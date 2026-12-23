#!/usr/bin/env python3
"""Register one disposable external-profile Online Engine through the System API."""

from __future__ import annotations

import argparse
import base64
from contextlib import contextmanager
from datetime import datetime, timedelta, timezone
import hashlib
import re
import json
import os
import stat
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid
from pathlib import Path
from typing import Callable, Mapping

if not __package__:
    sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
from scripts.test import online_browser


class RegistrationError(RuntimeError):
    pass


class MetadataGrantError(RegistrationError):
    """Stable fixture diagnostics; never include remote text or credentials."""
    def __init__(self, stage, code):
        self.stage, self.code = stage, code
        super().__init__(f'metadata_grant.{stage}.{code}')


def metadata_error_evidence(error, stage='scenario'):
    """Stable labels plus a digest; exception text may contain transport secrets."""
    result={'error_type':type(error).__name__,'stage':stage,
            'message_sha256':hashlib.sha256(str(error).encode()).hexdigest()}
    if isinstance(error,MetadataGrantError):result.update(stage=error.stage,code=error.code)
    else:
        result['code']='unexpected_error'
        match=re.search(r' returned HTTP ([1-5][0-9]{2})(?: \([a-zA-Z0-9_]{1,64}\))?$',str(error))
        if match:result.update(http_status=int(match[1]),code='http_request_failed')
    return result


def metadata_facts_evidence(facts, expected):
    """Keep contract facts; hash unknown identities and omit arbitrary payloads."""
    def digest(value):
        if value is None:return None
        try:
            raw=json.dumps(value,sort_keys=True,ensure_ascii=False,allow_nan=False,separators=(',',':')).encode()
            return {'sha256':hashlib.sha256(raw).hexdigest(),'bytes':len(raw)}
        except (ValueError,TypeError,RecursionError):
            return {'invalid_type':type(value).__name__}
    def known(value, allowed):
        return value if isinstance(value,str) and value in allowed else digest(value)
    def hex_value(value):
        return value if isinstance(value,str) and re.fullmatch('[0-9a-f]{64}',value) else digest(value)
    if not isinstance(facts,dict): return {'invalid_type':type(facts).__name__,'body':digest(facts)}
    fields={'schema_version','engine_id','item_fingerprint','item_type','full_name','basis_state','boundary_hash','observed_at','boundary'}
    result={'body':digest(facts),'unrecognized_field_count':len(set(facts)-fields)}
    for key in ('schema_version','engine_id','item_fingerprint','item_type','full_name'):
        if key in facts:result[key]=known(facts[key],{expected[key]})
    if 'basis_state' in facts:
        result['basis_state']=known(facts['basis_state'],{'complete','incomplete','needs_refresh','unsupported'})
    if 'boundary_hash' in facts:result['boundary_hash']=hex_value(facts['boundary_hash'])
    if 'observed_at' in facts:
        value=facts['observed_at']
        result['observed_at']=value if isinstance(value,str) and re.fullmatch(
            r'\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?(?:Z|[+-]\d{2}:\d{2})',value) else digest(value)
    boundary=facts.get('boundary')
    if not isinstance(boundary,dict):
        result['boundary']=digest(boundary);return result
    clean={'unrecognized_field_count':len(set(boundary)-{'layout','metadata_target','native_target','file_composition'})}
    if 'layout' in boundary:clean['layout']=known(boundary['layout'],{'single','multi','whole'})
    metadata=boundary.get('metadata_target')
    if isinstance(metadata,dict):
        view={'unrecognized_field_count':len(set(metadata)-{'target','layout','data_type','format','composition_digest'})}
        if 'target' in metadata:
            target=metadata['target']; matches=[t for t in expected['targets'] if t==target]
            view['target']=matches[0] if matches else digest(target)
        for key in ('data_type','format'):
            if key in metadata:view[key]=known(metadata[key],{expected[key]})
        if 'layout' in metadata:view['layout']=known(metadata['layout'],{'single','multi','whole'})
        if 'composition_digest' in metadata:view['composition_digest']=hex_value(metadata['composition_digest'])
        clean['metadata_target']=view
    else:clean['metadata_target']=digest(metadata)
    for field in ('native_target', 'file_composition'):
        if field in boundary:
            clean[field] = digest(boundary[field])
    result['boundary']=clean
    return result


SOURCE_INITIALIZER_ROLE = 'tenant.engine_access_delegation_administrator'
SOURCE_INITIALIZER_PERMISSIONS = {
    'iam.department.read',
    'iam.project_group.read',
    'iam.tenant_membership.read',
    'system.engine.read',
    'system.engine_access_delegation.create',
    'system.engine_access_delegation.read',
    'system.engine_access_delegation.revoke',
    'system.engine_access_grant.create',
    'system.engine_access_grant.read',
    'system.engine_access_grant.revoke',
    'system.engine_catalog.read',
}


def read_exact_record_authorization_facts(authorizer, path):
    """Read System's trusted Meta projection; a path alone never proves ownership."""
    engine_id = path['engine_id']
    leaf = path['segments'][-1]
    flat = leaf['term'] in ('index', 'keyspace', 'topic')
    full_name = leaf['name'] if flat else path['segments'][1]['name'] + '.' + leaf['name']
    fingerprint = hashlib.sha256(f'{engine_id}:{full_name}'.encode()).hexdigest()
    facts = authorizer.request('GET', f'/api/v1/system/engines/{engine_id}/data-items/{fingerprint}/authorization-facts', (200,)).payload
    expected = {'schema_version': 'meta.data_item_authorization_facts/v1',
                'engine_id': str(engine_id), 'item_fingerprint': fingerprint,
                'item_type': leaf['term'], 'full_name': full_name, 'basis_state': 'complete',
                'boundary': {'layout': 'single', 'native_target': path}}
    if flat:
        data_type = {'keyspace': 'key_value', 'topic': 'unknown', 'index': 'table'}[leaf['term']]
        metadata = facts.get('boundary', {}).get('metadata_target') if isinstance(facts, dict) and isinstance(facts.get('boundary'), dict) else None
        if (not isinstance(metadata, dict) or metadata.get('target') != path or metadata.get('layout') != 'single'
                or metadata.get('data_type') != data_type or not re.fullmatch('[0-9a-f]{64}', str(metadata.get('composition_digest')))):
            raise RegistrationError(leaf['term'] + ' metadata boundary mismatch')
        expected['boundary'] = {'layout': 'single', 'metadata_target': metadata}
    if (not isinstance(facts, dict) or any(facts.get(key) != value for key, value in expected.items())
        or not isinstance(facts.get('boundary_hash'), str) or not re.fullmatch('[0-9a-f]{64}', facts['boundary_hash'])
        or not facts.get('observed_at')):
        raise RegistrationError('source Grant requires a complete matching System authorization boundary')
    return facts


