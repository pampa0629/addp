#!/usr/bin/env python3
"""Sixteen complete GeoPackages, 36 exact failures, 712 real GeoPackage rereads, fixed 600s."""
from __future__ import annotations
import copy
from datetime import datetime, timedelta, timezone
import hashlib
import importlib
import json
import math
import os
from pathlib import Path
import re
import subprocess
import sys
import time

base = importlib.import_module('scripts.test.raster-statistics-percentile-workflow-online')
registration = importlib.import_module('scripts.test.online-engine-registration')
online_api = importlib.import_module('scripts.utils.online-api')
fixture = importlib.import_module('business.scripts.online-raster-sample-points-fixture')
lineage = importlib.import_module('scripts.utils.online_raster_lineage')
def source_edges(client, identifier):
    graph = obj(client.request('GET', f'/api/v1/meta/lineage/graph?subject_kind=data_item&item_id={identifier}&direction=downstream', (200,)).payload, 'source graph')
    if graph.get('truncated') is not False: raise SuiteError('source graph is incomplete')
    return sorted(json.dumps(edge, sort_keys=True) for edge in array(graph.get('edges'), 'edges')
                  if edge.get('status') == 'active' and edge.get('relation_kind') == 'derive')
raster, support, readonly = base.raster, base.support, base.readonly
obj, array, positive, SuiteError = base.obj, base.array, base.positive, base.SuiteError
SUITE, FAILURES = fixture.SUITE, fixture.FAILURES
SubmittedLanguageClient, BudgetClient = base.SubmittedLanguageClient, base.BudgetClient
encoded, immutable, archive_response = base.encoded, base.immutable, base.archive_response
MESSAGES={name:('点位栅格采样必须显式选择有效的一基数据波段','Raster point sampling requires an explicit valid one-based data band')for name in FAILURES if name.startswith('band_')}
MESSAGES.update({name:('点位栅格采样仅接受非空、有效、有限XY的二维Point','Raster point sampling requires non-empty valid finite XY two-dimensional Points')for name in ('multipoint','line','polygon')})
MESSAGES.update({name:('点位栅格采样不允许重复列名或覆盖sample_value／sample_status列','Raster point sampling forbids duplicate columns or overwriting sample_value/sample_status')for name in ('collision_value','collision_status')})
MESSAGES.update({'different_crs':('点位与栅格必须具有相同的明确CRS','Points and raster must have the same explicit CRS'),
 'alpha':('点位栅格采样不能选择alpha作为数据波段','Raster point sampling cannot select alpha as data'),
 'missing_grid':('点位栅格采样需要有限可逆的完整仿射网格','Raster point sampling requires a complete finite invertible affine grid')})
MESSAGES.update({name:('有效采样值无法由Float64精确表示','A valid sampled value cannot be represented exactly as Float64')for name in ('inexact_int64','inexact_uint64')})
vector_persistence=importlib.import_module('scripts.utils.online_vector_persistence')

ENTRY_PARAMETERS = {
    **dict.fromkeys(('band_boolean', 'band_list', 'band_null', 'band_object', 'band_string'), 'band'),
}

class DiagnosticClient(base.DiagnosticClient):
    diagnostic_name = 'raster-sample-points-submission-error.json'
    diagnostic_schema = 'addp.raster-sample-points-submission-diagnostic/v1'

def case_inputs(name):return [fixture.CASES[name][1],fixture.CASES[name][0]]
def definition(sources,parent,name,*,invalid=None,language='zh-cn'):
 if name not in fixture.CASES or invalid not in (None,*FAILURES)or language not in ('zh-cn','en')or(invalid and name!='base.gpkg'):raise SuiteError('unknown exact point sampling case')
 raster,vector,mode=fixture.CASES[name]
 if invalid in ('inexact_int64','inexact_uint64'):raster=invalid.replace('_','-')+'.tif';vector='integer-points.gpkg'
 if invalid=='missing_grid':raster='missing-grid.tif'
 if invalid in ('different_crs','multipoint','line','polygon','collision_value','collision_status'):vector=invalid.replace('_','-')+'.gpkg'
 tasks=[{'id':'values','operator':'raster_load','depends_on':[],'params':{'locator':sources[raster]}},
        {'id':'points','operator':'load','depends_on':[],'params':{'locator':sources[vector]}}]
 data='values';band=2
 if mode!='direct':
  data='derived';band=1
  params={'input_raster':{'$ref':'values'},'band':2,'rules':fixture.class_rules()}if mode=='classify'else{'input_raster':{'$ref':'values'},'expression':'b2 * 2 + 1'}
  tasks.append({'id':data,'operator':'raster_reclassify'if mode=='classify'else'raster_band_math','depends_on':['values'],'params':params})
 if invalid and invalid.startswith('band_'):band={'zero':0,'negative':-1,'high':99,'boolean':True,'string':'2','null':None,'list':[2],'object':{'band':2}}[invalid[5:]]
 if invalid=='alpha':band=3
 tasks.append({'id':'sample','operator':'raster_sample_points','depends_on':[data,'points'],'params':{'input_raster':{'$ref':data},'input_gdf':{'$ref':'points'},'band':band}})
 tasks.append({'id':'save','operator':'save','depends_on':['sample'],'params':{'input_df':{'$ref':'sample'},'target_parent_locator':parent,'target_name':f'failed-{invalid}-{language}.gpkg'if invalid else name,'mode':'fail'}})
 return {'tasks':tasks}
