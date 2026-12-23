import importlib.util
import json
import hashlib
import stat
import sys
import tempfile
import unittest
import urllib.parse
from copy import deepcopy
from importlib import import_module
from datetime import datetime
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import Mock, patch


SCRIPT = Path(__file__).with_name("online-engine-registration.py")
SPEC = importlib.util.spec_from_file_location("online_engine_registration", SCRIPT)
REGISTRATION = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
sys.modules[SPEC.name] = REGISTRATION
SPEC.loader.exec_module(REGISTRATION)


class OnlineEngineRegistrationTest(unittest.TestCase):
    def test_sole_node_read_checks_exact_scope_and_distinguishes_expiry_from_revoke(self):
        leaf = REGISTRATION.ExactRecordGrants.target(17, "db", "orders", "collection")
        for case in ("revoke", "expire", "stale", "lost", "wrong_scope", "duplicate", "revoked_history", "wrong_withdrawal"):
            with self.subTest(case=case), patch.object(REGISTRATION.time, "sleep") as sleep:
                timed = case in ("expire", "revoked_history")
                scope = dict(leaf, segments=leaf["segments"][:1 if timed else 2])
                current = [dict()] if case == "stale" else []
                commands, revoked = [], []
                def request(method, path, statuses, body=None):
                    if "/history?" in path:
                        self.assertIn("state=expired", path)
                        self.assertIn("recipient_id=8", path)
                        sleep.assert_called_once()
                        row = current.pop()
                        if case == "revoked_history":
                            row["revocation"] = {"reason": "not natural"}
                        return SimpleNamespace(payload=dict(total=1, data=[row]))
                    if method == "GET":
                        return SimpleNamespace(payload=dict(total=len(current), data=current))
                    if path.endswith("/revoke"):
                        command = path.split("/")[-2]
                        revoked.append(command)
                        current.clear()
                        self.assertEqual(404 in statuses, case == "lost")
                        return SimpleNamespace(status=200, payload=dict(request_id=command,
                            revoked_request_ids=[] if case == "wrong_withdrawal" else [command]))
                    self.assertEqual((statuses, body["catalog_path"], body["node_recursive"]), ((201,), scope, timed))
                    commands.append(body["request_id"])
                    receipt = dict(body, operator_principal_id="7", approval_mode="independent", engine_id="17")
                    current.append(dict(receipt, grant_count=2 if case == "duplicate" else 1))
                    if case == "lost":
                        raise REGISTRATION.RegistrationError("response lost")
                    if case == "wrong_scope":
                        receipt["node_recursive"] = True
                    return SimpleNamespace(payload=receipt)
                grants = SimpleNamespace(authorizer=SimpleNamespace(request=request), operator="7", recipient="8")
                def run():
                    with REGISTRATION.sole_node_read(grants, scope, recursive=timed, lifetime=30 if timed else None) as proof:
                        self.assertEqual(len(current), 1)
                    return proof
                if case in ("revoke", "expire"):
                    self.assertTrue(run()["expired_without_revocation" if timed else "revoked"])
                else:
                    with self.assertRaises(REGISTRATION.RegistrationError):
                        run()
                self.assertEqual(len(commands), int(case != "stale"))
                self.assertEqual(revoked, [] if case == "expire" else commands)
                self.assertEqual(len(current), int(case == "stale"))

    def test_kafka_exact_source_is_a_single_service_leaf(self):
        target = REGISTRATION.ExactRecordGrants.target
        path = target(14, None, 'Orders.v1', 'topic', 'service')
        self.assertEqual(path['segments'], [{'term': 'service', 'kind': 'service', 'name': ''},
                                            {'term': 'topic', 'kind': 'topic', 'name': 'Orders.v1'}])
        for name in ('.', '..', 'foo/bar', 'foo*', 'foo ', 'a' * 250):
            with self.assertRaises(REGISTRATION.MetadataGrantError):
                target(14, None, name, 'topic', 'service')

    def test_exact_tiff_content_grant_needs_one_primary_image_and_revokes(self):
        for source_layout, sidecar in (('single', False), ('multi', True), (None, False), ('multi', False)):
            with self.subTest(source_layout=source_layout, sidecar=sidecar):
                preparer, consumer = Mock(), Mock()
                with patch.object(REGISTRATION, 'source_grant_participants', return_value=('8', '7')):
                    grants = REGISTRATION.ExactFileReadGrants(preparer, consumer, 2)
                target = grants.target(9, 'inputs/dem.tif', 'nfs')
                fingerprint = hashlib.sha256(b'9:inputs/dem.tif').hexdigest()
                primary = dict(target=target, role='image', required=True, primary=True)
                refs = [primary]
                if sidecar:
                    refs.append(dict(primary, target=grants.target(9, 'inputs/dem.tif.aux.xml', 'nfs'),
                                     role='auxiliary_metadata', primary=False))
                composition = dict(format='tiff', refs=refs)
                if source_layout is not None:
                    composition['source_layout'] = source_layout
                facts = dict(schema_version='meta.data_item_authorization_facts/v1', engine_id='9',
                    item_fingerprint=fingerprint, item_type='file', full_name='inputs/dem.tif',
                    basis_state='complete', boundary_hash='a' * 64, observed_at='2026-11-29T00:00:00Z',
                    boundary=dict(layout='multi' if sidecar else 'single', file_composition=composition))

                def prepare(method, path, statuses, body=None):
                    if method == 'GET':
                        self.assertTrue(path.endswith(f'/{fingerprint}/authorization-facts'))
                        return SimpleNamespace(payload=facts)
                    if path.endswith('/revoke'):
                        self.assertEqual(statuses, (200,))
                        self.assertEqual(path.split('/')[-2], grants.pending[0]['request_id'])
                        return SimpleNamespace(payload={})
                    self.assertEqual(statuses, (201,))
                    self.assertEqual(body['action'], 'read')
                    self.assertEqual(body['catalog_path'], target)
                    return SimpleNamespace(payload=dict(body, engine_id='9', boundary_hash='a' * 64,
                        file_composition=composition, approval_mode='independent', operator_principal_id='8',
                        revocation=None, expires_at=None))

                preparer.request.side_effect = prepare
                consumer.request.return_value = SimpleNamespace(payload={'observed_at': '2026-11-29T00:00:01Z'})
                if sidecar or source_layout != 'single':
                    with self.assertRaisesRegex(REGISTRATION.MetadataGrantError, 'complete_file_boundary_required'):
                        grants.grant(9, 'inputs/dem.tif', file_format='tiff')
                    self.assertEqual(preparer.request.call_count, 1)
                    consumer.request.assert_not_called()
                    self.assertEqual(grants.pending, [])
                else:
                    receipt = grants.grant(9, 'inputs/dem.tif', file_format='tiff')
                    self.assertEqual(receipt['file_composition'], composition)
                    revocations = Mock()
                    self.assertEqual(grants.cleanup(on_revocation=revocations), {'grants_revoked': True, 'content_reads_denied': True})
                    self.assertEqual([call.args[0]['request_id'] for call in revocations.call_args_list],
                                     [receipt['request_id'], receipt['request_id']])
                    self.assertEqual([call.args[2] for call in consumer.request.call_args_list], [(403,), (200,), (403,)])
                    self.assertEqual(grants.pending, [])

    def test_cog_observes_the_original_production_grant_without_creating_a_grant(self):
        preparer, consumer = Mock(), Mock()
        with patch.object(REGISTRATION, 'source_grant_participants', return_value=('8', '7')):
            grants = REGISTRATION.ExactFileReadGrants(preparer, consumer, 2)
        target = grants.target(9, 'outputs/result.tif', 'nfs')
        execution = 'b93dcb8f-cb13-47c5-ad4a-e977c3e5f38a'
        produced = dict(catalog_path=target, engine_id='9', action='read', recipient_type='user', recipient_id='7',
            item_fingerprint=hashlib.sha256(b'9:outputs/result.tif').hexdigest(), boundary_hash='b' * 64,
            approval_mode='task_production', production_execution_id=execution, producer_owner='develop',
            production_result_id='b0158391-0fb7-425a-b26a-fd024b025cef',
            operator_principal_id='7', request_id='72574811-ac87-4642-84cc-dc81efae15e3',
            revocation=None, expires_at=None, expiry_mode='until_revoked',
            file_composition=dict(format='tiff', source_layout='single',
                refs=[dict(target=target, role='image', required=True, primary=True)]))
        preparer.request.return_value = SimpleNamespace(payload=dict(data=[produced], total=1))
        consumer.request.return_value = SimpleNamespace(payload={'observed_at': '2026-11-29T00:00:01Z'})
        self.assertEqual(grants.production_grant(9, 'outputs/result.tif', execution, file_format='tiff'), produced)
        self.assertEqual(preparer.request.call_count, 1)
        self.assertEqual(preparer.request.call_args.args[0], 'GET')
        self.assertEqual(consumer.request.call_args.args[2], (200,))
        self.assertEqual(grants.pending, [dict(engine=9, request_id=produced['request_id'], target=target, confirmed=True)])

        expiry = datetime.fromisoformat('2026-11-29T00:10:00+00:00')
        for label, mode, expires, accepted in (
            ('same-instant', 'at_time', '2026-11-29T08:10:00+08:00', True),
            ('later', 'at_time', '2026-11-29T00:10:01Z', False),
            ('earlier', 'at_time', '2026-11-29T00:09:59Z', False),
            ('permanent', 'until_revoked', None, False),
            ('missing', 'at_time', None, False),
        ):
            with self.subTest(label=label):
                grants.pending.clear()
                preparer.reset_mock()
                consumer.reset_mock()
                receipt = dict(produced, expiry_mode=mode, expires_at=expires)
                preparer.request.return_value = SimpleNamespace(payload=dict(data=[receipt], total=1))
                if accepted:
                    self.assertEqual(grants.production_grant(9, 'outputs/result.tif', execution,
                                                            file_format='tiff', expires_at=expiry), receipt)
                    consumer.request.assert_called_once()
                else:
                    with self.assertRaisesRegex(REGISTRATION.MetadataGrantError, 'initial_grant_expiry_mismatch'):
                        grants.production_grant(9, 'outputs/result.tif', execution, file_format='tiff', expires_at=expiry)
                    consumer.request.assert_not_called()
                self.assertEqual(grants.pending, [dict(engine=9, request_id=produced['request_id'], target=target, confirmed=True)])
                self.assertEqual(preparer.request.call_args.args[0], 'GET')

    def test_native_metadata_preview_uses_exact_namespace_and_cleans_up_on_failure(self):
        for namespace_term in ('schema', 'database'):
            for outcome in ('success', 'browser_failure', 'wrong_report', 'missing_item'):
                with self.subTest(namespace_term=namespace_term, outcome=outcome), tempfile.TemporaryDirectory() as temp:
                    target = REGISTRATION.ExactRecordGrants.target(9, 'business', 'source', 'table', namespace_term)
                    self.assertEqual(target['segments'][1]['term'], namespace_term)
                    receipt = dict(catalog_path=target, item_fingerprint='a' * 64)
                    grants = Mock()
                    grants.grant.return_value = receipt
                    record = dict(id=7, full_name='business.source', fingerprint='a' * 64, item_type='table')
                    consumer, preparer = Mock(), Mock()
                    consumer.request.side_effect = [SimpleNamespace(payload={}),
                        SimpleNamespace(payload=[] if outcome == 'missing_item' else [record]),
                        SimpleNamespace(payload={'principal': {'id': '33'}, 'authorization': {
                            'role_assignments': [{'permissions': ['manager.data_item.read', 'meta.catalog.read']}]}})]
                    expected = dict(locator='addp://engine/9/path/business/source?type=table&item_id=7', engine_id=9,
                        tenant_id='2', principal_id='33', permissions=['manager.data_item.read', 'meta.catalog.read'])
                    def browser(*args, env, **kwargs):
                        self.assertNotIn('ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN', env)
                        self.assertNotIn('ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN', env)
                        self.assertNotIn('ADDP_ONLINE_POOL_OPERATOR_USERNAME', env)
                        self.assertNotIn('ADDP_ONLINE_POOL_OPERATOR_PASSWORD', env)
                        self.assertEqual(json.loads(env['ADDP_ONLINE_NATIVE_PREVIEW_EXPECTATIONS']), expected)
                        report = dict(expected, preview_status=200 if outcome == 'wrong_report' else 403, rows_visible=False)
                        Path(env['ADDP_ONLINE_NATIVE_PREVIEW_REPORT']).write_text(json.dumps(report))
                        return SimpleNamespace(returncode=1 if outcome == 'browser_failure' else 0)
                    with patch.dict(REGISTRATION.os.environ, ADDP_ONLINE_ARTIFACT_DIR=temp,
                            ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN='preparer', ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN='provisioner',
                            ADDP_ONLINE_POOL_OPERATOR_USERNAME='operator', ADDP_ONLINE_POOL_OPERATOR_PASSWORD='operator-private'), \
                         patch.object(REGISTRATION, 'ExactRecordGrants', return_value=grants) as lifecycle, \
                         patch.object(REGISTRATION.subprocess, 'run', side_effect=browser) as run:
                        operation = lambda: REGISTRATION.verify_native_preview_metadata_only(
                            preparer, consumer, 2, 9, namespace_term, 'business', 'source', on_change=None)
                        if outcome == 'success':
                            self.assertEqual(operation(), dict(expected, preview_status=403, rows_visible=False))
                        else:
                            with self.assertRaises(REGISTRATION.RegistrationError): operation()
                        lifecycle.assert_called_once_with(preparer, consumer, 2, action='metadata_read', scan_preparation=True, on_change=None)
                        grants.grant.assert_called_once_with(9, 'business', 'source', 'table', namespace_term=namespace_term)
                        grants.cleanup.assert_called_once_with()
                        self.assertEqual(run.call_count, 0 if outcome == 'missing_item' else 1)
                        self.assertEqual(consumer.request.call_args_list[0].args[2:], ((403,), {'targets': [target]}))

    def test_table_write_preparation_only_for_the_separate_transfer_issuer(self):
        context, issuer, consumer = self.grant_clients()
        permissions = context['authorization']['role_assignments'][0]['permissions']
        permissions.extend(['meta.scan_task.execute', 'meta.scan_task.read'])
        with self.assertRaises(REGISTRATION.RegistrationError):
            REGISTRATION.source_grant_participants(issuer, consumer, 2, scan_preparation=True, table_write_preparation=True)
        permissions.append('system.engine_access_grant.approve')
        with self.assertRaises(REGISTRATION.RegistrationError):
            REGISTRATION.source_grant_participants(issuer, consumer, 2, scan_preparation=True)
        self.assertEqual(REGISTRATION.source_grant_participants(
            issuer, consumer, 2, scan_preparation=True, table_write_preparation=True), ('8', '7'))

    def test_scan_preparation_requires_exact_explicit_permissions(self):
        for scan_preparation, extra, accepted in (
                (False, set(), True),
                (False, {'meta.scan_task.execute', 'meta.scan_task.read'}, False),
                (True, set(), False),
                (True, {'meta.scan_task.execute'}, False),
                (True, {'meta.scan_task.execute', 'meta.scan_task.read'}, True),
                (True, {'meta.scan_task.execute', 'meta.scan_task.read', 'system.engine.create'}, False)):
            with self.subTest(scan_preparation=scan_preparation, extra=extra):
                current, issuer, consumer = self.grant_clients()
                current['authorization']['role_assignments'][0]['permissions'] += sorted(extra)
                if accepted:
                    self.assertEqual(REGISTRATION.source_grant_participants(
                        issuer, consumer, 2, scan_preparation=scan_preparation), ('8', '7'))
                else:
                    with self.assertRaises(REGISTRATION.RegistrationError):
                        REGISTRATION.source_grant_participants(issuer, consumer, 2, scan_preparation=scan_preparation)

    def test_scan_preparation_profile_reaches_both_grant_helpers(self):
        current, issuer, consumer = self.grant_clients()
        current['authorization']['role_assignments'][0]['permissions'] += ['meta.scan_task.execute', 'meta.scan_task.read']
        grants = REGISTRATION.ExactFileMetadataGrants(issuer, consumer, 2, scan_preparation=True)
        self.assertEqual((grants.operator, grants.recipient), ('8', '7'))
        result = REGISTRATION.initialize_exact_record_read_grants(
            issuer, consumer, 2, [(4, 'schema', 'results', 'hdfs_totals')], scan_preparation=True)
        self.assertEqual(len(result), 1)

    def grant_clients(self):
        current = {'principal': {'type': 'user', 'id': '8'},
                   'context': {'type': 'tenant', 'tenant_id': '2'},
                   'authorization': {'role_assignments': [{'role_key': REGISTRATION.SOURCE_INITIALIZER_ROLE, 'permissions': sorted(REGISTRATION.SOURCE_INITIALIZER_PERMISSIONS)}]}}
        consumer_current = {'principal': {'type': 'user', 'id': '7'}, 'context': {'type': 'tenant', 'tenant_id': '2'}}
        authorizer, consumer = Mock(), Mock()
        records = []
        for engine, namespace_term, namespace, name, term in (
                (4, 'schema', 'results', 'hdfs_totals', 'table'),
                (23, 'database', 'business', 'customers', 'table'),
                (29, 'database', 'Outdoor', 'Persons', 'collection')):
            full_name = namespace + '.' + name
            records.append({'engine_id': engine, 'term': term, 'full_name': full_name,
                'fingerprint': hashlib.sha256(f'{engine}:{full_name}'.encode()).hexdigest(),
                'path': {'version': 'catalog.path/v1', 'engine_id': engine, 'segments': [
                    {'term': 'server', 'kind': 'server', 'name': ''},
                    {'term': namespace_term, 'kind': 'namespace', 'name': namespace},
                    {'term': term, 'kind': term, 'name': name}]}})
        granted = set()
        def prepare(method, path, expected, body=None):
            if path == '/api/v1/system/auth/context':
                return SimpleNamespace(payload=current)
            if method == 'GET':
                fingerprint = path.split('/')[-2]
                matches = [item for item in records if item['fingerprint'] == fingerprint]
                if not matches:
                    raise REGISTRATION.RegistrationError('authorization_target_not_found: HTTP 404')
                item = matches[0]
                return SimpleNamespace(payload={'schema_version': 'meta.data_item_authorization_facts/v1',
                    'item_fingerprint': fingerprint, 'engine_id': str(item['engine_id']), 'item_type': item['term'],
                    'full_name': item['full_name'], 'basis_state': 'complete', 'observed_at': '2026-10-16T00:00:00Z',
                    'boundary_hash': 'a' * 64, 'boundary': {'layout': 'single', 'native_target': item['path']}})
            self.assertEqual(expected, (201,))
            granted.add(body['item_fingerprint'])
            return SimpleNamespace(payload=dict(body, engine_id=str(body['catalog_path']['engine_id']), approval_mode='independent', revocation=None, boundary_hash=body['expected_boundary_hash']))
        def read(method, path, expected, body=None):
            if path == '/api/v1/system/auth/context':
                return SimpleNamespace(payload=consumer_current)
            if method == 'GET':
                engine = int(path.split('/')[5])
                namespace = urllib.parse.unquote(path.split('branch=')[1])
                items = [item for item in records if item['engine_id'] == engine and item['path']['segments'][1]['name'] == namespace]
                if not items or not any(item['fingerprint'] in granted for item in items):
                    raise REGISTRATION.RegistrationError('recipient Meta branch hidden: HTTP 404')
                return SimpleNamespace(payload=[{'full_name': item['full_name'], 'item_type': item['term'],
                    'fingerprint': item['fingerprint']} for item in items if item['fingerprint'] in granted])
            self.assertEqual(path, '/api/v1/system/engine-access/read-observations/current-source')
            self.assertEqual(len(body['targets']), 1)
            target = body['targets'][0]
            self.assertEqual(expected, (200,) if any(item['path'] == target and item['fingerprint'] in granted for item in records) else (403,))
            return SimpleNamespace(payload={'observed_at': '2026-10-10T00:00:00Z'} if expected == (200,) else {})
        authorizer.request.side_effect, consumer.request.side_effect = prepare, read
        return current, authorizer, consumer

    def metadata_clients(self, engine=14, full_name='grib/weather.grb2', storage='nfs',
                         data_type='container', format_name='grib', layout='single', boundary_kind='metadata_target'):
        current, issuer, consumer = self.grant_clients()
        target = REGISTRATION.ExactFileMetadataGrants.target(engine, full_name, storage, layout=layout)
        fingerprint = hashlib.sha256(f'{engine}:{full_name}'.encode()).hexdigest()
        metadata = dict(target=target, layout=layout, data_type=data_type, format=format_name, composition_digest='b'*64)
        if boundary_kind == 'file_composition':
            boundary_value = dict(format=format_name, source_layout=layout,
                                  refs=[dict(target=target, role='image', primary=True, required=True)])
        else:
            boundary_value = target if boundary_kind == 'native_target' else metadata
        receipt_boundary = {} if boundary_kind == 'native_target' else {boundary_kind: boundary_value}
        facts = dict(schema_version='meta.data_item_authorization_facts/v1', engine_id=str(engine), item_fingerprint=fingerprint,
            item_type='object' if storage == 'minio' else 'file', full_name=full_name, basis_state='complete', boundary_hash='a'*64,
            observed_at='2026-11-03T00:00:00Z', boundary=dict(layout=layout, **{boundary_kind: boundary_value}))
        issuer_identity, consumer_identity = issuer.request.side_effect, consumer.request.side_effect
        state = dict(visible=False, events=[])
        def authorize(method, path, expected, body=None):
            if path.endswith('/auth/context'):return issuer_identity(method,path,expected,body)
            state['events'].append((method,path,body))
            if path.endswith('/authorization-facts'):return SimpleNamespace(payload=facts)
            if path.endswith('/revoke'):
                state['visible']=False
                return SimpleNamespace(payload={})
            self.assertEqual((method,expected),('POST',(201,)))
            self.assertEqual(body['action'],'metadata_read')
            self.assertEqual(body['catalog_path'],target)
            self.assertEqual(body['expected_boundary_hash'], facts['boundary_hash'])
            self.assertFalse({'metadata_target', 'file_composition', 'native_target', 'scope'} & body.keys())
            self.assertFalse(state['visible'])
            state['visible']=True
            return SimpleNamespace(payload=dict(body,engine_id=str(engine),boundary_hash='a'*64,
                approval_mode='independent',operator_principal_id='8',revocation=None,
                expires_at=body.get('expires_at'), **receipt_boundary))
        def observe(method,path,expected,body=None):
            if path.endswith('/auth/context'):return consumer_identity(method,path,expected,body)
            self.assertEqual((method,path,expected),('POST','/api/v1/system/engine-access/metadata-checks/meta-query',(200,)))
            self.assertEqual(body,dict(targets=[target]))
            state['events'].append(('observe',state['visible'],None))
            return SimpleNamespace(payload=dict(observed_at='2026-11-03T00:00:00Z',targets=[dict(target=target,visible=state['visible'])]))
        issuer.request.side_effect, consumer.request.side_effect = authorize, observe
        return issuer,consumer,facts,state

    def test_exact_metadata_grant_keeps_explicit_bounded_expiry_and_revokes(self):
        from datetime import datetime, timedelta, timezone
        expiry=(datetime.now(timezone.utc)+timedelta(seconds=3600)).isoformat()
        issuer,consumer,_,state=self.metadata_clients()
        grants=REGISTRATION.ExactFileMetadataGrants(issuer,consumer,2)
        receipt=grants.grant(14,'grib/weather.grb2','nfs',data_type='container',format_name='grib',layout='single',expires_at=expiry)
        self.assertEqual(receipt['expiry_mode'],'at_time')
        self.assertEqual(receipt['expires_at'],expiry)
        self.assertEqual(grants.cleanup(),{'grants_revoked':True,'metadata_hidden':True})
        for bad in ('invalid','2000-01-01T00:00:00+00:00',
                    (datetime.now(timezone.utc)+timedelta(seconds=10801)).isoformat()):
            with self.subTest(bad=bad),self.assertRaises(REGISTRATION.RegistrationError):
                grants.grant(14,'grib/weather.grb2','nfs',data_type='container',format_name='grib',layout='single',expires_at=bad)

    def test_metadata_grant_reuses_canonical_tiff_and_csv_boundaries(self):
        cases = (
            (14, 'north.tif', 'nfs', 'media', 'tiff', 'file_composition'),
            (12, 'transfer-upload/upload-check.csv', 'minio', 'table', 'csv', 'native_target'),
        )
        for engine, full_name, storage, data_type, format_name, kind in cases:
            with self.subTest(kind=kind):
                issuer, consumer, facts, state = self.metadata_clients(
                    engine, full_name, storage, data_type, format_name, boundary_kind=kind)
                events = []
                grants = REGISTRATION.ExactFileMetadataGrants(issuer, consumer, 2, on_evidence=events.append)
                receipt = grants.grant(engine, full_name, storage, data_type=data_type,
                                       format_name=format_name, layout='single')
                self.assertEqual(receipt['action'], 'metadata_read')
                self.assertEqual(receipt['boundary_hash'], facts['boundary_hash'])
                self.assertNotIn('metadata_target', receipt)
                self.assertNotIn('native_target', receipt)
                if kind == 'file_composition':
                    self.assertEqual(receipt[kind], facts['boundary'][kind])
                self.assertEqual(grants.cleanup(), {'grants_revoked': True, 'metadata_hidden': True})
                self.assertEqual([event[1] for event in state['events'] if event[0] == 'observe'], [False, True, False])
                evidence = events[0]['facts']['boundary']
                self.assertEqual(evidence['unrecognized_field_count'], 0)
                self.assertIn(kind, evidence)

    def test_content_boundary_must_bind_the_exact_file_or_object_before_metadata_grant(self):
        for kind in ('file_composition', 'native_target'):
            full_name, format_name, data_type = (
                ('bucket/sample.tif', 'tiff', 'media') if kind == 'file_composition'
                else ('bucket/sample.csv', 'csv', 'table')
            )
            for fault in ('foreign_target', 'extra_boundary', 'invalid_layout'):
                with self.subTest(kind=kind, fault=fault):
                    issuer, consumer, facts, state = self.metadata_clients(
                        12, full_name, 'minio', data_type, format_name, boundary_kind=kind)
                    boundary = facts['boundary']
                    if fault == 'foreign_target':
                        foreign = deepcopy(boundary[kind])
                        target = foreign['refs'][0]['target'] if kind == 'file_composition' else foreign
                        target['segments'][-1]['name'] = 'other.' + format_name
                        boundary[kind] = foreign
                    elif fault == 'extra_boundary':
                        boundary['metadata_target'] = {}
                    elif kind == 'file_composition':
                        boundary[kind]['source_layout'] = 'multi'
                    else:
                        boundary['layout'] = 'multi'
                    grants = REGISTRATION.ExactFileMetadataGrants(issuer, consumer, 2)
                    with self.assertRaises(REGISTRATION.MetadataGrantError) as raised:
                        grants.grant(12, full_name, 'minio', data_type=data_type,
                                     format_name=format_name, layout='single')
                    self.assertEqual(raised.exception.stage, 'facts_validate')
                    self.assertFalse(grants.pending)
                    self.assertFalse(any(event[0] == 'POST' for event in state['events']))

    def test_composition_metadata_grant_requires_matching_receipt_and_revokes_on_mismatch(self):
        issuer, consumer, _, state = self.metadata_clients(
            14, 'north.tif', 'nfs', 'media', 'tiff', boundary_kind='file_composition')
        original = issuer.request.side_effect

        def changed_receipt(method, path, expected, body=None):
            result = original(method, path, expected, body)
            if path.endswith('/access_grants'):
                result.payload['file_composition'] = {'format': 'tiff', 'refs': []}
            return result

        issuer.request.side_effect = changed_receipt
        grants = REGISTRATION.ExactFileMetadataGrants(issuer, consumer, 2)
        with self.assertRaises(REGISTRATION.MetadataGrantError) as raised:
            grants.grant(14, 'north.tif', 'nfs', data_type='media', format_name='tiff', layout='single')
        self.assertEqual(raised.exception.stage, 'receipt_validate')
        self.assertEqual(grants.cleanup(), {'grants_revoked': True, 'metadata_hidden': True})
        self.assertFalse(state['visible'])

    def test_metadata_grant_exact_facts_hidden_visible_then_revoked(self):
        issuer,consumer,_,state=self.metadata_clients()
        grants=REGISTRATION.ExactFileMetadataGrants(issuer,consumer,2)
        receipt=grants.grant(14,'grib/weather.grb2','nfs',data_type='container',format_name='grib',layout='single')
        self.assertEqual(receipt['action'],'metadata_read')
        self.assertEqual([e[1] for e in state['events'] if e[0]=='observe'],[False,True])
        self.assertEqual(grants.cleanup(),dict(grants_revoked=True,metadata_hidden=True))
        self.assertFalse(state['visible']);self.assertFalse(grants.pending)
        self.assertEqual([e[1] for e in state['events'] if e[0]=='observe'],[False,True,False])
        self.assertFalse(any('/manager/' in e[1] for e in state['events'] if e[0] in {'GET','POST'}))

    def test_hdfs_and_minio_whole_metadata_grants_keep_exact_item_shapes_and_journal(self):
        for engine, name, storage, fmt, layout in (
            (17, 'samples/orders.csv', 'hdfs', 'csv', 'single'),
            (20, 'result/results/hdfs_totals/one-result', 'minio', 'parquet', 'whole'),
        ):
            with self.subTest(storage=storage):
                issuer, consumer, _, state = self.metadata_clients(engine, name, storage, 'table', fmt, layout)
                snapshots = []
                grants = REGISTRATION.ExactFileMetadataGrants(issuer, consumer, 2,
                    on_change=lambda rows: snapshots.append(json.loads(json.dumps(rows))))
                receipt = grants.grant(engine, name, storage, data_type='table', format_name=fmt, layout=layout)
                segments = receipt['catalog_path']['segments']
                self.assertEqual(segments[-1]['term'], 'prefix' if layout == 'whole' else 'file')
                self.assertEqual(receipt['action'], 'metadata_read')
                self.assertFalse(snapshots[0][0]['confirmed'])
                self.assertTrue(snapshots[1][0]['confirmed'])
                grants.cleanup()
                self.assertEqual(snapshots[-1], [])
                self.assertEqual([e[1] for e in state['events'] if e[0] == 'observe'], [False, True, False])

    def test_single_table_read_requires_same_file_proof_and_uses_its_hash(self):
        for storage in ('hdfs', 'ftp'):
            with self.subTest(storage=storage):
                self.check_single_file_proof(storage)

    def check_single_file_proof(self, storage):
        name = 'samples/orders.csv'
        issuer, consumer, facts, state = self.metadata_clients(17, name, storage, 'table', 'csv')
        grants = REGISTRATION.ExactFileMetadataGrants(issuer, consumer, 2)
        def grant():
            return grants.grant(17, name, storage, action='read', data_type='table', format_name='csv', layout='single')
        with self.assertRaises(REGISTRATION.MetadataGrantError):
            grant()
        target = grants.target(17, name, storage)
        ref = dict(target=grants.target(17, 'other.csv', storage), role='main', required=True, primary=True)
        proof = dict(item_fingerprint=facts['item_fingerprint'], boundary_hash='d'*64,
                     file_composition=dict(format='csv', refs=[ref]))
        facts['single_file_read'] = proof
        with self.assertRaises(REGISTRATION.MetadataGrantError):
            grant()
        self.assertEqual(grants.pending, [])
        ref['target'] = target
        proof['boundary_hash'] = facts['boundary_hash']
        with self.assertRaises(REGISTRATION.MetadataGrantError):
            grant()
        proof['boundary_hash'] = 'd'*64
        original = issuer.request.side_effect
        def issue(method, path, expected, body=None):
            if not path.endswith('/access_grants'):
                return original(method, path, expected, body)
            self.assertEqual((body['action'], body['expected_boundary_hash']), ('read', 'd'*64))
            state['visible'] = True
            return SimpleNamespace(payload=dict(body, engine_id='17', approval_mode='independent',
                operator_principal_id='8', revocation=None, expires_at=None, boundary_hash=proof['boundary_hash'],
                file_composition=proof['file_composition']))
        issuer.request.side_effect = issue
        grant()
        grants.cleanup()
        self.assertFalse(state['visible'])

    def test_minio_parquet_read_requires_the_published_whole_item_and_matching_receipt(self):
        name = 'result/results/hdfs_totals/one-result'
        issuer, consumer, facts, state = self.metadata_clients(20, name, 'minio', 'table', 'parquet', 'whole')
        grants = REGISTRATION.ExactFileMetadataGrants(issuer, consumer, 2)
        target = grants.target(20, name, 'minio', layout='whole')
        scope = dict(format='parquet', rule_version=1, root=target)
        proof = dict(item_fingerprint=facts['item_fingerprint'], boundary_hash='d'*64, scope=scope)
        def grant():
            return grants.grant(20, name, 'minio', action='read', data_type='table', format_name='parquet', layout='whole')
        sibling = grants.target(20, name + '-other', 'minio', layout='whole')
        for invalid in (None, dict(proof, item_fingerprint='b'*64), dict(proof, boundary_hash=facts['boundary_hash']),
                        dict(proof, scope=dict(scope, root=sibling)), dict(proof, scope=dict(scope, rule_version=2)),
                        dict(proof, scope=dict(scope, rule_version=True)), dict(proof, native_target=target)):
            facts['whole_table_read'] = invalid
            with self.assertRaises(REGISTRATION.MetadataGrantError) as error:
                grant()
            self.assertEqual(error.exception.stage, 'facts_validate')
            self.assertFalse(grants.pending)
        self.assertFalse(any(event[0] == 'POST' for event in state['events']))
        facts['whole_table_read'] = proof
        original = issuer.request.side_effect
        def issue(method, path, expected, body=None):
            if not path.endswith('/access_grants'):
                return original(method, path, expected, body)
            self.assertEqual((body['action'], body['catalog_path'], body['expected_boundary_hash']), ('read', target, 'd'*64))
            self.assertFalse({'scope', 'node_recursive', 'metadata_target'} & body.keys())
            state['visible'] = True
            return SimpleNamespace(payload=dict(body, engine_id='20', approval_mode='independent',
                operator_principal_id='8', revocation=None, expires_at=None, boundary_hash='d'*64, scope=returned_scope))
        issuer.request.side_effect = issue
        returned_scope = dict(scope, root=sibling)
        with self.assertRaises(REGISTRATION.MetadataGrantError) as error:
            grant()
        self.assertEqual(error.exception.stage, 'receipt_validate')
        self.assertFalse(grants.pending[0]['confirmed'])
        grants.cleanup()
        self.assertFalse(state['visible'])
        returned_scope = scope
        self.assertEqual(grant()['scope'], scope)
        self.assertTrue(grants.pending[0]['confirmed'])
        grants.cleanup()
        self.assertFalse(state['visible'])

    def test_pending_metadata_grant_can_be_recovered_after_lost_write_response(self):
        issuer, consumer, _, state = self.metadata_clients(17, 'samples/orders.csv', 'hdfs', 'table', 'csv')
        original, durable = issuer.request.side_effect, []
        def lose_response(method, path, expected, body=None):
            response = original(method, path, expected, body)
            if method == 'POST' and path.endswith('/access_grants'):
                raise TimeoutError('response lost after actual write')
            return response
        issuer.request.side_effect = lose_response
        grants = REGISTRATION.ExactFileMetadataGrants(issuer, consumer, 2,
            on_change=lambda rows: durable.append(json.loads(json.dumps(rows))))
        with self.assertRaises(TimeoutError):
            grants.grant(17, 'samples/orders.csv', 'hdfs', data_type='table', format_name='csv', layout='single')
        self.assertTrue(state['visible'])
        self.assertEqual(len(durable), 1)
        self.assertFalse(durable[0][0]['confirmed'])
        recovered = REGISTRATION.ExactFileMetadataGrants(issuer, consumer, 2)
        recovered.pending = durable[0]
        self.assertEqual(recovered.cleanup(), dict(grants_revoked=True, metadata_hidden=True))
        self.assertFalse(state['visible'])

    def test_failed_metadata_checkpoint_prevents_a_grant_write(self):
        issuer, consumer, _, state = self.metadata_clients()
        grants = REGISTRATION.ExactFileMetadataGrants(issuer, consumer, 2,
            on_change=Mock(side_effect=OSError('checkpoint unavailable')))
        with self.assertRaises(OSError):
            grants.grant(14, 'grib/weather.grb2', 'nfs', data_type='container', format_name='grib', layout='single')
        self.assertFalse(state['visible'])
        self.assertFalse(any(e[0] == 'POST' for e in state['events']))

    def test_metadata_grant_rejects_untrusted_or_content_boundary_before_write(self):
        for mutation in ('fingerprint','identity','composition','content','missing','scope','null_boundary','null_metadata','boundary_shape','metadata_shape'):
            with self.subTest(mutation=mutation):
                issuer,consumer,facts,state=self.metadata_clients()
                if mutation=='fingerprint':facts['item_fingerprint']='c'*64
                elif mutation=='identity':facts['boundary']['metadata_target']['format']='netcdf'
                elif mutation=='composition':facts['boundary']['metadata_target']['composition_digest']='invalid'
                elif mutation=='content':facts['boundary']['file_composition']={'format':'grib'}
                elif mutation=='missing':facts['basis_state']='incomplete'
                elif mutation=='null_boundary':facts['boundary']=None
                elif mutation=='null_metadata':facts['boundary']['metadata_target']=None
                elif mutation=='boundary_shape':facts['boundary']=[]
                elif mutation=='metadata_shape':facts['boundary']['metadata_target']=[]
                else:facts['boundary']['metadata_target']['target']['segments'].pop()
                grants=REGISTRATION.ExactFileMetadataGrants(issuer,consumer,2)
                with self.assertRaises(REGISTRATION.RegistrationError):
                    grants.grant(14,'grib/weather.grb2','nfs',data_type='container',format_name='grib',layout='single')
                self.assertFalse(grants.pending)
                self.assertFalse(any(e[0]=='POST' for e in state['events']))

    def test_metadata_grant_unknown_write_outcome_is_revoked(self):
        issuer,consumer,_,state=self.metadata_clients();original=issuer.request.side_effect
        def lost(method,path,expected,body=None):
            result=original(method,path,expected,body)
            if path.endswith('/access_grants'):raise TimeoutError('lost receipt')
            return result
        issuer.request.side_effect=lost
        grants=REGISTRATION.ExactFileMetadataGrants(issuer,consumer,2)
        with self.assertRaises(TimeoutError):
            grants.grant(14,'grib/weather.grb2','nfs',data_type='container',format_name='grib',layout='single')
        self.assertTrue(state['visible']);self.assertEqual(len(grants.pending),1)
        grants.cleanup();self.assertFalse(state['visible']);self.assertFalse(grants.pending)

    def test_metadata_grant_receipt_content_escalation_rejected_and_cleaned(self):
        issuer,consumer,_,state=self.metadata_clients();original=issuer.request.side_effect
        def escalated(method,path,expected,body=None):
            result=original(method,path,expected,body)
            if path.endswith('/access_grants'):result.payload['action']='read'
            return result
        issuer.request.side_effect=escalated
        grants=REGISTRATION.ExactFileMetadataGrants(issuer,consumer,2)
        with self.assertRaises(REGISTRATION.RegistrationError):
            grants.grant(14,'grib/weather.grb2','nfs',data_type='container',format_name='grib',layout='single')
        grants.cleanup();self.assertFalse(state['visible'])

    def test_metadata_grant_exact_object_and_invalid_leaf_paths(self):
        target=REGISTRATION.ExactFileMetadataGrants.target(12,'bucket/grib/weather.grb2','minio')
        self.assertEqual([s['term'] for s in target['segments']],['service','bucket','prefix','object'])
        for name in ('','/grib/a','grib//a','grib/../a','grib/a\\b','grib/a:b'):
            with self.assertRaises(REGISTRATION.RegistrationError):REGISTRATION.ExactFileMetadataGrants.target(14,name,'nfs')
        with self.assertRaises(REGISTRATION.RegistrationError):REGISTRATION.ExactFileMetadataGrants.target(12,'bucket','minio')

    def test_consumer_metadata_hidden_until_grant_uses_administrator_facts_first(self):
        _, authorizer, consumer = self.grant_clients()
        events = []
        issued = False
        prepare, read = authorizer.request.side_effect, consumer.request.side_effect
        def authorize(method, path, expected, body=None):
            nonlocal issued
            if path.endswith('/authorization-facts'): events.append('administrator-facts')
            if method == 'POST':
                self.assertEqual(events, ['administrator-facts', 'consumer-denied'])
                issued = True
                events.append('grant')
            return prepare(method, path, expected, body)
        def consume(method, path, expected, body=None):
            if '/items?branch=' in path:
                if not issued:
                    raise REGISTRATION.RegistrationError('consumer metadata branch is hidden: HTTP 404')
                events.append('consumer-catalog')
            elif method == 'POST':
                self.assertEqual(expected, (200,) if issued else (403,))
                events.append('consumer-allowed' if issued else 'consumer-denied')
            return read(method, path, expected, body)
        authorizer.request.side_effect, consumer.request.side_effect = authorize, consume
        receipts = REGISTRATION.initialize_exact_record_read_grants(authorizer, consumer, 2,
            [(4, 'schema', 'results', 'hdfs_totals')])
        self.assertEqual(len(receipts), 1)
        self.assertEqual(events, ['administrator-facts', 'consumer-denied', 'grant', 'consumer-allowed', 'consumer-catalog'])

    def test_cdc_source_grant_uses_consumer_catalog_without_manager_permission(self):
        _, authorizer, consumer = self.grant_clients()
        request = consumer.request.side_effect
        api = import_module('scripts.utils.online-api')
        gateway = api.GatewayClient('http://127.0.0.1:1', 'fixture', 10)
        read_catalog = lambda path: gateway.request('GET', path, (200,), response_type=list).payload
        paths = []

        def reply(http_request, timeout):
            path = urllib.parse.urlsplit(http_request.full_url).path
            path += '?' + urllib.parse.urlsplit(http_request.full_url).query
            paths.append(path)
            items = request('GET', path, (200,)).payload
            response = Mock()
            response.__enter__ = Mock(return_value=SimpleNamespace(status=200, read=lambda: json.dumps(items).encode()))
            response.__exit__ = Mock(return_value=False)
            return response

        with patch.object(api.urllib.request, 'urlopen', side_effect=reply):
            receipts = REGISTRATION.initialize_exact_record_read_grants(
                authorizer, consumer, 2, [(4, 'schema', 'results', 'hdfs_totals')],
                observe_manager_read=False, catalog_items=read_catalog)
        self.assertEqual(len(receipts), 1)
        self.assertEqual(receipts[0]['action'], 'read')
        self.assertEqual(paths, ['/api/v1/meta/engines/4/items?branch=results'])
        self.assertFalse(any('/read-observations/' in call.args[1] for call in consumer.request.call_args_list))

    def test_exact_table_grant_uses_separate_preparer_and_checks_denial_then_read(self):
        _, authorizer, consumer = self.grant_clients()
        receipts = REGISTRATION.initialize_exact_record_read_grants(authorizer, consumer, 2, [(4, 'schema', 'results', 'hdfs_totals')])
        self.assertEqual(len(receipts), 1)
        writes = [call for call in authorizer.request.call_args_list if call.args[0] == 'POST']
        self.assertEqual(len(writes), 1)
        body = writes[0].args[3]
        self.assertEqual(body['recipient_id'], '7')
        self.assertEqual(body['action'], 'read')
        self.assertNotIn('direct_permission_source', body)
        self.assertNotIn('direct_permission_version', body)
        self.assertFalse(any('direct-permission' in call.args[1] for call in authorizer.request.call_args_list))
        self.assertNotIn('initialize_approval', body)
        self.assertEqual(body['item_fingerprint'], hashlib.sha256(b'4:results.hdfs_totals').hexdigest())
        self.assertEqual(body['expected_boundary_hash'], 'a' * 64)
        self.assertEqual(body['catalog_path']['segments'][-1], {'term': 'table', 'kind': 'table', 'name': 'hdfs_totals'})
        checks = [call for call in consumer.request.call_args_list if call.args[0] == 'POST']
        self.assertEqual([call.args[2] for call in checks], [(403,), (200,)])
        self.assertTrue(all(call.args[3]['targets'] == [body['catalog_path']] for call in checks))

    def test_grant_preparation_rejects_self_wrong_tenant_and_extra_permissions_before_writes(self):
        for invalid in ('self', 'tenant', 'extra', 'missing', 'custom_role'):
            current, authorizer, consumer = self.grant_clients()
            if invalid == 'self': current['principal']['id'] = '7'
            if invalid == 'tenant': current['context']['tenant_id'] = '9'
            permissions = current['authorization']['role_assignments'][0]['permissions']
            if invalid == 'extra': permissions.append('system.engine.create')
            if invalid == 'missing': permissions.pop()
            if invalid == 'custom_role': current['authorization']['role_assignments'][0]['role_key'] = 'online.custom'
            with self.subTest(invalid=invalid), self.assertRaises(REGISTRATION.RegistrationError):
                REGISTRATION.initialize_exact_record_read_grants(authorizer, consumer, 2, [(4, 'schema', 'results', 'hdfs_totals')])
            self.assertTrue(all(call.args[0] == 'GET' for call in authorizer.request.call_args_list))

    def test_exact_collection_grant_uses_provider_catalog_terms(self):
        _, authorizer, consumer = self.grant_clients()
        REGISTRATION.initialize_exact_record_read_grants(authorizer, consumer, 2,
            [(29, 'database', 'Outdoor', 'Persons')], item_term='collection')
        write = next(call for call in authorizer.request.call_args_list if call.args[0] == 'POST')
        self.assertEqual(write.args[3]['catalog_path']['segments'][-1],
                         {'term': 'collection', 'kind': 'collection', 'name': 'Persons'})

    def test_rejects_unknown_item_term_and_collection_schema_before_any_request(self):
        for term, namespace in (('unknown', 'database'), ('collection', 'schema')):
            _, authorizer, consumer = self.grant_clients()
            with self.subTest(term=term, namespace=namespace), self.assertRaises(REGISTRATION.RegistrationError):
                REGISTRATION.initialize_exact_record_read_grants(authorizer, consumer, 2,
                    [(29, namespace, 'Outdoor', 'Persons')], item_term=term)
            authorizer.request.assert_not_called()
            consumer.request.assert_not_called()

    def test_mysql_table_uses_database_namespace_and_bound_receipt(self):
        _, authorizer, consumer = self.grant_clients()
        receipts = REGISTRATION.initialize_exact_record_read_grants(authorizer, consumer, 2, [(23, 'database', 'business', 'customers')])
        self.assertEqual(receipts[0]['boundary_hash'], 'a' * 64)
        self.assertEqual(receipts[0]['catalog_path']['segments'][1]['term'], 'database')

    def test_unresolved_or_substituted_facts_cannot_issue_a_grant(self):
        for corruption in ('basis_state', 'engine_id', 'item_type', 'item_fingerprint', 'full_name', 'boundary', 'boundary_hash', 'observed_at'):
            _, authorizer, consumer = self.grant_clients()
            original = authorizer.request.side_effect
            def corrupted(method, path, expected, body=None):
                response = original(method, path, expected, body)
                if path.endswith('/authorization-facts'):
                    response.payload[corruption] = '' if corruption == 'observed_at' else 'invalid'
                return response
            authorizer.request.side_effect = corrupted
            with self.subTest(corruption=corruption), self.assertRaises(REGISTRATION.RegistrationError):
                REGISTRATION.initialize_exact_record_read_grants(authorizer, consumer, 2, [(4, 'schema', 'results', 'hdfs_totals')])
            self.assertFalse(any(call.args[0] == 'POST' for call in authorizer.request.call_args_list))

    def test_missing_system_facts_never_issue_or_browse_as_recipient(self):
        _, authorizer, consumer = self.grant_clients()
        original = authorizer.request.side_effect
        def unavailable(method, path, expected, body=None):
            if path.endswith('/authorization-facts'):
                raise REGISTRATION.RegistrationError('authorization_target_not_found: HTTP 404')
            return original(method, path, expected, body)
        authorizer.request.side_effect = unavailable
        with self.assertRaises(REGISTRATION.RegistrationError):
            REGISTRATION.initialize_exact_record_read_grants(authorizer, consumer, 2, [(4, 'schema', 'results', 'hdfs_totals')])
        self.assertFalse(any(call.args[0] == 'POST' for call in authorizer.request.call_args_list))
        self.assertEqual([call.args[1] for call in consumer.request.call_args_list], ['/api/v1/system/auth/context'])

    def test_post_grant_catalog_must_match_the_authoritative_identity(self):
        for corruption in ('missing', 'duplicate', 'fingerprint', 'hidden'):
            _, authorizer, consumer = self.grant_clients()
            original = consumer.request.side_effect
            def corrupted(method, path, expected, body=None):
                response = original(method, path, expected, body)
                if '/items?branch=' in path:
                    if corruption == 'hidden': raise REGISTRATION.RegistrationError('post-grant Meta catalog HTTP 404')
                    if corruption == 'missing': response.payload = []
                    if corruption == 'duplicate': response.payload *= 2
                    if corruption == 'fingerprint': response.payload[0]['fingerprint'] = 'b' * 64
                return response
            consumer.request.side_effect = corrupted
            with self.subTest(corruption=corruption), self.assertRaises(REGISTRATION.RegistrationError):
                REGISTRATION.initialize_exact_record_read_grants(authorizer, consumer, 2, [(4, 'schema', 'results', 'hdfs_totals')])
            self.assertEqual(sum(call.args[0] == 'POST' for call in authorizer.request.call_args_list), 1)
            self.assertFalse(any('/items?branch=' in call.args[1] for call in authorizer.request.call_args_list))

    def setUp(self) -> None:
        self.temporary = tempfile.TemporaryDirectory(
            prefix="addp-online-engine-registration-"
        )
        self.root = Path(self.temporary.name)
        self.descriptor = self.root / "engine.json"
        self.payload = {
            "name": "Hosted Online Engine",
            "engine_type": "sampledb",
            "engine_origin": "general",
            "connection_info": {"host": "127.0.0.1", "port": 15432},
            "description": "Disposable fixture",
        }
        self.descriptor.write_text(json.dumps(self.payload), encoding="utf-8")
        self.descriptor.chmod(0o600)

    def tearDown(self) -> None:
        self.temporary.cleanup()

    def test_registers_descriptor_and_requires_successful_connection_test(self) -> None:
        requester = Mock(
            side_effect=[
                {"id": 17, "engine_type": "sampledb"},
                {"success": True},
            ]
        )

        engine_id = REGISTRATION.register_engine(
            "http://127.0.0.1:8180", "addp_at_engine", self.payload, requester
        )

        self.assertEqual(engine_id, 17)
        self.assertEqual(requester.call_count, 2)
        self.assertEqual(
            requester.call_args_list[0].args[2:4],
            ("POST", "/api/v1/system/engines"),
        )
        self.assertEqual(
            requester.call_args_list[1].args[2:4],
            ("POST", "/api/v1/system/engines/17/test"),
        )

        requester = Mock(
            side_effect=[
                {"id": 17, "engine_type": "sampledb"},
                {"success": False},
            ]
        )
        with self.assertRaisesRegex(
            REGISTRATION.RegistrationError, "connection test did not succeed"
        ):
            REGISTRATION.register_engine(
                "http://127.0.0.1:8180", "addp_at_engine", self.payload, requester
            )

    def test_failed_probe_reports_reason_without_configured_credentials(self) -> None:
        secret = "secret 密码/&+"
        self.payload["connection_info"]["credentials"] = {"password": secret}
        variants = (secret, urllib.parse.quote(secret, safe=""),
                    urllib.parse.quote_plus(secret), json.dumps(secret)[1:-1])
        requester = Mock(side_effect=[{"id": 17, "engine_type": "sampledb"},
                         {"success": False, "error": "SASL negotiation failed\n" + " ".join(variants)}])
        with self.assertRaises(REGISTRATION.RegistrationError) as raised:
            REGISTRATION.register_engine("http://127.0.0.1:8180", "token", self.payload, requester)
        detail = str(raised.exception)
        self.assertIn("type=sampledb, id=17", detail)
        self.assertIn("SASL negotiation failed", detail)
        for value in variants:
            self.assertNotIn(value, detail)
        self.assertNotIn("\n", detail)

    def test_descriptor_requires_owner_only_canonical_payload(self) -> None:
        self.assertEqual(
            REGISTRATION.load_descriptor(self.descriptor)["engine_type"], "sampledb"
        )
        self.descriptor.chmod(0o644)
        with self.assertRaisesRegex(REGISTRATION.RegistrationError, "owner-only"):
            REGISTRATION.load_descriptor(self.descriptor)

    def test_external_environment_rejects_external_system(self) -> None:
        base, token = REGISTRATION.require_external_environment(
            {
                "GITHUB_ACTIONS": "true",
                "RUNNER_OS": "Linux",
                "ADDP_ONLINE_HOSTED": "1",
                "SYSTEM_URL": "http://127.0.0.1:8180",
                "ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN": "addp_at_engine",
            }
        )
        self.assertEqual(base, "http://127.0.0.1:8180")
        self.assertEqual(token, "addp_at_engine")
        with self.assertRaisesRegex(REGISTRATION.RegistrationError, "loopback"):
            REGISTRATION.require_external_environment(
                {
                    "GITHUB_ACTIONS": "true",
                    "RUNNER_OS": "Linux",
                    "ADDP_ONLINE_HOSTED": "1",
                    "SYSTEM_URL": "https://system.example.com",
                    "ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN": "addp_at_engine",
                }
            )

    def test_owner_managed_environment_is_an_independent_external_profile(self) -> None:
        base, token = REGISTRATION.require_external_environment(
            {
                "GITHUB_ACTIONS": "true",
                "RUNNER_OS": "Linux",
                "ADDP_ONLINE_OWNER_MANAGED": "1",
                "SYSTEM_URL": "http://localhost:8180",
                "ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN": "addp_at_engine",
            }
        )
        self.assertEqual(base, "http://localhost:8180")
        self.assertEqual(token, "addp_at_engine")
        with self.assertRaisesRegex(REGISTRATION.RegistrationError, "exactly one"):
            REGISTRATION.require_external_environment(
                {
                    "GITHUB_ACTIONS": "true",
                    "RUNNER_OS": "Linux",
                    "ADDP_ONLINE_HOSTED": "1",
                    "ADDP_ONLINE_OWNER_MANAGED": "1",
                }
            )

    def test_result_contains_only_engine_id_with_owner_permissions(self) -> None:
        output = self.root / "secret/engine.env"

        REGISTRATION.write_result(output, 17)

        self.assertEqual(stat.S_IMODE(output.stat().st_mode), 0o600)
        self.assertEqual(
            output.read_text(encoding="utf-8"),
            "export ADDP_ONLINE_CONSUMER_ENGINE_ID='17'\n",
        )
        self.assertNotIn("addp_at_", output.read_text(encoding="utf-8"))

    def test_request_rejects_non_json_response(self) -> None:
        class Response:
            status = 200

            def __enter__(self):
                return self

            def __exit__(self, *_args):
                return None

            @staticmethod
            def read() -> bytes:
                return b"not-json"

        original = REGISTRATION.urllib.request.urlopen
        REGISTRATION.urllib.request.urlopen = lambda *_args, **_kwargs: Response()
        try:
            with self.assertRaisesRegex(
                REGISTRATION.RegistrationError, "did not return valid JSON"
            ):
                REGISTRATION.request_json(
                    "http://127.0.0.1:8180", "token", "GET", "/health", None, (200,)
                )
        finally:
            REGISTRATION.urllib.request.urlopen = original


if __name__ == "__main__":
    unittest.main()