def source_grant_participants(authorizer, consumer, tenant_id, *, scan_preparation=False, approval_preparation=False, cdc_target_approval=False, table_write_preparation=False):
    """Verify separate tenant Users; preparation confers no consumer authority."""
    if type(tenant_id) is not int or tenant_id <= 1:
        raise RegistrationError('source Grant preparation requires a disposable nondefault Tenant')
    def identity(client):
        context = client.request('GET', '/api/v1/system/auth/context', (200,)).payload
        if not isinstance(context, dict):
            raise RegistrationError('source Grant preparation requires a current User AuthContext')
        principal, scope = context.get('principal', {}), context.get('context', {})
        principal_id = principal.get('id')
        if (principal.get('type') != 'user' or scope.get('type') != 'tenant'
            or scope.get('tenant_id') != str(tenant_id) or not isinstance(principal_id, str)
            or not re.fullmatch('[1-9][0-9]*', principal_id)):
            raise RegistrationError('source Grant preparation requires current Users in the disposable Tenant')
        return context, principal_id
    current, initializer_id = identity(authorizer)
    _, recipient_id = identity(consumer)
    roles = current.get('authorization', {}).get('role_assignments', [])
    permissions = {permission for role in roles for permission in role.get('permissions', [])}
    expected_permissions = SOURCE_INITIALIZER_PERMISSIONS
    if scan_preparation:
        expected_permissions = expected_permissions | {'meta.scan_task.execute', 'meta.scan_task.read'}
    if approval_preparation:
        expected_permissions = expected_permissions | {'system.develop_file_create_approval.create'}
    if cdc_target_approval:
        expected_permissions = expected_permissions | {'transfer.cdc_target.approve'}
    if table_write_preparation:
        expected_permissions = expected_permissions | {'system.engine_access_grant.approve'}
    if (type(table_write_preparation) is not bool or type(scan_preparation) is not bool or type(approval_preparation) is not bool or type(cdc_target_approval) is not bool or initializer_id == recipient_id or permissions != expected_permissions
        or not any(role.get('role_key') == SOURCE_INITIALIZER_ROLE for role in roles)):
        raise RegistrationError('source initializer must be separate and have the exact formal engine authorization administrator permissions')
    return initializer_id, recipient_id


class _ExactGrantLifecycle:
    """Shared formal identity, visibility observations and precise revocation."""
    def __init__(self, authorizer, consumer, tenant_id, *, on_change=None, on_evidence=None, scan_preparation=False, approval_preparation=False, cdc_target_approval=False, table_write_preparation=False):
        self.phase = 'participants'
        self.operator, self.recipient = source_grant_participants(authorizer, consumer, tenant_id, scan_preparation=scan_preparation, approval_preparation=approval_preparation, cdc_target_approval=cdc_target_approval, table_write_preparation=table_write_preparation)
        self.authorizer, self.consumer = authorizer, consumer
        self.pending = []
        self.on_change = on_change
        self.on_evidence = on_evidence

    read_check_path = '/api/v1/system/engine-access/read-observations/current-source'

    def observe_current_read(self, target, allowed, *, phase='read_check'):
        self.phase = phase
        response = self.consumer.request('POST', self.read_check_path,
                                         (200,) if allowed else (403,), {'targets': [target]})
        if allowed and (not isinstance(response.payload, dict) or not response.payload.get('observed_at')):
            raise MetadataGrantError(phase, 'read_observation_invalid')
        return response.payload

    def checkpoint(self):
        if self.on_change is not None:
            self.on_change(self.pending)

    def observe(self, target, visible, *, phase='visibility_check'):
        self.phase=phase
        result = self.consumer.request('POST', '/api/v1/system/engine-access/metadata-checks/meta-query',
                                       (200,), {'targets': [target]}).payload
        if (not isinstance(result, dict) or not result.get('observed_at')
            or result.get('targets') != [dict(target=target, visible=visible)]):
            raise MetadataGrantError(phase,'visibility_mismatch')
        return result

    def cleanup(self, *, rows=None, on_revocation=None):
        errors = []
        for row in list(self.pending if rows is None else rows):
            try:
                self.phase='grant_revoke'
                response = self.authorizer.request('POST', f"/api/v1/system/engines/{row['engine']}/access_grants/{row['request_id']}/revoke",
                    (200,) if row['confirmed'] else (200,404), {'reason':'Disposable Online metadata cleanup'})
                if on_revocation is not None:
                    self.phase = 'revoke_receipt'
                    on_revocation(row, response, None)
                visibility = self.observe(row['target'],False,phase='visibility_after_revoke')
                if on_revocation is not None:
                    self.phase = 'revocation_evidence'
                    on_revocation(row, response, visibility)
                self.pending.remove(row)
                self.checkpoint()
            except Exception as error:
                errors.append(row['request_id'])
                if self.on_evidence:
                    try:self.on_evidence({'stage':'failure','request_id':row['request_id'],
                        'error':metadata_error_evidence(error,self.phase)})
                    except Exception:errors.append('evidence_write_failed')
        if errors:
            raise MetadataGrantError('cleanup','revoke_or_visibility_failed')
        return {'grants_revoked': True, 'metadata_hidden': True}