def expected_lineage(sources,name,target):
 inputs=[{'port':'input.'+role,'locator':sources[source]}for role,source in zip(('points','values'),case_inputs(name))]
 return {'schema_version':'addp.lineage-facts/v1','inputs':inputs,'outputs':[{'port':'output.save','locator':target,'write_mode':'create'}],
 'operations':[{'kind':'derive','operator':'save','input_ports':[v['port']for v in inputs],'output_ports':['output.save']}]}

def validate_publication(execution, engine, name, target):
    resource = {'locator': target, 'type': 'file', 'write_mode': 'create'}
    if execution.get('outputs') != {'save': {'resource': resource}}:
        raise SuiteError('expected the exact approved GeoPackage output')
    metadata = obj(execution.get('metadata'), 'execution metadata')
    result = obj(metadata.get('result'), 'protected execution result')
    if (result.get('produced_targets') != [{'task_id': 'save', 'engine_id': engine, 'type': 'file',
            'path': ['outputs', name], 'locator': target, 'write_mode': 'create'}]
        or 'final_result' in result or 'meta_scan_runs' in result):
        raise SuiteError('protected GeoPackage result or no-preview projection differs')
    return obj(metadata.get('lineage_facts'), 'lineage facts')


PARAMETER_RULES = {
    'band': 'band', 'geometry': 'input_gdf', 'columns': 'input_gdf', 'crs': '',
    'grid': 'input_raster', 'alpha': 'band', 'numeric': 'input_raster',
}


def node_diagnostic(problem, dag):
    if problem.startswith('band_'):
        cause = 'band'
    elif problem in ('multipoint', 'line', 'polygon'):
        cause = 'geometry'
    elif problem in ('collision_value', 'collision_status'):
        cause = 'columns'
    else:
        cause = {'different_crs': 'crs', 'missing_grid': 'grid', 'alpha': 'alpha',
                 'inexact_int64': 'numeric', 'inexact_uint64': 'numeric'}[problem]
    node_index, = (index for index, task in enumerate(dag['tasks'], 1) if task['id'] == 'sample')
    operator = {'operator_id': 'raster_sample_points', 'node_index': node_index}
    if parameter := PARAMETER_RULES[cause]:
        operator['parameter'] = parameter
    return {'schema_version': 'addp.execution-failure/v3', 'stage': 'execution',
            'reason': 'operator_raster_sample_' + cause, 'operator': operator}


