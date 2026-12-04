from datetime import datetime, timedelta, timezone
from importlib import import_module
import hashlib
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch


FLOW = import_module('scripts.test.readonly-sql-consumer-flow-online')
AUDIT = import_module('scripts.test.dameng-source-audit')
READER = 'ADDP_READ_FIXTURE1'
SOURCE, CONTROL = FLOW.DM8_PROFILE.catalog_tables
SCAN_TARGETS = [f'addp://engine/17/path/ADDP_BUSINESS/{name}?type=table' for name in (SOURCE, CONTROL)]
SOURCE_PATH = ('ADDP_BUSINESS', SOURCE)
CONTROL_PATH = ('ADDP_BUSINESS', CONTROL)
QUERY = 'SELECT a.ITEM_CODE FROM "ADDP_BUSINESS"."ADDP_RELATIONAL_SAMPLE" a WHERE a.ID=?'


class AuditFixture:
    """Reconstruct the observed DM8 arrival/completion shape without raw logs."""
    def __init__(self):
        self.text = ''
        self.native_id = 250000

    def snapshot(self):
        return AUDIT.Snapshot('fixture-stream', self.text)

    def log(self, sql, kind, transaction, statement, *, complete=False, rows=None,
            reader=READER, session='0x121', ora_colon=False):
        if complete:
            self.native_id += 1
            row_count = f' ROWCOUNT: {rows}(rows)' if rows is not None else ''
            sql += f' EXECTIME: 0(ms){row_count} EXEC_ID: {self.native_id}.'
        self.text += (
            f'2026-11-30 06:36:06.908 (EP[0] sess:{session} thrd:1481 user:{reader} '
            f'trxid:{transaction} stmt:0x{statement:x} appname: ip:::ffff:172.18.0.3) '
            f'[{kind}]' + (':' if ora_colon else '') + f' {sql}\n'
        )

    def read(self, sql=QUERY, *, tx=9638, tables=(), business=True, complete=True):
        if tables:
            self.log(AUDIT.MODE, 'SEL', tx, 1, complete=True, rows=1)
        catalog = AUDIT.CATALOG.replace(' FROM SYS.ALL_OBJECTS', '\n\t\tFROM SYS.ALL_OBJECTS', 1)
        for index, (schema, table) in enumerate(tables, 2):
            self.log(catalog, 'SEL', tx, index, complete=True, rows=1)
            self.log(f'LOCK TABLE "{schema}"."{table}" IN INTENT SHARE MODE NOWAIT',
                     'DML', tx, index, complete=True)
            self.log(catalog, 'SEL', tx, index, complete=True, rows=1)
        if business:
            self.log(sql, 'ORA', tx, 30, ora_colon=True)
            if complete:
                self.log(sql, 'SEL', tx, 30)
                self.log(sql, 'SEL', tx, 30, complete=True, rows=1)

    def close(self, sql=AUDIT.END):
        self.log(sql, 'SEL', 9900, 31, complete=True, rows=1, session='0x299')
        return self.snapshot()