class ExactFileMetadataGrants(_ExactGrantLifecycle):
    """Issue exact metadata Grants or explicit reads using Meta's separate read proof."""
    @staticmethod
    def target(engine, full_name, storage, *, layout='single'):
        parts = full_name.split('/') if isinstance(full_name, str) else []
        if (type(engine) is not int or engine <= 0 or storage not in {'nfs', 'minio', 'hdfs', 'ftp'} or not parts
            or len(parts) > 63 or any(not p or p in {'.', '..'} or any(c in p for c in '\\:\x00') for p in parts)
            or (storage == 'minio' and len(parts) < 2) or layout not in {'single', 'multi', 'whole'}
            or (layout == 'whole' and storage != 'minio')):
            raise RegistrationError('metadata Grant requires an exact file or object target')
        if storage == 'minio':
            segments = [dict(term='service', kind='service', name=''), dict(term='bucket', kind='bucket', name=parts[0])]
            segments += [dict(term='prefix', kind='prefix', name=p) for p in (parts[1:] if layout == 'whole' else parts[1:-1])]
            if layout != 'whole':
                segments += [dict(term='object', kind='object', name=parts[-1])]
        else:
            segments = [dict(term='root', kind='root', name='')]
            segments += [dict(term='directory', kind='directory', name=p) for p in parts[:-1]]
            segments += [dict(term='file', kind='file', name=parts[-1])]
        return dict(version='catalog.path/v1', engine_id=engine, segments=segments)

    def metadata_facts(self, engine, full_name, storage, *, data_type, format_name, layouts):
        if (not isinstance(layouts,tuple) or not layouts
            or any(not isinstance(layout,str) or layout not in {'single','multi','whole'} for layout in layouts)
            or len(set(layouts))!=len(layouts)):
            raise MetadataGrantError('facts_validate','allowed_layouts_invalid')
        targets=[self.target(engine,full_name,storage,layout=layout) for layout in layouts]
        fingerprint=hashlib.sha256(f'{engine}:{full_name}'.encode()).hexdigest()
        expected=dict(schema_version='meta.data_item_authorization_facts/v1',engine_id=str(engine),
            item_fingerprint=fingerprint,item_type='object' if storage=='minio' else 'file',full_name=full_name,
            data_type=data_type,format=format_name,targets=targets)
        context={'engine_id':engine,'full_name':full_name,'allowed_layouts':list(layouts),
                 'expected_data_type':data_type,'expected_format':format_name}
        def fail(code):
            if self.on_evidence:self.on_evidence({'stage':'failure','error_stage':'facts_validate','code':code,**context})
            raise MetadataGrantError('facts_validate',code)
        self.phase='facts_read'
        try:
            facts=self.authorizer.request('GET',f'/api/v1/system/engines/{engine}/data-items/{fingerprint}/authorization-facts',(200,)).payload
        except Exception as error:
            if self.on_evidence:self.on_evidence({'stage':'failure','error_stage':'facts_read',
                'code':'request_failed','error':metadata_error_evidence(error,'facts_read'),**context})
            raise MetadataGrantError('facts_read','request_failed') from None
        self.phase='facts_validate'
        if self.on_evidence:self.on_evidence({'stage':'authorization_facts',**context,
                                              'facts':metadata_facts_evidence(facts,expected)})
        if not isinstance(facts,dict):fail('response_shape_invalid')
        if any(facts.get(k)!=expected[k] for k in ('schema_version','engine_id','item_fingerprint','item_type','full_name')):
            fail('identity_mismatch')
        if facts.get('basis_state')!='complete':fail('basis_not_complete')
        boundary=facts.get('boundary')
        if not isinstance(boundary,dict):fail('boundary_shape_invalid')
        layout=boundary.get('layout')
        if not isinstance(layout,str) or layout not in layouts:fail('layout_not_allowed')
        fields = set(boundary) - {'layout'}
        if len(fields) != 1 or not fields <= {'metadata_target', 'file_composition', 'native_target'}:
            fail('boundary_fields_mismatch')
        field, = fields
        value = boundary[field]
        if not isinstance(value, dict):
            fail('boundary_value_invalid')
        target = self.target(engine, full_name, storage, layout=layout)
        if field == 'metadata_target':
            if value.get('layout') != layout:
                fail('boundary_layout_mismatch')
            if value.get('target') != target:
                fail('target_mismatch')
            if value.get('data_type') != data_type or value.get('format') != format_name:
                fail('item_type_mismatch')
            if not re.fullmatch('[0-9a-f]{64}', str(value.get('composition_digest', ''))):
                fail('composition_digest_invalid')
            if set(value) != {'target', 'layout', 'data_type', 'format', 'composition_digest'}:
                fail('boundary_fields_mismatch')
        elif field == 'file_composition':
            # Meta admits a composition only for the data type of its declared format.
            if value.get('format') != format_name:
                fail('item_type_mismatch')
            if layout not in {'single', 'multi'}:
                fail('boundary_layout_mismatch')
            composition_fields = {'format', 'refs'}
            if format_name == 'tiff':
                composition_fields.add('source_layout')
                if value.get('source_layout') != layout:
                    fail('boundary_layout_mismatch')
            if set(value) != composition_fields:
                fail('boundary_fields_mismatch')
            refs = value.get('refs')
            if not isinstance(refs, list) or not all(isinstance(ref, dict) for ref in refs):
                fail('composition_refs_invalid')
            primary = [ref for ref in refs if ref.get('primary') is True]
            if len(primary) != 1 or primary[0].get('required') is not True or primary[0].get('target') != target:
                fail('target_mismatch')
        else:
            # The native object boundary binds the path; format and data type
            # are checked on the scenario's Meta item projection.
            if storage != 'minio' or layout != 'single':
                fail('boundary_layout_mismatch')
            if value != target:
                fail('target_mismatch')
        if not re.fullmatch('[0-9a-f]{64}',str(facts.get('boundary_hash',''))):fail('boundary_hash_invalid')
        observed=facts.get('observed_at')
        try:
            if not isinstance(observed,str) or datetime.fromisoformat(observed.replace('Z','+00:00')).tzinfo is None:raise ValueError()
        except (ValueError,TypeError):fail('observed_at_invalid')
        return facts

    def grant(self, engine, full_name, storage, *, data_type, format_name, layout, expires_at=None, action="metadata_read"):
        self.phase='expiry_validate'
        if expires_at is not None:
            try:
                remaining = (datetime.fromisoformat(expires_at.replace('Z', '+00:00')) - datetime.now(timezone.utc)).total_seconds()
                if not 0 < remaining <= 10800: raise ValueError()
            except (ValueError, TypeError, AttributeError):
                raise MetadataGrantError('expiry_validate','expiry_out_of_bounds') from None
        target = self.target(engine, full_name, storage, layout=layout)
        fingerprint = hashlib.sha256(f'{engine}:{full_name}'.encode()).hexdigest()
        facts=self.metadata_facts(engine,full_name,storage,data_type=data_type,format_name=format_name,layouts=(layout,))
        boundary = facts['boundary']
        boundary_hash = facts['boundary_hash']
        if action == 'read' and storage == 'minio':
            proof = facts.get('whole_table_read')
            expected = dict(format='parquet', rule_version=1, root=target)
            if (layout != 'whole' or data_type != 'table' or format_name != 'parquet'
                or 'metadata_target' not in boundary or not isinstance(proof, dict)
                or set(proof) != {'scope', 'boundary_hash', 'item_fingerprint'}
                or proof['item_fingerprint'] != fingerprint or proof['scope'] != expected
                or type(proof['scope']['rule_version']) is not int
                or proof['boundary_hash'] == boundary_hash
                or not isinstance(proof['boundary_hash'], str)
                or not re.fullmatch('[0-9a-f]{64}', proof['boundary_hash'])):
                raise MetadataGrantError('facts_validate', 'whole_table_read_required')
            boundary, boundary_hash = proof, proof['boundary_hash']
        elif action == 'read':
            proof = facts.get('single_file_read')
            expected = dict(format=format_name, refs=[dict(target=target, role='main', required=True, primary=True)])
            if (storage not in {'hdfs', 'ftp'} or layout != 'single' or data_type != 'table' or format_name not in ('csv','json','parquet')
                or 'metadata_target' not in boundary or not isinstance(proof, dict)
                or set(proof) != {'file_composition','boundary_hash','item_fingerprint'}
                or proof['item_fingerprint'] != fingerprint or proof['file_composition'] != expected
                or proof['boundary_hash'] == boundary_hash
                or not re.fullmatch('[0-9a-f]{64}', str(proof['boundary_hash']))):
                raise MetadataGrantError('facts_validate','single_file_read_required')
            boundary, boundary_hash = proof, proof['boundary_hash']
        elif action != 'metadata_read':
            raise MetadataGrantError('facts_validate','invalid_action')
        self.observe(target,False,phase='visibility_before_grant')
        command = str(uuid.uuid4())
        body = dict(request_id=command, catalog_path=target, item_fingerprint=fingerprint,
                    expected_boundary_hash=boundary_hash, recipient_type='user', recipient_id=self.recipient,
                    action=action, expiry_mode='until_revoked', reason='Disposable Online exact file Grant acceptance')
        if expires_at is not None:
            body.update(expiry_mode='at_time', expires_at=expires_at)
        pending = dict(engine=engine, request_id=command, target=target, confirmed=False)
        self.pending.append(pending)  # Unknown write outcomes must also be cleaned.
        self.checkpoint()
        self.phase='grant_create'
        receipt = self.authorizer.request('POST', f'/api/v1/system/engines/{engine}/access_grants', (201,), body).payload
        self.phase='receipt_validate'
        expected = {k:body[k] for k in ('request_id','catalog_path','item_fingerprint','recipient_type','recipient_id','action','expiry_mode')}
        expected.update(engine_id=str(engine), boundary_hash=boundary_hash,
                        metadata_target=boundary.get('metadata_target'), file_composition=boundary.get('file_composition'),
                        scope=boundary.get('scope'), approval_mode='independent', operator_principal_id=self.operator, revocation=None)
        if expires_at is None:
            expected['expires_at'] = None
        else:
            try:
                if datetime.fromisoformat(receipt['expires_at'].replace('Z', '+00:00')) != datetime.fromisoformat(expires_at.replace('Z', '+00:00')):
                    raise ValueError()
            except (KeyError, TypeError, ValueError):
                raise MetadataGrantError('receipt_validate','expiry_mismatch') from None
        if (not isinstance(receipt, dict) or any(receipt.get(k) != v for k,v in expected.items())
            or (expected['scope'] is not None and type(receipt['scope']['rule_version']) is not int)
            or receipt.get('native_target') is not None
            or receipt.get('node_recursive') is not None):
            raise MetadataGrantError('receipt_validate','boundary_mismatch')
        pending['confirmed'] = True
        self.checkpoint()
        self.observe(target,True,phase='visibility_after_grant')
        return receipt