class SamplingFilePublication:
    def __init__(self, env, consumer, tenant, principal, engine, directory, remaining, cleanup_remaining, fixture_scope, *, result_format="geopackage"):
        self.fixture = fixture_scope
        self.result_format = result_format
        issuer = raster.GatewayClient(env['GATEWAY_URL'], env['ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN'], 30)
        self.issuer = BudgetClient(issuer, remaining)
        self.consumer = consumer
        self.tenant, self.principal, self.engine = tenant, principal, engine
        self.remaining, self.cleanup_remaining = remaining, cleanup_remaining
        self.directory = directory
        self.env = env
        self.meta_observer = None
        self.production_observer = None
        self.file_fingerprints = {}
        self.source_expiry = None
        self.evidence = {'source_grants': {}, 'approvals': {}, 'productions': {}, 'revocations': [], 'pending': []}
        self.unresolved = {}
        self.grants = registration.DevelopFileReadGrants(
            self.issuer, consumer, tenant, on_change=self.pending, scan_preparation=True, approval_preparation=True)
        self.write()

    def write(self):
        # Rewrite the complete checkpoint on every grant and revocation. Avoid
        # re-indenting the growing history, leaving immutable archives unchanged.
        snapshot = json.dumps(self.evidence, sort_keys=True, ensure_ascii=False,
                              allow_nan=False, separators=(',', ':'))
        (self.directory / f'{self.fixture.PREFIX}-publication.json').write_bytes((snapshot + '\n').encode())

    def pending(self, rows):
        self.evidence['pending'] = rows
        self.write()

    def check_scan_inventory(self, preparation, production, message):
        observed = {'preparation': base.scan_ids(self.issuer), 'production': base.scan_ids(self.consumer)}
        self.evidence['scan_inventory'] = observed
        self.write()
        if observed != {'preparation': sorted(preparation), 'production': sorted(production)}:
            raise SuiteError(message)

    def prepare(self, scopes, *, expires_at=None):
        self.source_expiry = expires_at
        scan = support.wait_for_meta_scan(self.issuer, self.engine, time.monotonic()+self.remaining(),
                                          depth='basic', scope={'targets': list(scopes.values())})
        self.evidence['source_scan'] = scan
        self.write()
        for name in scopes:
            self.evidence['source_grants'][name] = self.grants.grant(
                self.engine, name, file_format='tiff' if name in self.fixture.RASTERS else 'geopackage', expires_at=expires_at)
            self.file_fingerprints[name] = self.evidence['source_grants'][name]['item_fingerprint']
            self.write()
        return scan

    def approve(self, identifier, full_name):
        events = []
        self.evidence['approvals'][identifier] = events
        self.unresolved[identifier] = full_name
        def record(event):
            events.append(event)
            self.write()
        target = self.grants.target(self.engine, full_name, 'nfs')
        registration.approve_geopackage_save(self.issuer, identifier, self.tenant, self.principal,
                                             target, on_evidence=record)

    def produced(self, identifier, full_name):
        approved = self.evidence['approvals'][identifier][0]['context']
        proof = self.observe_production(identifier, full_name, approved['target']['engine_version'], identifier)
        self.unresolved.pop(identifier)
        return proof

    def observe_production(self, identifier, full_name, engine_version, evidence_key):
        # Multi-target workflows have a separate scan and Grant per result.
        while True:
            self.remaining()
            grant = self.grants.production_grant(
                self.engine, full_name, identifier, file_format=self.result_format, expires_at=self.source_expiry)
            if grant is not None:
                break
            time.sleep(min(0.25, self.remaining()))
        reference = {'owner': 'develop', 'execution_id': identifier, 'result_id': grant['production_result_id']}
        result_id = reference['result_id']
        if not isinstance(result_id,str) or not re.fullmatch(r'[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}', result_id):
            raise SuiteError('production result ID invalid')
        # Waiting for the initial Grant can outlast a service access token.
        # Obtain the same qualified observer only when needed for the read.
        now = datetime.now(timezone.utc)
        if self.production_observer is None or self.production_observer[1] <= now + timedelta(seconds=30):
            self.remaining()
            observer, identity = online_api.system_production_observer(self.env, self.tenant)
            self.remaining()
            try:
                expires = datetime.fromisoformat(identity['token']['expires_at'])
                if expires.tzinfo is None or expires <= datetime.now(timezone.utc):
                    raise ValueError()
            except (KeyError, TypeError, ValueError):
                raise SuiteError('production observer expiry is invalid') from None
            qualification = {key: identity[key] for key in ('principal', 'client', 'context', 'authorization')}
            if self.evidence.setdefault('production_observer', qualification) != qualification:
                raise SuiteError('production observer identity or qualification changed')
            self.production_observer = (BudgetClient(observer, self.remaining), expires)
            self.write()
        proof = obj(self.production_observer[0].request('GET', f'/api/v1/meta/runtime/productions/develop/{identifier}/{result_id}/basic-scan',
                                          (200,)).payload, 'formal production scan binding')
        binding = {key: grant[key] for key in ('item_fingerprint', 'boundary_hash', 'file_composition')}
        if (proof.get('reference') != reference or proof.get('tenant_id') != str(self.tenant)
            or proof.get('engine_version') != engine_version
            or proof.get('status') != 'success' or proof.get('logical_item_state') != 'new'
            or proof.get('binding') != binding or not isinstance(proof.get('scan_execution_id'), str)
            or not proof['scan_execution_id']):
            raise SuiteError('approved target / production Scan / initial Grant binding differs')
        self.evidence['productions'][evidence_key] = {'grant': grant, 'basic': proof}
        self.file_fingerprints[full_name] = binding['item_fingerprint']
        self.write()
        return proof

    def meta_snapshot(self, item_id, name, depth):
        fingerprint = self.file_fingerprints.get(name)
        if not fingerprint or type(item_id) is not int or item_id <= 0:
            raise SuiteError('point Meta evidence target is outside the granted source or produced file scope')
        path = f'/api/v1/meta/items/{item_id}'
        visible = obj(self.consumer.request('GET', path, (200,)).payload, 'ordinary User Meta detail')
        binding = {'id': item_id, 'tenant_id': self.tenant, 'engine_id': self.engine,
                   'full_name': name, 'item_type': 'file', 'fingerprint': fingerprint,
                   'scanned_depth': depth, 'scanned_at': visible.get('scanned_at')}
        if name.startswith('outputs/'):
            format_name = self.result_format
        else:
            format_name = 'tiff' if name in self.fixture.RASTERS else 'geopackage'
        descriptor = {'layout': 'single', 'format': format_name,
                      'data_type': 'media' if format_name == 'tiff' else 'container'}
        attrs = obj(visible.get('attributes'), 'ordinary User Meta attributes')
        if (any(type(visible.get(k)) is not int for k in ('id', 'tenant_id', 'engine_id'))
            or any(visible.get(k) != v for k, v in binding.items())
            or not isinstance(binding['scanned_at'], str) or not binding['scanned_at']
            or attrs.get('item') != descriptor or 'size_bytes' in visible or 'storage' in attrs):
            raise SuiteError('ordinary User Meta identity, scan or protected projection differs')

        now = datetime.now(timezone.utc)
        if self.meta_observer is None or self.meta_observer[1] <= now + timedelta(seconds=30):
            self.remaining()
            client, identity = online_api.manager_service_client(self.env, self.tenant)
            self.remaining()
            roles = identity.get('authorization', {}).get('role_assignments', [])
            if not any(role.get('role_key') == 'tenant.manager_runtime' and
                       'meta.catalog.read' in role.get('permissions', []) for role in roles):
                raise SuiteError('point Meta observer lacks the existing Manager catalog qualification')
            expires = datetime.fromisoformat(identity['token']['expires_at'])
            if expires.tzinfo is None or expires <= now:
                raise SuiteError('point Meta observer has no valid expiry')
            qualification = {k: identity[k] for k in ('principal', 'client', 'context')}
            qualification.update(role='tenant.manager_runtime', permission='meta.catalog.read')
            if self.evidence.setdefault('meta_observer', qualification) != qualification:
                raise SuiteError('point Meta observer identity changed')
            self.meta_observer = (BudgetClient(client, self.remaining), expires)
            self.write()

        observed = obj(self.meta_observer[0].request('GET', path, (200,)).payload, 'point Meta facts')
        raw_attrs = obj(observed.get('attributes'), 'point Meta fact attributes')
        raw_item = obj(raw_attrs.get('item'), 'point Meta fact file descriptor')
        size = observed.get('size_bytes')
        if (any(type(observed.get(k)) is not int for k in ('id', 'tenant_id', 'engine_id'))
            or any(observed.get(k) != v for k, v in binding.items())
            or any(raw_item.get(k) != v for k, v in descriptor.items())
            or type(size) is not int or size <= 0):
            raise SuiteError('point Meta facts identity, scan or size differs')
        facts = {**binding, 'size_bytes': size, 'attributes': {'item': descriptor}}
        if depth == 'deep' and format_name == 'tiff':
            for section, group, keys in (
                ('type_info', 'media', ('width', 'height')),
                ('format_info', 'tiff', ('profile', 'is_cloud_optimized', 'cog_check_level', 'is_tiled', 'has_overviews')),
                ('capabilities', 'spatial', ('srid', 'extent')),
            ):
                values = obj(obj(raw_attrs.get(section), section).get(group), group)
                facts['attributes'][section] = {group: {key: values[key] for key in keys}}
        elif depth == 'deep':
            types = obj(raw_attrs.get('type_info'), 'point GeoPackage type facts')
            children = array(obj(types.get('container'), 'point container facts').get('children'), 'point container children')
            if 'table' in types or 'spatial' in obj(raw_attrs.get('capabilities', {}), 'point file capabilities'):
                raise SuiteError('point GeoPackage layer facts escaped their container boundary')
            facts['attributes']['type_info'] = {'container': {'children': [
                {'name': layer.get('name'), 'child_kind': layer.get('child_kind'),
                 'native': {'table': obj(layer.get('native'), 'point layer native facts').get('table')}}
                for layer in (obj(child, 'point container child') for child in children)]}}
        return visible, facts

    def close(self):
        self.issuer.remaining = self.cleanup_remaining
        self.consumer.remaining = self.cleanup_remaining
        unconfirmed = []
        for identifier, full_name in self.unresolved.items():
            # A failed receipt check can leave a completed publication outside
            # the verified inventory. Revoke its original Grant if observable.
            if not any(entry['target'] == self.grants.target(self.engine, full_name, 'nfs')
                       for entry in self.grants.pending):
                try:
                    self.grants.production_grant(
                        self.engine, full_name, identifier, file_format=self.result_format, expires_at=self.source_expiry)
                except Exception:
                    unconfirmed.append(identifier)
        self.evidence['unresolved_executions'] = sorted(self.unresolved)
        self.write()
        def evidence(row, receipt, visibility):
            self.evidence['revocations'].append({'request_id': row['request_id'], 'target': row['target'],
                'revocation_status': receipt.status, 'stage': 'revocation' if visibility is None else 'read_denied',
                **({'denial': visibility} if visibility is not None else {'receipt': receipt.payload})})
            self.write()
        self.grants.cleanup(on_revocation=evidence)
        if self.grants.pending:
            raise SuiteError('precise read Grant cleanup has residuals')
        confirmed = {entry['request_id'] for entry in self.evidence['revocations'] if entry['stage'] == 'read_denied'}
        expected = {row['request_id'] for row in self.evidence['source_grants'].values()} | {
            entry['grant']['request_id'] for entry in self.evidence['productions'].values()}
        if not expected <= confirmed:
            raise SuiteError('not all observed Grants were checked after revocation')
        if unconfirmed:
            raise SuiteError('unverified publication cleanup observation')
        self.evidence['cleanup'] = 'passed'
        self.write()