class DamengAuditTest(unittest.TestCase):
    def test_disql_arrival_can_precede_native_transaction_allocation(self):
        audit = AuditFixture()
        start = audit.snapshot()
        for session in ('0x121', '0x299'):
            audit.log('select user;', 'ORA', 0, 1, session=session)
            audit.log('select user;', 'SEL', 9637, 1, session=session, complete=True, rows=1)
        audit.log(QUERY + ';', 'ORA', 0, 30)
        audit.log(QUERY + ';', 'SEL', 9638, 30, complete=True, rows=1)
        audit.log(AUDIT.END + ';', 'SEL', 9900, 31, session='0x299', complete=True, rows=1)
        observed = AUDIT.Snapshot('fixture-stream', audit.text.replace('appname: ip:', 'appname:disql ip:'))
        report = AUDIT.verify_window(start, observed, READER, 1)
        self.assertEqual((report['source_selects'], report['completed_selects']), (1, 1))

    def test_native_directory_query_can_follow_an_empty_header(self):
        audit = AuditFixture()
        start = audit.snapshot()
        audit.read(tables=(SOURCE_PATH,))
        after = audit.close()
        observed = AUDIT.Snapshot(after.generation, after.text.replace('[SEL] SELECT o.OBJECT_ID\n', '[SEL] \n\tSELECT o.OBJECT_ID\n'))
        self.assertEqual(AUDIT.verify_window(start, observed, READER, 1, (SOURCE_PATH,))['source_selects'], 1)
        unknown = AUDIT.Snapshot(after.generation, observed.text.replace('SELECT o.OBJECT_ID', 'SELECT X'))
        with self.assertRaisesRegex(ValueError, 'unrecognized multiline'):
            AUDIT.verify_window(start, unknown, READER, 1, (SOURCE_PATH,))

    def test_exact_version_probe_is_distinct_from_business_reads(self):
        audit = AuditFixture()
        start = audit.snapshot()
        audit.read(tables=(SOURCE_PATH,), business=False)
        audit.close()
        audit.log(AUDIT.HEALTH, 'ORA', 0, 1, session='0x432')
        audit.log(AUDIT.HEALTH, 'SEL', 0, 1, session='0x432', complete=True, rows=1)
        report = AUDIT.verify_window(start, audit.snapshot(), READER, 0, (SOURCE_PATH,))
        self.assertEqual(report['source_selects'], 0)
        self.assertEqual(len(report['native_health_ids']), 1)
        wrong = AUDIT.Snapshot('fixture-stream', audit.text.replace('V$INSTANCE', 'ADDP_BUSINESS.OTHER'))
        with self.assertRaisesRegex(ValueError, 'activity after closing'):
            AUDIT.verify_window(start, wrong, READER, 0, (SOURCE_PATH,))

    def test_native_arrival_and_completion_are_counted_separately(self):
        audit = AuditFixture()
        start = audit.snapshot()
        audit.read(tables=(SOURCE_PATH,))
        audit.log(QUERY, 'ORA', 9810, 1, reader='UNRELATED')
        report = AUDIT.verify_window(start, audit.close(), READER, 1, (SOURCE_PATH,))
        self.assertEqual((report['source_selects'], report['completed_selects']), (1, 1))
        self.assertEqual(report['native_select_ids'], ['0:0x121:9638:250005'])
        self.assertEqual(len(report['native_catalog_ids']), 2)
        self.assertEqual(set(report['native_table_locks']), {f'ADDP_BUSINESS.{SOURCE}'})

    def test_arrival_without_completion_cannot_prove_zero_read(self):
        audit = AuditFixture()
        start = audit.snapshot()
        audit.read(tables=(SOURCE_PATH, CONTROL_PATH), complete=False)
        with self.assertRaisesRegex(ValueError, 'arrived 1, completed 0'):
            AUDIT.verify_window(start, audit.close(), READER, 0, (SOURCE_PATH, CONTROL_PATH))

    def test_schema_is_part_of_every_table_lock_identity(self):
        audit = AuditFixture()
        outside = ('NODE_CONTROL', SOURCE)
        start = audit.snapshot()
        audit.read(tables=(SOURCE_PATH, outside), business=False)
        end = audit.close()
        self.assertEqual(set(AUDIT.verify_window(start, end, READER, 0, (SOURCE_PATH, outside))['native_table_locks']),
                         {f'ADDP_BUSINESS.{SOURCE}', f'NODE_CONTROL.{SOURCE}'})
        with self.assertRaisesRegex(ValueError, 'expected scope'):
            AUDIT.verify_window(start, end, READER, 0, (SOURCE_PATH, SOURCE_PATH))

    def test_invalid_windows_are_never_treated_as_zero(self):
        audit = AuditFixture()
        audit.read(tx=9636)
        audit.close()
        start = audit.snapshot()
        audit.read(tables=(SOURCE_PATH,), business=False)
        without_barrier = audit.snapshot()
        end = audit.close()
        for label, bad in {
            'missing': start,
            'missing barrier': without_barrier,
            'rotated': AUDIT.Snapshot('new-generation', end.text),
            'changed history': AUDIT.Snapshot(end.generation, end.text[1:]),
            'partially read record': AUDIT.Snapshot(end.generation, end.text[:-1]),
            'corrupt header': AUDIT.Snapshot(end.generation, start.text + 'broken record\n' + end.text[len(start.text):]),
            'truncated sql': AUDIT.Snapshot(end.generation, start.text + end.text[len(start.text):].replace(
                'EXEC_ID:', 'EXEC_I', 1)),
        }.items():
            with self.subTest(label=label), self.assertRaises(ValueError):
                AUDIT.verify_window(start, bad, READER, 0, (SOURCE_PATH,))

    def test_another_reader_transaction_makes_the_window_ambiguous(self):
        audit = AuditFixture()
        start = audit.snapshot()
        audit.read(tables=(SOURCE_PATH,), business=False)
        audit.read(tx=9640)
        with self.assertRaisesRegex(ValueError, 'isolated, closed'):
            AUDIT.verify_window(start, audit.close(), READER, 0, (SOURCE_PATH,))

    def test_completion_without_arrival_cannot_prove_a_valid_read(self):
        audit = AuditFixture()
        start = audit.snapshot()
        audit.log(QUERY, 'SEL', 9638, 30, complete=True, rows=1)
        with self.assertRaisesRegex(ValueError, 'no matching arrival'):
            AUDIT.verify_window(start, audit.close(), READER, 1)