class ExactFileReadGrants(_ExactGrantLifecycle):
    """Exact read Grants for complete single-file inputs and produced results."""
    target = staticmethod(ExactFileMetadataGrants.target)

    @staticmethod
    def _composition(storage, file_format, target):
        roles = {('nfs', 'geopackage'): 'container', ('nfs', 'tiff'): 'image', ('minio', 'geojson'): 'data'}
        role = roles.get((storage, file_format))
        if role is None:
            raise MetadataGrantError('file_facts', 'unsupported_storage_format')
        composition = dict(format=file_format, refs=[dict(target=target, role=role, required=True, primary=True)])
        if file_format == 'tiff':
            composition['source_layout'] = 'single'
        return composition

    def observe(self, target, allowed, *, phase='read_check'):
        return self.observe_current_read(target, allowed, phase=phase)

    def grant(self, engine, full_name, *, storage='nfs', file_format=None, expires_at=None):
        if file_format is None:
            file_format = {'nfs': 'geopackage', 'minio': 'geojson'}.get(storage)
        target = self.target(engine, full_name, storage)
        composition = self._composition(storage, file_format, target)
        item_type = 'object' if storage == 'minio' else 'file'
        fingerprint = hashlib.sha256(f'{engine}:{full_name}'.encode()).hexdigest()
        self.phase = 'file_facts'
        facts = self.authorizer.request('GET', f'/api/v1/system/engines/{engine}/data-items/{fingerprint}/authorization-facts', (200,)).payload
        expected = dict(schema_version='meta.data_item_authorization_facts/v1', engine_id=str(engine),
                        item_fingerprint=fingerprint, item_type=item_type, full_name=full_name, basis_state='complete',
                        boundary=dict(layout='single', file_composition=composition))
        if (not isinstance(facts, dict) or any(facts.get(k) != v for k, v in expected.items())
            or not re.fullmatch('[0-9a-f]{64}', str(facts.get('boundary_hash', ''))) or not facts.get('observed_at')):
            raise MetadataGrantError(self.phase, 'complete_file_boundary_required')
        self.observe(target, False, phase='read_before_grant')
        command = str(uuid.uuid4())
        body = dict(request_id=command, catalog_path=target, item_fingerprint=fingerprint,
                    expected_boundary_hash=facts['boundary_hash'], recipient_type='user', recipient_id=self.recipient,
                    action='read', expiry_mode='until_revoked', reason=f'Disposable Online exact {file_format} source read')
        if expires_at is not None:
            body.update(expiry_mode='at_time', expires_at=expires_at.isoformat())
        pending = dict(engine=engine, request_id=command, target=target, confirmed=False)
        self.pending.append(pending)
        self.checkpoint()
        self.phase = 'file_grant_create'
        receipt = self.authorizer.request('POST', f'/api/v1/system/engines/{engine}/access_grants', (201,), body).payload
        expected = {k:body[k] for k in ('request_id', 'catalog_path', 'item_fingerprint', 'recipient_type', 'recipient_id', 'action', 'expiry_mode')}
        expected.update(engine_id=str(engine), boundary_hash=facts['boundary_hash'], file_composition=composition,
                        approval_mode='independent', operator_principal_id=self.operator, revocation=None)
        if expires_at is None:
            expected['expires_at'] = None
        else:
            try:
                observed_expiry = datetime.fromisoformat(receipt['expires_at'].replace('Z', '+00:00'))
            except (AttributeError, KeyError, TypeError, ValueError):
                raise MetadataGrantError('receipt_validate', 'read_expiry_mismatch') from None
            if observed_expiry != expires_at:
                raise MetadataGrantError('receipt_validate', 'read_expiry_mismatch')
        if (not isinstance(receipt, dict) or any(receipt.get(k) != v for k,v in expected.items())
            or receipt.get('node_recursive') is not None or receipt.get('metadata_target') or receipt.get('scope')):
            raise MetadataGrantError('receipt_validate', 'file_boundary_mismatch')
        pending['confirmed'] = True
        self.checkpoint()
        self.observe(target, True, phase='read_after_grant')
        return receipt

    def cleanup(self, *, rows=None, on_revocation=None):
        super().cleanup(rows=rows, on_revocation=on_revocation)
        return {'grants_revoked': True, 'content_reads_denied': True}

    def production_grant(self, engine, full_name, execution_id, *, file_format='geopackage', expires_at=None):
        """Observe the producer's existing initial Grant; never issue a substitute."""
        target = self.target(engine, full_name, 'nfs')
        composition = self._composition('nfs', file_format, target)
        query = urllib.parse.urlencode(dict(catalog_path=json.dumps(target, separators=(',', ':')),
                        recipient_type='user', recipient_id=self.recipient, page=1, page_size=100))
        self.phase = 'initial_grant_history'
        listing = self.authorizer.request('GET', f'/api/v1/system/engines/{engine}/access_grants/history?{query}', (200,)).payload
        if (not isinstance(listing, dict) or not isinstance(listing.get('data'), list)
            or type(listing.get('total')) is not int or listing['total'] != len(listing['data'])):
            raise MetadataGrantError(self.phase, 'history_incomplete')
        rows = [row for row in listing['data'] if row.get('catalog_path') == target and row.get('action') == 'read'
                and row.get('recipient_type') == 'user' and row.get('recipient_id') == self.recipient
                and row.get('approval_mode') == 'task_production' and row.get('production_execution_id') == execution_id
                and row.get('producer_owner') == 'develop' and row.get('revocation') is None]
        if not rows:
            return None
        if len(rows) != 1:
            raise MetadataGrantError(self.phase, 'initial_grant_not_unique')
        row = rows[0]
        # Track the original revocation anchor before validating its projection.
        try:
            valid_id = str(uuid.UUID(row['request_id'])) == row['request_id']
        except (ValueError, TypeError, KeyError):
            valid_id = False
        if not valid_id:
            raise MetadataGrantError(self.phase, 'initial_grant_identity_invalid')
        self.pending.append(dict(engine=engine, request_id=row['request_id'], target=target, confirmed=True))
        self.checkpoint()
        if (row.get('engine_id') != str(engine) or row.get('item_fingerprint') != hashlib.sha256(f'{engine}:{full_name}'.encode()).hexdigest()
            or not re.fullmatch('[0-9a-f]{64}', str(row.get('boundary_hash', '')))
            or row.get('file_composition') != composition or row.get('node_recursive') is not None
            or row.get('operator_principal_id') != self.recipient or not row.get('production_result_id')):
            raise MetadataGrantError(self.phase, 'initial_grant_boundary_mismatch')
        expiry_mode = 'at_time' if expires_at is not None else 'until_revoked'
        raw_expiry = row.get('expires_at')
        try:
            actual_expiry = None if raw_expiry is None else datetime.fromisoformat(raw_expiry.replace('Z', '+00:00'))
        except (AttributeError, TypeError, ValueError):
            raise MetadataGrantError(self.phase, 'initial_grant_expiry_mismatch') from None
        if row.get('expiry_mode') != expiry_mode or actual_expiry != expires_at:
            raise MetadataGrantError(self.phase, 'initial_grant_expiry_mismatch')
        self.observe(target, True, phase='initial_grant_readable')
        return row