def check_physical(value, sources, previous, anchor, names):
    if (value.get('runtime_workspaces_removed') is not True or value.get('publication_staging_empty') is not True
        or type(value.get('runtime_business_mounts')) is not int or value['runtime_business_mounts'] != 0 or value.get('full_source_pixels_verified') is not True or value.get('full_source_vectors_verified') is not True
        or type(value.get('full_gpkg_checks')) is not int or value['full_gpkg_checks'] != len(names)
        or value.get('oracle_sha256') != anchor or value.get('sources') != sources
        or set(obj(value.get('targets'), 'physical targets')) != set(names)):
        raise SuiteError('complete source/GeoPackage/count/cache/cleanup evidence differs')
    cache=obj(value.get('archived_oracle'),'original frozen oracle')
    if set(cache)!={fixture.ORACLE}or cache[fixture.ORACLE].get('sha256')!=anchor or cache[fixture.ORACLE].get('path')!='raster-sample-points-oracle/'+fixture.ORACLE or type(cache[fixture.ORACLE].get('size_bytes'))is not int or cache[fixture.ORACLE]['size_bytes']<=0:raise SuiteError('frozen oracle archive differs')
    archives = obj(value.get('archived_gpkgs'), 'original GeoPackages')
    if set(archives) != set(names) or set(obj(value.get('archived_sources'), 'original sources')) != set(fixture.SOURCES): raise SuiteError('archive inventory differs')
    for source, fact in sources.items():
        if (type(fact.get('size_bytes')) is not int or fact['size_bytes'] <= 0 or not isinstance(fact.get('sha256'), str)
            or not re.fullmatch('[0-9a-f]{64}', fact['sha256']) or value['archived_sources'][source] != {'path': 'raster-sample-points-sources/'+source, **fact}): raise SuiteError('original source hash/size differs')
    for name, fact in value['targets'].items():
        if (fact.get('complete_geometry_attributes_statistics_verified') is not True or fact.get('schema')!=[list(v) for v in fixture.schema(name)]
            or fact.get('crs')!='EPSG:'+str(fixture.vector_crs(fixture.CASES[name][1])) or not isinstance(fact.get('layer_name'),str) or not fact['layer_name']
            or type(fact.get('feature_count')) is not int or fact['feature_count']<0
            or type(fact.get('size_bytes')) is not int or fact['size_bytes']<=0
            or not isinstance(fact.get('sha256'),str) or not re.fullmatch('[0-9a-f]{64}',fact['sha256'])
            or archives[name]!={'path':'raster-sample-points-gpkgs/'+name,**{k:fact[k] for k in ('size_bytes','sha256')}}):raise SuiteError('full GeoPackage schema/size/hash/archive proof differs')
        if name in previous and fact!=previous[name]:raise SuiteError('previous complete GeoPackage changed')