class Endpoint:
    def __init__(self, handler):
        self.handler = handler

    def request(self, method, route, expected, body=None):
        status, payload = self.handler(method, route, body)
        if status not in expected:
            raise FLOW.API.SuiteError(f'{method} {route}: {status} outside {expected}')
        return FLOW.API.Response(status, payload)


class DamengFlowTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.directory = Path(temp.name)
        self.private = self.directory / 'private'
        self.private.mkdir(mode=0o700)
        self.journal = self.private / 'readonly-sql-grants.json'
        self.audit = AuditFixture()
        self.grants = {}
        self.submitted = []
        self.revoked = []
        self.scanned = False
        self.audit_leak = False
        self.uncertain_grant = False
        self.fail_revoke = False
        self.fail_poll = False
        self.duplicate_id = False
        self.targets = {
            name: FLOW.REGISTRATION.ExactRecordGrants.target(17, 'ADDP_BUSINESS', name, 'table', 'schema')
            for name in (SOURCE, CONTROL)
        }
        self.fingerprints = {
            name: hashlib.sha256(f'17:ADDP_BUSINESS.{name}'.encode()).hexdigest() for name in self.targets
        }

    def context(self, issuer):
        role = FLOW.REGISTRATION.SOURCE_INITIALIZER_ROLE if issuer else 'isolated_dm8_consumer'
        issuer_permissions = FLOW.REGISTRATION.SOURCE_INITIALIZER_PERMISSIONS | {'meta.scan_task.execute', 'meta.scan_task.read'}
        return dict(principal=dict(type='user', id='8' if issuer else '7'),
                    context=dict(type='tenant', tenant_id='2'), token=dict(type='first_party_access_token'),
                    authorization=dict(role_assignments=[dict(
                        role_key=role, permissions=sorted(issuer_permissions if issuer else FLOW.PERMISSIONS))]))

    def issue(self, method, route, body):
        if (method, route) == ('GET', '/api/v1/system/auth/context'):
            return 200, self.context(True)
        if (method, route) == ('POST', '/api/v1/meta/scan/run/manual'):
            self.assertEqual(body, dict(engine_id=17, scan_depth='deep', trigger_type='manual',
                                        force=True, targets=SCAN_TARGETS))
            return 201, {'execution_id': 'scan-1'}
        if (method, route) == ('GET', '/api/v1/meta/executions/scan-1'):
            self.scanned = True
            return 200, {'status': 'success'}
        if method == 'GET' and route.endswith('/authorization-facts'):
            self.assertTrue(self.scanned)
            fingerprint = route.split('/')[-2]
            name = next(name for name, value in self.fingerprints.items() if value == fingerprint)
            return 200, dict(schema_version='meta.data_item_authorization_facts/v1', engine_id='17',
                             item_fingerprint=fingerprint, item_type='table', full_name='ADDP_BUSINESS.'+name,
                             basis_state='complete', boundary=dict(layout='single', native_target=self.targets[name]),
                             boundary_hash='b'*64, observed_at='2026-11-30T06:00:00Z')
        if (method, route) == ('POST', '/api/v1/system/engines/17/access_grants'):
            request_id = body['request_id']
            intent = next(row for row in json.loads(self.journal.read_text()) if row['request_id'] == request_id)
            self.assertEqual((intent['action'], intent['target']), (body['action'], body['catalog_path']))
            name = body['catalog_path']['segments'][-1]['name']
            self.assertEqual(body['action'], 'read' if name == SOURCE else 'metadata_read')
            self.assertEqual(body['recipient_id'], '7')
            self.grants[request_id] = body
            if self.uncertain_grant and name == CONTROL:
                raise OSError('grant POST outcome unknown')
            return 201, dict(body, engine_id='17', boundary_hash='b'*64, operator_principal_id='8',
                             approval_mode='independent', expires_at=None, revocation=None)
        if method == 'POST' and route.endswith('/revoke'):
            request_id = route.split('/')[-2]
            self.revoked.append(request_id)
            if self.fail_revoke and len(self.revoked) == 1:
                return 500, {}
            self.grants.pop(request_id)
            return 200, {}
        self.fail(f'Unexpected issuer call {method} {route}')

    def consume(self, method, route, body):
        if (method, route) == ('GET', '/api/v1/system/auth/context'):
            return 200, self.context(False)
        if method == 'POST' and route.endswith(('/meta-query', '/current-source')):
            target, = body['targets']
            actions = {grant['action'] for grant in self.grants.values() if grant['catalog_path'] == target}
            if route.endswith('/meta-query'):
                return 200, dict(observed_at='2026-11-30T06:00:00Z', targets=[dict(target=target, visible=bool(actions))])
            return (200 if 'read' in actions else 403), {'observed_at': '2026-11-30T06:00:00Z'}
        if (method, route) == ('GET', '/api/v1/meta/engines/17/items?branch=ADDP_BUSINESS'):
            return 200, [dict(full_name='ADDP_BUSINESS.'+SOURCE, item_type='table', fingerprint=self.fingerprints[SOURCE])]
        if (method, route) == ('POST', '/api/v1/develop/executions'):
            query = body['content']['query']
            self.assertEqual(body['content']['target_locator'], SCAN_TARGETS[0])
            self.assertEqual(body['execution_config'], {'engine_id': 17})
            self.assertEqual(body['trigger_type'], 'manual')
            self.submitted.append(query)
            step = len(self.submitted)
            execution_id = f'dev-{1 if self.duplicate_id else step}'
            if step == 3:
                self.assertFalse(self.grants)
                self.assertEqual(query, self.submitted[0])
            else:
                self.assertEqual({grant['action'] for grant in self.grants.values()}, {'read', 'metadata_read'})
            self.assertEqual('JOIN' in query, step == 2)
            tables = (SOURCE_PATH, CONTROL_PATH) if step == 2 else (SOURCE_PATH,)
            self.audit.read(query, tx=9638+step, tables=tables, business=step == 1 or self.audit_leak,
                            complete=step == 1)
            return 200, {'execution_id': execution_id}
        if method == 'GET' and route.endswith('/result'):
            execution_id = route.split('/')[-2]
            if self.fail_poll:
                return 500, {}
            result = dict(execution_id=execution_id, rows_affected=0)
            if execution_id == 'dev-1':
                result.update(status='success', metadata=dict(
                    result=dict(summary=dict(preview_rows=[dict(fixture_code='DM8-001')]))))
            else:
                result.update(status='failed', error_details=dict(
                    code='develop.query.source_read_denied',
                    diagnostic=dict(stage='authorization', reason='permission_denied')))
            return 200, result
        self.fail(f'Unexpected consumer call {method} {route}')

    def run_flow(self, calibrate=None, close_audit=None):
        return FLOW.run_dameng_source_grants(Endpoint(self.consume), Endpoint(self.issue), 2, 17,
            self.private, self.directory, reader=READER, read_audit=self.audit.snapshot,
            calibrate=calibrate or self.audit.read, close_audit=close_audit or self.audit.close)

    def report(self, name):
        return json.loads((self.directory / f'dameng-{name}.json').read_text())

    def assert_clean(self):
        self.assertEqual(len(self.revoked), 2)
        self.assertFalse(self.grants)
        cleanup = self.report('grant-cleanup')
        self.assertEqual(len(cleanup['grants']), 2)
        self.assertEqual(cleanup['failed_requests'], [])
        self.assertTrue(cleanup['metadata_hidden'] and cleanup['read_denied'])

    def test_shared_prepare_consume_revoke_and_replay(self):
        result = self.run_flow()
        self.assertEqual(result, self.report('develop-source-reads'))
        self.assertEqual(result['principal_id'], '7')
        self.assertEqual(result['calibration']['source_selects'], 1)
        for index, (phase, expected) in enumerate((('authorized', 1), ('ungranted_join', 0), ('revoked', 0)), 1):
            check = result['checks'][phase]
            self.assertEqual(check['execution_id'], f'dev-{index}')
            self.assertEqual((check['source_selects'], check['completed_selects']), (expected, expected))
        self.assertEqual(self.journal.stat().st_mode & 0o777, 0o600)
        self.assert_clean()
        self.assertNotIn('dameng', FLOW.PROFILES)

    def test_failed_source_evidence_preserves_execution_id_and_performs_cleanup(self):
        self.audit_leak = True
        with self.assertRaisesRegex(FLOW.API.SuiteError, 'ungranted_join .*arrived 1, completed 0'):
            self.run_flow()
        self.assertEqual(len(self.submitted), 2)
        check = self.report('develop-source-reads')['checks']['ungranted_join']
        self.assertEqual(check['execution_id'], 'dev-2')
        self.assertTrue(check['source_audit_failed'])
        self.assert_clean()

    def test_unknown_grant_post_outcome_is_revoked_from_journal(self):
        self.uncertain_grant = True
        with self.assertRaisesRegex(OSError, 'grant POST outcome unknown'):
            self.run_flow()
        self.assertEqual(self.submitted, [])
        self.assert_clean()

    def test_failed_calibration_cleans_grants_without_submitting_sql(self):
        with self.assertRaisesRegex(ValueError, 'arrived 1, completed 0'):
            self.run_flow(calibrate=lambda sql: self.audit.read(sql, complete=False))
        self.assertEqual(self.submitted, [])
        self.assert_clean()

    def test_audit_rotation_after_calibration_is_rejected_and_grants_are_cleaned(self):
        def close(sql):
            snapshot = self.audit.close(sql)
            return AUDIT.Snapshot('rotated-stream', snapshot.text) if self.submitted else snapshot
        with self.assertRaisesRegex(FLOW.API.SuiteError, 'dev-1.*audit stream changed'):
            self.run_flow(close_audit=close)
        self.assertEqual(len(self.submitted), 1)
        self.assert_clean()

    def test_cleanup_attempts_both_grants_and_blocks_replay_on_failure(self):
        self.fail_revoke = True
        with self.assertRaisesRegex(FLOW.API.SuiteError, 'cleanup incomplete'):
            self.run_flow()
        self.assertEqual(len(self.submitted), 2)
        self.assertEqual(len(self.revoked), 2)
        self.assertEqual(self.report('grant-cleanup')['failed_requests'], self.revoked[:1])

    def test_polling_failure_preserves_submitted_id_and_performs_cleanup(self):
        self.fail_poll = True
        with self.assertRaisesRegex(FLOW.API.SuiteError, 'GET .* outside'):
            self.run_flow()
        self.assertEqual(self.report('develop-source-reads')['checks']['authorized'], {'execution_id': 'dev-1'})
        self.assert_clean()

    def test_reused_execution_id_fails_and_performs_cleanup(self):
        self.duplicate_id = True
        with self.assertRaisesRegex(FLOW.API.SuiteError, 'expected a new Develop execution ID'):
            self.run_flow()
        self.assertEqual(len(self.submitted), 2)
        self.assert_clean()