class DevelopFileReadGrants(ExactFileReadGrants):
    """Observe the current read Grants of the ordinary Develop workflow user."""
    read_check_path = '/api/v1/system/engine-access/read-checks/develop-workflow-result'


def approve_geopackage_save(authorizer, execution_id, tenant_id, actor_id, target, *, on_evidence, target_index=0):
    """One command against the formal original context; unknown outcomes never resubmit."""
    path = f'/api/v1/system/execution-authorizations/develop-file-workflows/{execution_id}/create-approval-context?target_index={target_index}'
    context = authorizer.request('GET', path, (200,)).payload
    if (not isinstance(context, dict) or context.get('execution_id') != execution_id
        or context.get('tenant_id') != str(tenant_id) or context.get('actor_principal_id') != str(actor_id)
        or type(context.get('expected_attempt')) is not int or context['expected_attempt'] != 1
        or not re.fullmatch('[1-9][0-9]*', str(context.get('authorization_id', '')))
        or not re.fullmatch('[0-9a-f]{64}', str(context.get('scope_digest', '')))
        or type(context.get('target_index')) is not int or context['target_index'] != target_index
        or not isinstance(context.get('target'), dict) or context['target'].get('target') != target
        or context['target'].get('mode') != 'fail' or not context['target'].get('engine_version')
        or context.get('state') != 'awaiting_approval' or context.get('approval') is not None):
        raise MetadataGrantError('approval_context', 'original_binding_mismatch')
    try:
        expires = datetime.fromisoformat(context['authorization_expires_at'].replace('Z', '+00:00'))
        observed = datetime.fromisoformat(context['observed_at'].replace('Z', '+00:00'))
        if expires.tzinfo is None or observed.tzinfo is None or not expires > max(observed, datetime.now(timezone.utc)):
            raise ValueError()
    except (ValueError, TypeError, KeyError):
        raise MetadataGrantError('approval_context', 'expiry_invalid') from None
    # Archive the original binding and intent before the only possible write.
    on_evidence(dict(stage='approval_intent', context=context))
    body = dict(target_index=target_index, scope_digest=context['scope_digest'], expires_at=context['authorization_expires_at'])
    try:
        receipt = authorizer.request('POST', f"/api/v1/system/execution-authorizations/{context['authorization_id']}/develop-geopackage-create-approvals", (201,), body).payload
    except Exception:
        on_evidence(dict(stage='approval_outcome_unknown', authorization_id=context['authorization_id'], target_index=target_index))
        raise MetadataGrantError('approval_command', 'outcome_unknown_no_resubmit') from None
    try:
        valid = (isinstance(receipt, dict) and str(uuid.UUID(receipt['approval_id'])) == receipt['approval_id']
                 and datetime.fromisoformat(receipt['expires_at'].replace('Z', '+00:00')) == expires
                 and observed <= datetime.fromisoformat(receipt['approved_at'].replace('Z', '+00:00')) < expires)
    except (ValueError, KeyError, TypeError):
        valid = False
    if not valid:
        raise MetadataGrantError('approval_receipt', 'receipt_mismatch_no_resubmit')
    on_evidence(dict(stage='approval_confirmed', target_index=target_index, receipt=receipt))
    return receipt


def manager_source_denied(payload):
    return (isinstance(payload, dict) and set(payload) <= {'error', 'error_code'}
            and bool(payload.get('error')) and payload.get('error_code') != 'security_protection_required')


@contextmanager
def sole_node_read(grants, scope, *, recursive, lifetime=None):
    """Exercise one rule on an otherwise empty disposable engine, including its real end state."""
    engine = scope['engine_id']
    route = f'/api/v1/system/engines/{engine}/access_grants'
    request = grants.authorizer.request
    command = str(uuid.uuid4())
    rule = dict(request_id=command, catalog_path=scope, node_recursive=recursive, action='read',
                recipient_type='user', recipient_id=grants.recipient, expiry_mode='until_revoked')
    expires = None

    def check(row, *, current=False):
        actual = row.get('expires_at')
        if actual:
            actual = datetime.fromisoformat(actual.replace('Z', '+00:00'))
        if (any(row.get(key) != value for key, value in rule.items())
                or row.get('node_recursive') is not recursive or actual != expires
                or row.get('approval_mode') != 'independent' or row.get('item_fingerprint')
                or any(row.get(k) for k in ('boundary_hash', 'file_composition', 'scope', 'metadata_target', 'revocation'))
                or (current and row.get('grant_count') != 1)
                or (not current and (row.get('operator_principal_id') != grants.operator
                                     or row.get('engine_id') != str(engine)))):
            raise RegistrationError('unexpected node Grant scope, identity or lifetime')

    def relations(active=False):
        page = request('GET', route, (200,)).payload
        if page.get('total') != int(active) or len(page['data']) != int(active):
            raise RegistrationError('unexpected current Grant count on disposable engine')
        if active:
            check(page['data'][0], current=True)

    relations()
    if lifetime is not None:
        expires = datetime.now(timezone.utc).replace(microsecond=0) + timedelta(seconds=lifetime)
        rule.update(expiry_mode='at_time')
    body = dict(rule, reason='Disposable Online record node read')
    if expires:
        body['expires_at'] = expires.isoformat()
    evidence = dict(rule, operator=grants.operator, expires_at=body.get('expires_at'))
    issued = expired = False
    try:
        receipt = request('POST', route, (201,), body).payload
        issued = True
        check(receipt)
        relations(True)
        yield evidence
        if expires:
            remaining = (expires - datetime.now(timezone.utc)).total_seconds()
            if not 0 < remaining <= lifetime:
                raise RegistrationError('node reads missed their active window')
            time.sleep(remaining + 0.25)
            query = urllib.parse.urlencode(dict(state='expired', recipient_type='user',
                                                recipient_id=grants.recipient, page_size=100))
            history = request('GET', route + '/history?' + query, (200,)).payload
            if history.get('total') != 1 or len(history['data']) != 1:
                raise RegistrationError('expected one naturally expired node Grant')
            check(history['data'][0])
            expired = True
            evidence['expired_without_revocation'] = True
    finally:
        if not expired:
            statuses = (200,) + ((409,) if expires else ()) + (() if issued else (404,))
            reply = request('POST', f'{route}/{command}/revoke', statuses,
                            {'reason': 'End disposable Online node read'})
            if reply.status == 200:
                if reply.payload.get('request_id') != command or reply.payload.get('revoked_request_ids') != [command]:
                    raise RegistrationError('wrong node Grant withdrawn')
                evidence['revoked'] = True
            if reply.status == 409 and reply.payload.get('error_code') != 'engine_access_grant_expired':
                raise RegistrationError('unexpected node Grant cleanup conflict')
        relations()