def validate_item(item,fact,name,expected_rows):
    sizes=vector_persistence.validate_item(item,fact,name)
    if fact['feature_count']!=len(expected_rows):raise SuiteError('GeoPackage feature count differs')
    return sizes

def fixture_call(repository, env, action, names, timeout):
    if action not in ('oracle', 'verify', 'cleanup-oracle'): raise SuiteError('unknown oracle action')
    result = subprocess.run([sys.executable, 'business/scripts/online-raster-sample-points-fixture.py', action, *names],
                            cwd=repository, env=dict(env), capture_output=True, text=True, timeout=min(150, timeout))
    if result.returncode: raise SuiteError('independent point sampling GeoPackage verification failed: '+result.stderr[-1000:])
    return obj(json.loads(result.stdout), 'point sampling physical evidence')

def current(execution, identity, identifier, dag, runtime, language, status):
    readonly.actor(execution, identity, 'develop'); readonly.execution_snapshot(execution, dag, runtime)
    if 'tenant_id' in execution:
        raise SuiteError('public Develop receipt exposes tenant_id')
    if (execution.get('execution_id') != identifier or execution.get('task_type') != 'workflow'
        or execution.get('status') != status or execution['execution_config'].get('display_language') != language):
        raise SuiteError('current execution identity/status/language differs')