class DamengNodeFlowTest(unittest.TestCase):
    outside = ('NODE_CONTROL', SOURCE)
    schema_future = ('ADDP_BUSINESS', 'NODE_GRANT_FUTURE')
    root_future = ('NODE_FUTURE', 'NODE_GRANT_FUTURE')
    cases = (
        (SOURCE_PATH, None, 'DM8-001'),
        (schema_future, None, 'DM8-NODE-FUTURE'),
        (outside, None, None),
        (SOURCE_PATH, outside, None),
        (schema_future, None, None),
        (outside, None, 'DM8-OUTSIDE'),
        (root_future, None, 'DM8-ROOT-FUTURE'),
        (root_future, None, None),
    )

    def run_matrix(self, *, fail_at=None):
        audit = AuditFixture()
        current = [None]
        submitted = []
        tables = {SOURCE_PATH}
        requests = []
        expired = False
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            private = root / 'private'
            private.mkdir()

            def create_table(phase):
                table = {'outside': self.outside, 'namespace': self.schema_future, 'root': self.root_future}[phase]
                if phase != 'outside':
                    self.assertEqual(current[0]['node_recursive'], phase == 'root')
                self.assertNotIn(table, tables)
                tables.add(table)

            def issue(method, route, body):
                if route.endswith('/access_grants'):
                    requests.append(body['request_id'])
                    current[0] = body
                    journal = json.loads((private / 'readonly-sql-grants.json').read_text())
                    self.assertEqual(journal[0]['request_id'], body['request_id'])
                    return 201, dict(body, engine_id='17', operator_principal_id='8',
                                     approval_mode='independent', revocation=None)
                if route.endswith('/revoke'):
                    self.assertEqual(route.split('/')[-2], current[0]['request_id'])
                    current[0] = None
                    return (409, {'error_code': 'engine_access_grant_expired'}) if expired else (200, {})
                self.fail(f'unexpected grant call {method} {route}')

            def consume(method, route, body):
                if route.endswith(('/meta-query', '/current-source')):
                    self.assertTrue(expired or current[0] is None)
                    observed = (datetime.now(timezone.utc) + timedelta(minutes=5)).isoformat()
                    if route.endswith('/meta-query'):
                        return 200, dict(observed_at=observed, targets=[dict(target=body['targets'][0], visible=False)])
                    return 403, {}
                if route.endswith('/executions'):
                    step = len(submitted)
                    table, join, expected = self.cases[step]
                    self.assertIn(table, tables)
                    query = body['content']['query']
                    self.assertIn('FROM '+'.'.join(table)+' a', query)
                    self.assertEqual(body['content']['target_locator'], f'addp://engine/17/path/{"/".join(table)}?type=table')
                    if join:
                        self.assertIn('JOIN '+'.'.join(join)+' b', query)
                    if step in (4, 7):
                        self.assertEqual(query, submitted[1 if step == 4 else 6])
                    submitted.append(query)
                    audit.read(query, tx=9638 + step, tables=(table, join) if join else (table,),
                               business=expected is not None or step == fail_at, complete=expected is not None)
                    return 200, {'execution_id': f'dev-{step+1}'}
                if route.endswith('/result'):
                    step = len(submitted) - 1
                    expected = self.cases[step][2]
                    result = dict(execution_id=f'dev-{step+1}')
                    if expected is None:
                        return 200, dict(result, status='failed', error_details=dict(
                            code='develop.query.source_read_denied',
                            diagnostic=dict(stage='authorization', reason='permission_denied')))
                    return 200, dict(result, status='success', metadata=dict(
                        result=dict(summary=dict(preview_rows=[dict(optional_text=expected)]))))
                self.fail(f'unexpected consume call {method} {route}')

            def expire(seconds):
                nonlocal expired
                self.assertGreater(seconds, 0)
                self.assertEqual(current[0]['expiry_mode'], 'at_time')
                expired = True

            def scan(client, engine, deadline, *, scan_depth, targets):
                self.assertEqual(scan_depth, 'basic')
                self.assertEqual(len(targets), 1)
                self.assertTrue(any(targets[0].endswith(f'/path/{"/".join(table)}?type=table') for table in tables))
                return 'scan-ok'

            with patch.object(FLOW.API, 'validate_user_identity'), \
                    patch.object(FLOW.REGISTRATION, 'source_grant_participants', return_value=('8','7')), \
                    patch.object(FLOW.SUPPORT, 'wait_for_scan', side_effect=scan), \
                    patch.object(FLOW.time, 'sleep', side_effect=expire):
                def run():
                    return FLOW.run_dameng_node_grants(Endpoint(consume), Endpoint(issue), 2, 17, private, root,
                        reader=READER, read_audit=audit.snapshot, calibrate=audit.read,
                        close_audit=audit.close, create_table=create_table)
                if fail_at is None:
                    report = run()
                    self.assertEqual([x['source_selects'] for x in report['checks'].values()], [1,1,0,0,0,1,1,0])
                    self.assertEqual([x['completed_selects'] for x in report['checks'].values()], [1,1,0,0,0,1,1,0])
                    self.assertEqual(len({x['execution_id'] for x in report['checks'].values()}), 8)
                    cleanup = json.loads((root / 'dameng-root-grant-cleanup.json').read_text())
                    self.assertEqual(cleanup['expired_grants'][0]['request_id'], requests[-1])
                else:
                    with self.assertRaisesRegex(FLOW.API.SuiteError, r'DM8 audit for schema_outside_join \(dev-4\)'):
                        run()
                    self.assertEqual(len(submitted), 4)
                    cleanup = json.loads((root / 'dameng-node-failure-cleanup.json').read_text())
                    self.assertEqual(cleanup['grants'][0]['request_id'], requests[-1])
                self.assertIsNone(current[0])
                self.assertTrue(cleanup['metadata_hidden'] and cleanup['read_denied'])
                self.assertFalse((private / 'readonly-sql-grants.json').exists())

    def test_node_scope_matrix_uses_distinct_execution_ids(self):
        self.run_matrix()

    def test_unexpected_read_in_denied_join_cleans_active_grant(self):
        self.run_matrix(fail_at=3)