class ExactRecordGrants(_ExactGrantLifecycle):
    """Exact formal table, collection, index, topic or keyspace grants with an explicit action."""
    def __init__(self, authorizer, consumer, tenant_id, *, action, **options):
        if action not in {'metadata_read', 'read'}:
            raise MetadataGrantError('action_validate', 'record_action_invalid')
        self.action = action
        super().__init__(authorizer, consumer, tenant_id, **options)

    def observe(self, target, allowed, *, phase='visibility_check'):
        if self.action == 'metadata_read':
            return super().observe(target, allowed, phase=phase)
        self.phase = phase
        if target['segments'][-1]['term'] in ('index', 'keyspace', 'topic'):
            super().observe(target, allowed, phase=phase)
            return self.observe_current_read(target, allowed, phase=phase)
        # Each grant/revoke deliberately changes the basis: start a fresh query
        # for this observation, then prove the same basis before accepting it.
        nonce, expected_tag = uuid.uuid4().hex, None
        full_name = target['segments'][1]['name'] + '.' + target['segments'][2]['name']
        fingerprint = hashlib.sha256(f"{target['engine_id']}:{full_name}".encode()).hexdigest()
        for _ in range(2):
            result = self.consumer.request('POST', '/api/v1/system/engine-access/metadata-checks/manager-search',
                (200,), dict(targets=[target], query_nonce=nonce, expected_observation_tag=expected_tag)).payload
            if not isinstance(result, dict):
                raise MetadataGrantError(phase, 'read_observation_invalid')
            tag, observed_at = result.get('observation_tag'), result.get('observed_at')
            try:
                if not isinstance(tag, str) or not re.fullmatch('[A-Za-z0-9_-]{43}', tag):
                    raise ValueError()
                decoded = base64.urlsafe_b64decode(tag + '=')
                if len(decoded) != 32 or base64.urlsafe_b64encode(decoded).decode().rstrip('=') != tag:
                    raise ValueError()
                if not isinstance(observed_at, str): raise ValueError()
                observed = datetime.fromisoformat(observed_at.replace('Z', '+00:00'))
                if observed.tzinfo is None or observed == datetime.min.replace(tzinfo=timezone.utc):
                    raise ValueError()
            except (ValueError, TypeError):
                raise MetadataGrantError(phase, 'read_observation_invalid') from None
            if expected_tag is not None and tag != expected_tag:
                raise MetadataGrantError(phase, 'read_observation_mismatch')
            if not isinstance(result.get('targets'), list) or len(result['targets']) != 1:
                raise MetadataGrantError(phase, 'read_observation_invalid')
            row = result['targets'][0]
            if (not isinstance(row, dict) or row.get('target') != target
                or type(row.get('visible')) is not bool or type(row.get('content_readable')) is not bool
                or row['content_readable'] is not allowed or (allowed and not row['visible'])
                or row.get('item_fingerprint', '') != (fingerprint if row['visible'] else '')):
                raise MetadataGrantError(phase, 'read_observation_mismatch')
            expected_tag = tag
    @staticmethod
    def target(engine, namespace, name, item_term, namespace_term="database"):
        if item_term == 'keyspace':
            if (type(engine) is not int or engine <= 0 or namespace is not None or namespace_term != 'server' or name != 'keyspace'):
                raise MetadataGrantError('target_validate', 'record_target_invalid')
            return dict(version='catalog.path/v1', engine_id=engine, segments=[
                dict(term='server', kind='server', name=''), dict(term='keyspace', kind='keyspace', name=name)])
        if item_term == 'topic':
            if (type(engine) is not int or engine <= 0 or namespace is not None or namespace_term != 'service'
                    or not isinstance(name, str) or name in ('.', '..') or not re.fullmatch(r'[A-Za-z0-9_.-]{1,249}', name)):
                raise MetadataGrantError('target_validate', 'record_target_invalid')
            return dict(version='catalog.path/v1', engine_id=engine, segments=[
                dict(term='service', kind='service', name=''), dict(term='topic', kind='topic', name=name)])
        if item_term == 'index':
            if (type(engine) is not int or engine <= 0 or namespace is not None or namespace_term != 'service'
                    or not isinstance(name, str) or not re.fullmatch(r'[a-z0-9][a-z0-9_.-]{0,254}', name)):
                raise MetadataGrantError('target_validate', 'record_target_invalid')
            return dict(version='catalog.path/v1', engine_id=engine, segments=[
                dict(term='service', kind='service', name=''), dict(term='index', kind='index', name=name)])
        if (namespace_term not in {"schema", "database"} or type(engine) is not int or engine <= 0 or item_term not in {'table', 'collection'}
            or any(not isinstance(v, str) or not v or any(c in v for c in '/\\.\x00') for v in (namespace, name))):
            raise MetadataGrantError('target_validate', 'record_target_invalid')
        return dict(version='catalog.path/v1', engine_id=engine, segments=[
            dict(term='server', kind='server', name=''),
            dict(term=namespace_term, kind='namespace', name=namespace),
            dict(term=item_term, kind=item_term, name=name)])

    def grant(self, engine, namespace, name, item_term, *, namespace_term="database"):
        target = self.target(engine, namespace, name, item_term, namespace_term)
        facts = read_exact_record_authorization_facts(self.authorizer, target)
        if item_term in ('index', 'keyspace', 'topic') and self.action == 'read':
            binding = facts.get(item_term + '_read')
            if (not isinstance(binding, dict) or set(binding) != {'item_fingerprint', 'boundary_hash', 'native_target'}
                    or binding['item_fingerprint'] != facts['item_fingerprint'] or binding['native_target'] != target
                    or not re.fullmatch('[0-9a-f]{64}', str(binding['boundary_hash']))
                    or binding['boundary_hash'] == facts['boundary_hash']):
                raise MetadataGrantError('facts_validate', item_term + '_read_boundary_mismatch')
            facts = binding
        self.observe(target, False, phase='visibility_before_grant')
        command = str(uuid.uuid4())
        body = dict(request_id=command, catalog_path=target, item_fingerprint=facts['item_fingerprint'],
            expected_boundary_hash=facts['boundary_hash'], recipient_type='user', recipient_id=self.recipient,
            action=self.action, expiry_mode='until_revoked', reason='Disposable Online exact record access acceptance')
        pending = dict(engine=engine, request_id=command, target=target, action=self.action, confirmed=False)
        self.pending.append(pending)
        self.checkpoint()  # Persist before POST, including an uncertain write outcome.
        receipt = self.authorizer.request('POST', f'/api/v1/system/engines/{engine}/access_grants', (201,), body).payload
        expected = {key: body[key] for key in ('request_id', 'catalog_path', 'item_fingerprint',
            'recipient_type', 'recipient_id', 'action', 'expiry_mode')}
        expected.update(engine_id=str(engine), boundary_hash=facts['boundary_hash'],
            approval_mode='independent', operator_principal_id=self.operator, revocation=None, expires_at=None)
        if (not isinstance(receipt, dict) or any(receipt.get(k) != v for k, v in expected.items())
            or receipt.get('metadata_target') or receipt.get('file_composition') or receipt.get('scope')
            or receipt.get('node_recursive') is not None
            or receipt.get('native_target')):
            raise MetadataGrantError('receipt_validate', 'record_boundary_mismatch')
        pending['confirmed'] = True
        self.checkpoint()
        self.observe(target, True, phase='visibility_after_grant')
        return receipt