def run_scenario(repository, env, client, physical_runner=fixture_call, lineage_reader=lineage.read_current,
                 *, failed_reader=lineage.read_failed_execution,
                 inventory_reader=lineage.check_execution_inventory):
    env = dict(env); started = time.monotonic(); budget = float(env.get('ADDP_ONLINE_TEST_TIMEOUT_SECONDS', '600'))
    if not math.isfinite(budget) or budget != 600: raise SuiteError('point sampling business budget must be exactly 600 seconds')
    def cleanup_remaining():
        left = budget-(time.monotonic()-started)
        if left <= 0: raise SuiteError('point sampling business budget exhausted')
        return left
    def remaining():
        left = cleanup_remaining()-50
        if left <= 0: raise SuiteError('point sampling business budget exhausted')
        return left
    client = BudgetClient(client, remaining); directory = Path(env['ADDP_ONLINE_ARTIFACT_DIR']); directory.mkdir(parents=True, exist_ok=True)
    stages = []; primary = cleanup_error = report = publication = None
    def progress(status):
        (directory/'raster-sample-points-progress.json').write_bytes(encoded({'suite': SUITE, 'result': status,
            'budget_ms': 600000, 'elapsed_ms': round((time.monotonic()-started)*1000), 'stages': stages}))
    try:
        tenant = positive(env['ADDP_ONLINE_TEST_TENANT_ID'], 'tenant')
        if tenant <= 1: raise SuiteError('point sampling acceptance forbids default tenant')
        identity = raster.validate_identity(client, tenant, required_permissions=raster.EDITOR_PERMISSIONS)
        engine = positive(env['ADDP_ONLINE_RASTER_SAMPLE_POINTS_NFS_ENGINE_ID'], 'NFS engine')
        scopes = {name: f'addp://engine/{engine}/path/{name}?type=file' for name in fixture.SOURCES}
        principal = int(identity['principal_id'])
        publication = SamplingFilePublication(env, client, tenant, principal, engine, directory, remaining, cleanup_remaining, fixture)
        scan = publication.prepare(scopes)
        items = {name: support.find_fixture_item(client, engine, name, 'point sampling source') for name in fixture.SOURCES}
        sources = {name: scopes[name]+f'&item_id={items[name]["id"]}' for name in fixture.SOURCES}
        source_scan_identity = base.validate_scan(raster.wait_execution(publication.issuer, 'meta', scan, remaining()), scan, None, tenant, int(publication.grants.operator), engine)
        source_snapshots = {name: publication.meta_snapshot(item['id'], name, 'basic') for name, item in items.items()}
        before = {name: visible for name, (visible, _) in source_snapshots.items()}
        source_facts_before = {name: facts for name, (_, facts) in source_snapshots.items()}
        immutable(directory/'source-meta-before.json', encoded(before))
        immutable(directory/'source-meta-facts-before.json', encoded(source_facts_before))
        selected = [v for v in array(client.request('GET', '/api/v1/develop/workflow-engines', (200,)).payload, 'runtimes')
                    if v.get('engine_type') == 'geopython_workflow' and v.get('connection_status') == 'online']
        if len(selected) != 1: raise SuiteError('exactly one same-source product Runtime is required')
        runtime = positive(selected[0].get('id'), 'Runtime'); parent = f'addp://engine/{engine}/path/outputs?type=directory'
        baseline = physical_runner(repository, env, 'oracle', [], remaining()); remaining()
        anchor = baseline.get('oracle_sha256'); expected = obj(baseline.get('expectations'), 'independent expectations')
        if set(expected) != set(fixture.CASES) or not isinstance(anchor, str) or not re.fullmatch('[0-9a-f]{64}', anchor): raise SuiteError('sixteen frozen independent expectations required')
        expected = copy.deepcopy(expected); env['ADDP_ONLINE_RASTER_SAMPLE_POINTS_ORACLE_SHA256'] = anchor
        immutable(directory/'raster-sample-points-expectations.json', encoded(expected))
        check_physical(baseline, baseline.get('sources'), {}, anchor, [])
        for name in fixture.SOURCES:
            if source_facts_before[name]['size_bytes'] != baseline['sources'][name]['size_bytes']:
                raise SuiteError(f'physical/Meta source size differs for {name}')
        publication.check_scan_inventory([scan], [], 'unexpected source initialization scan')
        physical_calls, full_checks = 1, 0; cases, failures, names, scans, previous = [], [], [], [], {}
        for index, name in enumerate(fixture.CASES, 1):
            stages.append({'case': name, 'status': 'running'}); progress('running')
            language = 'zh-cn' if index % 2 else 'en'; dag = definition(sources, parent, name); target = parent.replace('/outputs?type=directory', '/outputs/'+name+'?type=file')
            identifier = raster.submit(SubmittedLanguageClient(client, language), runtime, dag, execution_timeout=min(180, max(1, int(remaining()))))
            publication.approve(identifier, 'outputs/'+name)
            execution = raster.wait_execution(client, 'develop', identifier, remaining()); current(execution, identity, identifier, dag, runtime, language, 'success')
            wanted = expected_lineage(sources, name, target)
            evidence = lineage.collect(env, SUITE, identifier, name, wanted, execution, tenant, int(identity['principal_id']), dag, lineage_reader); remaining()
            facts = validate_publication(execution, engine, name, target)
            lineage.validate(facts, wanted, public=True)
            proof = publication.produced(identifier, 'outputs/'+name)
            output_scan = proof['scan_execution_id']
            if output_scan in scans: raise SuiteError('duplicate automatic GeoPackage scan')
            scans.append(output_scan)
            scanned = raster.wait_execution(client, 'meta', output_scan, remaining())
            scan_identity = base.validate_scan(scanned, output_scan, identifier, tenant, principal, engine)
            if scanned.get('source') != 'develop' or scanned['scan_context'].get('scan_depth') != 'basic':
                raise SuiteError('output identification did not use the formal production basic scan')
            monitor = client.request('GET', '/api/v1/monitor/executions/by-execution-id/'+identifier, (200,)).payload
            readonly.actor(monitor, identity, 'develop')
            if monitor.get('execution_id') != identifier or 'tenant_id' in monitor or monitor.get('status') != 'success' or obj(monitor.get('metadata'), 'metadata').get('lineage_facts') != facts: raise SuiteError('Monitor current output lineage differs')
            names.append(name); native = physical_runner(repository, env, 'verify', names, remaining()); remaining()
            check_physical(native, baseline['sources'], previous, anchor, names); previous = copy.deepcopy(native['targets'])
            physical_calls += 1; full_checks += len(names)
            item0 = support.find_fixture_item(client, engine, 'outputs/'+name, 'GeoPackage')
            item, item_facts = publication.meta_snapshot(item0['id'], 'outputs/'+name, 'basic')
            if item_facts['size_bytes'] != native['targets'][name]['size_bytes']:
                raise SuiteError('formal production item or physical registered size differs')
            immutable(directory/('target-'+name+'-basic-public.json'), encoded(item))
            immutable(directory/('target-'+name+'-basic-meta.json'), encoded(item_facts))
            cases.append({'name': name, 'execution_id': identifier, 'target_item_id': item['id'], 'target_locator': target,
                          'automatic_scan_execution_id': output_scan, 'scan_identity': scan_identity, 'lineage_evidence': evidence, 'physical': native['targets'][name]})
            stages[-1]['status'] = 'passed'; progress('running')
        # The production scan binds the exact DataItem. One separate scoped
        # enrichment checks the original layer/native field metadata for all 16.
        enriched = support.wait_for_meta_scan(publication.issuer, engine, time.monotonic()+remaining(),
            depth='deep', scope={'targets': [case['target_locator'] for case in cases]})
        enriched_identity = base.validate_scan(
            raster.wait_execution(publication.issuer, 'meta', enriched, remaining()), enriched, None,
            tenant, int(publication.grants.operator), engine)
        target_snapshots = {}
        for case in cases:
            name = case['name']
            item, item_facts = publication.meta_snapshot(case['target_item_id'], 'outputs/'+name, 'deep')
            target_snapshots[case['target_item_id']] = (item, item_facts)
            case['size_evidence'] = validate_item(item_facts, case['physical'], name, expected[name])
            immutable(directory/('target-'+name+'-public-before.json'), encoded(item))
            immutable(directory/('target-'+name+'-meta-before.json'), encoded(item_facts))
            case['lineage'] = [raster.wait_lineage(client, items[name]['id'], case['target_item_id'], case['execution_id'], remaining()) for name in case_inputs(case['name'])]
        preparation_scans = [scan, enriched]
        publication.check_scan_inventory(preparation_scans, scans, 'unexpected automatic scan inventory')
        edges = {name: source_edges(client, item['id']) for name, item in items.items()}
        known_executions = [case['execution_id'] for case in cases]
        for problem in FAILURES:
            for language in ('zh-cn', 'en'):
                stages.append({'problem': problem, 'language': language, 'status': 'running'}); progress('running')
                dag = definition(sources, parent, 'base.gpkg', invalid=problem, language=language)
                failure = {'problem': problem, 'language': language, 'no_publication_or_scan_or_lineage': True}
                parameter = ENTRY_PARAMETERS.get(problem)
                if parameter is not None:
                    raw = base.reject_workflow_parameter(
                        client, runtime, dag, 'sample', parameter, language, min(180, max(1, int(remaining())))
                    )
                    inventory_reader(env, tenant, known_executions)
                    remaining()
                    receipt = immutable(directory/f'entry-{problem}-{language}.json', raw)
                    failure.update(rejection_stage='develop_entry', no_execution_created=True,
                                   submission={**receipt, 'http_status': 400})
                else:
                    identifier = raster.submit(SubmittedLanguageClient(client, language), runtime, dag, execution_timeout=min(180, max(1, int(remaining()))))
                    known_executions.append(identifier)
                    publication.approve(identifier, 'outputs/'+dag['tasks'][-1]['params']['target_name'])
                    execution = raster.wait_execution(client, 'develop', identifier, remaining(), expected='failed'); current(execution, identity, identifier, dag, runtime, language, 'failed')
                    details = obj(execution.get('error_details'), 'Develop error details')
                    diagnostic = node_diagnostic(problem, dag)
                    if (details.get('category') != 'execution_failed' or details.get('code') != 'develop.workflow.invalid_params'
                        or details.get('diagnostic') != diagnostic):
                        raise SuiteError('wrong exact failure task/cause')
                    cause = MESSAGES[problem][language == 'en']
                    failed_identity = failed_reader(env, identifier, tenant, principal, dag, expected_message=cause)
                    if failed_identity.get('localized_message_matches') is not True:
                        raise SuiteError('stored sample node message differs from its submitted language')
                    remaining()
                    readonly.no_publication(execution)
                    monitor = client.request('GET', '/api/v1/monitor/executions/by-execution-id/'+identifier, (200,)).payload
                    readonly.actor(monitor, identity, 'develop'); readonly.no_publication(monitor)
                    if monitor.get('execution_id') != identifier or 'tenant_id' in monitor or monitor.get('status') != 'failed' or obj(monitor.get('error_details'), 'Monitor error') != details: raise SuiteError('Monitor failed identity/category differs')
                    queried = SubmittedLanguageClient(client, 'en' if language == 'zh-cn' else 'zh-cn').request('GET', '/api/v1/develop/executions/'+identifier, (200,)).payload
                    if base.stored_failure_snapshot(queried) != base.stored_failure_snapshot(execution):
                        raise SuiteError('query language rewrote stored failure')
                    failure.update(rejection_stage='sample_node', execution_id=identifier,
                                   diagnostic=diagnostic, exact_cause=cause, internal_execution_identity=failed_identity)
                publication.check_scan_inventory(preparation_scans, scans, 'failed execution added scan')
                if any(source_edges(client, item['id']) != edges[name] for name, item in items.items()): raise SuiteError('failed execution added derived lineage')
                native = physical_runner(repository, env, 'verify', names, remaining()); remaining(); check_physical(native, baseline['sources'], previous, anchor, names)
                physical_calls += 1; full_checks += len(names)
                if parameter is None:
                    full_name = publication.unresolved[identifier]
                    if publication.grants.production_grant(engine, full_name, identifier) is not None:
                        raise SuiteError('failed execution produced an initial read Grant')
                    publication.unresolved.pop(identifier)
                failures.append(failure)
                stages[-1]['status'] = 'passed'; progress('running')
        inventory_reader(env, tenant, known_executions)
        remaining()
        if sum(failure['rejection_stage'] == 'develop_entry' for failure in failures) != 10:
            raise SuiteError('exact Develop entry rejection count differs')
        if len(cases) != 16 or len(failures) != 36 or full_checks != 712 or physical_calls != 53: raise SuiteError('all 16 successes, 36 failures, 712 GeoPackage checks and 53 physical calls required')
        targets_after = {case['target_item_id']: publication.meta_snapshot(case['target_item_id'], 'outputs/'+case['name'], 'deep')
                         for case in cases}
        immutable(directory/'target-public-after.json', encoded({key: visible for key, (visible, _) in targets_after.items()}))
        immutable(directory/'target-meta-after.json', encoded({key: facts for key, (_, facts) in targets_after.items()}))
        if targets_after != target_snapshots:
            raise SuiteError('target metadata changed')
        sources_after = {name: publication.meta_snapshot(item['id'], name, 'basic') for name, item in items.items()}
        immutable(directory/'source-meta-after.json', encoded({name: visible for name, (visible, _) in sources_after.items()}))
        immutable(directory/'source-meta-facts-after.json', encoded({name: facts for name, (_, facts) in sources_after.items()}))
        if sources_after != source_snapshots:
            raise SuiteError('source metadata changed')
        lineage.verify_archive(env, SUITE, cases); remaining()
        immutable(directory/'raster-sample-points-expectations.json', encoded(expected))
        report = {'schema_version': 'addp.'+SUITE+'/v1', 'suite': SUITE, 'result': 'passed', 'identity': identity,
                  'run_id': env['ADDP_ONLINE_TEST_RUN_ID'], 'sources': sources, 'runtime_engine_id': runtime,
                  'source_scan_execution_id': scan, 'source_scan_identity': source_scan_identity, 'target_enrichment_scan': enriched_identity,
                  'cases': cases, 'failed_parameters': failures, 'full_target_checks': full_checks, 'physical_verification_calls': physical_calls,
                  'physical': native, 'archived_gpkgs': native['archived_gpkgs'], 'source_unchanged': True,'source_meta_unchanged':True,'target_meta_unchanged':True,'oracle_sha256': anchor}
    except BaseException as error: primary = error
    finally:
        try:
            if publication is not None:
                publication.close()
        except BaseException as error: cleanup_error = error
        try:
            removed = physical_runner(repository, env, 'cleanup-oracle', [], cleanup_remaining()); cleanup_remaining()
            if removed.get('oracle_cache_removed') is not True: raise SuiteError('oracle cleanup proof missing')
        except BaseException as error:
            if cleanup_error is None: cleanup_error = error
    if primary is not None:
        progress('failed')
        if cleanup_error is not None: raise SuiteError(str(primary)+'; grant or oracle cleanup also failed: '+type(cleanup_error).__name__) from primary
        raise primary
    if cleanup_error is not None: progress('failed'); raise cleanup_error
    report['oracle_cache_removed'] = True; report['grant_cleanup'] = publication.evidence['cleanup']
    cleanup_remaining(); progress('passed'); cleanup_remaining()
    report.update(elapsed_ms=round((time.monotonic()-started)*1000), business_budget_ms=600000)
    if report['elapsed_ms'] > 600000: raise SuiteError('business budget exceeded')
    return report

def main():
    env = dict(os.environ)
    report = run_scenario(Path(__file__).resolve().parents[2], env, DiagnosticClient(env['GATEWAY_URL'], env['ADDP_ONLINE_TEST_USER_ACCESS_TOKEN'], 30, env['ADDP_ONLINE_ARTIFACT_DIR']))
    (Path(env['ADDP_ONLINE_ARTIFACT_DIR'])/'raster-sample-points-persistence.json').write_bytes(encoded(report)); print(json.dumps(report, ensure_ascii=False, sort_keys=True))

if __name__ == '__main__':
    try: main()
    except Exception as error:
        detail = str(error) if isinstance(error, (SuiteError, registration.MetadataGrantError)) else type(error).__name__
        print(f'Point sampling persistence acceptance failed: {detail}', file=sys.stderr); raise SystemExit(1)