def verify_native_preview_metadata_only(authorizer, consumer, tenant_id, engine_id, namespace_term, namespace, table, *, on_change):
    """Ordinary consumer pages must reject content for the same exact metadata-only table."""
    grants = ExactRecordGrants(authorizer, consumer, tenant_id, action='metadata_read',
                              scan_preparation=True, on_change=on_change)
    try:
        receipt = grants.grant(engine_id, namespace, table, 'table', namespace_term=namespace_term)
        target = receipt['catalog_path']
        consumer.request('POST', '/api/v1/system/engine-access/read-observations/current-source',
                         (403,), {'targets': [target]})
        items = consumer.request('GET', f'/api/v1/meta/engines/{engine_id}/items?branch=' + urllib.parse.quote(namespace, safe=''), (200,)).payload
        if not isinstance(items, list):
            raise RegistrationError('metadata-only preview requires the consumer Meta catalog')
        matches = [item for item in items if item.get('full_name') == namespace + '.' + table
                   and item.get('fingerprint') == receipt['item_fingerprint'] and item.get('item_type') == 'table']
        if len(matches) != 1 or type(matches[0].get('id')) is not int or matches[0]['id'] <= 0:
            raise RegistrationError('metadata-only preview requires the exact scanned table')
        locator = (f'addp://engine/{engine_id}/path/' + '/'.join(urllib.parse.quote(part, safe='') for part in (namespace, table))
                   + '?type=table&item_id=' + str(matches[0]['id']))
        context = consumer.request('GET', '/api/v1/system/auth/context', (200,)).payload
        expected = dict(locator=locator, engine_id=engine_id, tenant_id=str(tenant_id),
                        principal_id=context['principal']['id'],
                        permissions=sorted({permission for role in context['authorization']['role_assignments'] for permission in role['permissions']}))
        root = Path(__file__).resolve().parents[2]
        artifacts = Path(os.environ['ADDP_ONLINE_ARTIFACT_DIR'])
        report = artifacts / f'native-preview-{engine_id}-metadata-only.json'
        report.unlink(missing_ok=True)
        environment = dict(online_browser.browser_env(os.environ, *online_browser.USER_LOGIN), ADDP_ONLINE_NATIVE_PREVIEW_EXPECTATIONS=json.dumps(expected),
                           ADDP_ONLINE_NATIVE_PREVIEW_REPORT=str(report))
        result = subprocess.run(['npm', 'exec', '--', 'playwright', 'test',
            'e2e/online/native-preview-authorization.spec.js', '--config=playwright.online.config.js'],
            cwd=root / 'console/frontend', env=environment)
        if result.returncode != 0 or not report.is_file():
            raise RegistrationError('metadata-only native preview Console acceptance failed')
        actual = json.loads(report.read_text())
        if actual != dict(expected, preview_status=403, rows_visible=False):
            raise RegistrationError('metadata-only native preview browser evidence differs')
        return actual
    finally:
        grants.cleanup()


def initialize_exact_record_read_grants(authorizer, consumer, tenant_id, targets, *, item_term="table", scan_preparation=False, cdc_target_approval=False, table_write_preparation=False, observe_manager_read=True, catalog_items=None, on_pending=None, expires_at=None):
    """Prepare precise reads with separate Users and the formal System command."""
    if not isinstance(tenant_id, int) or tenant_id <= 1 or not targets or len(targets) > 200:
        raise RegistrationError('source Grant preparation requires a nondefault Tenant and exact record datasets')
    if item_term not in ("table", "collection"):
        raise RegistrationError("source Grant requires a table or collection catalog term")
    for engine_id, namespace_term, namespace, table in targets:
        if (not isinstance(engine_id, int) or engine_id <= 0 or namespace_term not in (('database',) if item_term == 'collection' else ('schema', 'database'))
            or not isinstance(namespace, str) or not namespace or not isinstance(table, str) or not table):
            raise RegistrationError('source Grant preparation requires an exact ordinary record target')
    _, recipient_id = source_grant_participants(authorizer, consumer, tenant_id, scan_preparation=scan_preparation, cdc_target_approval=cdc_target_approval, table_write_preparation=table_write_preparation)
    receipts = []
    for engine_id, namespace_term, namespace, table in targets:
        body = {
            'request_id': str(uuid.uuid4()),
            'catalog_path': {'version': 'catalog.path/v1', 'engine_id': engine_id, 'segments': [
                {'term': 'server', 'kind': 'server', 'name': ''},
                {'term': namespace_term, 'kind': 'namespace', 'name': namespace},
                {'term': item_term, 'kind': item_term, 'name': table},
            ]},
            'recipient_type': 'user', 'recipient_id': recipient_id,
            'action': 'read', 'expiry_mode': 'until_revoked',
            'reason': 'Disposable Online exact record read acceptance',
        }
        if expires_at is not None:
            body.update(expiry_mode="at_time", expires_at=expires_at.isoformat())
        # System reads the persisted Meta identity/boundary under its own
        # Service credential and rechecks this administrator's qualification.
        # A recipient without a Grant must not browse Meta to bootstrap a Grant.
        facts = read_exact_record_authorization_facts(authorizer, body['catalog_path'])
        fingerprint = facts['item_fingerprint']
        body.update(item_fingerprint=fingerprint, expected_boundary_hash=facts['boundary_hash'])
        check_path = '/api/v1/system/engine-access/read-observations/current-source'
        check_body = {'targets': [body['catalog_path']]}
        if observe_manager_read:
            consumer.request('POST', check_path, (403,), check_body)
        if on_pending is not None:
            on_pending(engine_id, body['request_id'], body['catalog_path'])
        issued = authorizer.request('POST', f'/api/v1/system/engines/{engine_id}/access_grants', (201,), body).payload
        expected = {key: body[key] for key in (
            'request_id', 'catalog_path', 'recipient_type', 'recipient_id', 'action', 'expiry_mode')}
        expected.update(engine_id=str(engine_id), approval_mode='independent', revocation=None,
                        item_fingerprint=fingerprint, boundary_hash=facts['boundary_hash'])
        if not isinstance(issued, dict) or any(issued.get(key) != value for key, value in expected.items()):
            raise RegistrationError('source Grant receipt differs from its exact consumer and record dataset')
        if expires_at is not None and datetime.fromisoformat(issued["expires_at"].replace("Z", "+00:00")) != expires_at:
            raise RegistrationError("precise source Grant expiry differs from the reviewed time")
        if observe_manager_read:
            observed = consumer.request('POST', check_path, (200,), check_body).payload
            if not isinstance(observed, dict) or not observed.get('observed_at'):
                raise RegistrationError('source Grant did not produce a current read observation')
        # Now the recipient must see the same persisted identity through its
        # ordinary, permission-filtered catalog. Do not substitute preparer IO.
        full_name = namespace + '.' + table
        catalog_path = f'/api/v1/meta/engines/{engine_id}/items?branch=' + urllib.parse.quote(namespace, safe='')
        items = (catalog_items(catalog_path) if catalog_items is not None else
                 consumer.request('GET', catalog_path, (200,)).payload)
        if not isinstance(items, list):
            raise RegistrationError('source Grant requires a scanned Meta item list')
        matches = [item for item in items if isinstance(item, dict) and item.get('full_name') == full_name and item.get('item_type') == item_term]
        if len(matches) != 1 or matches[0].get('fingerprint') != fingerprint:
            raise RegistrationError('source Grant requires one matching persisted DataItem identity')
        receipts.append(issued)
    return receipts


def require_external_environment(environment: Mapping[str, str]) -> tuple[str, str]:
    profiles = {
        name
        for name in ("ADDP_ONLINE_HOSTED", "ADDP_ONLINE_OWNER_MANAGED")
        if environment.get(name) == "1"
    }
    if environment.get("GITHUB_ACTIONS") != "true" or environment.get("RUNNER_OS") != "Linux" or len(profiles) != 1:
        raise RegistrationError(
            "Engine registration requires exactly one GitHub Hosted or owner-managed Linux Online profile"
        )
    system_url = environment.get("SYSTEM_URL", "").rstrip("/")
    parsed = urllib.parse.urlsplit(system_url)
    if parsed.scheme != "http" or parsed.hostname not in {"127.0.0.1", "localhost"}:
        raise RegistrationError("SYSTEM_URL must be a loopback HTTP endpoint")
    token = environment.get("ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN", "")
    if not token:
        raise RegistrationError("Engine provisioner access token is required")
    return system_url, token


def load_descriptor(path: Path) -> dict[str, object]:
    if not path.is_absolute() or not path.is_file():
        raise RegistrationError("Engine descriptor must be an existing absolute path")
    if stat.S_IMODE(path.stat().st_mode) & 0o077:
        raise RegistrationError("Engine descriptor must be owner-only")
    try:
        raw = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as error:
        raise RegistrationError("Engine descriptor is not valid JSON") from error
    if not isinstance(raw, dict):
        raise RegistrationError("Engine descriptor must be a JSON object")
    required = {
        "name",
        "engine_type",
        "engine_origin",
        "connection_info",
        "description",
    }
    if set(raw) != required:
        raise RegistrationError("Engine descriptor must use the canonical create fields")
    if not isinstance(raw.get("name"), str) or not raw["name"]:
        raise RegistrationError("Engine descriptor name is required")
    if not isinstance(raw.get("engine_type"), str) or not raw["engine_type"]:
        raise RegistrationError("Engine descriptor engine_type is required")
    if raw.get("engine_origin") != "general":
        raise RegistrationError("External Online profiles only register general Engines")
    if not isinstance(raw.get("connection_info"), dict) or not raw["connection_info"]:
        raise RegistrationError("Engine descriptor connection_info is required")
    return raw


def request_json(
    base_url: str,
    token: str,
    method: str,
    path: str,
    body: dict[str, object] | None,
    expected_statuses: tuple[int, ...],
) -> dict[str, object]:
    encoded = None if body is None else json.dumps(body).encode()
    headers = {"Authorization": f"Bearer {token}"}
    if encoded is not None:
        headers["Content-Type"] = "application/json"
    request = urllib.request.Request(
        base_url + path, data=encoded, headers=headers, method=method
    )
    try:
        with urllib.request.urlopen(request, timeout=30) as response:
            if response.status not in expected_statuses:
                raise RegistrationError(
                    f"{method} {path} returned HTTP {response.status}"
                )
            raw = response.read()
    except urllib.error.HTTPError as error:
        raise RegistrationError(
            f"{method} {path} returned HTTP {error.code}"
        ) from error
    except urllib.error.URLError as error:
        raise RegistrationError(f"{method} {path} could not reach System") from error
    if not raw:
        return {}
    try:
        parsed = json.loads(raw)
    except json.JSONDecodeError as error:
        raise RegistrationError(f"{method} {path} did not return valid JSON") from error
    if not isinstance(parsed, dict):
        raise RegistrationError(f"{method} {path} did not return a JSON object")
    return parsed


def register_engine(
    base_url: str,
    token: str,
    descriptor: dict[str, object],
    requester: Callable[..., dict[str, object]] = request_json,
) -> int:
    created = requester(
        base_url,
        token,
        "POST",
        "/api/v1/system/engines",
        descriptor,
        (200, 201),
    )
    engine = created.get("data", created)
    if not isinstance(engine, dict):
        raise RegistrationError("System did not return an Engine object")
    engine_id = engine.get("id")
    if not isinstance(engine_id, int) or engine_id <= 0:
        raise RegistrationError("System did not return a positive Engine ID")
    if engine.get("engine_type") != descriptor["engine_type"]:
        raise RegistrationError("System returned a different Engine type")
    tested = requester(
        base_url,
        token,
        "POST",
        f"/api/v1/system/engines/{engine_id}/test",
        None,
        (200,),
    )
    test_result = tested.get("data", tested)
    if not isinstance(test_result, dict) or test_result.get("success") is not True:
        detail = str(test_result.get("error", "missing successful probe")) if isinstance(test_result, dict) else "invalid probe response"
        # Connection errors may contain a DSN. Redact every configured string,
        # including nested credentials and URL-encoded values, before logging.
        def strings(value):
            if isinstance(value, str) and value:
                yield value
            elif isinstance(value, dict):
                for item in value.values():
                    yield from strings(item)
            elif isinstance(value, list):
                for item in value:
                    yield from strings(item)
        values = {variant for value in strings(descriptor["connection_info"])
                  for variant in (value, urllib.parse.quote(value, safe=""), urllib.parse.quote_plus(value),
                                  json.dumps(value, ensure_ascii=True)[1:-1])}
        for value in sorted(values, key=len, reverse=True):
            detail = detail.replace(value, "<configured>")
        detail = " ".join(detail.split())[:384]
        raise RegistrationError(f"System Engine connection test did not succeed (type={descriptor['engine_type']}, id={engine_id}): {detail}")
    return engine_id


def write_result(path: Path, engine_id: int) -> None:
    if not path.is_absolute():
        raise RegistrationError("Engine result path must be absolute")
    path.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    temporary = path.with_name(path.name + ".tmp")
    descriptor = os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    try:
        os.fchmod(descriptor, 0o600)
        os.write(
            descriptor,
            f"export ADDP_ONLINE_CONSUMER_ENGINE_ID='{engine_id}'\n".encode(),
        )
    finally:
        os.close(descriptor)
    temporary.replace(path)


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--descriptor", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    if args.descriptor.resolve() == args.output.resolve():
        raise RegistrationError("Engine descriptor and result paths must be different")
    base_url, token = require_external_environment(os.environ)
    descriptor = load_descriptor(args.descriptor)
    engine_id = register_engine(base_url, token, descriptor)
    write_result(args.output, engine_id)
    print(
        f"External Online Engine registered: type={descriptor['engine_type']}, id={engine_id}"
    )
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except RegistrationError as error:
        print(f"External Online Engine registration failed: {error}", file=sys.stderr)
        raise SystemExit(1)
