import importlib
import io
import itertools
import json
import sqlite3
import tempfile
import unittest
import uuid
from copy import deepcopy
from datetime import datetime, timedelta, timezone
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import Mock, patch
from urllib.parse import parse_qs, urlsplit

ONLINE = importlib.import_module('scripts.test.pg-source-authorization-online')
REAL_BASIC_SCAN = ONLINE.basic_scan
REAL_BROWSER_OBSERVATION = ONLINE.BrowserObservation
REAL_WORKSPACE_OBSERVATION = ONLINE.WorkspaceObservation
REAL_DEPENDENCY_OUTAGE = ONLINE.DependencyOutage
REAL_MUTATE_SOURCE_CONTENT = ONLINE.mutate_source_content
REAL_BIND_AUDITS = ONLINE.bind_audit_requests
READ_CHECK = '/api/v1/system/engine-access/read-checks/manager-pg-preview'


class FixtureLifecycle(ONLINE.Lifecycle):
    """Domain simulator; the actual wire handoff has separate contract tests below."""
    def __init__(self, *args, **kwargs):
        super().__init__(*args, **kwargs)
        self.pg_runtime_principal = '99'
    def read_check(self, user, targets, expected, sources=None):
        if sources is not None:
            assert [source['native_target'] for source in sources] == targets
        return user.request('POST', READ_CHECK, expected, {'targets': targets})


class Server:
    def __init__(self, fault=None):
        self.grants, self.calls = {}, []
        self.expired_grants = set()
        self.expired, self.fault = False, fault
        self.memberships = {'department': '41', 'project_group': '51'}
        self.version, self.current_reader_token = 1, 'reader-private-token'
        self.meta_down = False
        self.catalog_down = False
        self.people = ('A', 'B')

    def context(self, kind):
        reader = kind.startswith('reader')
        permissions = ONLINE.READER_PERMISSIONS if reader or kind == 'outsider' else (
            ONLINE.CONFIRMER_PERMISSIONS if kind == 'business' else
            ONLINE.ORGANIZATION_PERMISSIONS if kind == 'coordinator' else ONLINE.OPERATOR_PERMISSIONS)
        if kind == 'business' and self.fault == 'function_permission_added':
            permissions = permissions | {'manager.data_item.read'}
        return {'principal': {'id': '33' if reader else '34' if kind == 'outsider' else '36' if kind == 'business' else '35', 'type': 'user'},
                'context': {'type': 'tenant', 'tenant_id': '3', 'tenant_membership_id': '71'},
                'token': {'type': 'first_party_access_token'},
                'authorization': {'authorization_version': str(self.version), 'role_assignments': [
                    {'role_key': 'online.reader', 'scope': {'type': 'tenant', 'tenant_id': '3'},
                     'permissions': sorted(permissions)}]},
                'organization': {'departments': [{'department_id': '41'}] if reader and 'department' in self.memberships else [],
                                 'project_groups': [{'project_group_id': '51'}] if reader and 'project_group' in self.memberships else []}}

    def inherited(self, row, principal='33'):
        kind = row['recipient_type']
        return (kind == 'user' and row['recipient_id'] == principal) or (kind != 'user' and principal == '33'
                and (kind in self.memberships or self.fault == 'inherit_after_exit'))

    def client(self, kind):
        server = self
        class Client:
            token = kind + '-private-token'
            base_url, timeout = 'http://127.0.0.1:8000', 10
            def request(self, method, url, expected, body=None, **kwargs):
                path, query = urlsplit(url).path, parse_qs(urlsplit(url).query)
                server.calls.append((kind, method, path, body))
                status, result = 200, {}
                if kind.startswith('reader') and self.token != server.current_reader_token and server.fault != 'stale_token_accepted':
                    status, result = 401, {'error': 'authentication required'}
                elif path == '/api/v1/system/auth/context':
                    result = server.context(kind)
                    if server.fault == 'changed_login_identity' and '-' in kind:
                        result['principal']['id'] = '999'
                    if server.fault == 'changed_login_permissions' and '-' in kind:
                        result['authorization']['role_assignments'][0]['permissions'].append('system.engine_access_grant.create')
                    if server.fault == 'same_authorization_version' and '-' in kind:
                        result['authorization']['authorization_version'] = '1'
                elif path == '/api/v1/system/login':
                    server.current_reader_token = f'reader-{server.version}-private-token'
                    result = {'next_action': 'session_issued', 'session': {'access_token': server.current_reader_token}}
                elif path.endswith('/authorization-facts'):
                    status, result = 503, {'error': 'dependency unavailable', 'error_code': 'authorization_facts_unavailable'}
                elif path.startswith('/api/v1/meta/items/'):
                    status, result = 404, {'error': 'not found'}
                    if server.fault == 'withdrawn_metadata_leaks':
                        status, result = 200, {'id': 10, 'full_name': 'public.metric_people'}
                elif path == READ_CHECK:
                    assert method == 'POST' and kind == 'reader' and body == {'targets': [ONLINE.table_path(2, 'metric_people')]}
                    result = {'observed_at': '2026-10-22T00:00:00Z'}
                elif '/memberships' in path:
                    membership_kind = 'department' if '/departments/' in path else 'project_group'
                    row = {'id': '81' if membership_kind == 'department' else '91', 'version': 1,
                           'principal_id': '33', 'tenant_membership_id': '71', 'status': 'active'}
                    if method == 'GET':
                        rows = [row] if membership_kind in server.memberships else []
                        result = {'data': rows, 'total': len(rows)}
                    else:
                        assert kind == 'coordinator' and body['version'] == 1
                        server.memberships.pop(membership_kind)
                        server.version += 1
                        server.current_reader_token = None
                        if server.fault == 'exit_revokes_organization':
                            for grant in server.grants.values():
                                if grant['recipient_type'] == membership_kind:
                                    grant['revocation'] = {'reason': 'wrong member exit'}
                        result = dict(row, status='ended', version=2, ended_at='2026-10-16T04:00:00Z')
                        if server.fault == 'wrong_membership_closed':
                            result['principal_id'] = '999'
                elif server.catalog_down and server.fault == 'catalog_blocks_rule_writes' and method == 'POST':
                    status, result = 503, {'error': 'wrong rule dependency'}
                elif path.endswith('/access_grants') and method == 'POST':
                    if body['request_id'] in server.grants:
                        result, status = dict(server.grants[body['request_id']]), 201
                        if server.fault == 'direct_replay_renews':
                            server.grants[body['request_id']]['granted_at'] = '2026-10-16T02:00:00Z'
                        if server.fault == 'direct_replay_restores_revoked':
                            server.grants[body['request_id']]['revocation'] = None
                    elif any(row['revocation'] is None and key not in server.expired_grants
                           and (row['recipient_type'], row['recipient_id']) == (body['recipient_type'], body['recipient_id'])
                           and row['action'] == body['action']
                           for key, row in server.grants.items()):
                        status, result = 409, {'error_code': 'engine_access_grant_relation_exists'}
                    else:
                        result = dict(body, engine_id='2', boundary_hash=body['expected_boundary_hash'], revocation=None,
                                      approval_mode='independent', granted_at='2026-10-16T01:00:00Z')
                        server.grants[body['request_id']] = result
                        server.expired = False
                        status = 201
                elif '/access_grants/' in path and path.endswith('/revoke'):
                    server.grants[path.split('/')[-2]]['revocation'] = {'reason': body['reason']}
                    if server.fault == 'withdrawal_overreach' and any(row['recipient_type'] != 'user' for row in server.grants.values()):
                        for row in server.grants.values():
                            row['revocation'] = {'reason': body['reason']}
                elif path.endswith('/history') or path.endswith('/access_grants'):
                    state = query.get('state', [''])[0]
                    if state == 'expired' and server.fault != 'never_expire':
                        server.expired = True
                        server.expired_grants.update(key for key, row in server.grants.items() if row['revocation'] is None)
                    history = path.endswith('/history')
                    recipient = (query['recipient_type'][0], query['recipient_id'][0])
                    account = recipient == ('user', '33') and not history
                    rows = []
                    for key, row in server.grants.items():
                        revoked = row['revocation'] is not None
                        current = 'revoked' if revoked else 'expired' if key in server.expired_grants else 'active'
                        matches = (row.get('recipient_type', 'user'), row.get('recipient_id', '33')) == recipient
                        if server.fault == 'history_expands_organizations' and history and recipient == ('user', '33'):
                            matches = True
                        state_matches = (not state or current == state) if history else current == 'active'
                        if row['catalog_path'] == json.loads(query['catalog_path'][0]) and state_matches and (matches or (account and server.inherited(row))):
                            rows.append(dict(row))
                    if account:
                        sources = [{key: row[key] for key in ('recipient_type', 'recipient_id', 'request_id', 'expiry_mode', 'expires_at')}
                                   | {'grant_count': 1} for row in rows]
                        if server.fault == 'wrong_source_anchor' and any(row['recipient_type'] == 'project_group' for row in sources):
                            sources[-1]['request_id'] = 'wrong'
                        rows = []
                        if sources:
                            reason = 'grant'
                            target = json.loads(query['catalog_path'][0])
                            rows = [{'catalog_path': target, 'item_fingerprint': 'a' * 64, 'recipient_type': 'user',
                                     'recipient_id': '33', 'grant_count': len(sources), 'inspection': {
                                         'account_id': '33', 'catalog_path': target, 'item_fingerprint': 'a' * 64,
                                         'observed_at': '2026-10-16T03:00:00Z', 'rule_covered': reason == 'grant',
                                         'reason': reason, 'sources': sources}}]
                    result = {'data': rows, 'total': len(rows)}
                    if kind == 'operator' and recipient == ('user', '36') and server.fault == 'function_grant_missing':
                        result = {'data': [], 'total': 0}
                        server.fault = None
                    if recipient == ('user', '36') and server.fault == 'function_wrong_binding' and rows:
                        rows[0]['item_fingerprint'] = 'wrong-dataitem'
                elif path == '/api/v1/manager/engines':
                    result = {'data': []}
                elif path == '/api/v1/manager/preview':
                    target = query['locator'][0]
                    matching = [row for key, row in server.grants.items()
                                if row['revocation'] is None and key not in server.expired_grants and row['action'] == 'read'
                                and row['catalog_path']['segments'][-1]['name'] + '?' in target]
                    active = any(server.inherited(row, '33' if kind.startswith('reader') else '36' if kind == 'business' else '34') for row in matching)
                    allowed = (kind.startswith('reader') or kind == 'outsider') and active
                    if server.fault == 'nonmember_granted' and kind == 'outsider' and matching:
                        allowed = True
                    if server.fault == 'expired_ignored' and server.expired:
                        allowed = True
                    if server.fault == 'adjacent_granted' and 'metric_events?' in target and any(
                            row['revocation'] is None for row in server.grants.values()):
                        allowed = True
                    status = 200 if allowed else 403
                    result = {'preview_type': 'table', 'data': {'columns': ['person_id'], 'rows': [
                        {'person_id': value} for value in server.people], 'total': len(server.people),
                        'has_more': False}} if allowed else {'error': 'denied'}
                    if allowed and server.fault == 'stale_content' and len(server.people) == 3:
                        result['data'] = {'columns': ['person_id'], 'rows': [{'person_id': 'A'}, {'person_id': 'B'}],
                                          'total': 2, 'has_more': False}
                    if allowed and 'metric_events?' in target:
                        result['data'] = {'columns': ['event_id', 'event_date'],
                            'rows': [{'event_id': value, 'event_date': '2026-01-01'} for value in ('e1', 'e2', 'e3', 'old')],
                            'total': 4, 'has_more': False}
                    if server.fault == 'wrong_rows' and allowed:
                        result['data']['rows'][1]['person_id'] = 'wrong'
                    if server.fault == 'leaked_denial' and not allowed:
                        result['data'] = {'rows': []}
                    if server.meta_down:
                        status, result = 503, {'error': 'dependency unavailable', 'error_code': 'authorization_service_unavailable'}
                        if server.fault == 'outage_fallback':
                            status, result = 200, {'data': {'rows': []}}
                        elif server.fault == 'outage_masquerades_as_missing':
                            status = 404
                        elif server.fault == 'outage_leaks':
                            result['data'] = {'rows': []}
                    if server.catalog_down and server.fault == 'catalog_blocks_existing_read':
                        status, result = 503, {'error': 'wrong read dependency'}
                    if kind == 'business':
                        status, result = 403, {'error': 'forbidden', 'error_code': 'permission_denied'}
                        if active and server.fault == 'function_grant_bypasses_guard':
                            status, result = 200, {'data': {'rows': []}}
                        if server.fault == 'function_wrong_denial':
                            result['error_code'] = 'source_access_denied'
                        if server.fault == 'function_denial_leaks':
                            result['data'] = {'rows': []}
                        if active and server.fault == 'function_denial_revokes_grant':
                            for row in matching:
                                row['revocation'] = {'reason': 'wrong functional denial side effect'}
                else:
                    raise AssertionError('unexpected request ' + path)
                if status not in expected:
                    raise ONLINE.SuiteError('unexpected test HTTP status')
                return SimpleNamespace(status=status, payload=result)
        return Client()


class AuditLatencyObservationTest(unittest.TestCase):
    def test_audit_binding_requires_exact_unique_request_windows(self):
        stamp = '2026-10-22T01:19:16.956+00:00'
        nanos = int(datetime.fromisoformat(stamp).timestamp() * 1000000000)
        request = {'started_unix_ns': nanos - 1000000, 'finished_unix_ns': nanos + 2000000}
        audit = {'id': 41, 'request_id': '0730c2c4-e230-42df-a63c-a88673af29f0',
                 'created_at': stamp, 'pre_audit_ms': 11}
        rows = [dict(request)]
        REAL_BIND_AUDITS(rows, [audit])
        self.assertEqual((rows[0]['audit_id'], rows[0]['pre_audit_ms']), (41, 11))
        for requests, audits in [([request], []), ([request, request], [audit, audit]),
                                  ([dict(request, started_unix_ns=nanos + 1000000000)], [audit]),
                                  ([request], [dict(audit, request_id='private diagnostic')])]:
            with self.subTest(audits=audits), self.assertRaises(ONLINE.SuiteError):
                REAL_BIND_AUDITS(requests, audits)

    def test_query_is_bounded_and_accepts_split_json_without_stderr(self):
        observer = ONLINE.AuditLatencyObservation({}, '33')
        observer.process = SimpleNamespace(stdin=io.BytesIO(), stdout=Mock())
        observer.process.stdout.fileno.return_value = 19
        with patch.object(ONLINE.select, 'select', return_value=([19], [], [])), \
             patch.object(ONLINE.os, 'read', side_effect=[b'{"safe":', b'true}\n']):
            self.assertEqual(observer.query('SELECT 1;'), {'safe': True})
        self.assertEqual(observer.process.stdin.getvalue(), b'SELECT 1;\n')
        for chunks, ready in [([b''], [19]), ([b'x' * (512 * 1024 + 1)], [19]), ([], [])]:
            observer.buffer = b''
            with self.subTest(ready=ready), patch.object(ONLINE.select, 'select', return_value=(ready, [], [])), \
                 patch.object(ONLINE.os, 'read', side_effect=chunks), self.assertRaises(ONLINE.SuiteError):
                observer.query('SELECT 1;')

    def test_personal_deployment_is_rejected_before_any_docker_call(self):
        with patch.dict(ONLINE.os.environ, {'GITHUB_ACTIONS': 'false'}), \
             patch.object(ONLINE.subprocess, 'run') as run, patch.object(ONLINE.subprocess, 'Popen') as popen:
            with self.assertRaises(ONLINE.SuiteError):
                with ONLINE.AuditLatencyObservation({}, '33'):
                    self.fail('personal deployment was admitted')
            run.assert_not_called()
            popen.assert_not_called()
        for principal in ('0', '33; SELECT 1', '-1'):
            with self.subTest(principal=principal), self.assertRaises(ONLINE.SuiteError):
                ONLINE.AuditLatencyObservation({}, principal)

    def test_sampler_failure_is_not_zero_wait_success(self):
        evidence = {}
        observer = ONLINE.AuditLatencyObservation(evidence, '33')
        observer.process = Mock()
        observer.stop = Mock()
        observer.stop.wait.return_value = False
        with patch.object(observer, 'sample', side_effect=ONLINE.SuiteError('private diagnostic')):
            observer.collect()
        self.assertEqual(observer.failure, 'audit_observation_failed')
        with self.assertRaises(ONLINE.SuiteError):
            observer.healthy()
        self.assertEqual(evidence['result'], 'failed')
        self.assertNotIn('private', json.dumps(evidence))

    def test_linux_disk_counters_preserve_raw_units_and_skip_loop_devices(self):
        documents = {'/proc/diskstats': '7 0 loop0 ' + ' '.join(['0'] * 17) + '\n'
                     + '259 1 nvme0n1p1 ' + ' '.join(map(str, range(17))),
                     '/proc/pressure/io': 'some avg10=0.00 total=3', '/proc/stat': 'cpu 1 2 3 4 5 6 7 8\ncpu0 1',
                     '/proc/pressure/cpu': 'some avg10=1.00 total=7', '/proc/loadavg': '1.00 1.20 0.30 4/50 100'}
        with patch.object(Path, 'read_text', autospec=True, side_effect=lambda path: documents[str(path)]):
            sample = ONLINE.disk_observation()
        self.assertEqual(list(sample['disks']), ['259:1'])
        self.assertEqual(sample['disks']['259:1']['counters'], list(range(17)))
        self.assertEqual(sample['cpu_pressure'], documents['/proc/pressure/cpu'])
        self.assertEqual(sample['load_average'], documents['/proc/loadavg'])

    def test_load_cpu_uses_pid_start_identity_and_stat_ticks(self):
        fields = ['S', '12'] + ['0'] * 18
        fields[11], fields[12], fields[19] = '55', '13', '9001'
        with patch.object(Path, 'read_text', return_value='40 (process ) test) ' + ' '.join(fields)):
            process = ONLINE.process_cpu(40)
        self.assertEqual(process, {'pid': 40, 'parent_pid': 12, 'user_ticks': 55,
                                   'system_ticks': 13, 'start_ticks': 9001})
        observer = ONLINE.LoadCPUObservation.__new__(ONLINE.LoadCPUObservation)
        observer.processes, observer.postgres = {'system': process, 'system_capture': None}, None
        with patch.object(ONLINE, 'process_cpu', return_value={**process, 'user_ticks': 65}):
            self.assertEqual(observer.sample()['processes']['system']['user_ticks'], 65)
        with patch.object(ONLINE, 'process_cpu', return_value={**process, 'start_ticks': 9002}):
            self.assertEqual(observer.sample()['processes'], {'system': None, 'system_capture': None})

    def test_system_tail_requires_exact_audit_id_and_main_post(self):
        request = 'a' * 36
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            instance = root / 'instance'
            instance.mkdir()
            path = instance / '1.jsonl'
            message = {'request_id': request, 'msg': 'http.request.completed', 'method': 'GET',
                       'route': ONLINE.READ_CHECK, 'private': 'must not be projected'}
            entry = {'module_name': 'system', 'role': 'backend', 'request_id': request,
                     'message': json.dumps(message)}
            path.write_text(json.dumps(entry) + '\n')
            audits = [{'request_id': request}]
            self.assertEqual(ONLINE.collect_system_load_tail(root, audits, wait_seconds=0),
                             {'result': 'incomplete', 'expected': 1, 'matched': 0, 'reason': 'deadline'})
            entry['message'] = json.dumps({**message, 'method': 'POST'})
            def publish_tail(_):
                with path.open('a') as stream:
                    stream.write(json.dumps(entry) + '\n')
            with patch.object(ONLINE.time, 'sleep', side_effect=publish_tail):
                self.assertEqual(ONLINE.collect_system_load_tail(root, audits),
                                 {'result': 'matched', 'expected': 1, 'matched': 1, 'reason': 'all_load_audit_ids'})

    def test_system_tail_matches_only_safe_unique_rule_timings(self):
        request = 'a' * 36
        timing = {'backend_pid': 23, 'started_unix_ns': '1793948995000000001',
                  'finished_unix_ns': '1793948995000000002'}
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / 'instance').mkdir()
            def record(message):
                return json.dumps({'module_name': 'system', 'role': 'backend', 'request_id': request,
                                   'message': json.dumps({'request_id': request, **message})}) + '\n'
            message = {'msg': 'http.request.completed', 'method': 'POST', 'route': ONLINE.READ_CHECK}
            identity = {phase: {key: index for index, key in enumerate(ONLINE.AUTH_CONTEXT_STAGES, 1)}
                        for phase in ONLINE.AUTH_CONTEXT_PHASES}
            for timings in identity.values():
                timings.update(session_snapshot=8000, session_snapshot_query_wall=6000,
                               session_snapshot_server_to_row=4000, session_snapshot_before_query=500,
                               session_snapshot_to_first_row=4500, session_snapshot_after_first_row=1000)
            diagnostics = {'source_rule_query': {**timing, 'private': 'ignore'}, 'auth_context_ns': identity}
            self.assertEqual(ONLINE.AUTH_CONTEXT_PHASES, ('route', 'rule_snapshot'))
            http = record({**message, 'diagnostics': diagnostics})
            path = root / 'instance' / '1.jsonl'
            path.write_text(http)
            collected = {}
            result = ONLINE.collect_system_load_tail(root, [{'request_id': request}],
                                                     rule_timings=collected, wait_seconds=0)
            self.assertEqual(result['result'], 'matched')
            self.assertEqual(collected, {request: {**{key: int(value) for key, value in timing.items()},
                                                  'auth_context_ns': identity}})
            for invalid in (http + http, record(message),
                            record({**message, 'diagnostics': {**diagnostics, 'auth_context_ns': {
                                **identity, 'pre_meta': identity['route']}}}),
                            record({**message, 'diagnostics': {**diagnostics, 'auth_context_ns': {
                                'route': identity['route']}}}),
                            record({**message, 'diagnostics': {**diagnostics, 'auth_context_ns': {}}}),
                            record({**message, 'diagnostics': {**diagnostics, 'auth_context_ns': {
                                **identity, 'rule_snapshot': {**identity['rule_snapshot'],
                                                               'session_snapshot': '[REDACTED]'}}}}),
                            record({**message, 'diagnostics': {**diagnostics,
                                                              'source_rule_query': {**timing, 'backend_pid': True}}})):
                path.write_text(invalid)
                self.assertEqual(ONLINE.collect_system_load_tail(root, [{'request_id': request}],
                                 rule_timings={}, wait_seconds=0)['result'], 'incomplete')
            for invalid_timing in ({'session_snapshot_server_to_row': None},
                                   {'session_snapshot_server_to_row': 7000},
                                   {'session_snapshot_query_wall': 9000},
                                   {'session_snapshot_after_first_row': 999},
                                   {'session_snapshot_before_query': -1},
                                   {'session_snapshot_to_first_row': None}):
                invalid_identity = {**identity, 'rule_snapshot': {**identity['rule_snapshot'], **invalid_timing}}
                path.write_text(record({**message, 'diagnostics': {**diagnostics, 'auth_context_ns': invalid_identity}}))
                self.assertEqual(ONLINE.collect_system_load_tail(root, [{'request_id': request}],
                                 rule_timings={}, wait_seconds=0)['result'], 'incomplete')

    def test_rule_waits_bind_only_same_pid_active_rule_and_query_window(self):
        epoch = 1_700_000_000
        start = epoch * 1_000_000_000
        timing = {'backend_pid': 23, 'started_unix_ns': start, 'finished_unix_ns': start + 2_000_000_000}
        stamp = lambda offset: datetime.fromtimestamp(epoch + offset, timezone.utc).isoformat()
        row = {'pid': 23, 'query_start': stamp(.1), 'state': 'active',
               'query_class': 'source_rules', 'wait_event_type': 'LWLock'}
        def snapshot(offset, activity):
            return json.dumps({'db': {'at': stamp(offset), 'activity': activity}})
        same_pid_later = {**timing, 'started_unix_ns': start + 3_000_000_000,
                         'finished_unix_ns': start + 5_000_000_000}
        requests = ONLINE.bind_source_rule_waits({'one': timing, 'later': same_pid_later}, [
            snapshot(1, [row, {**row, 'pid': 24}, {**row, 'query_class': 'auth_context'},
                         {**row, 'state': 'idle'}, {**row, 'query_start': stamp(-1)}]),
            snapshot(1.5, [{**row, 'wait_event_type': None}]),
            snapshot(4, [row]),
        ])
        self.assertEqual([(r['request_id'], r['active_samples'], r['wait_samples']) for r in requests],
                         [('one', 2, {'LWLock': 1}), ('later', 0, {})])

    def test_read_only_session_ownership_settings_and_cleanup(self):
        class Process:
            def __init__(self):
                self.stdin, self.stdout = io.BytesIO(), io.BytesIO()
                self.returncode = None
            def poll(self):
                return self.returncode
            def wait(self, timeout):
                self.input = self.stdin.getvalue()
                self.returncode = 0
                return 0
            def kill(self):
                raise AssertionError('clean observer must not require kill')
        container = {'Id': 'a' * 64, 'Config': {'Labels': {
            'com.docker.compose.project': 'addp-infra', 'com.docker.compose.service': 'postgres',
            'com.docker.compose.project.working_dir': str(Path(ONLINE.__file__).resolve().parents[2])},
            'Env': ['POSTGRES_DB=addp_online', 'POSTGRES_USER=addp', 'POSTGRES_PASSWORD=private-password']},
            'State': {'Running': True}, 'Mounts': [{'Destination': '/var/lib/postgresql/data',
                'Type': 'volume', 'Name': 'addp-infra_postgres_data', 'Source': '/var/lib/docker/volumes/addp-infra_postgres_data/_data'}]}
        settings = {'database': 'addp_online', 'pid': 44, 'read_only': 'on', 'track_io_timing': 'on', 'track_wal_io_timing': 'on'}
        with tempfile.TemporaryDirectory() as directory:
            env = {'GITHUB_ACTIONS': 'true', 'RUNNER_OS': 'Linux', 'ADDP_ONLINE_TEST': '1',
                'ADDP_ONLINE_HOSTED': '1', 'ADDP_ONLINE_HOST': '1', 'POSTGRES_DB': 'addp_online',
                'ADDP_ONLINE_ARTIFACT_DIR': directory, 'POSTGRES_USER': 'addp', 'POSTGRES_PASSWORD': 'private-password'}
            for fault in ('none', 'owner', 'working_directory', 'database', 'read_only', 'timing', 'init_query', 'final_query'):
                with self.subTest(fault=fault):
                    evidence, process = {}, Process()
                    current = json.loads(json.dumps(container))
                    if fault == 'owner':
                        current['Config']['Labels']['com.docker.compose.project'] = 'personal'
                    if fault == 'working_directory':
                        current['Config']['Labels']['com.docker.compose.project.working_dir'] = '/personal'
                    if fault == 'database':
                        current['Config']['Env'][0] = 'POSTGRES_DB=personal'
                    current_settings = dict(settings)
                    if fault == 'read_only':
                        current_settings['read_only'] = 'off'
                    if fault == 'timing':
                        current_settings['track_wal_io_timing'] = 'off'
                    replies = [current_settings, {'connections': 1, 'activity': []}, {'connections': 1, 'activity': []}, []]
                    if fault == 'init_query':
                        replies[0] = ONLINE.SuiteError('private-password')
                    if fault == 'final_query':
                        replies[-1] = ONLINE.SuiteError('private-password')
                    thread = Mock()
                    thread.is_alive.return_value = False
                    with patch.dict(ONLINE.os.environ, env), patch.object(ONLINE.sys, 'platform', 'linux'), \
                         patch.object(Path, 'exists', return_value=False), \
                         patch.object(Path, 'read_text', return_value='1 0 259:1 / / rw - ext4 /dev/nvme0n1p1 rw'), \
                         patch.object(ONLINE.subprocess, 'run', return_value=SimpleNamespace(stdout=json.dumps(current))), \
                         patch.object(ONLINE.subprocess, 'Popen', return_value=process) as popen, \
                         patch.object(ONLINE.AuditLatencyObservation, 'query', side_effect=replies) as query, \
                         patch.object(ONLINE, 'disk_observation', return_value={'disks': {}}), \
                         patch.object(ONLINE.threading, 'Thread', return_value=thread):
                        def run():
                            with ONLINE.AuditLatencyObservation(evidence, '33') as observer:
                                observer.healthy()
                        if fault == 'none':
                            run()
                            self.assertEqual(evidence['result'], 'passed')
                            self.assertEqual(evidence['samples'], 2)
                            self.assertTrue(evidence['connection_closed'])
                            self.assertEqual(evidence['volume_host_device'], '259:1')
                            self.assertEqual(process.input, b'\\q\n')
                            command = popen.call_args.args[0]
                            self.assertIn('a' * 64, command)
                            self.assertNotIn('private-password', ' '.join(command))
                            self.assertIn('default_transaction_read_only=on', popen.call_args.kwargs['env']['PGOPTIONS'])
                            self.assertIn('statement_timeout=2000', popen.call_args.kwargs['env']['PGOPTIONS'])
                            self.assertTrue(all(call.args[0].startswith('SELECT') for call in query.call_args_list))
                        else:
                            with self.assertRaises(ONLINE.SuiteError):
                                run()
                            self.assertEqual(evidence['result'], 'failed')
                        if fault not in ('owner', 'working_directory', 'database'):
                            self.assertEqual(process.returncode, 0)
                        else:
                            popen.assert_not_called()
                    Path(directory, 'pg-audit-waits.jsonl').unlink(missing_ok=True)
                    self.assertNotIn('private', json.dumps(evidence))

    def test_sample_count_byte_and_activity_caps_fail_closed(self):
        for fault in ('samples', 'bytes', 'connections', 'missing_activity'):
            with self.subTest(fault=fault):
                observer = ONLINE.AuditLatencyObservation({}, '33')
                observer.stream = io.StringIO()
                if fault == 'samples':
                    observer.samples = 2000
                if fault == 'bytes':
                    observer.bytes = 32 * 1024 * 1024
                result = {'connections': 258 if fault == 'connections' else 1,
                          'activity': None if fault == 'missing_activity' else []}
                with patch.object(observer, 'query', return_value=result), \
                     patch.object(ONLINE, 'disk_observation', return_value={}), self.assertRaises(ONLINE.SuiteError):
                    observer.sample()
                self.assertEqual(observer.stream.getvalue(), '')

    def test_close_failure_cannot_publish_a_pass(self):
        evidence = {}
        observer = ONLINE.AuditLatencyObservation(evidence, '33')
        observer.thread = Mock()
        observer.thread.is_alive.return_value = False
        with patch.object(observer, 'sample'), patch.object(observer, 'query', return_value=[]), \
             patch.object(observer, 'close', side_effect=ONLINE.SuiteError('cleanup failed')):
            with self.assertRaises(ONLINE.SuiteError):
                observer.__exit__(None, None, None)
        self.assertEqual(evidence['result'], 'failed')
        self.assertFalse(evidence['connection_closed'])


class PGPreviewPaginationTest(unittest.TestCase):
    def test_authorized_preview_requires_exact_rows_and_complete_pagination(self):
        data = {'columns': ['person_id'], 'rows': [{'person_id': 'B'}, {'person_id': 'A'}]}
        response = SimpleNamespace(payload={'preview_type': 'table'})
        reader = Mock()
        reader.request.return_value = response
        for fields in ({'total': 2, 'has_more': False}, {'total': None, 'has_more': False}):
            with self.subTest(fields=fields):
                response.payload['data'] = {**data, **fields}
                ONLINE.preview(reader, 'test', True, 2)
        for fields in ({'total': None, 'has_more': True}, {'total': None}, {'has_more': False},
                       {'total': 3, 'has_more': False}, {'total': 2.0, 'has_more': False},
                       {'total': None, 'has_more': False, 'rows': [{'person_id': 'A'}]}):
            with self.subTest(fields=fields):
                response.payload['data'] = {**data, **fields}
                with self.assertRaises(ONLINE.SuiteError):
                    ONLINE.preview(reader, 'test', True, 2)


class PGAuthorizationOnlineTest(unittest.TestCase):
    def setUp(self):
        self.facts = {'item_fingerprint': 'a' * 64, 'boundary_hash': 'b' * 64,
                      'basis_state': 'complete', 'boundary': {'layout': 'single', 'native_target': ONLINE.table_path(2, 'metric_people')}}
        self.scans = patch.object(ONLINE, 'basic_scan', side_effect=[
            'initial-basic', 'exact-basic', 'content-grant-basic', 'content-reset-basic',
            'content-revoked-basic', 'content-restored-basic']).start()
        self.addCleanup(patch.stopall)
        observation = patch.object(ONLINE, 'AuditLatencyObservation').start()
        def open_observation(evidence, principal):
            evidence.update(result='passed', connection_closed=True, audit_rows=[])
            return observation.return_value
        observation.side_effect = open_observation
        patch.object(ONLINE, 'bind_audit_requests').start()
        patch.object(ONLINE, 'item', side_effect=lambda reader, engine, name: {
            'id': 10 if name == 'metric_people' else 11, 'fingerprint': 'a' * 64}).start()
        patch.object(ONLINE.REGISTRATION, 'read_exact_record_authorization_facts', return_value=self.facts).start()
        patch.object(ONLINE.time, 'sleep').start()
        def mutate(action):
            self.server.people = ('A', 'B2', 'C') if action == 'content-change' else ('A', 'B')
            if self.server.fault == 'content_restores_withdrawn' and action == 'content-change':
                for row in self.server.grants.values():
                    row['revocation'] = None
        self.content = patch.object(ONLINE, 'mutate_source_content', side_effect=mutate).start()
        self.browser = patch.object(ONLINE, 'BrowserObservation').start().return_value.__enter__.return_value
        self.browser.finish.return_value = {'result': 'passed'}
        self.outage = patch.object(ONLINE, 'DependencyOutage').start().return_value
        self.outage.before, self.outage.after = {}, {}
        def down():
            self.server.meta_down = True
            return self.outage
        def restored(*_):
            self.server.meta_down = False
            if self.server.fault == 'recovery_loses_grant':
                for row in self.server.grants.values():
                    row['revocation'] = {'reason': 'incorrect recovery side effect'}
        self.outage.__enter__.side_effect = down
        self.outage.__exit__.side_effect = restored
        patch.object(ONLINE.API, 'GatewayClient', side_effect=lambda base, token, timeout:
                     self.server.client(token.removesuffix('-private-token'))).start()

    def lifecycle(self, fault=None):
        server = Server(fault)
        self.server = server
        lifecycle = FixtureLifecycle(server.client('operator'), server.client('reader'), 3, 2, '33',
                                     {'department': '41', 'project_group': '51'}, server.client('outsider'),
                                     server.client('coordinator'), server.client('login'), 'external-online-consumer', 'private-password')
        return server, lifecycle

    def test_cpu_profile_skips_serial_benchmark_and_keeps_authorization_lifecycle(self):
        server, lifecycle = self.lifecycle()
        report = {}
        lifecycle.run(report, load_profile=ONLINE.CPU_LOAD_PROFILE)
        lifecycle.cleanup()
        self.assertNotIn('authorization_latency', report)
        self.assertFalse(any(call[2] == READ_CHECK for call in server.calls))
        self.assertEqual(len(report['checks']), 26)
        self.assertTrue(report['same_credential_through_grant_expiry'])
        self.assertIn(lifecycle.expiry_grant, server.expired_grants)

    def test_full_flow_keeps_one_table_same_credential_and_natural_expiry(self):
        server, lifecycle = self.lifecycle()
        report = {}
        lifecycle.run(report)
        lifecycle.cleanup()
        self.assertEqual(len(report['checks']), 26)
        self.assertEqual(len(server.grants), 9)
        self.assertTrue(report['same_credential_through_grant_expiry'])
        self.assertIn(lifecycle.expiry_grant, server.expired_grants)
        self.assertIsNone(server.grants[lifecycle.expiry_grant]['revocation'])
        self.assertFalse(any('/access_denies' in call[2] for call in server.calls))
        self.assertEqual(self.scans.call_args_list[0].args[2], ['metric_people', 'metric_events'])
        self.assertEqual(self.scans.call_args_list[1].args[2], ['metric_people'])
        decisions = [call for call in server.calls if call[2] == READ_CHECK]
        self.assertEqual(len(decisions), 1530)
        self.assertEqual(report['authorization_latency']['sample_count'], 1500)
        writes = [call for call in server.calls if call[1] == 'POST' and call[2] != READ_CHECK]
        self.assertTrue(all(call[0] == ('login' if call[2].endswith('/login') else
                                      'coordinator' if '/memberships/' in call[2] else 'operator') for call in writes))
        self.assertTrue(all(call[3]['catalog_path']['segments'][-1]['name'] == 'metric_people'
                            for call in writes if 'catalog_path' in call[3]))
        self.assertNotIn('private-token', json.dumps(report))
        self.assertNotIn('person_id', json.dumps(report))
        self.assertEqual([len(row['sources']) for row in report['source_observations']], [1, 2, 3, 2, 1, 0, 2, 1, 0])
        self.assertEqual(report['membership_observations'], [
            {'closed_type': 'department', 'old_token_status': 401, 'remaining_sources': 1, 'preview_status': 200},
            {'closed_type': 'project_group', 'old_token_status': 401, 'remaining_sources': 0, 'preview_status': 403}])
        self.assertEqual(server.memberships, {})
        self.assertEqual([call.args[0] for call in self.browser.wait.call_args_list], ['department', 'project_group'])
        self.assertEqual([call.args[0] for call in self.browser.release.call_args_list], ['department', 'project_group'])
        self.assertTrue(report['meta_recovery']['verified_without_rescan'])
        self.assertEqual(self.scans.call_count, 6)
        self.assertEqual(server.people, ('A', 'B'))
        self.assertTrue(report['content_changes']['source_baseline_restored'])

    def test_latency_statistics_use_nearest_rank_without_discarding_tail(self):
        self.assertEqual((ONLINE.LOAD_ROUNDS, ONLINE.LOAD_SAMPLES, ONLINE.LOAD_WARMUPS), (3, 100, 10))
        self.assertEqual(ONLINE.latency_statistics(list(range(1, 101))),
                         {'sample_count': 100, 'p50_ms': 50, 'p95_ms': 95, 'min_ms': 1, 'max_ms': 100})
        for invalid in ([], [float('nan')], [float('inf')], [-1], [True]):
            with self.subTest(invalid=invalid), self.assertRaises(ONLINE.SuiteError):
                ONLINE.latency_statistics(invalid)

    def test_latency_sampling_is_read_only_and_excludes_warmups(self):
        server, lifecycle = self.lifecycle()
        command, _ = lifecycle.grant(self.facts)
        before_calls = len(server.calls)
        self.assertEqual((ONLINE.LATENCY_ROUNDS, ONLINE.LATENCY_SAMPLES, ONLINE.LATENCY_WARMUPS), (3, 500, 10))
        # Each warmup costs 1s; each measured request costs 1..500ms per round.
        durations = ([1000] * 10 + list(range(1, 501))) * 3
        clock = iter(value for duration in durations for value in (0, duration * 1000000))
        report = {}
        with patch.object(ONLINE.time, 'perf_counter_ns', side_effect=lambda: next(clock)):
            lifecycle.measure_read_latency(report, self.facts, command)
        result = report['authorization_latency']
        self.assertEqual((result['sample_count'], result['warmup_count'], result['failed_count']), (1500, 30, 0))
        self.assertEqual((result['p50_ms'], result['p95_ms']), (250, 475))
        self.assertEqual(result['round_p95_range_ms'], [475, 475])
        self.assertTrue(result['unchanged_identity_rules_boundary'])
        self.assertEqual(len(result['rounds']), 3)
        self.assertTrue(all(row['samples_ms'] == list(range(1, 501)) for row in result['rounds']))
        self.assertEqual(len(server.grants), 1)
        self.assertTrue(all(call[1] == 'GET' or call[1:3] == ('POST', READ_CHECK)
                            for call in server.calls[before_calls:]))
        self.assertNotIn('private-token', json.dumps(result))
        self.assertEqual(len(result['requests']), 1530)
        self.assertEqual(sum(row['warmup'] for row in result['requests']), 30)
        self.assertTrue(result['audit_observation']['connection_closed'])

    def test_observer_failure_stops_sampling_without_retry_or_rule_writes(self):
        server, lifecycle = self.lifecycle()
        command, _ = lifecycle.grant(self.facts)
        start = len(server.calls)
        with patch.object(ONLINE, 'AuditLatencyObservation') as context:
            context.return_value.__enter__.return_value.healthy.side_effect = ONLINE.SuiteError('observer failed')
            report = {}
            with self.assertRaises(ONLINE.SuiteError):
                lifecycle.measure_read_latency(report, self.facts, command)
            context.return_value.__exit__.assert_called_once()
        self.assertEqual(report['authorization_latency']['result'], 'failed')
        self.assertFalse(any(call[1] == 'POST' for call in server.calls[start:]))

    def test_latency_failure_stops_without_retry_and_preserves_partial_evidence(self):
        for fault in ('denied', 'transport', 'invalid_time', 'extra_data', 'credential', 'context', 'grant', 'boundary', 'budget'):
            with self.subTest(fault=fault):
                server, lifecycle = self.lifecycle()
                command, _ = lifecycle.grant(self.facts)
                request = lifecycle.reader.request
                count = 0
                def intercept(method, path, expected, body=None):
                    nonlocal count
                    if path == READ_CHECK:
                        count += 1
                        if count == 12:
                            if fault in ('denied', 'transport'):
                                raise ONLINE.SuiteError('private diagnostic must not enter public evidence')
                            if fault == 'credential':
                                lifecycle.reader.token = 'changed-private-token'
                            if fault == 'context':
                                server.version += 1
                            if fault == 'grant':
                                server.grants[command]['expires_at'] = '2099-01-01T00:00:00Z'
                            if fault in ('invalid_time', 'extra_data'):
                                return SimpleNamespace(status=200, payload={'observed_at': 'invalid'} if fault == 'invalid_time'
                                                       else {'observed_at': '2026-10-22T00:00:00Z', 'data': []})
                    return request(method, path, expected, body)
                lifecycle.reader.request = intercept
                reads = 0
                def facts(*_):
                    nonlocal reads
                    reads += 1
                    return dict(self.facts, boundary_hash='c' * 64) if fault == 'boundary' and reads > 1 else self.facts
                report = {}
                with patch.object(ONLINE.REGISTRATION, 'read_exact_record_authorization_facts', side_effect=facts), \
                     patch.object(ONLINE.time, 'monotonic', side_effect=(lambda: 0 if count < 12 else 100) if fault == 'budget'
                                  else ONLINE.time.monotonic):
                    with self.assertRaises(ONLINE.SuiteError):
                        lifecycle.measure_read_latency(report, self.facts, command)
                result = report['authorization_latency']
                self.assertEqual(result['result'], 'failed')
                self.assertLessEqual(count, 510)
                self.assertNotIn('private', json.dumps(result))
                if fault in ('denied', 'transport', 'invalid_time', 'extra_data'):
                    self.assertEqual((count, result['sample_count'], result['failed_count']), (12, 1, 1))

    def test_initial_security_boundary_must_be_ready_before_scan_or_grant(self):
        server, lifecycle = self.lifecycle()
        report = {}
        with patch.object(ONLINE.API, 'wait_manager_read_boundary', create=True,
                          side_effect=ONLINE.SuiteError('initial Security synchronization')) as ready:
            with self.assertRaisesRegex(ONLINE.SuiteError, 'initial Security synchronization'):
                lifecycle.run(report)
        self.assertEqual(report['phase'], 'initial_protection_sync')
        self.assertEqual(ready.call_args.args[:2], (lifecycle.reader, 2))
        self.scans.assert_not_called()
        self.assertFalse(server.grants)
        self.assertFalse(any('/access_denies' in call[2] for call in server.calls))

    def test_workspace_distinguishes_exact_catalog_read_from_authorization_writes(self):
        spec = Path(__file__).resolve().parents[2] / 'console/frontend/e2e/online/pg-source-authorization.spec.js'
        program = r'''
            const { readFileSync } = require('node:fs')
            const source = readFileSync(process.argv[1], 'utf8')
            if (!source.includes('if (isEngineAuthorizationWrite(request.method(), path, base)) writes.push(path)')) {
              throw new Error('workspace listener does not use the classifier')
            }
            const body = source.match(/^function isEngineAuthorizationWrite\(method, path, base\) \{\n([\s\S]*?)^\}/m)
            if (!body) throw new Error('workspace request classifier missing')
            const classify = new Function('method', 'path', 'base', body[1])
            const base = '/api/v1/system/engines/7'
            for (const [method, suffix, expected] of [
              ['GET', '/access_grants', false], ['GET', '/access_grants/history', false],
              ['POST', '/catalog/children', false], ['POST', '/catalog/children/extra', true],
              ['POST', '/catalog/children-extra', true], ['PUT', '/catalog/children', true],
              ['DELETE', '/catalog/children', true], ['POST', '/access_grants', true],
              ['POST', '/access_grants/known/revoke', true], ['POST', '/access_denies', true],
              ['POST', '/access_denies/known/release', true], ['PATCH', '/unknown', true],
              ['PUT', '/data-items/test/direct-permission', true], ['POST', '/access_delegations', true],
            ]) {
              if (classify(method, base + suffix, base) !== expected) {
                throw new Error('incorrect workspace classification: ' + method + ' ' + suffix)
              }
            }
        '''
        result = ONLINE.subprocess.run(['node', '-e', program, str(spec)],
                                       capture_output=True, text=True, timeout=10)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_workspace_mixed_picker_uses_the_explicit_item_search_control(self):
        spec = Path(__file__).resolve().parents[2] / 'console/frontend/e2e/online/pg-source-authorization.spec.js'
        program = r"""
            const { readFileSync } = require('node:fs')
            const source = readFileSync(process.argv[1], 'utf8')
            const block = source.match(/phase = 'create_picker'\n([\s\S]*?)await expect\(system.getByTestId\('approval-targets'\)\)/)
            if (!block) throw new Error('picker selection scenario missing')
            const events = []
            const textbox = { async fill(value) { events.push(['search', value]) } }
            const picker = {
                getByRole(role) { if (role !== 'textbox') throw new Error('wrong semantic input'); return textbox },
                locator(selector) {
                    if (selector !== '.search-result-label') throw new Error('wrong control')
                    return { filter(options) {
                        if (!options.hasText.test('metric_people') || options.hasText.test('metric_people_copy')) throw new Error('wrong exact item')
                        const button = { async click() { events.push(['select', 'metric_people']) } }
                        const parent = { locator(selector) { if (selector !== '..') throw new Error('wrong result parent'); return button } }
                        return { locator(selector) { if (selector !== '..') throw new Error('wrong label parent'); return parent } }
                    } }
                }
            }
            const system = { getByTestId(id) {
                if (id !== 'approval-resource-tree') throw new Error('mutually exclusive mode must be absent')
                return picker
            } }
            new (Object.getPrototypeOf(async function(){}).constructor)('system', block[1])(system)
              .then(() => {
                if (JSON.stringify(events) !== JSON.stringify([['search','metric_people'],['select','metric_people']])) throw new Error('search or selection changed')
              }).catch(error => { console.error(error.message); process.exitCode = 1 })
        """
        result = ONLINE.subprocess.run(['node', '-e', program, str(spec)], capture_output=True, text=True, timeout=10)
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_shared_manager_boundary_waits_only_for_initial_projection(self):
        client = SimpleNamespace(request=Mock(side_effect=[
            SimpleNamespace(status=403, payload={'error_code': 'security_protection_required'}),
            SimpleNamespace(status=200, payload={'data': [{'id': 2}]}),
        ]))
        with patch.object(ONLINE.time, 'monotonic', return_value=0), patch.object(ONLINE.time, 'sleep') as sleep:
            ONLINE.API.wait_manager_read_boundary(client, 2, 10)
        sleep.assert_called_once_with(1)
        for call in client.request.call_args_list:
            self.assertEqual(call.args, ('GET', '/api/v1/manager/engines', (200, 403)))

    def test_shared_manager_boundary_rejects_wrong_permissions_or_engine(self):
        for response in [SimpleNamespace(status=403, payload={'error_code': 'permission_denied'}),
                         SimpleNamespace(status=200, payload={'data': []}),
                         SimpleNamespace(status=200, payload={'data': [{'id': 3}]}),
                         SimpleNamespace(status=200, payload={'data': [{'id': 2}, {'id': 2}]}),
                         SimpleNamespace(status=200, payload={'data': {}}),
                         SimpleNamespace(status=200, payload=[])]:
            client = SimpleNamespace(request=Mock(return_value=response))
            with self.subTest(response=response), patch.object(ONLINE.time, 'monotonic', return_value=0), \
                    patch.object(ONLINE.time, 'sleep') as sleep, self.assertRaises(ONLINE.SuiteError):
                ONLINE.API.wait_manager_read_boundary(client, 2, 10)
            sleep.assert_not_called()
            client.request.assert_called_once()

    def test_shared_manager_boundary_accepts_empty_authorized_catalog(self):
        client = SimpleNamespace(request=Mock(return_value=SimpleNamespace(status=200, payload={'data': []})))
        with patch.object(ONLINE.time, 'monotonic', return_value=0):
            ONLINE.API.wait_manager_read_boundary(client, 2, 10, target_visible=False)
        client.request.assert_called_once_with('GET', '/api/v1/manager/engines', (200, 403))

    def test_shared_manager_boundary_fails_when_initial_sync_does_not_finish(self):
        client = SimpleNamespace(request=Mock(return_value=SimpleNamespace(
            status=403, payload={'error_code': 'security_protection_required'})))
        with patch.object(ONLINE.time, 'monotonic', side_effect=[0, 11]), \
                self.assertRaisesRegex(ONLINE.SuiteError, 'initial Security protection synchronization'):
            ONLINE.API.wait_manager_read_boundary(client, 2, 10)
        client.request.assert_called_once()

    def test_workspace_requires_actual_withdrawal_and_preserves_tracked_history(self):
        server, lifecycle = self.lifecycle()
        report = {'checks': []}
        with patch.object(ONLINE, 'WorkspaceObservation') as observation:
            observed = observation.return_value.__enter__.return_value
            def finish():
                lifecycle.revoke(lifecycle.grants[-1])
                return {'result': 'passed'}
            observed.finish.side_effect = finish
            lifecycle.workspace_flow(report, '35')
            self.assertEqual(observation.call_args.args, (3, '33', ONLINE.locator(2, 'metric_people', 10), 2, '35', lifecycle.grants[-1],
                ))
        self.assertEqual(report['checks'], ONLINE.WORKSPACE_CHECKS)
        self.assertIsNotNone(server.grants[lifecycle.grants[-1]]['revocation'])
        lifecycle.cleanup()

    def test_valid_grant_does_not_replace_manager_read_function(self):
        server, lifecycle = self.lifecycle()
        report = {'checks': []}
        lifecycle.function_permission_flow(report, server.client('business'), '36')
        proof = report['function_permission_boundary']
        self.assertEqual(proof['principal_id'], '36')
        self.assertEqual(proof['preview_status'], 403)
        self.assertEqual(proof['error_code'], 'permission_denied')
        self.assertTrue(proof['grant_still_active'])
        self.assertTrue(proof['same_credential'])
        self.assertTrue(proof['withdrawn'])
        self.assertEqual(report['checks'], ['data_grant_without_read_function_denied'])
        command = proof['grant_id']
        self.assertEqual(server.grants[command]['recipient_id'], '36')
        self.assertIsNotNone(server.grants[command]['revocation'])
        preview_calls = [call for call in server.calls if call[2] == '/api/v1/manager/preview']
        self.assertEqual([call[0] for call in preview_calls], ['business'])
        self.assertNotIn('private-token', json.dumps(report))
        lifecycle.cleanup()

    def test_function_boundary_rejects_bypass_leaks_lost_grant_or_added_permission(self):
        for fault in ('function_grant_bypasses_guard', 'function_wrong_denial', 'function_denial_leaks',
                      'function_denial_revokes_grant', 'function_grant_missing', 'function_wrong_binding',
                      'function_permission_added'):
            with self.subTest(fault=fault):
                server, lifecycle = self.lifecycle(fault)
                with self.assertRaises(ONLINE.SuiteError):
                    lifecycle.function_permission_flow({'checks': []}, server.client('business'), '36')
                if fault == 'function_permission_added':
                    self.assertFalse(server.grants)
                lifecycle.cleanup()
                self.assertTrue(all(row['revocation'] is not None for row in server.grants.values()))

    def test_workspace_isolates_retained_organization_grants_without_erasing_history(self):
        server, lifecycle = self.lifecycle()
        report = {}
        lifecycle.run(report)
        retained = {key for key, row in server.grants.items()
                    if row['revocation'] is None and key not in server.expired_grants}
        self.assertEqual({server.grants[key]['recipient_type'] for key in retained},
                         {'department', 'project_group'})
        previous = set(server.grants)
        with patch.object(ONLINE, 'WorkspaceObservation') as observation:
            observed = observation.return_value.__enter__.return_value
            def withdraw():
                self.assertTrue(all(server.grants[key]['revocation'] for key in retained))
                self.assertTrue(previous.issubset(server.grants))
                self.assertFalse(any('/access_denies' in call[2] for call in server.calls))
                active = {key for key, row in server.grants.items()
                          if row['revocation'] is None and key not in server.expired_grants}
                self.assertEqual(active, {lifecycle.grants[-1]})
                lifecycle.revoke(lifecycle.grants[-1])
                return {'result': 'passed'}
            observed.finish.side_effect = withdraw
            lifecycle.workspace_flow(report, '35')
        self.assertEqual(report['workspace_isolation'], 'zero_current_source_rules')
        lifecycle.cleanup()

    def test_workspace_does_not_issue_or_open_browser_after_failed_isolation(self):
        _, lifecycle = self.lifecycle()
        with patch.object(lifecycle, 'cleanup', side_effect=ONLINE.SuiteError('residual rules')), \
             patch.object(lifecycle, 'grant') as grant, \
             patch.object(ONLINE, 'WorkspaceObservation') as browser:
            with self.assertRaisesRegex(ONLINE.SuiteError, 'residual rules'):
                lifecycle.workspace_flow({'checks': []}, '35')
            grant.assert_not_called()
            browser.assert_not_called()

    def test_workspace_missing_withdrawal_or_browser_failure_still_owns_cleanup(self):
        for fault in ('missing_withdrawal', 'browser_failed'):
            with self.subTest(fault=fault):
                server, lifecycle = self.lifecycle()
                with patch.object(ONLINE, 'WorkspaceObservation') as observation:
                    observed = observation.return_value.__enter__.return_value
                    observed.finish.return_value = {'result': 'passed'}
                    if fault == 'browser_failed':
                        observed.finish.side_effect = ONLINE.SuiteError('browser failed')
                    else:
                        observed.finish.side_effect = lambda: {'result': 'passed'}
                    with self.assertRaises(ONLINE.SuiteError):
                        lifecycle.workspace_flow({'checks': []}, '35')
                self.assertEqual(len(lifecycle.grants), 1)
                lifecycle.cleanup()
                self.assertTrue(all(row['revocation'] for row in server.grants.values()))

    def test_content_changes_require_current_data_stable_binding_and_withdrawal(self):
        for fault in ('stale_content', 'content_restores_withdrawn',
                      'direct_replay_restores_revoked', 'content_changes_identity', 'content_changes_boundary',
                      'withdrawn_metadata_leaks'):
            with self.subTest(fault=fault):
                server, lifecycle = self.lifecycle(fault)
                self.scans.side_effect = lambda *_: 'exact-content-basic'
                facts = dict(self.facts)
                if fault == 'content_changes_boundary':
                    facts['boundary_hash'] = 'c' * 64
                with patch.object(ONLINE.REGISTRATION, 'read_exact_record_authorization_facts', return_value=facts), \
                     patch.object(ONLINE, 'item', return_value={
                         'id': 99 if fault == 'content_changes_identity' else 10, 'fingerprint': 'a' * 64}):
                    with self.assertRaises(ONLINE.SuiteError):
                        lifecycle.content_change_flow({'checks': []}, self.facts, {'id': 10, 'fingerprint': 'a' * 64},
                            ONLINE.locator(2, 'metric_people', 10), ONLINE.locator(2, 'metric_events', 11))
                self.assertEqual(server.people, ('A', 'B'))
                lifecycle.cleanup()
                self.assertFalse(any('/access_denies' in call[2] for call in server.calls))
                self.assertTrue(all(row['revocation'] is not None for row in server.grants.values()))

    def test_lost_source_mutation_response_restores_baseline_and_leaves_grant_owned_for_cleanup(self):
        mutate = self.content.side_effect
        for interrupted_action in ('content-change', 'content-reset'):
            with self.subTest(action=interrupted_action):
                server, lifecycle = self.lifecycle()
                self.scans.side_effect = lambda *_: 'exact-content-basic'
                interrupted = False
                def lost_response(action):
                    nonlocal interrupted
                    mutate(action)
                    if action == interrupted_action and not interrupted:
                        interrupted = True
                        raise ONLINE.SuiteError('source operation response lost')
                self.content.side_effect = lost_response
                with self.assertRaisesRegex(ONLINE.SuiteError, 'response lost'):
                    lifecycle.content_change_flow({'checks': []}, self.facts, {'id': 10, 'fingerprint': 'a' * 64},
                        ONLINE.locator(2, 'metric_people', 10), ONLINE.locator(2, 'metric_events', 11))
                self.assertTrue(interrupted)
                self.assertEqual(server.people, ('A', 'B'))
                self.assertEqual(len(lifecycle.grants), 1)
                lifecycle.cleanup()
                self.assertFalse(any('/access_denies' in call[2] for call in server.calls))
                self.assertTrue(all(row['revocation'] is not None for row in server.grants.values()))

    def test_meta_recovery_rejects_fallback_wrong_status_lost_grant_and_leaks(self):
        for fault in ('outage_fallback', 'outage_masquerades_as_missing', 'outage_leaks', 'recovery_loses_grant'):
            with self.subTest(fault=fault):
                server, lifecycle = self.lifecycle(fault)
                with self.assertRaises(ONLINE.SuiteError):
                    lifecycle.meta_recovery_flow({}, self.facts, ONLINE.locator(2, 'metric_people', 10),
                                                  ONLINE.locator(2, 'metric_events', 11))
                lifecycle.cleanup()
                self.assertFalse(server.meta_down)
                self.assertFalse(any('/access_denies' in call[2] for call in server.calls))
                self.assertTrue(all(row['revocation'] is not None for row in server.grants.values()))

    def test_browser_failure_still_withdraws_both_organization_grants(self):
        server, lifecycle = self.lifecycle()
        self.browser.wait.side_effect = ONLINE.SuiteError('browser did not reach its authorized observation')
        with self.assertRaisesRegex(ONLINE.SuiteError, 'browser'):
            lifecycle.run({})
        lifecycle.cleanup()
        self.assertTrue(all(row['revocation'] is not None or key in server.expired_grants
                            for key, row in server.grants.items()))
        self.assertEqual(server.memberships, {'department': '41', 'project_group': '51'})

    def test_member_exit_oracles_reject_stale_tokens_inheritance_and_grant_deletion(self):
        for fault in ('stale_token_accepted', 'inherit_after_exit', 'exit_revokes_organization',
                      'changed_login_identity', 'changed_login_permissions', 'same_authorization_version',
                      'wrong_membership_closed'):
            with self.subTest(fault=fault):
                self.scans.side_effect = ['initial-basic', 'exact-basic']
                server, lifecycle = self.lifecycle(fault)
                with self.assertRaises(ONLINE.SuiteError):
                    lifecycle.run({})
                lifecycle.cleanup()
                self.assertTrue(all(row['revocation'] is not None or key in server.expired_grants
                                    for key, row in server.grants.items()))

    def test_member_exit_interruption_still_cleans_organization_grants(self):
        server, lifecycle = self.lifecycle()
        original = lifecycle.organization_operator.request
        def interrupted(method, path, expected, body=None):
            response = original(method, path, expected, body)
            if method == 'POST':
                raise ONLINE.SuiteError('membership response lost')
            return response
        lifecycle.organization_operator.request = interrupted
        with self.assertRaisesRegex(ONLINE.SuiteError, 'response lost'):
            lifecycle.run({})
        lifecycle.cleanup()
        self.assertNotIn('department', server.memberships)
        self.assertIn('project_group', server.memberships)
        self.assertTrue(all(row['revocation'] is not None or key in server.expired_grants
                            for key, row in server.grants.items()))

    def test_organization_projection_history_and_nonmember_oracles(self):
        for fault in ('wrong_source_anchor', 'nonmember_granted', 'history_expands_organizations', 'withdrawal_overreach'):
            with self.subTest(fault=fault):
                self.scans.side_effect = ['initial-basic', 'exact-basic']
                server, lifecycle = self.lifecycle(fault)
                with self.assertRaises(ONLINE.SuiteError):
                    lifecycle.run({})
                lifecycle.cleanup()
                self.assertFalse(any('/access_denies' in call[2] for call in server.calls))
                self.assertTrue(all(row['revocation'] is not None or key in server.expired_grants
                                    for key, row in server.grants.items()))

    def test_cleanup_tracks_organization_unknown_write_outcomes(self):
        for kind, recipient in (('department', '41'), ('project_group', '51')):
            with self.subTest(kind=kind):
                server, lifecycle = self.lifecycle()
                original = lifecycle.operator.request
                def interrupted(method, path, expected, body=None):
                    response = original(method, path, expected, body)
                    if method == 'POST' and path.endswith('/access_grants'):
                        raise ONLINE.SuiteError('response lost')
                    return response
                lifecycle.operator.request = interrupted
                with self.assertRaises(ONLINE.SuiteError):
                    lifecycle.grant(self.facts, recipient_type=kind, recipient_id=recipient)
                lifecycle.operator.request = original
                lifecycle.cleanup()
                self.assertTrue(all(row['revocation'] is not None for row in server.grants.values()))

    def test_organization_memberships_must_match_current_context(self):
        client = Mock()
        client.request.return_value.payload = {'organization': {'departments': [{'department_id': '41'}],
                                                               'project_groups': [{'project_group_id': '51'}]}}
        ONLINE.organization_memberships(client, {'department': '41', 'project_group': '51'})
        with self.assertRaises(ONLINE.SuiteError):
            ONLINE.organization_memberships(client, {})
        with self.assertRaises(ONLINE.SuiteError):
            ONLINE.organization_memberships(client, {'department': '42', 'project_group': '51'})

    def test_functional_roles_require_current_tenant_scope_without_losing_memberships(self):
        client = Mock()
        current = Server().context('reader')
        client.request.return_value.payload = current
        principal, _ = ONLINE.identity(client, 3, ONLINE.READER_PERMISSIONS)
        self.assertEqual(principal, '33')
        ONLINE.organization_memberships(client, {'department': '41', 'project_group': '51'})
        for scope in (None, {}, {'type': 'platform'}, {'type': 'tenant', 'tenant_id': '4'},
                      {'type': 'department', 'tenant_id': '3', 'department_id': '41'},
                      {'type': 'project_group', 'tenant_id': '3', 'project_group_id': '51'},
                      {'type': 'tenant', 'tenant_id': '3', 'department_id': None}):
            with self.subTest(scope=scope):
                invalid = json.loads(json.dumps(current))
                invalid['authorization']['role_assignments'][0]['scope'] = scope
                client.request.return_value.payload = invalid
                with self.assertRaises(ONLINE.SuiteError):
                    ONLINE.identity(client, 3, ONLINE.READER_PERMISSIONS)

    def test_membership_actor_requires_existing_same_tenant_administrator(self):
        client = Mock()
        context = Server().context('coordinator')
        context['authorization']['role_assignments'][0]['role_key'] = 'tenant.administrator'
        client.request.return_value.payload = context
        actor, _ = ONLINE.organization_administrator(client, 3)
        self.assertEqual(actor, '35')
        for change in ('tenant', 'principal', 'permissions', 'role', 'scope', 'token'):
            with self.subTest(change=change):
                invalid = json.loads(json.dumps(context))
                if change == 'tenant':
                    invalid['context']['tenant_id'] = '4'
                elif change == 'principal':
                    invalid['principal']['type'] = 'service_principal'
                elif change == 'permissions':
                    invalid['authorization']['role_assignments'][0]['permissions'].pop()
                elif change == 'role':
                    invalid['authorization']['role_assignments'][0]['role_key'] = 'online.reader'
                elif change == 'scope':
                    invalid['authorization']['role_assignments'][0]['scope'] = {'type': 'project_group', 'tenant_id': '3', 'project_group_id': '51'}
                else:
                    invalid['token']['type'] = 'oauth_access_token'
                client.request.return_value.payload = invalid
                with self.assertRaises(ONLINE.SuiteError):
                    ONLINE.organization_administrator(client, 3)


    def test_oracle_rejects_ignored_expiry_scope_data_and_denial_leaks(self):
        for fault in ('expired_ignored', 'adjacent_granted', 'wrong_rows', 'leaked_denial'):
            with self.subTest(fault=fault):
                self.scans.side_effect = ['initial-basic', 'exact-basic']
                server, lifecycle = self.lifecycle(fault)
                with self.assertRaises(ONLINE.SuiteError):
                    lifecycle.run({})
                lifecycle.cleanup()
                self.assertFalse(any('/access_denies' in call[2] for call in server.calls))

    def test_changed_boundary_after_basic_scan_fails_and_cleans_the_grant(self):
        ONLINE.REGISTRATION.read_exact_record_authorization_facts.side_effect = [
            self.facts, self.facts, dict(self.facts, boundary_hash='c' * 64)]
        server, lifecycle = self.lifecycle()
        with self.assertRaisesRegex(ONLINE.SuiteError, 'boundary'):
            lifecycle.run({})
        lifecycle.cleanup()
        self.assertTrue(all(row['revocation'] is not None for row in server.grants.values()))

    def test_natural_expiry_deadline_is_bounded_and_failure_still_withdraws(self):
        server, lifecycle = self.lifecycle('never_expire')
        with patch.object(lifecycle, 'measure_read_latency'), \
             patch.object(ONLINE.time, 'monotonic', side_effect=[0, 1, 0, 1, 100]):
            with self.assertRaisesRegex(ONLINE.SuiteError, 'naturally expire'):
                lifecycle.run({})
        lifecycle.cleanup()
        self.assertTrue(all(row['revocation'] is not None for row in server.grants.values()))

    def test_basic_scan_uses_only_leaf_locators_and_checks_counter_scope(self):
        # Call the real function saved before its suite-level patch.
        execution = 'd4263076-2286-4a52-9ea0-c472c92eb2dd'
        client = Mock()
        for metadata, succeeds in (({'items_scanned': 1, 'catalog_nodes_scanned': 0}, True),
                                   ({'items_scanned': 2, 'catalog_nodes_scanned': 1}, False)):
            client.request.side_effect = [SimpleNamespace(payload={'execution_id': execution}),
                SimpleNamespace(payload={'execution_id': execution, 'status': 'success',
                                         'scan_context': {'scan_depth': 'basic'}, 'metadata': metadata})]
            if succeeds:
                self.assertEqual(REAL_BASIC_SCAN(client, 2, ['metric_people']), execution)
            else:
                with self.assertRaisesRegex(ONLINE.SuiteError, 'selected leaves'):
                    REAL_BASIC_SCAN(client, 2, ['metric_people'])
            body = client.request.call_args_list[-2].args[3]
            self.assertEqual(body['scan_depth'], 'basic')
            self.assertTrue(body['force'])
            self.assertNotIn('catalog_paths', body)
            self.assertEqual(len(body['targets']), 1)

    def test_unknown_write_outcome_is_tracked_before_submission(self):
        server, lifecycle = self.lifecycle()
        original = lifecycle.operator.request
        def timeout_after_commit(method, path, expected, body=None):
            result = original(method, path, expected, body)
            if method == 'POST' and path.endswith('/access_grants'):
                raise ONLINE.SuiteError('response lost')
            return result
        lifecycle.operator.request = timeout_after_commit
        with self.assertRaises(ONLINE.SuiteError):
            lifecycle.grant(self.facts)
        self.assertEqual(len(lifecycle.grants), 1)
        lifecycle.operator.request = original
        lifecycle.cleanup()
        self.assertTrue(all(row['revocation'] is not None for row in server.grants.values()))

    def test_cleanup_never_revokes_an_unowned_grant_and_reports_failure(self):
        server, lifecycle = self.lifecycle()
        server.grants['unowned'] = {'request_id': 'unowned', 'revocation': None, 'catalog_path': lifecycle.path}
        with self.assertRaises(ONLINE.SuiteError):
            lifecycle.cleanup()
        self.assertIsNone(server.grants['unowned']['revocation'])

    def test_cleanup_continues_other_recipients_without_touching_unowned_grants(self):
        server, lifecycle = self.lifecycle()
        lifecycle.grant(self.facts, recipient_type='department', recipient_id='41')
        lifecycle.grant(self.facts, recipient_type='project_group', recipient_id='51')
        server.grants['unowned'] = {'request_id': 'unowned', 'revocation': None, 'catalog_path': lifecycle.path,
                                    'recipient_type': 'department', 'recipient_id': '41'}
        with self.assertRaises(ONLINE.SuiteError):
            lifecycle.cleanup()
        self.assertIsNone(server.grants['unowned']['revocation'])
        self.assertTrue(all(row['revocation'] is not None for key, row in server.grants.items() if key != 'unowned'))


    def test_main_rejects_personal_environment_before_any_client(self):
        with patch.dict(ONLINE.os.environ, {}, clear=True), patch.object(ONLINE.API, 'GatewayClient') as client:
            self.assertEqual(ONLINE.main(), 1)
            client.assert_not_called()

    def test_late_load_failure_keeps_scoped_refresh_evidence_and_runs_final_cleanup(self):
        with tempfile.TemporaryDirectory() as directory:
            server, _ = self.lifecycle()
            env = dict(ADDP_ONLINE_TEST='1', ADDP_ONLINE_HOST='1', ADDP_ONLINE_HOSTED='1',
                GITHUB_ACTIONS='true', RUNNER_OS='Linux', POSTGRES_DB='addp_online',
                ADDP_ONLINE_TEST_TENANT_ID='3', ADDP_ONLINE_CONSUMER_ENGINE_ID='2',
                ADDP_ONLINE_ARTIFACT_DIR=directory, ADDP_ONLINE_TEST_RUN_ID='pg-fixture',
                GATEWAY_URL='http://127.0.0.1:8000', ADDP_ONLINE_TEST_USER_ACCESS_TOKEN='reader',
                ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN='operator',
                ADDP_ONLINE_FIXTURE_OUTSIDER_ACCESS_TOKEN='outsider',
                ADDP_ONLINE_FIXTURE_CONFIRMER_ACCESS_TOKEN='business',
                ADDP_ONLINE_ADMIN_USER_ACCESS_TOKEN='coordinator', ADDP_ONLINE_PG_PROBE_ACCESS_TOKEN='probe',
                ADDP_ONLINE_TEST_USER_USERNAME='external-online-consumer',
                ADDP_ONLINE_TEST_USER_PASSWORD='private-password',
                ADDP_ONLINE_FIXTURE_DEPARTMENT_ID='41', ADDP_ONLINE_FIXTURE_PROJECT_GROUP_ID='51')
            life = Mock(grants=[], paths=[])
            def after_member_exit(report, *, load_profile):
                # The existing membership scenario formally reauthenticates the same reader.
                self.assertEqual(load_profile, 'full')
                life.reader = server.client('reader-after-exit')
                server.current_reader_token = life.reader.token
            life.run.side_effect = after_member_exit
            collection = Mock()
            collection.run.side_effect = lambda report: report.update(meta_collection={})
            completed = []
            def refresh(*args, **kwargs):
                self.assertIs(args[1], life.reader)
                current = args[1].request('GET', '/api/v1/system/auth/context', (200,)).payload
                self.assertEqual(current['principal']['id'], '33')
                self.assertEqual(args[1].token, server.current_reader_token)
                proof = args[7]
                scenario = Mock()
                scenario.precise_and_node_flow.side_effect = lambda *a, **k: completed.append('ranges')
                def cutoff(node, names, kind, barrier):
                    completed.append(kind)
                    proof.update(result='passed', completed=list(completed))
                scenario.inflight_items.side_effect = cutoff
                return scenario
            def late_failure(report, *, cpu_arm):
                self.assertEqual(completed, ['ranges', 'withdrawal', 'expiry'])
                self.assertEqual(cpu_arm, '')
                raise ONLINE.SuiteError('read load exceeded its budget')
            life.production_flow.side_effect = late_failure
            with patch.dict(ONLINE.os.environ, env, clear=True), \
                 patch.object(ONLINE.API, 'GatewayClient', side_effect=lambda base, token, timeout: server.client(token)), \
                 patch.object(ONLINE, 'identity', side_effect=[('33', {}), ('31', {}), ('34', {}), ('36', {})]), \
                 patch.object(ONLINE, 'organization_administrator', return_value=('35', {})), \
                 patch.object(ONLINE, 'organization_memberships'), \
                 patch.object(ONLINE, 'Lifecycle', return_value=life), \
                 patch.object(ONLINE, 'manager_pg_runtime', return_value=(Mock(), '99')), \
                 patch.object(ONLINE, 'MetaCollectionScenario', return_value=collection), \
                 patch.object(ONLINE.REFRESH, 'PersistedScanObservation'), \
                 patch.object(ONLINE.REFRESH, 'ScopedRefreshScenario', side_effect=refresh):
                self.assertEqual(ONLINE.main(), 1)
            report = json.loads((Path(directory) / (ONLINE.SUITE + '.json')).read_text())
            self.assertEqual(report['result'], 'failed')
            self.assertEqual(report['scoped_refresh']['completed'], ['ranges', 'withdrawal', 'expiry'])
            life.production_flow.assert_called_once()
            life.cleanup.assert_called_once()
            self.assertEqual(report['cleanup'], 'zero_current_source_rules')

    def test_main_failure_after_writes_still_cleans_and_reports_no_secrets(self):
        for second_grant in (False, True):
            with self.subTest(second_grant=second_grant), tempfile.TemporaryDirectory() as directory:
                server, _ = self.lifecycle()
                env = {'ADDP_ONLINE_TEST': '1', 'ADDP_ONLINE_HOST': '1', 'ADDP_ONLINE_HOSTED': '1',
                       'GITHUB_ACTIONS': 'true', 'RUNNER_OS': 'Linux', 'POSTGRES_DB': 'addp_online',
                       'ADDP_ONLINE_TEST_TENANT_ID': '3', 'ADDP_ONLINE_CONSUMER_ENGINE_ID': '2',
                       'ADDP_ONLINE_ARTIFACT_DIR': directory, 'ADDP_ONLINE_TEST_RUN_ID': 'pg-fixture',
                       'GATEWAY_URL': 'http://127.0.0.1:8000', 'ADDP_ONLINE_TEST_USER_ACCESS_TOKEN': 'reader',
                       'ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN': 'operator',
                       'ADDP_ONLINE_FIXTURE_OUTSIDER_ACCESS_TOKEN': 'outsider',
                       'ADDP_ONLINE_FIXTURE_CONFIRMER_ACCESS_TOKEN': 'business',
                       'ADDP_ONLINE_ADMIN_USER_ACCESS_TOKEN': 'coordinator',
                       'ADDP_ONLINE_TEST_USER_USERNAME': 'external-online-consumer',
                       'ADDP_ONLINE_TEST_USER_PASSWORD': 'private-password',
                       'ADDP_ONLINE_FIXTURE_DEPARTMENT_ID': '41', 'ADDP_ONLINE_FIXTURE_PROJECT_GROUP_ID': '51'}
                def failed_run(lifecycle, report):
                    lifecycle.grant(self.facts)
                    if second_grant:
                        lifecycle.grant(self.facts, recipient_type='department', recipient_id='41')
                    raise ONLINE.SuiteError('injected interruption')
                with patch.dict(ONLINE.os.environ, env, clear=True), \
                     patch.object(ONLINE.API, 'GatewayClient', side_effect=lambda base, token, timeout: server.client(token)), \
                     patch.object(ONLINE, 'identity', side_effect=[('33', {}), ('31', {}), ('34', {}), ('36', {})]), \
                     patch.object(ONLINE, 'organization_administrator', return_value=('35', {})), \
                     patch.object(ONLINE, 'organization_memberships'), \
                     patch.object(ONLINE.Lifecycle, 'run', autospec=True, side_effect=failed_run):
                    self.assertEqual(ONLINE.main(), 1)
                report = json.loads((Path(directory) / (ONLINE.SUITE + '.json')).read_text())
                self.assertEqual(report['result'], 'failed')
                self.assertEqual(report['cleanup'], 'zero_current_source_rules')
                self.assertFalse(any('/access_denies' in call[2] for call in server.calls))
                self.assertTrue(all(row['revocation'] is not None for row in server.grants.values()))
                self.assertNotIn('private-token', json.dumps(report))
                if not second_grant:
                    del env['ADDP_ONLINE_FIXTURE_CONFIRMER_ACCESS_TOKEN']
                    with patch.dict(ONLINE.os.environ, env, clear=True), patch.object(ONLINE.Lifecycle, 'run') as run:
                        self.assertEqual(ONLINE.main(), 1)
                        run.assert_not_called()
                    missing = json.loads((Path(directory) / (ONLINE.SUITE + '.json')).read_text())
                    self.assertEqual(missing['phase'], 'fixture_identity_validation')
                    self.assertNotIn('grant_commands', missing)


class PGCatalogApprovalTest(unittest.TestCase):
    def setUp(self):
        self.reset()
        self.clock = itertools.count()
        patch.object(ONLINE.time, 'monotonic', side_effect=lambda: next(self.clock) * 10).start()
        patch.object(ONLINE.time, 'sleep').start()
        patch.object(ONLINE.REGISTRATION, 'read_exact_record_authorization_facts', return_value=self.facts).start()
        patch.object(ONLINE, 'item', return_value={'id': 11, 'fingerprint': 'c' * 64}).start()
        self.outage = patch.object(ONLINE, 'DependencyOutage').start().return_value
        self.outage.before, self.outage.after = {}, {}
        def down():
            self.server.catalog_down = True
            return self.outage
        def restored(*_):
            self.server.catalog_down = False
            if self.server.fault == 'catalog_recovery_restores_grant':
                self.server.grants[self.request_id]['revocation'] = None
        self.outage.__enter__.side_effect = down
        self.outage.__exit__.side_effect = restored
        self.addCleanup(patch.stopall)

    def reset(self):
        self.server = Server()
        self.path = ONLINE.table_path(2, 'metric_events')
        self.facts = {'item_fingerprint': 'c' * 64, 'boundary_hash': 'd' * 64}
        self.entry = {'id': '553f9868-9021-4d23-bae2-43d5a9fbc030', 'version': '1',
                      'governance_status': 'discovered', 'visibility': 'tenant', 'responsibilities': [], 'semantic_links': []}
        self.fulfillments = {}
        self.lifecycle = FixtureLifecycle(self.client('operator'), self.client('reader'), 3, 2, '33',
            {'department': '41', 'project_group': '51'}, self.client('outsider'), self.client('coordinator'),
            self.client('login'), 'external-online-consumer', 'private-password')
        self.report = {'checks': [], 'principals': {'operator': '35'}}

    def client(self, kind):
        client = self.server.client(kind)
        original = client.request
        def request(method, url, expected, body=None, **kwargs):
            path = urlsplit(url).path
            direct = path.endswith('/access_grants') and method == 'POST'
            fault = self.server.fault
            if '/catalog/' not in path:
                response = original(method, url, expected, body, **kwargs)
                if direct and fault == 'wrong_offline_direct_binding': response.payload['boundary_hash'] = 'f' * 64
                return response
            self.server.calls.append((kind, method, path, body))
            status, result = 200, {}
            if '/catalog/' in path and self.server.catalog_down:
                status, result = 503, {'error': 'module unavailable'}
                if fault == 'offline_fulfillment_issued':
                    self.issue(body['request_id'])
                    status, result = 200, {'state': 'accepted'}
                elif fault == 'outage_wrong_status':
                    status = 404
            elif path == '/api/v1/catalog/entries':
                result = {'data': [] if fault == 'missing_catalog_source' else [dict(self.entry)], 'total': 1}
            elif path.endswith('/sharing_boundary'):
                result = dict(self.facts, native_target=self.path)
                if fault == 'wrong_boundary':
                    result['boundary_hash'] = 'e' * 64
            elif path.endswith('/sharing_decisions'):
                self.decision = dict(body)
                result, status = dict(body, id=body['decision_id'], confirmed_by='36', self_beneficiary=False,
                    item_fingerprint=self.facts['item_fingerprint'], boundary_hash=self.facts['boundary_hash']), 201
                if fault == 'wrong_confirmer':
                    result['confirmed_by'] = '33'
                if fault == 'confirmation_grants':
                    self.issue('unrequested')
            elif path.endswith('/sharing_fulfillments'):
                if body['request_id'] in self.fulfillments:
                    row = self.fulfillments[body['request_id']]
                    result = {'request_id': body['request_id'], 'state': row['state']}
                    if result['state'] == 'closed' and fault == 'closed_stale_request_reopens':
                        result['state'] = 'pending'
                    return SimpleNamespace(status=200, payload=result)
                self.request_id = body['request_id']
                if self.request_id not in self.server.grants and fault != 'never_issue':
                    self.issue(self.request_id)
                    if fault == 'lost_issuance_response':
                        raise ONLINE.SuiteError('private upstream response must not enter the public report')
                elif self.request_id in self.server.grants:
                    grant = self.server.grants[self.request_id]
                    if fault == 'replay_renews':
                        grant['granted_at'] = '2026-10-16T02:00:00Z'
                    if fault == 'replay_restores_revoked':
                        grant['revocation'] = None
                result = {'request_id': self.request_id, 'state': 'accepted'}
            elif '/sharing_fulfillments/' in path:
                pending = self.fulfillments.get(path.rsplit('/', 1)[-1])
                if pending is not None:
                    return SimpleNamespace(status=200, payload=dict(pending))
                grant = self.server.grants.get(path.rsplit('/', 1)[-1])
                if grant is None:
                    result, status = {'error': 'not found'}, 404
                else:
                    result = {'request_id': grant['request_id'], 'state': 'accepted', 'granted_at': grant['granted_at'],
                              'decision_id': grant['business_decision_id'],
                              'recipient_id': grant['recipient_id'], 'action': 'read'}
            elif method == 'PUT':
                self.entry.update(body, version='2')
                result = dict(self.entry)
            else:
                result = dict(self.entry)
            if status not in expected:
                raise ONLINE.SuiteError('unexpected Catalog test status')
            return SimpleNamespace(status=status, payload=result)
        client.request = request
        return client

    def issue(self, request_id):
        decision = self.decision
        grant = {'request_id': request_id, 'catalog_request_id': request_id, 'approval_mode': 'catalog',
                 'business_decision_id': decision['decision_id'],
                 'engine_id': '2', 'operator_principal_id': '35',
                 'catalog_path': self.path, 'item_fingerprint': self.facts['item_fingerprint'],
                 'boundary_hash': self.facts['boundary_hash'], 'recipient_type': 'user', 'recipient_id': decision['recipient_id'],
                 'action': 'read', 'expiry_mode': 'at_time', 'expires_at': decision['expires_at'],
                 'granted_at': '2026-10-16T01:00:00Z', 'revocation': None}
        if self.server.fault == 'wrong_grant_boundary':
            grant['boundary_hash'] = 'e' * 64
        if self.server.fault == 'wrong_grant_recipient':
            grant['recipient_id'] = '34'
        self.server.grants[request_id] = grant

    def run_flow(self):
        self.lifecycle.catalog_flow(self.report, self.client('business'), '36')

    def test_business_approval_uses_formal_human_commands_and_system_history_not_runtime_credentials(self):
        self.run_flow()
        self.assertEqual(len(self.report['checks']), 11)
        self.assertEqual(self.report['catalog_approval']['rows'], 4)
        self.assertTrue(self.report['catalog_approval']['revoked_replay_denied'])
        decisions = [call for call in self.server.calls if call[2].endswith('/sharing_decisions')]
        requests = [call for call in self.server.calls if call[2].endswith('/sharing_fulfillments')]
        self.assertEqual([call[0] for call in decisions], ['business'])
        self.assertEqual(decisions[0][3]['action'], 'read')
        self.assertEqual([call[0] for call in requests], ['operator'] * 4)
        self.assertEqual(requests[0][3], requests[-1][3])
        self.assertNotEqual(requests[0][3]['request_id'], requests[2][3]['request_id'])
        self.assertEqual(set(requests[0][3]), {'request_id', 'decision_id'})
        self.assertFalse(any('/runtime/' in call[2] for call in self.server.calls))
        direct = [call for call in self.server.calls if call[2].endswith('/access_grants') and call[1] == 'POST']
        self.assertEqual(len(direct), 1)
        self.assertTrue(all(call[3]['recipient_id'] == '34' and 'direct_permission_source' not in call[3] for call in direct))
        self.assertIn('catalog_offline_explicit_direct_grant_and_revocation', self.report['checks'])
        self.assertTrue(self.report['catalog_outage']['same_credential'])
        self.assertFalse(self.server.catalog_down)
        self.assertEqual(self.lifecycle.paths, [ONLINE.table_path(2, 'metric_people'), self.path])
        self.lifecycle.cleanup()
        self.assertFalse(any('/access_denies' in call[2] for call in self.server.calls))
        self.assertTrue(all(row['revocation'] is not None for row in self.server.grants.values()))

    def test_wrong_confirmation_binding_issuance_scope_replay_or_missing_convergence_cannot_pass(self):
        for fault in ('missing_catalog_source', 'wrong_boundary', 'wrong_confirmer',
                      'wrong_grant_boundary', 'wrong_grant_recipient', 'never_issue',
                      'replay_renews', 'replay_restores_revoked'):
            with self.subTest(fault=fault):
                self.reset()
                self.server.fault = fault
                with self.assertRaises((ONLINE.SuiteError, ONLINE.REGISTRATION.RegistrationError)):
                    self.run_flow()
                self.assertNotEqual(len(self.report['checks']), 21)

    def test_catalog_outage_cannot_mask_read_dependency_fallback_mode_change_or_recovery_regrant(self):
        for fault in ('catalog_blocks_existing_read', 'wrong_offline_direct_binding', 'offline_fulfillment_issued', 'outage_wrong_status',
                      'catalog_recovery_restores_grant', 'catalog_blocks_rule_writes'):
            with self.subTest(fault=fault):
                self.reset()
                self.server.fault = fault
                with self.assertRaises((ONLINE.SuiteError, ONLINE.REGISTRATION.RegistrationError)):
                    self.run_flow()
                self.assertFalse(self.server.catalog_down)
                self.lifecycle.cleanup()
                self.assertFalse(any('/access_denies' in call[2] for call in self.server.calls))
                self.assertTrue(all(row['revocation'] is not None for row in self.server.grants.values()))

    def test_unknown_issuance_outcome_is_owned_before_send_and_cleanup_checks_both_targets(self):
        self.server.fault = 'lost_issuance_response'
        with self.assertRaises(ONLINE.SuiteError):
            self.run_flow()
        self.assertIn(self.request_id, self.lifecycle.grants)
        with patch.object(self.lifecycle, 'listing', wraps=self.lifecycle.listing) as listing:
            self.lifecycle.cleanup()
            targets = {call.kwargs['catalog_path']['segments'][-1]['name'] for call in listing.call_args_list}
            self.assertEqual(targets, {'metric_people', 'metric_events'})
        self.assertIsNotNone(self.server.grants[self.request_id]['revocation'])
        self.assertEqual(len(self.lifecycle.paths), 2)


class PGDependencyOutageTest(unittest.TestCase):
    module = 'meta'

    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.env = {'ADDP_ONLINE_TEST': '1', 'ADDP_ONLINE_HOST': '1', 'ADDP_ONLINE_HOSTED': '1',
            'GITHUB_ACTIONS': 'true', 'RUNNER_OS': 'Linux', 'POSTGRES_DB': 'addp_online',
            'PATH': '/usr/bin:/bin',
            'META_URL': 'http://127.0.0.1:8082', 'MANAGER_URL': 'http://127.0.0.1:8081',
            'SYSTEM_URL': 'http://127.0.0.1:8180', 'GATEWAY_URL': 'http://127.0.0.1:8000',
            'CATALOG_URL': 'http://127.0.0.1:8192',
            'ADDP_ONLINE_SECRET_DIR': self.directory.name,
            'ADDP_ONLINE_PG_SOURCE_PREFIX': 'pg_auth_0123456789abcdef',
            'ADDP_ONLINE_TEST_USER_ACCESS_TOKEN': 'must-not-inherit',
            'ADDP_ONLINE_ADMIN_USER_ACCESS_TOKEN': 'must-not-inherit',
            'ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN': 'must-not-inherit'}
        patch.dict(ONLINE.os.environ, self.env, clear=True).start()
        patch.object(ONLINE.sys, 'platform', 'linux').start()
        patch.object(ONLINE.os, 'uname', return_value=SimpleNamespace(machine='x86_64')).start()
        patch.object(ONLINE.Path, 'exists', return_value=False).start()
        patch.object(ONLINE.PREFLIGHT, 'git', return_value='commit').start()
        self.addCleanup(patch.stopall)

    def identity(self, module, recovered=False):
        return {'instance_id': 'new' if recovered and module == self.module else 'original-' + module,
                'started_at': '2026-10-16T01:01:00+00:00' if recovered and module == self.module else '2026-10-16T01:00:00+00:00',
                'build_id': module + '-build', 'git_commit': 'commit', 'source_fingerprint': module + '-source'}

    def test_unsafe_host_is_refused_before_lifecycle(self):
        with patch.dict(ONLINE.os.environ, {'GITHUB_ACTIONS': 'false'}), patch.object(ONLINE.subprocess, 'run') as run:
            with self.assertRaises(ONLINE.SuiteError):
                REAL_DEPENDENCY_OUTAGE(self.module)
            run.assert_not_called()
        with patch.object(ONLINE.subprocess, 'run') as run:
            with self.assertRaises(ONLINE.SuiteError):
                REAL_DEPENDENCY_OUTAGE('system')
            run.assert_not_called()

    def test_content_fixture_is_bounded_token_free_and_checks_source_receipt(self):
        for action, receipt in (('content-change', 'pg-content:changed'), ('content-reset', 'pg-content:baseline'), ('node-future-create', 'pg-node:created'), ('node-empty-create', 'pg-node:empty')):
            with self.subTest(action=action), \
                 patch.object(ONLINE.subprocess, 'run', return_value=SimpleNamespace(returncode=0, stdout=receipt)) as run:
                REAL_MUTATE_SOURCE_CONTENT(action)
                self.assertEqual(run.call_args.args[0][-1], action)
                self.assertEqual(run.call_args.kwargs['timeout'], 30)
                self.assertEqual(run.call_args.kwargs['env']['ONLINE_SUITE'], ONLINE.SUITE)
                self.assertFalse(any(key.startswith(('ADDP_ONLINE_TEST_USER_', 'ADDP_ONLINE_ADMIN_USER_',
                                                    'ADDP_ONLINE_FIXTURE_')) for key in run.call_args.kwargs['env']))
        for response in (SimpleNamespace(returncode=1, stdout='pg-content:changed'),
                         SimpleNamespace(returncode=0, stdout='wrong rows'),
                         ONLINE.subprocess.TimeoutExpired('private-output', 30)):
            with self.subTest(response=response), patch.object(ONLINE.subprocess, 'run', side_effect=[response]):
                with self.assertRaises(ONLINE.SuiteError):
                    REAL_MUTATE_SOURCE_CONTENT('content-change')
        for action, overrides in (('arbitrary-sql', {}), ('content-change', {'GITHUB_ACTIONS': 'false'}),
                                  ('content-reset', {'POSTGRES_DB': 'personal'})):
            with self.subTest(action=action, overrides=overrides), patch.dict(ONLINE.os.environ, overrides), \
                 patch.object(ONLINE.subprocess, 'run') as run:
                with self.assertRaises(ONLINE.SuiteError):
                    REAL_MUTATE_SOURCE_CONTENT(action)
                run.assert_not_called()

    def test_health_uses_shared_client_and_the_actual_gateway_standalone_contract(self):
        outage = REAL_DEPENDENCY_OUTAGE(self.module)
        payload = {'module': 'meta', 'status': 'ready', 'role': 'backend', 'registration_state': 'registered',
            'instance_id': 'ca8c0683-5f9f-4d15-9c97-f00bb74ba05c', 'started_at': '2026-10-16T01:00:00+00:00',
            'built_at': '2026-10-16T00:00:00+00:00', 'build_id': 'build', 'git_commit': 'commit', 'source_fingerprint': 'sha256:source'}
        with patch.object(ONLINE.API, 'GatewayClient') as client:
            client.return_value.request.return_value.payload = payload
            self.assertEqual(outage.snapshot('meta')['instance_id'], payload['instance_id'])
            self.assertEqual(client.call_args.args, ('http://127.0.0.1:8082', '', 10))
            self.assertEqual(client.return_value.request.call_args.args, ('GET', '/health/ready', (200,)))
            payload['module'] = 'gateway'
            for key in ('role', 'registration_state', 'instance_id'):
                payload.pop(key)
            self.assertNotIn('instance_id', outage.snapshot('gateway'))
            payload['git_commit'] = 'different-build'
            with self.assertRaises(ONLINE.PREFLIGHT.PreflightError):
                outage.snapshot('gateway')

    def test_standard_stop_start_private_output_and_identity_verification(self):
        outage = REAL_DEPENDENCY_OUTAGE(self.module)
        snapshots = lambda module: self.identity(module, run.call_count == 2)
        with patch.object(outage, 'snapshot', side_effect=snapshots), \
             patch.object(ONLINE.subprocess, 'run', return_value=SimpleNamespace(returncode=0)) as run, \
             patch.object(ONLINE.socket, 'create_connection', side_effect=ConnectionRefusedError):
            with outage:
                self.assertTrue(outage.stopped)
            self.assertEqual([call.args[0] for call in run.call_args_list], [
                ['bash', 'scripts/dev/stop.sh', '-' + self.module], ['bash', 'scripts/dev/start.sh', '-' + self.module]])
            self.assertEqual(ONLINE.socket.create_connection.call_args.args[0],
                             ('127.0.0.1', 8082 if self.module == 'meta' else 8192))
            for call in run.call_args_list:
                self.assertEqual(call.kwargs['env']['PGAPPNAME'], 'pg_auth_0123456789abcdef_' + self.module)
                self.assertFalse(any(key.startswith(('ADDP_ONLINE_TEST_USER_', 'ADDP_ONLINE_ADMIN_USER_',
                                                     'ADDP_ONLINE_FIXTURE_')) for key in call.kwargs['env']))
                self.assertEqual(call.kwargs['timeout'], 120)
                self.assertTrue(Path(call.kwargs['stdout'].name).resolve().is_relative_to(Path(self.directory.name).resolve()))

    def test_failure_and_live_listener_still_attempt_recovery(self):
        for cause in ('body', 'listener', 'stop', 'timeout'):
            with self.subTest(cause=cause):
                outage = REAL_DEPENDENCY_OUTAGE(self.module)
                snapshots = lambda module: self.identity(module, run.call_count == 2)
                failure = ONLINE.subprocess.TimeoutExpired('stop', 120) if cause == 'timeout' else SimpleNamespace(returncode=1)
                with patch.object(outage, 'snapshot', side_effect=snapshots), \
                     patch.object(ONLINE.subprocess, 'run', side_effect=[failure if cause in {'stop', 'timeout'} else SimpleNamespace(returncode=0),
                                                                       SimpleNamespace(returncode=0)]) as run, \
                     patch.object(ONLINE.socket, 'create_connection', side_effect=None if cause == 'listener' else ConnectionRefusedError):
                    with self.assertRaises(ONLINE.SuiteError):
                        with outage:
                            raise ONLINE.SuiteError('injected body failure')
                    self.assertEqual(run.call_count, 2)

    def test_recovery_rejects_noop_changed_build_or_another_owner_restart(self):
        for fault in ('noop', 'build', 'other_owner'):
            with self.subTest(fault=fault):
                outage = REAL_DEPENDENCY_OUTAGE(self.module)
                def snapshot(module):
                    result = self.identity(module, run.call_count == 2 and fault != 'noop')
                    if run.call_count == 2 and ((fault == 'build' and module == self.module) or (fault == 'other_owner' and module == 'system')):
                        result['build_id'] = 'changed'
                    return result
                with patch.object(outage, 'snapshot', side_effect=snapshot), \
                     patch.object(ONLINE.subprocess, 'run', return_value=SimpleNamespace(returncode=0)) as run, \
                     patch.object(ONLINE.socket, 'create_connection', side_effect=ConnectionRefusedError):
                    with self.assertRaises(ONLINE.SuiteError):
                        with outage:
                            pass


class PGCatalogOutageTest(PGDependencyOutageTest):
    module = 'catalog'


class PGBrowserObservationTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.environment = {'ADDP_ONLINE_ARTIFACT_DIR': self.directory.name,
            'ADDP_ONLINE_SECRET_DIR': self.directory.name, 'ADDP_ONLINE_TEST_RUN_ID': 'pg-browser-test',
            'ADDP_ONLINE_HOSTED': '1', 'ADDP_ONLINE_TEST': '1', 'CONSOLE_URL': 'http://127.0.0.1:5170',
            'ADDP_ONLINE_TEST_USER_USERNAME': 'external-online-consumer',
            'ADDP_ONLINE_TEST_USER_PASSWORD': 'reader-private-password',
            'ADDP_ONLINE_ADMIN_USER_ACCESS_TOKEN': 'must-not-reach-browser',
            'SYSTEM_SERVICE_CLIENT_SECRET': 'must-not-reach-browser'}
        self.process = Mock(pid=12345)
        self.process.poll.return_value = None
        self.process.wait.return_value = 0

    def expected(self, browser):
        return dict(browser.binding, schema_version='addp.pg-source-authorization-browser/v1', result='passed',
                    checks=ONLINE.BROWSER_CHECKS, login_requests=1, anonymous_refreshes=1,
                    observations=[{'closed_type': 'department', 'refreshes': 1, 'preview_status': 200},
                                  {'closed_type': 'project_group', 'refreshes': 1, 'preview_status': 403}])

    def test_control_binding_private_process_scope_and_exact_report(self):
        with patch.dict(ONLINE.os.environ, self.environment), patch.object(ONLINE.subprocess, 'Popen', return_value=self.process) as popen, \
             patch.object(ONLINE.os, 'killpg') as kill:
            with REAL_BROWSER_OBSERVATION(2, '33', 'addp://engine/1/path/public/metric_people?type=table&item_id=10') as browser:
                control = browser.control
                for kind in ('department', 'project_group'):
                    (control / f'ready-{kind}.json').write_text(json.dumps(browser.marker(kind)))
                    browser.wait(kind)
                    browser.release(kind)
                    self.assertEqual(json.loads((control / f'release-{kind}.json').read_text()), browser.marker(kind))
                browser.evidence.write_text(json.dumps(self.expected(browser)))
                self.assertEqual(browser.finish(), self.expected(browser))
                env = popen.call_args.kwargs['env']
                self.assertNotIn('ADDP_ONLINE_ADMIN_USER_ACCESS_TOKEN', env)
                self.assertNotIn('SYSTEM_SERVICE_CLIENT_SECRET', env)
                self.assertEqual(env['ADDP_ONLINE_TEST_USER_PASSWORD'], 'reader-private-password')
                self.assertTrue(popen.call_args.kwargs['start_new_session'])
                self.assertTrue(popen.call_args.args[0][-2].startswith('--output=' + str(control)))
                self.process.poll.return_value = 0
            kill.assert_not_called()
            self.assertFalse(control.exists())

    def test_report_missing_relogin_or_duplicate_refresh_cannot_pass(self):
        with patch.dict(ONLINE.os.environ, self.environment), patch.object(ONLINE.subprocess, 'Popen', return_value=self.process), \
             patch.object(ONLINE.os, 'killpg'):
            with REAL_BROWSER_OBSERVATION(2, '33', 'target') as browser:
                for field in ('missing', 'relogin', 'duplicate_refresh', 'wrong_principal', 'incomplete_checks'):
                    with self.subTest(field=field):
                        value = self.expected(browser)
                        if field == 'missing':
                            browser.evidence.unlink(missing_ok=True)
                        else:
                            if field == 'relogin': value['login_requests'] = 2
                            if field == 'duplicate_refresh': value['observations'][0]['refreshes'] = 2
                            if field == 'wrong_principal': value['principal_id'] = 'other'
                            if field == 'incomplete_checks': value['checks'] = value['checks'][:-1]
                            browser.evidence.write_text(json.dumps(value))
                        with self.assertRaises(ONLINE.SuiteError):
                            browser.finish()
                (browser.control / 'ready-department.json').write_text(json.dumps({'run_id': 'wrong'}))
                with self.assertRaisesRegex(ONLINE.SuiteError, 'binding'):
                    browser.wait('department')

    def test_early_exit_and_deadline_stop_private_browser_process(self):
        with patch.dict(ONLINE.os.environ, self.environment), patch.object(ONLINE.subprocess, 'Popen', return_value=self.process), \
             patch.object(ONLINE.os, 'killpg') as kill:
            with REAL_BROWSER_OBSERVATION(2, '33', 'target') as browser:
                control = browser.control
                self.process.poll.return_value = 1
                with self.assertRaisesRegex(ONLINE.SuiteError, 'observation'):
                    browser.wait('department')
                self.process.poll.return_value = None
                self.process.wait.side_effect = [ONLINE.subprocess.TimeoutExpired('playwright', 180), 0]
            self.assertEqual([call.args[1] for call in kill.call_args_list], [ONLINE.signal.SIGTERM, ONLINE.signal.SIGKILL])
            self.assertFalse(control.exists())

    def test_workspace_private_logins_exact_completion_and_no_token_inheritance(self):
        environment = dict(self.environment, ADDP_ONLINE_PG_OPERATOR_USERNAME='external-online-pg-authorizer',
                           ADDP_ONLINE_PG_OPERATOR_PASSWORD='operator-private-password')
        with patch.dict(ONLINE.os.environ, environment), patch.object(ONLINE.subprocess, 'Popen', return_value=self.process) as popen, \
             patch.object(ONLINE.os, 'killpg'):
            facts = {'boundary': {'native_target': ONLINE.table_path(1, 'metric_people')}, 'boundary_hash': 'b' * 64}
            with REAL_WORKSPACE_OBSERVATION(2, '33', 'target', 1, '35', 'owned-grant') as browser:
                expected = dict(browser.binding, schema_version='addp.pg-authorization-workspace/v1', result='passed',
                                checks=ONLINE.WORKSPACE_CHECKS, login_requests=2, preview_statuses=[200, 403])
                browser.evidence.write_text(json.dumps(expected))
                self.assertEqual(browser.finish(), expected)
                env = popen.call_args.kwargs['env']
                self.assertFalse(any('TOKEN' in key or 'SECRET' in key for key in env))
                self.assertEqual(env['ADDP_ONLINE_PG_OPERATOR_PASSWORD'], 'operator-private-password')
                self.assertIn(browser.test_name, popen.call_args.args[0])
                for fault in ('missing_check', 'wrong_grant', 'relogin', 'still_readable', 'extra_field'):
                    bad = deepcopy(expected)
                    if fault == 'missing_check': bad['checks'] = bad['checks'][:-1]
                    if fault == 'wrong_grant': bad['grant_id'] = 'unowned'
                    if fault == 'relogin': bad['login_requests'] = 3
                    if fault == 'still_readable': bad['preview_statuses'] = [200, 200]
                    if fault == 'extra_field': bad['raw_token'] = 'must-not-accept'
                    browser.evidence.write_text(json.dumps(bad))
                    with self.subTest(fault=fault), self.assertRaises(ONLINE.SuiteError):
                        browser.finish()


class PGLoadCPUWindowTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.online = self.root / 'online'
        self.online.write_text('0-3\n')
        self.writes = []
        self.fail_write = None
        self.addCleanup(patch.stopall)
        patch.object(ONLINE, 'PG_CPU_SYSFS', self.root).start()
        patch.object(ONLINE.sys, 'platform', 'linux').start()
        patch.dict(ONLINE.os.environ, ADDP_ONLINE_HOSTED='1', GITHUB_ACTIONS='true',
                   ADDP_ONLINE_ARTIFACT_DIR=directory.name).start()
        patch.object(ONLINE.subprocess, 'run', side_effect=self.write_cpu).start()

    def write_cpu(self, argv, *, input, timeout, check, **kwargs):
        self.assertEqual(argv, ['sudo', '-n', 'tee', str(self.root / 'cpu3/online')])
        self.assertEqual(timeout, 5)
        self.assertTrue(check)
        self.writes.append(input)
        if input == self.fail_write:
            raise ONLINE.subprocess.CalledProcessError(1, argv)
        self.online.write_text('0-3\n' if input == '1\n' else '0-2\n')

    def test_four_vcpus_are_observed_without_writing_cpu_state(self):
        with ONLINE.pg_load_cpu_window('4'):
            self.assertEqual(self.online.read_text(), '0-3\n')
        self.assertEqual(self.writes, [])
        self.assertEqual((self.root / 'cpu-arm.txt').read_text(),
                         'scope=single_target_load\nrequested_vcpus=4\nbefore=0-3\n'
                         'during_start=0-3\nduring_end=0-3\nafter=0-3\n')

    def test_three_vcpus_are_restored_when_sampling_is_interrupted(self):
        with self.assertRaises(KeyboardInterrupt):
            with ONLINE.pg_load_cpu_window('3'):
                self.assertEqual(self.online.read_text(), '0-2\n')
                raise KeyboardInterrupt()
        self.assertEqual(self.writes, ['0\n', '1\n'])
        self.assertEqual(self.online.read_text(), '0-3\n')
        self.assertIn('during_end=0-2\nafter=0-3\n', (self.root / 'cpu-arm.txt').read_text())

    def test_switch_and_restore_failures_do_not_pass(self):
        for failed_write, expected_after in (('0\n', '0-3'), ('1\n', '0-2')):
            with self.subTest(failed_write=failed_write):
                self.fail_write = failed_write
                entered = False
                with self.assertRaisesRegex(ONLINE.SuiteError, 'CPU switch failed'):
                    with ONLINE.pg_load_cpu_window('3'):
                        entered = True
                self.assertEqual(entered, failed_write == '1\n')
                self.assertIn(f'after={expected_after}\n', (self.root / 'cpu-arm.txt').read_text())


class PGReadLoadTest(unittest.TestCase):
    def setUp(self):
        observation = patch.object(ONLINE, 'AuditLatencyObservation').start()
        def observe(evidence, principal, *, phase):
            self.assertEqual(phase, 'load')
            evidence.update(result='passed', connection_closed=True, audit_rows=[])
            return observation.return_value
        observation.side_effect = observe
        self.audit_windows = patch.object(ONLINE, 'verify_load_audit_windows').start()
        self.server = Server()
        self.reader = self.server.client('reader')
        self.lifecycle = FixtureLifecycle(self.server.client('operator'), self.reader, 3, 2, '33', {},
            self.server.client('outsider'), Mock(), Mock(), 'external-online-consumer', 'private-password')
        self.runtime = SimpleNamespace(token='fresh-private-runtime')
        self.runtime_factory = patch.object(ONLINE, 'manager_pg_runtime', return_value=(self.runtime, '99')).start()
        self.paths = [ONLINE.table_path(2, name) for name in ('metric_people', 'pg_initial_disposable')]
        self.bindings = [(path, {'item_fingerprint': letter * 64, 'boundary_hash': 'b' * 64, 'basis_state':'complete', 'boundary':{'layout':'single','native_target':path}}, str(index))
                         for index, (path, letter) in enumerate(zip(self.paths, ('a', 'c')))]
        for path, facts, command in self.bindings:
            self.server.grants[command] = dict(request_id=command, catalog_path=path, **facts,
                recipient_type='user', recipient_id='33', action='read', revocation=None,
                expires_at='2099-01-01T00:00:00Z')
        def facts(client, path):
            return next(dict(value) for target, value, _ in self.bindings if target == path)
        patch.object(ONLINE.REGISTRATION, 'read_exact_record_authorization_facts', side_effect=facts).start()
        for key, value in [('LOAD_ROUNDS', 1), ('LOAD_SAMPLES', 20), ('LOAD_WARMUPS', 2)]:
            patch.object(ONLINE, key, value).start()
        self.addCleanup(patch.stopall)
        self.reads, self.active = [], 0
        self.lock = ONLINE.threading.Lock()
        self.fault = None
        for client in (self.reader, self.lifecycle.outsider):
            original = client.request
            def request(method, path, expected, body=None, *, client=client, original=original):
                if path != READ_CHECK:
                    return original(method, path, expected, body)
                self.assertEqual(method, 'POST')
                self.assertTrue(all(target in self.paths for target in body['targets']))
                with self.lock:
                    self.active += 1
                    self.reads.append((client is self.reader, body))
                try:
                    # Permit true thread overlap without globally patching the worker clock.
                    ONLINE.threading.Event().wait(.002)
                    allowed = client is self.reader and all(any(row['catalog_path'] == target
                        and row['revocation'] is None for row in self.server.grants.values()) for target in body['targets'])
                    payload = {'observed_at': '2026-10-22T00:00:00Z'} if allowed else {'error': 'denied'}
                    status = 200 if allowed else 403
                    if client is self.reader and self.fault:
                        if self.fault == 'transport':
                            raise ONLINE.SuiteError('private secret diagnostics')
                        if self.fault == 'wrong_status':
                            status = 403
                        if self.fault == 'time':
                            payload = {'observed_at': '2026-10-22T00:00:00'}
                        if self.fault == 'shape':
                            payload['data'] = []
                        if self.fault == 'credential':
                            self.reader.token = 'changed-private-token'
                        if self.fault == 'runtime_credential':
                            self.lifecycle.pg_runtime.token = 'changed-private-runtime'
                        if self.fault == 'context':
                            self.server.version += 1
                        if self.fault == 'grant':
                            self.server.grants['0']['expires_at'] = '2098-01-01T00:00:00Z'
                        if self.fault == 'boundary':
                            self.bindings[0][1]['boundary_hash'] = 'd' * 64
                    return SimpleNamespace(status=status, payload=payload)
                finally:
                    with self.lock:
                        self.active -= 1
            client.request = request

    def test_matrix_uses_real_distinct_targets_and_counts_operations_not_http_calls(self):
        report = {}
        before = json.dumps(self.server.grants, sort_keys=True)
        original_tokens = (self.reader.token, self.lifecycle.operator.token, self.lifecycle.outsider.token)
        self.lifecycle.pg_runtime = SimpleNamespace(token='expired-private-runtime')
        self.lifecycle.measure_read_load(report, self.bindings)
        self.runtime_factory.assert_called_once_with(self.lifecycle.login, 3)
        self.assertIs(self.lifecycle.pg_runtime, self.runtime)
        self.assertEqual((self.reader.token, self.lifecycle.operator.token, self.lifecycle.outsider.token), original_tokens)
        evidence = report['authorization_load']
        self.assertEqual(evidence['result'], 'passed')
        self.assertEqual(evidence['profile'], 'full')
        self.assertTrue(evidence['audit_observer_enabled'])
        self.assertTrue(evidence['audit_observation']['connection_closed'])
        control = evidence['outsider_control']
        self.assertEqual(set(control), {'started_unix_ns', 'finished_unix_ns', 'status'})
        self.assertEqual(control['status'], 403)
        self.assertLessEqual(control['started_unix_ns'], control['finished_unix_ns'])
        self.assertEqual(sum(not reader for reader, _ in self.reads), 1)
        self.assertEqual([(cell['mode'], cell['concurrency_limit']) for cell in evidence['cells']],
            [('single_target', 1), ('single_target', 5), ('single_target', 10),
             ('two_target_batch', 1), ('two_target_batch', 5), ('two_target_batch', 10), ('two_target_separate', 1)])
        for cell in evidence['cells']:
            self.assertEqual(cell['sample_count'], 20)
            row = cell['rounds'][0]
            self.assertEqual(len(row['requests']), 22)
            self.assertEqual(sum(sample['warmup'] for sample in row['requests']), 2)
            self.assertEqual(row['http_attempted_count'], 22 * cell['http_requests_per_operation'])
            self.assertGreater(row['observed_operations_per_second'], 0)
            if cell['concurrency_limit'] > 1:
                self.assertGreater(row['peak_in_flight'], 1)
        self.assertEqual(self.active, 0)
        self.assertEqual(json.dumps(self.server.grants, sort_keys=True), before)
        self.assertTrue(all(call[1] == 'GET' for call in self.server.calls))
        self.assertNotIn('private', json.dumps(evidence))
        self.server.grants['0']['revocation'] = {'reason': 'test'}
        self.lifecycle.require_batch_denied(self.reader, self.paths)
        self.assertIsNone(self.server.grants['1']['revocation'])

    def test_cpu_profile_runs_only_the_original_single_target_cells(self):
        report = {}
        before = json.dumps(self.server.grants, sort_keys=True)
        self.lifecycle.measure_read_load(report, self.bindings, profile=ONLINE.CPU_LOAD_PROFILE)
        evidence = report['authorization_load']
        self.assertEqual(evidence['profile'], 'single_target_cpu')
        self.assertEqual(evidence['result'], 'passed')
        self.assertEqual(evidence['budget_seconds'], 90)
        self.assertEqual([(cell['mode'], cell['concurrency_limit']) for cell in evidence['cells']],
                         [('single_target', 1), ('single_target', 5), ('single_target', 10)])
        self.assertEqual([body['targets'] for reader, body in self.reads if reader], [[self.paths[0]]] * 66)
        self.assertTrue(evidence['outsider_batch_denied'])
        self.assertTrue(evidence['unchanged_identity_rules_boundary'])
        self.assertTrue(evidence['audit_observation']['connection_closed'])
        self.assertEqual(self.active, 0)
        self.assertEqual(json.dumps(self.server.grants, sort_keys=True), before)

    def test_failure_stops_without_retry_drains_threads_and_preserves_failure(self):
        for fault in ('transport', 'wrong_status', 'time', 'shape', 'credential', 'runtime_credential', 'context', 'grant', 'boundary'):
            with self.subTest(fault=fault):
                self.fault = fault
                report = {}
                with self.assertRaises(ONLINE.SuiteError):
                    self.lifecycle.measure_read_load(report, self.bindings)
                self.assertEqual(report['authorization_load']['result'], 'failed')
                self.assertEqual(self.active, 0)
                self.assertNotIn('private', json.dumps(report))
                if fault in ('transport', 'wrong_status', 'time', 'shape', 'credential'):
                    self.assertLessEqual(len(report['authorization_load']['cells'][0]['rounds'][0]['requests']), 1)
                self.reader.token = 'reader-private-token'
                self.runtime.token = 'fresh-private-runtime'
                self.server.version = 1
                self.server.grants['0']['expires_at'] = '2099-01-01T00:00:00Z'
                self.bindings[0][1]['boundary_hash'] = 'b' * 64

    def test_runtime_preparation_failure_or_changed_principal_never_starts_window(self):
        for failure in ('wrong_principal', 'authentication_failed'):
            with self.subTest(failure=failure), patch.object(ONLINE, 'AuditLatencyObservation') as observer:
                self.runtime_factory.reset_mock()
                self.runtime_factory.return_value = (self.runtime, 'unexpected')
                self.runtime_factory.side_effect = ONLINE.SuiteError('authentication failed') if failure == 'authentication_failed' else None
                with self.assertRaises(ONLINE.SuiteError):
                    self.lifecycle.measure_read_load({}, self.bindings)
                self.runtime_factory.assert_called_once_with(self.lifecycle.login, 3)
                observer.assert_not_called()
                self.assertEqual(self.reads, [])

    def test_duplicate_item_or_control_mismatch_stops_before_sampling(self):
        for bindings in ([self.bindings[0], self.bindings[0]],
                         [self.bindings[0], (self.paths[1], self.bindings[0][1], '1')],
                         [(*self.bindings[0][:2], 'wrong'), self.bindings[1]]):
            with self.subTest(bindings=bindings), self.assertRaises(ONLINE.SuiteError):
                self.lifecycle.measure_read_load({}, bindings)
        self.assertEqual(self.reads, [])

    def test_observer_failure_never_counts_as_a_valid_load_sample(self):
        with patch.object(ONLINE, 'AuditLatencyObservation') as context:
            context.return_value.__enter__.return_value.healthy.side_effect = ONLINE.SuiteError('observer failed')
            report = {}
            with self.assertRaises(ONLINE.SuiteError):
                self.lifecycle.measure_read_load(report, self.bindings)
            context.return_value.__exit__.assert_called_once()
        self.assertEqual(report['authorization_load']['result'], 'failed')
        self.assertEqual(self.reads, [])

    def test_observer_initialization_failure_retains_failure_evidence(self):
        report = {}
        with patch.object(ONLINE, 'AuditLatencyObservation') as context:
            context.return_value.__enter__.side_effect = ONLINE.SuiteError('initialization failed')
            with self.assertRaises(ONLINE.SuiteError):
                self.lifecycle.measure_read_load(report, self.bindings)
        self.assertEqual(report['authorization_load']['result'], 'failed')
        self.assertIn('audit_observation', report['authorization_load'])
        self.assertEqual(self.reads, [])

    def test_concurrent_failure_drains_all_requests_without_later_cells(self):
        original = self.reader.request
        def fail_in_second_cell(method, path, expected, body=None):
            # First cell completes 22 operations; fail only when actual load is concurrent.
            if path == READ_CHECK and sum(reader for reader, _ in self.reads) >= 22:
                self.fault = 'transport'
            return original(method, path, expected, body)
        self.reader.request = fail_in_second_cell
        report = {}
        with self.assertRaises(ONLINE.SuiteError):
            self.lifecycle.measure_read_load(report, self.bindings)
        cells = report['authorization_load']['cells']
        self.assertEqual([cell['concurrency_limit'] for cell in cells], [1, 5])
        self.assertEqual(cells[0]['result'], 'passed')
        self.assertGreater(cells[1]['failed_count'], 0)
        self.assertLessEqual(cells[1]['rounds'][0]['http_attempted_count'], 2)
        self.assertEqual(self.active, 0)

    def test_budget_and_denial_shape_fail_closed(self):
        clock = [0]
        original = self.reader.request
        def expired(method, path, expected, body=None):
            response = original(method, path, expected, body)
            if path == READ_CHECK:
                clock[0] = 100
            return response
        self.reader.request = expired
        report = {}
        with patch.object(ONLINE.time, 'monotonic', side_effect=lambda: clock[0]), self.assertRaises(ONLINE.SuiteError):
            self.lifecycle.measure_read_load(report, self.bindings)
        self.assertEqual(report['authorization_load']['failure_code'], 'read_load_budget_exceeded')
        self.assertEqual(self.active, 0)
        for payload, status in (({'error': 'denied', 'data': []}, 403),
                                ({'error': 'denied', 'error_code': 'permission_denied'}, 403),
                                ({'error': 'denied'}, 200)):
            with self.subTest(payload=payload, status=status), patch.object(self.lifecycle.outsider, 'request',
                return_value=SimpleNamespace(status=status, payload=payload)), self.assertRaises(ONLINE.SuiteError):
                self.lifecycle.require_batch_denied(self.lifecycle.outsider, self.paths)


class PGLoadAuditWindowTest(unittest.TestCase):
    def fixture(self):
        start = datetime(2026, 10, 22, tzinfo=timezone.utc).timestamp() * 1000000000
        result = {'outsider_control': {'started_unix_ns': start - 20000000,
            'finished_unix_ns': start - 10000000, 'status': 403}, 'cells': [{'rounds': [{'http_attempted_count': count,
            'requests': [{'started_unix_ns': start + offset, 'finished_unix_ns': start + offset + 10000000}]}]}
            for count, offset in ((2, 0), (1, 20000000))]}
        audits = [{'id': index, 'request_id': str(ONLINE.uuid.uuid4()), 'http_status': 200, 'created_at':
            datetime.fromtimestamp((start + offset) / 1000000000, timezone.utc).isoformat()}
            for index, offset in enumerate((1000000, 2000000, 21000000))]
        audits.append({'id': 99, 'request_id': str(ONLINE.uuid.uuid4()), 'http_status': 403,
            'created_at': datetime.fromtimestamp((start - 19000000) / 1000000000, timezone.utc).isoformat()})
        return result, audits

    def test_commit_order_is_not_individual_request_order(self):
        result, audits = self.fixture()
        ONLINE.verify_load_audit_windows(result, list(reversed(audits)))
        self.assertEqual(result['audit_correlation'], 'cell_time_windows_only_not_individual_requests')
        self.assertNotIn('request_id', result['cells'][0]['rounds'][0]['requests'][0])
        self.assertEqual(result['outsider_control']['audit_id'], 99)
        self.assertEqual(result['outsider_control']['request_id'], audits[-1]['request_id'])

    def test_denied_control_is_unique_bound_and_never_hides_extra_audits(self):
        for fault in ('missing_control', 'control_allowed', 'control_outside', 'extra_denied',
                      'sample_denied', 'unknown_control_status', 'control_window_overlap'):
            with self.subTest(fault=fault):
                result, audits = self.fixture()
                if fault == 'missing_control': audits.pop()
                elif fault == 'control_allowed': audits[-1]['http_status'] = 200
                elif fault == 'control_outside': audits[-1]['created_at'] = '2026-10-21T23:59:59+00:00'
                elif fault == 'extra_denied':
                    audits.append(dict(audits[-1], id=100, request_id=str(ONLINE.uuid.uuid4())))
                elif fault == 'sample_denied': audits[0]['http_status'] = 403
                elif fault == 'unknown_control_status': result['outsider_control']['status'] = 500
                else:
                    result['outsider_control']['finished_unix_ns'] = result['cells'][0]['rounds'][0]['requests'][0]['finished_unix_ns']
                with self.assertRaises(ONLINE.SuiteError):
                    ONLINE.verify_load_audit_windows(result, audits)

    def test_missing_duplicate_or_outside_audits_fail_closed(self):
        for fault in ('missing', 'duplicate_request', 'duplicate_id', 'outside', 'timezone'):
            with self.subTest(fault=fault):
                result, audits = self.fixture()
                if fault == 'missing':
                    audits.pop()
                elif fault == 'duplicate_request':
                    audits[1]['request_id'] = audits[0]['request_id']
                elif fault == 'duplicate_id':
                    audits[1]['id'] = audits[0]['id']
                elif fault == 'outside':
                    audits[0]['created_at'] = '2026-10-22T00:01:00+00:00'
                else:
                    audits[0]['created_at'] = '2026-10-22T00:00:00'
                with self.assertRaises(ONLINE.SuiteError):
                    ONLINE.verify_load_audit_windows(result, audits)

    def test_observation_phase_keeps_separate_file_and_bounded_query(self):
        load = ONLINE.AuditLatencyObservation({}, '33', phase='load')
        serial = ONLINE.AuditLatencyObservation({}, '33')
        self.assertEqual((load.file, load.audit_limit), ('pg-load-waits.jsonl', 2642))
        self.assertEqual((serial.file, serial.audit_limit), ('pg-audit-waits.jsonl', 1531))
        with self.assertRaises(ONLINE.SuiteError):
            ONLINE.AuditLatencyObservation({}, '33', phase='arbitrary')


def production_lineage_graph(level, execution, *, visible=True):
    def node(item_id):
        value = {'kind': 'data_item' if level == 'item' else 'field_ref', 'item_id': item_id,
                 'hidden_upstream_count': 0, 'hidden_downstream_count': 0}
        if level == 'field':
            value.update(field_name='person_id', schema_snapshot_hash='sha256:' + 'a' * 64)
        return value
    source, output = node(10), node(12)
    return {'granularity': level, 'subject': output, 'nodes': [output, source] if visible else [output],
            'edges': [{'source': source, 'target': output, 'relation_kind': 'derive', 'granularity': level,
                       'status': 'active', 'last_observed_at': '2026-11-01T00:00:00Z',
                       'evidence': {'execution_id': execution}}] if visible else [], 'truncated': False,
            'permission_filtered': not visible}


class ProductionLineageObservationTest(unittest.TestCase):
    def setUp(self):
        self.reader, self.outsider = Mock(token='unchanged'), Mock(token='outsider')
        self.probe = ONLINE.ProductionLineageObservation(self.reader, self.outsider, 10, 12, 'execution', {10: 'sha256:' + 'a' * 64, 12: 'sha256:' + 'a' * 64})

    def test_field_failure_retains_exact_predicate_without_retry_or_private_payload(self):
        def query(method, url, expected):
            level = parse_qs(urlsplit(url).query)['granularity'][0]
            graph = production_lineage_graph(level, 'execution')
            if level == 'field':
                graph['subject']['schema_snapshot_hash'] = 'private-schema-hash'
            return SimpleNamespace(status=200, payload=graph)
        self.reader.request.side_effect = query
        with self.assertRaisesRegex(ONLINE.SuiteError, 'field lineage lost the exact field and schema identity'):
            self.probe.issued()
        self.assertEqual(self.reader.request.call_count, 2)
        self.assertEqual(self.probe.diagnostic['result'], 'failed')
        self.assertEqual(self.probe.diagnostic['operation'], 'issued')
        self.assertEqual(self.probe.diagnostic['granularity'], 'field')
        self.assertEqual(self.probe.diagnostic['consumer'], 'reader')
        self.assertEqual(self.probe.diagnostic['observed_status'], 200)
        self.assertEqual(self.probe.diagnostic['assertion'], 'field_identity')
        self.assertEqual(self.probe.diagnostic['location'], 'subject')
        self.assertEqual(self.probe.diagnostic['matches'], {'field_name': True, 'schema_snapshot': False})
        self.assertNotIn('private-schema-hash', json.dumps(self.probe.diagnostic))

    def test_request_failure_preserves_original_exception_without_publishing_its_text(self):
        original = ONLINE.SuiteError('private response bearer-token and SQL password')
        self.reader.request.side_effect = original
        with self.assertRaises(ONLINE.SuiteError) as raised:
            self.probe.issued()
        self.assertIs(raised.exception, original)
        self.assertEqual(self.reader.request.call_count, 1)
        self.assertEqual(self.probe.diagnostic['assertion'], 'request_failed')
        self.assertIsNone(self.probe.diagnostic['observed_status'])
        self.assertEqual(self.probe.diagnostic['expected_status'], 200)
        self.assertNotIn(str(original), json.dumps(self.probe.diagnostic))

    def test_unknown_structure_is_only_a_boolean_in_bounded_diagnostic(self):
        graph = production_lineage_graph('item', 'execution')
        graph['private-property-name'] = 'private-content' * 10000
        self.reader.request.return_value = SimpleNamespace(status=200, payload=graph)
        with self.assertRaisesRegex(ONLINE.SuiteError, 'invalid or truncated lineage response'):
            self.probe.issued()
        observed = json.dumps(self.probe.diagnostic)
        self.assertLess(len(observed), 2000)
        self.assertNotIn('private', observed)
        self.assertEqual(self.probe.diagnostic['assertion'], 'graph_envelope')
        self.assertFalse(self.probe.diagnostic['matches']['allowed_keys'])

    def test_rejects_each_hidden_fact_and_wrong_execution(self):
        for level in ('item', 'field'):
            mutations = [
                lambda g: g.update(truncated=True),
                lambda g: g.update(permission_filtered=True),
                lambda g: g.update(permission_filtered='false'),
                lambda g: g['subject'].update(hidden_upstream_count=1),
                lambda g: g['nodes'].append(dict(g['subject'], item_id=99)),
                lambda g: g['nodes'][0].update(kind='published_service', service_id=1),
                lambda g: g['edges'][0].update(transformation='private SQL'),
                lambda g: g['edges'][0]['evidence'].update(parameters={'password': 'private'}),
                lambda g: g['edges'][0]['evidence'].update(execution_id='foreign'),
                lambda g: g['edges'][0]['source'].update(item_id=99),
                lambda g: g['edges'].append(deepcopy(g['edges'][0])),
                lambda g: g['nodes'].pop(),
            ]
            if level == 'field':
                mutations += [lambda g: g['subject'].update(field_name='other'),
                              lambda g: g['subject'].update(schema_snapshot_hash='')]
            for index, mutate in enumerate(mutations):
                graph = production_lineage_graph(level, 'execution')
                mutate(graph)
                with self.subTest(level=level, mutation=index), self.assertRaises(ONLINE.SuiteError):
                    self.probe.validate(graph, level, source_visible=True, pending=True)

    def test_withdrawal_never_accepts_old_graph_or_waits_for_acl(self):
        for level in ('item', 'field'):
            with self.assertRaises(ONLINE.SuiteError):
                self.probe.validate(production_lineage_graph(level, 'execution'), level, source_visible=False)
            hidden = production_lineage_graph(level, 'execution', visible=False)
            self.assertTrue(self.probe.validate(hidden, level, source_visible=False))
            pending = dict(hidden, permission_filtered=False)
            self.assertFalse(self.probe.validate(pending, level, source_visible=True, pending=True))
            with self.assertRaises(ONLINE.SuiteError):
                self.probe.validate(hidden, level, source_visible=True)

    def test_failures_are_not_retried_and_collection_deadline_is_bounded(self):
        self.reader.request.side_effect = ONLINE.SuiteError('authority unavailable')
        with self.assertRaisesRegex(ONLINE.SuiteError, 'authority unavailable'):
            self.probe.issued()
        self.assertEqual(self.reader.request.call_count, 1)
        self.reader.request.side_effect = lambda method, url, expected: SimpleNamespace(
            payload=dict(production_lineage_graph(parse_qs(urlsplit(url).query)['granularity'][0],
                                                 'execution', visible=False), permission_filtered=False))
        with patch.object(ONLINE.time, 'monotonic', side_effect=[0, 121]), self.assertRaisesRegex(
                ONLINE.SuiteError, 'before deadline'):
            self.probe.issued()
        self.assertTrue(all(parse_qs(urlsplit(call.args[1]).query)['granularity'] == ['item']
                            for call in self.reader.request.call_args_list))

    def test_hidden_error_cannot_contain_facts_or_wrong_denial_code(self):
        for payload in ({'error': 'absent', 'error_code': 'lineage_subject_not_found', 'item_id': 12},
                        {'error': 'no function', 'error_code': 'permission_denied'}):
            self.reader.request.return_value = SimpleNamespace(payload=payload)
            with self.assertRaises(ONLINE.SuiteError):
                self.probe.query(self.reader, 'item', expected=404)

    def test_execution_schema_evidence_is_exact_and_required(self):
        source_path, output_path = ONLINE.table_path(2, 'metric_people'), ONLINE.table_path(2, 'output')
        ref = lambda name, identity: {'locator': ONLINE.locator(2, name, identity),
            'schema_snapshot': {'hash': 'sha256:' + 'a' * 64, 'fields': [{'name': 'person_id'}]}}
        current = {'metadata': {'lineage_facts': {'schema_version': 'addp.lineage-facts/v1',
            'inputs': [ref('metric_people', 10)], 'outputs': [ref('output', 12)]}}}
        self.assertEqual(ONLINE.production_lineage_schemas(current, 2, 10, 12, source_path, output_path),
                         {10: 'sha256:' + 'a' * 64, 12: 'sha256:' + 'a' * 64})
        for change in (
            lambda value: value['metadata'].clear(),
            lambda value: value['metadata']['lineage_facts']['outputs'].append(ref('output', 12)),
            lambda value: value['metadata']['lineage_facts']['outputs'][0].update(locator=ONLINE.locator(2, 'other', 12)),
            lambda value: value['metadata']['lineage_facts']['inputs'][0]['schema_snapshot'].update(hash='invalid'),
            lambda value: value['metadata']['lineage_facts']['inputs'][0]['schema_snapshot'].update(hash='a' * 64),
            lambda value: value['metadata']['lineage_facts']['inputs'][0]['schema_snapshot'].update(hash='sha256:' + 'A' * 64),
            lambda value: value['metadata']['lineage_facts']['inputs'][0]['schema_snapshot'].update(hash='sha256:' + 'a' * 63),
            lambda value: value['metadata']['lineage_facts']['inputs'][0]['schema_snapshot'].update(fields=[]),
        ):
            value = deepcopy(current)
            change(value)
            with self.assertRaises(ONLINE.SuiteError):
                ONLINE.production_lineage_schemas(value, 2, 10, 12, source_path, output_path)
        graph = production_lineage_graph('field', 'execution')
        graph['subject']['schema_snapshot_hash'] = 'sha256:' + 'b' * 64
        with self.assertRaises(ONLINE.SuiteError):
            self.probe.validate(graph, 'field', source_visible=True)


class InitialProductionOnlineTest(unittest.TestCase):
    def setUp(self):
        self.execution = 'b9041a08-785c-48bc-bb12-c0650b720dac'
        self.command = 'c9041a08-785c-48bc-bb12-c0650b720dac'
        self.source_command = 'd9041a08-785c-48bc-bb12-c0650b720dac'
        self.facts = {'item_fingerprint': 'a' * 64, 'boundary_hash': 'b' * 64}
        self.expiry = '2030-10-20T10:00:00+00:00'
        self.calls, self.source_revoked, self.output_revoked = [], False, False
        self.bad = None
        self.reader, self.operator = Mock(), Mock()
        self.lifecycle = FixtureLifecycle(self.operator, self.reader, 3, 2, '33', {}, Mock(), Mock(), Mock(),
                                          'external-online-consumer', 'private-password')
        self.lifecycle.grants.append(self.source_command)
        self.lifecycle.grant = Mock(return_value=(self.source_command, {'expires_at': self.expiry}))
        self.lifecycle.listing = Mock(side_effect=self.listing)
        self.lifecycle.revoke = Mock(side_effect=self.revoke)
        self.lifecycle.measure_read_load = Mock(side_effect=lambda report, bindings, *, profile:
                                               report.update(authorization_load={}))
        self.lifecycle.require_batch_denied = Mock()
        self.reader.request.side_effect = self.request
        self.operator.request.side_effect = self.request
        self.lifecycle.outsider.request.return_value = SimpleNamespace(status=404, payload={
            'error': 'not found', 'error_code': 'lineage_subject_not_found'})
        patch.object(ONLINE, 'item', side_effect=lambda client, engine, name: {
            'id': 10 if name == 'metric_people' else 12, 'node_id': 7}).start()
        patch.object(ONLINE.REGISTRATION, 'read_exact_record_authorization_facts', return_value=self.facts).start()
        self.preview = patch.object(ONLINE, 'preview', side_effect=self.read).start()
        patch.object(ONLINE.time, 'sleep').start()
        self.addCleanup(patch.stopall)

    def row(self):
        row = dict(request_id=self.command, approval_mode='task_production', producer_owner='transfer',
                   production_execution_id=self.execution, catalog_path=self.path, recipient_type='user', recipient_id='33',
                   operator_principal_id='33', action='read',  expiry_mode='at_time',
                   expires_at=self.expiry, revocation={'reason': 'test'} if self.output_revoked else None,
                   issuer_principal_id='55', issuer_membership_id='66', **self.facts)
        if self.bad:
            row.update(self.bad)
        return row

    def request(self, method, url, expected, body=None, **kwargs):
        self.calls.append((method, url))
        status, result = 200, {}
        if url.endswith('/data-items?page=1&page_size=100'):
            result = {'data': [], 'total': 0, 'page': 1, 'page_size': 100}
        elif '/lineage/graph?' in url:
            query = parse_qs(urlsplit(url).query)
            if query.get('granularity') == ['field'] and query.get('schema_snapshot_hash') != ['sha256:' + 'a' * 64]:
                raise ONLINE.SuiteError('field query without proven schema returned HTTP 400')
            if query['subject_kind'] == ['published_service']:
                status, result = 403, {'error': 'forbidden'}
            elif self.output_revoked or (query['item_id'] == ['10'] and self.source_revoked):
                status, result = 404, {'error': 'not found', 'error_code': 'lineage_subject_not_found'}
            else:
                result = production_lineage_graph(query['granularity'][0], self.execution,
                                                  visible=not self.source_revoked)
        elif url.endswith('/items?branch=public'):
            result = []
        elif method == 'POST' and url.endswith('/task-definitions'):
            self.assertFalse(body['auto_scan_metadata'])
            self.assertEqual(body['config']['target']['policy'], {'apply_mode': 'replace'})
            self.path = ONLINE.table_path(2, body['config']['target']['name'])
            status, result = 201, {'id': 91}
        elif url.endswith('/91/start'):
            result = {'execution_id': self.execution}
        elif url.endswith('/91/executions?page_size=100'):
            result = {'total': 1, 'data': [{'execution_id': self.execution, 'task_id': 91}]}
        elif url.endswith('/executions/' + self.execution):
            result = {'execution_id': self.execution, 'task_id': 91, 'status': 'success',
                      'records_read': 2, 'records_written': 2,
                      'metadata': {'initial_authorization': {'status': 'issued'}, 'lineage_facts': {
                          'schema_version': 'addp.lineage-facts/v1',
                          'inputs': [{'locator': ONLINE.locator(2, 'metric_people', 10),
                                      'schema_snapshot': {'hash': 'sha256:' + 'a' * 64, 'fields': [{'name': 'person_id'}]}}],
                          'outputs': [{'locator': ONLINE.locator(2, self.path['segments'][-1]['name'], 12),
                                       'schema_snapshot': {'hash': 'sha256:' + 'a' * 64, 'fields': [{'name': 'person_id'}]}}]}}}
        elif url.endswith('/scan/runs?page_size=100'):
            result = {'total': 1, 'items': [{'parent_execution_id': self.execution, 'status': 'success',
                'execution_id': 'e9041a08-785c-48bc-bb12-c0650b720dac', 'source': 'transfer', 'triggered_by': 33,
                'scan_context': {'engine_id': 2, 'scan_depth': 'basic'},
                'metadata': {'items_scanned': 1, 'catalog_nodes_scanned': 0}}]}
        elif method == 'GET' and url.endswith('/task-definitions/91'):
            status = 404
        elif method != 'DELETE':
            self.fail('unexpected production request ' + url)
        self.assertIn(status, expected)
        return SimpleNamespace(status=status, payload=result)

    def listing(self, **options):
        path = getattr(self, 'path', None)
        exact_search = path and options.get('table_search') == path['segments'][-1]['name']
        if exact_search or (path and options.get('catalog_path') == path):
            rows = [self.row()]
            if options.get('history') and options.get('state') != 'active' and not exact_search:
                # Formal path history also includes a covering ancestor Grant.
                rows.append(dict(request_id='ancestor-node-grant', approval_mode='independent',
                                 catalog_path={'engine_id': 2, 'segments': [{'type': 'schema', 'name': 'public'}]},
                                 node_recursive=True, recipient_type='user', recipient_id='33',
                                 revocation={'reason': 'prior isolated node scenario'}))
            if options.get('state') == 'active' and self.output_revoked:
                rows = []
            if options.get('state') == 'revoked' and not self.output_revoked:
                rows = []
            if not options.get('history') and self.output_revoked:
                rows = []
        else:
            rows = [] if self.source_revoked else [{'request_id': self.source_command}]
        return {'total': len(rows), 'data': rows}

    def revoke(self, command):
        self.calls.append(('revoke', command))
        if command == self.source_command:
            self.source_revoked = True
        else:
            self.assertEqual(command, self.command)
            self.output_revoked = True

    def read(self, client, target, allowed, expected=None):
        source = '/metric_people?' in target
        actual = (not self.source_revoked if source else not self.output_revoked) and client is self.reader
        self.assertEqual(allowed, actual)
        if allowed:
            self.assertEqual(expected, 2)

    def test_initial_output_checks_actual_reads_and_cleans_only_owned_task(self):
        report = {'checks': []}
        self.lifecycle.production_flow(report)
        self.assertEqual(report['checks'], ONLINE.PRODUCTION_CHECKS + ONLINE.LINEAGE_CHECKS)
        self.assertTrue(report['lineage_visibility']['history_uses_current_visibility'])
        lineage_calls = [url for method, url in self.calls if '/lineage/graph?' in url]
        self.assertEqual(len(lineage_calls), 11)
        self.assertEqual(sum('as_of=' in url for url in lineage_calls), 2)
        self.assertIn(self.command, self.lifecycle.grants)
        self.assertEqual(self.preview.call_count, 5)
        self.lifecycle.cleanup()
        self.assertIn(('DELETE', '/api/v1/transfer/task-definitions/91'), self.calls)
        self.assertIn(('GET', '/api/v1/transfer/task-definitions/91'), self.calls)
        self.assertEqual(report['initial_production']['scan_depth'], 'basic')
        bindings = self.lifecycle.measure_read_load.call_args.args[1]
        self.assertEqual([(path, command) for path, _, command in bindings],
                         [(self.lifecycle.path, self.source_command), (self.path, self.command)])
        self.lifecycle.require_batch_denied.assert_called_once_with(self.reader, [self.lifecycle.path, self.path])
        self.assertTrue(report['authorization_load']['mixed_withdrawn_batch_denied'])

    def test_cpu_window_contains_only_load_sampling_before_withdrawal(self):
        inside = False
        load = self.lifecycle.measure_read_load.side_effect
        revoke = self.lifecycle.revoke.side_effect

        @ONLINE.contextmanager
        def cpu_window(arm):
            nonlocal inside
            self.assertEqual(arm, '3')
            self.assertFalse(self.source_revoked)
            inside = True
            try:
                yield
            finally:
                inside = False

        def measure(report, bindings, *, profile):
            self.assertTrue(inside)
            self.assertEqual(profile, ONLINE.CPU_LOAD_PROFILE)
            load(report, bindings, profile=profile)

        def withdraw(command):
            self.assertFalse(inside)
            revoke(command)

        self.lifecycle.measure_read_load.side_effect = measure
        self.lifecycle.revoke.side_effect = withdraw
        with patch.object(ONLINE, 'pg_load_cpu_window', side_effect=cpu_window) as window:
            self.lifecycle.production_flow({'checks': []}, cpu_arm='3')
        window.assert_called_once_with('3')
        self.assertTrue(self.source_revoked and self.output_revoked)

    def test_output_candidate_search_is_literal_and_still_rejects_wrong_full_path(self):
        self.lifecycle.production_flow({'checks': []})
        searches = [call.kwargs for call in self.lifecycle.listing.call_args_list
                    if call.kwargs.get('history')]
        self.assertEqual(len(searches), 4)
        for query in searches:
            self.assertEqual(query['table_search'], self.path['segments'][-1]['name'])
            self.assertNotIn('catalog_path', query)
        self.bad = {'catalog_path': dict(self.path, segments=[
            {'type': 'schema', 'name': 'another_schema'}, self.path['segments'][-1]])}
        with self.assertRaisesRegex(ONLINE.SuiteError, 'foreign output Grant'):
            self.lifecycle.collect_production_grants()

    def test_output_search_uses_existing_history_filter_without_path_or_extra_request(self):
        self.operator.request.side_effect = None
        self.operator.request.return_value = SimpleNamespace(payload={'total': 0, 'data': []})
        result = ONLINE.Lifecycle.listing(self.lifecycle, history=True, state='revoked',
                                         table_search='pg_initial_100%_literal')
        self.assertEqual(result, {'total': 0, 'data': []})
        self.operator.request.assert_called_once()
        method, url, expected = self.operator.request.call_args.args
        self.assertEqual((method, expected), ('GET', (200,)))
        self.assertTrue(urlsplit(url).path.endswith('/access_grants/history'))
        self.assertEqual(parse_qs(urlsplit(url).query), {
            'table_search': ['pg_initial_100%_literal'], 'recipient_type': ['user'],
            'recipient_id': ['33'], 'page_size': ['100'], 'state': ['revoked']})

    def test_initial_grant_rejects_wrong_target_origin_source_or_expiry(self):
        for invalid in ({'approval_mode': 'independent'}, {'producer_owner': 'develop'},
                        {'production_execution_id': 'f9041a08-785c-48bc-bb12-c0650b720dac'},
                        {'recipient_id': '34'}, {'operator_principal_id': '35'}, {'issuer_principal_id': '33'},
                        {'boundary_hash': 'c' * 64},
                        {'expires_at': '2031-10-20T10:00:00Z'}):
            self.bad = invalid
            with self.subTest(invalid=invalid), self.assertRaises(ONLINE.SuiteError):
                self.lifecycle.production_flow({'checks': []})

    def test_lineage_failure_keeps_original_cleanup_and_never_marks_pass(self):
        original = self.request
        def failed(method, url, expected, body=None, **kwargs):
            if '/lineage/graph?' in url:
                raise ONLINE.SuiteError('lineage failed')
            return original(method, url, expected, body, **kwargs)
        self.reader.request.side_effect = failed
        report = {'checks': ['preceding_check_passed']}
        with self.assertRaisesRegex(ONLINE.SuiteError, 'lineage failed'):
            self.lifecycle.production_flow(report)
        self.assertEqual(report['checks'], ['preceding_check_passed'])
        self.assertEqual(report['phase'], 'production_lineage_visibility')
        self.assertEqual(report['lineage_diagnostic']['assertion'], 'request_failed')
        self.assertEqual(report['lineage_diagnostic']['operation'], 'issued')
        self.lifecycle.cleanup()
        self.assertTrue(self.source_revoked and self.output_revoked)

    def test_load_failure_keeps_source_and_output_owned_for_final_cleanup(self):
        self.lifecycle.measure_read_load.side_effect = ONLINE.SuiteError('load failed')
        with self.assertRaisesRegex(ONLINE.SuiteError, 'load failed'):
            self.lifecycle.production_flow({'checks': []})
        self.assertFalse(self.source_revoked or self.output_revoked)
        self.lifecycle.cleanup()
        self.assertTrue(self.source_revoked and self.output_revoked)

    def test_unknown_start_response_cleanup_recovers_by_owned_task_execution(self):
        original = self.request
        def lost(method, url, expected, body=None, **kwargs):
            result = original(method, url, expected, body, **kwargs)
            if url.endswith('/91/start'):
                raise ONLINE.SuiteError('response lost')
            return result
        self.reader.request.side_effect = lost
        with self.assertRaisesRegex(ONLINE.SuiteError, 'response lost'):
            self.lifecycle.production_flow({'checks': []})
        self.lifecycle.cleanup()
        self.assertTrue(self.source_revoked and self.output_revoked)
        self.assertIn(self.command, self.lifecycle.grants)
        self.assertLess(self.calls.index(('revoke', self.source_command)),
                        self.calls.index(('GET', '/api/v1/transfer/task-definitions/91/executions?page_size=100')))

    def test_cleanup_refuses_foreign_execution_grant(self):
        self.bad = {'production_execution_id': 'f9041a08-785c-48bc-bb12-c0650b720dac'}
        with self.assertRaises(ONLINE.SuiteError):
            self.lifecycle.production_flow({'checks': []})
        with self.assertRaises(ONLINE.SuiteError):
            self.lifecycle.cleanup()
        self.assertFalse(self.output_revoked)


class CentralScanServer:
    """HTTP fixture for controller behavior, not a substitute for Hosted evidence."""
    def __init__(self, fault=None):
        self.tasks, self.runs, self.calls = {}, {}, []
        self.fault = fault
        self.cancelled = set()
        self.rules_changed = False

    def client(self, actor):
        return SimpleNamespace(request=lambda *a, **kw: self.request(actor, *a, **kw))

    def request(self, actor, method, path, expected=(200,), body=None, **kwargs):
        self.calls.append((actor, method, path, deepcopy(body)))
        route = urlsplit(path).path
        if actor != 'operator':
            if self.fault == 'denial_creates_execution':
                identity = str(uuid.uuid4())
                self.runs[identity] = {'execution_id': identity, 'source_task_id': '1', 'status': 'failed'}
            payload, status = {'error_code': 'permission_denied', 'error': 'denied'}, 403
        elif route == '/api/v1/meta/scan/tasks' and method == 'GET':
            payload, status = list(deepcopy(self.tasks).values()), 200
        elif route == '/api/v1/meta/scan/tasks' and method == 'POST':
            task = dict(body, id=len(self.tasks)+1, tenant_id=7, created_by=31,
                        parameters={'scan_depth': body['scan_depth'], 'force': body.get('force', False)})
            self.tasks[task['id']] = task
            if self.fault == 'unknown_create':
                self.fault = None
                raise ONLINE.SuiteError('unknown creation outcome')
            payload, status = deepcopy(task), 201
        elif route == '/api/v1/meta/scan/runs':
            task = parse_qs(urlsplit(path).query)['task_id'][0]
            rows = [deepcopy(run) for run in self.runs.values() if run['source_task_id'] == task]
            payload, status = {'items': rows, 'total': len(rows)}, 200
        elif route.startswith('/api/v1/meta/scan/tasks/'):
            task = int(route.split('/')[6])
            if route.endswith('/trigger'):
                identity = str(uuid.uuid4())
                run = dict(execution_id=identity, source_task_id=str(task), tenant_id=7, module='meta',
                           task_type='scan', triggered_by=31, scan_context={'engine_id':9,'scan_depth':'basic'},
                           status='success', completed_at='2026-11-01T00:00:01Z',
                           metadata={'items_scanned':2,'catalog_nodes_scanned':1,'fields_scanned':0})
                if self.fault == 'wrong_actor': run['triggered_by'] = 33
                if self.fault == 'generic_failure': run.update(status='failed',error_details={'category':'execution_failed'})
                self.runs[identity] = run
                self.tasks[task].update(last_execution_id=identity,last_execution_status=run['status'])
                if self.fault == 'source_rule_change': self.rules_changed = True
                payload, status = {'execution_id':identity}, 200
            elif method == 'PUT':
                if body.get('scan_depth') != 'basic':
                    if self.fault == 'denied_update_persists': self.tasks[task]['parameters']['scan_depth'] = 'deep'
                    payload, status = {'error_code':'permission_denied'},403
                else:
                    if self.fault != 'pause_not_persisted': self.tasks[task].update(body)
                    self.tasks[task]['parameters'] = {'scan_depth':body['scan_depth'],'force':body.get('force',False)}
                    payload, status = deepcopy(self.tasks[task]),200
            elif method == 'DELETE':
                if self.fault == 'delete_failure': raise ONLINE.SuiteError('delete failed')
                del self.tasks[task]
                payload, status = {},200
            else: raise AssertionError((method,path))
        elif route.startswith('/api/v1/meta/executions/'):
            identity = route.split('/')[5]
            if route.endswith('/cancel'):
                self.cancelled.add(identity)
                self.runs[identity].update(status='cancelled',completed_at='2026-11-01T00:00:02Z')
                payload, status = deepcopy(self.runs[identity]),202
            else: payload, status = deepcopy(self.runs[identity]),200
        else: raise AssertionError((actor,method,path))
        if status not in expected: raise ONLINE.SuiteError(f'returned HTTP {status}')
        return SimpleNamespace(payload=payload,status=status)


class CentralScanControllerTest(unittest.TestCase):
    def scenario(self, fault=None):
        server = CentralScanServer(fault)
        life = SimpleNamespace(operator=server.client('operator'), reader=server.client('reader'),
            outsider=server.client('outsider'),engine=9,tenant=7,paths=['public/people'],recipients={('user','33')})
        life.listing=lambda **kw: {'data':[{'inspection':{'state':'changed'}}] if server.rules_changed else [],
                                  'total':1 if server.rules_changed else 0}
        return server,ONLINE.MetaCollectionScenario(life,'31','central-fixture')

    def test_repeated_basic_needs_management_but_no_approval_api(self):
        server,scenario=self.scenario()
        report={'checks':[]}
        scenario.run(report)
        self.assertEqual(report['checks'],ONLINE.COLLECTION_CHECKS)
        self.assertEqual(len(server.runs),3)
        self.assertTrue(all('qualification' not in path for _,_,path,_ in server.calls))
        self.assertTrue(all(run['triggered_by']==31 for run in server.runs.values()))
        scenario.cleanup()
        self.assertFalse(server.tasks)

    def test_wrong_actor_generic_failure_and_source_rule_change_fail_closed(self):
        for fault in ('wrong_actor','generic_failure','source_rule_change','denial_creates_execution','denied_update_persists'):
            with self.subTest(fault=fault):
                server,scenario=self.scenario(fault)
                with self.assertRaises(ONLINE.SuiteError): scenario.run({'checks':[]})
                scenario.cleanup()
                self.assertFalse(server.tasks)

    def test_unknown_creation_is_owned_before_post_and_recovered_for_cleanup(self):
        server,scenario=self.scenario('unknown_create')
        with self.assertRaises(ONLINE.SuiteError):scenario.create_task('_unknown')
        self.assertTrue(server.tasks)
        scenario.cleanup()
        self.assertFalse(server.tasks)

    def test_cleanup_cancels_owned_running_execution_and_keeps_history(self):
        server,scenario=self.scenario()
        task=scenario.create_task('_active')
        identity=str(uuid.uuid4())
        server.runs[identity]={'execution_id':identity,'source_task_id':str(task['id']),'status':'running'}
        scenario.cleanup()
        self.assertEqual(server.cancelled,{identity})
        self.assertEqual(server.runs[identity]['status'],'cancelled')
        self.assertFalse(server.tasks)

    def test_cleanup_never_deletes_foreign_recovery_match(self):
        server,scenario=self.scenario()
        task=scenario.create_task('_foreign')
        server.tasks[task['id']]['tenant_id']=8
        # An unknown outcome may not turn a same-name foreign task into owned data.
        with self.assertRaises(ONLINE.SuiteError):scenario.cleanup()
        self.assertTrue(server.tasks)
        self.assertFalse(any(method=='DELETE' for _,method,_,_ in server.calls))

    def test_cleanup_accepts_the_omitted_empty_schedule_from_the_scan_task_dto(self):
        server, scenario = self.scenario()
        task = scenario.create_task('_empty_schedule')
        original = scenario.life.operator.request
        def without_empty_schedule(method, path, expected, body=None, **kwargs):
            response = original(method, path, expected, body, **kwargs)
            if method == 'GET' and path == '/api/v1/meta/scan/tasks':
                for row in response.payload:
                    if row.get('schedule') == '':
                        del row['schedule']
            return response
        scenario.life.operator.request = without_empty_schedule
        scenario.cleanup()
        self.assertNotIn(task['id'], server.tasks)

    def test_cleanup_failure_is_not_reported_as_success(self):
        for fault in ('delete_failure','pause_not_persisted'):
            with self.subTest(fault=fault):
                server,scenario=self.scenario(fault)
                task=scenario.create_task('_cleanup')
                server.tasks[task['id']]['enabled']=True
                with self.assertRaises(ONLINE.SuiteError):scenario.cleanup()
                self.assertTrue(server.tasks)

    def test_cleanup_does_not_treat_a_null_schedule_as_an_omitted_empty_schedule(self):
        server, scenario = self.scenario()
        scenario.create_task('_null_schedule')
        original = scenario.life.operator.request
        def null_schedule(method, path, expected, body=None, **kwargs):
            response = original(method, path, expected, body, **kwargs)
            if method == 'GET' and path == '/api/v1/meta/scan/tasks':
                for row in response.payload:
                    row['schedule'] = None
            return response
        scenario.life.operator.request = null_schedule
        with self.assertRaisesRegex(ONLINE.SuiteError, 'collection pause/cancel cleanup failed'):
            scenario.cleanup()

    def test_cancelled_terminal_must_preserve_exact_admitted_count(self):
        server,scenario=self.scenario()
        task=scenario.create_task('_cancelled')
        identity,attempt=scenario.start_execution(task['id'],'cancelled')
        server.runs[identity]['status']='cancelled'
        server.tasks[task['id']]['last_execution_status']='cancelled'
        result=scenario.observe_execution(task['id'],identity,'cancelled',attempt,admitted_items=2)
        self.assertEqual(result['status'],'cancelled')
        for key,value in [('items_scanned',3),('catalog_nodes_scanned',2),('fields_scanned',1)]:
            old=server.runs[identity]['metadata'][key]
            server.runs[identity]['metadata'][key]=value
            with self.assertRaises(ONLINE.SuiteError):scenario.observe_execution(task['id'],identity,'cancelled',attempt,admitted_items=2)
            server.runs[identity]['metadata'][key]=old
        scenario.cleanup()

    def test_inflight_current_source_enumeration_accepts_one_workspace_probe(self):
        server, scenario = self.scenario()
        original = scenario.life.operator.request

        def running_request(method, path, expected=(200,), body=None, **kwargs):
            response = original(method, path, expected, body, **kwargs)
            if path.endswith('/trigger'):
                run = server.runs[response.payload['execution_id']]
                run['status'] = 'running'
                run.pop('completed_at')
            elif path.endswith('/cancel'):
                server.tasks[int(response.payload['source_task_id'])]['last_execution_status'] = 'cancelled'
                response.payload['status'] = 'running'
            return response

        scenario.life.operator.request = running_request
        barrier = Mock()
        barrier.baseline = {'reset_at': 'same', 'calls': dict.fromkeys(ONLINE.SOURCE_CATEGORIES, 0)}
        delta = {'namespaces': 1, 'tables': 1, 'workspace_detection': 1, 'other': 0}
        counts = {'reset_at': 'same', 'calls': delta}
        barrier.counts.return_value = counts
        blocked = {'pid': 185}
        barrier.wait_blocked.return_value = blocked
        row = PGSourceConnectionEvidenceTest().row
        events = [row(category='namespaces'), row(category='protocol_empty', kind='empty_query'),
                  row(category='workspace_detection'), row(category='tables')]
        observation = ONLINE.source_connection_summary(events, delta, blocked)
        barrier.connection_observation.return_value = observation
        report = {'checks': [], 'meta_collection': {'scheduled': {'executions': {'repeat': {'items_scanned': 2}}}}}
        with patch.object(ONLINE, 'PGCollectionReadBarrier', return_value=barrier):
            scenario.run_inflight(report)
        evidence = report['meta_collection']['inflight']
        self.assertEqual(evidence['source_call_delta'], delta)
        self.assertTrue(evidence['connection_observation']['verified'])
        self.assertIn('meta_central_cancel_stops_next_catalog', report['checks'])
        scenario.cleanup()
        self.assertFalse(server.tasks)
        self.assertEqual(barrier.close.call_count, 2)

    def test_inflight_extra_source_call_retains_connection_evidence_and_still_fails(self):
        server, scenario = self.scenario()
        original = scenario.life.operator.request

        def running_request(method, path, expected=(200,), body=None, **kwargs):
            response = original(method, path, expected, body, **kwargs)
            if path.endswith('/trigger'):
                run = server.runs[response.payload['execution_id']]
                run['status'] = 'running'
                run.pop('completed_at')
            elif path.endswith('/cancel'):
                server.tasks[int(response.payload['source_task_id'])]['last_execution_status'] = 'cancelled'
                response.payload['status'] = 'running'  # The admitted read finishes after release.
            return response

        scenario.life.operator.request = running_request
        barrier = Mock()
        barrier.baseline = {'reset_at': 'same', 'calls': dict.fromkeys(ONLINE.SOURCE_CATEGORIES, 0)}
        delta = {'namespaces': 1, 'tables': 1, 'workspace_detection': 2, 'other': 1}
        counts = {'reset_at': 'same', 'calls': delta}
        barrier.counts.return_value = counts
        blocked = {'pid': 185}
        barrier.wait_blocked.return_value = blocked
        row = PGSourceConnectionEvidenceTest().row
        events = [row(category='namespaces'), row(), row(category='workspace_detection'),
                  row(category='workspace_detection'), row('system', 'other', 299, 'version_probe', '-123')]
        observation = ONLINE.source_connection_summary(events, delta, blocked)
        barrier.connection_observation.return_value = observation
        report = {'checks': [], 'meta_collection': {'scheduled': {'executions': {'repeat': {'items_scanned': 2}}}}}
        with patch.object(ONLINE, 'PGCollectionReadBarrier', return_value=barrier):
            with self.assertRaisesRegex(ONLINE.SuiteError, 'source read beyond admitted enumeration'):
                scenario.run_inflight(report)
        evidence = report['meta_collection']['inflight']
        self.assertEqual(evidence.get('connection_observation'), observation)
        self.assertEqual(evidence['source_call_delta'], delta)
        self.assertFalse(report['checks'])
        barrier.connection_observation.assert_called_once_with(barrier.baseline, counts, blocked)
        self.assertIn(barrier, scenario.source_barriers)
        scenario.cleanup()
        self.assertFalse(server.tasks)
        barrier.close.assert_called_once_with()

class PGSourceConnectionEvidenceTest(unittest.TestCase):
    def row(self, module='meta', category='tables', pid=185, kind='unclassified', query_id='12'):
        return {'module': module, 'category': category, 'kind': kind, 'pid': pid,
                'session_id': 'abcdef01.123', 'at': '2030-01-01T00:00:01+00:00', 'query_id': query_id}

    def test_source_evidence_distinguishes_health_probe_without_subtracting_it(self):
        rows = [self.row('system', 'other', 200, 'version_probe', '-123'), self.row()]
        result = ONLINE.source_connection_summary(rows, {'tables': 1, 'other': 1}, {'pid': 185})
        self.assertTrue(result['reconciled'])
        self.assertTrue(result['blocked_pid_matched'])
        self.assertEqual(result['by_module']['system']['other'], 1)
        self.assertEqual(result['observed_calls']['other'], 1)
        self.assertEqual(result['events'], rows)

    def test_unknown_or_missing_records_and_second_enumeration_cannot_pass(self):
        cases = [([self.row('unknown')], {'tables': 1}, {'pid': 185}),
                 ([], {'tables': 1}, {'pid': 185}),
                 ([self.row(pid=999)], {'tables': 1}, {'pid': 185}),
                 ([self.row(), self.row(pid=999)], {'tables': 2}, {'pid': 185})]
        for rows, delta, blocked in cases:
            with self.subTest(rows=rows):
                result = ONLINE.source_connection_summary(rows, delta, blocked)
                self.assertFalse(result['verified'])

    def test_rejects_raw_fields_truncation_and_untrusted_identifiers(self):
        for row in [dict(self.row(), query='secret'), dict(self.row(), module='private token'),
                    dict(self.row(), module=[]), dict(self.row(), kind={}), dict(self.row(), at=None),
                    dict(self.row(), pid=True), dict(self.row(), session_id='secret/../path'),
                    dict(self.row(), query_id='private query')]:
            with self.subTest(row=row), self.assertRaises(ONLINE.SuiteError):
                ONLINE.source_connection_summary([row], {'tables': 1}, None)
        with self.assertRaises(ONLINE.SuiteError):
            ONLINE.source_connection_summary([self.row()] * 257, {'tables': 257}, None)

    def test_zero_source_repeat_is_distinct_from_missing_query_snapshot(self):
        result = ONLINE.source_connection_summary([], {}, None)
        self.assertTrue(result['verified'])
        with self.assertRaises(ONLINE.SuiteError):
            ONLINE.source_connection_summary([], {'other': -1}, None)

    def test_empty_protocol_is_retained_separately_and_zero_query_id_is_not_an_exemption(self):
        ping = self.row('system', 'protocol_empty', 299, 'empty_query', '0')
        version = self.row('system', 'other', 299, 'version_probe', '-123')
        result = ONLINE.source_connection_summary([ping, version], {'other': 1}, None)
        self.assertTrue(result['verified'])
        self.assertEqual(result['events'], [ping, version])
        self.assertEqual(result['protocol_empty_calls'], {'system': 1})
        self.assertEqual(result['observed_calls']['other'], 1)
        self.assertEqual(result['record_count'], 2)
        unknown_zero = self.row('system', 'other', 299, 'unclassified', '0')
        result = ONLINE.source_connection_summary([unknown_zero, version], {'other': 1}, None)
        self.assertFalse(result['verified'])
        self.assertEqual(result['observed_calls']['other'], 2)
        self.assertEqual(result['protocol_empty_calls'], {})
        result = ONLINE.source_connection_summary([dict(ping, module='unknown')], {}, None)
        self.assertFalse(result['verified'])

    def test_empty_query_classification_cannot_hide_sql_category_or_unknown_kind(self):
        for row in (self.row('system', 'other', kind='empty_query', query_id='0'),
                    self.row('meta', 'other', kind='empty_comment_ping', query_id='0'),
                    self.row('system', 'protocol_empty', kind='unclassified', query_id='0')):
            with self.subTest(row=row), self.assertRaises(ONLINE.SuiteError):
                ONLINE.source_connection_summary([row], {}, None)

    def test_comment_ping_preserves_inflight_sql_delta_and_unknown_origin_rejection(self):
        ping = self.row('meta', 'protocol_empty', 185, 'empty_comment_ping', '0')
        table = self.row('meta', 'tables', 185)
        result = ONLINE.source_connection_summary([ping, table], {'tables': 1}, {'pid': 185})
        self.assertTrue(result['verified'])
        self.assertEqual(result['events'], [ping, table])
        self.assertEqual(result['observed_calls']['other'], 0)
        self.assertEqual(result['protocol_empty_calls'], {'meta': 1})
        self.assertFalse(ONLINE.source_connection_summary([dict(ping, module='unknown'), table],
                                                         {'tables': 1}, {'pid': 185})['verified'])


class PGSourceConnectionObservationTest(unittest.TestCase):
    def setUp(self):
        self.barrier = ONLINE.PGCollectionReadBarrier()
        self.env = patch.dict(ONLINE.os.environ, {'ADDP_ONLINE_PG_SOURCE_PREFIX': 'pg_auth_0123456789abcdef'})
        self.env.start()
        self.addCleanup(self.env.stop)

    def test_checkpoint_requires_owned_complete_log_and_preserves_byte_offset(self):
        base = {'path': 'pg_source_private/statements.json', 'size': 120, 'complete': True}
        for value in (dict(base, path='/private/secret'), dict(base, size=True), dict(base, size=-1),
                      dict(base, complete=False)):
            with self.subTest(value=value), patch.object(self.barrier, 'query', return_value=value), self.assertRaises(ONLINE.SuiteError):
                self.barrier.begin_observation()
            self.assertIsNone(self.barrier.log_offset)
        with patch.object(self.barrier, 'query', return_value=base) as query:
            self.barrier.begin_observation()
            self.assertEqual(self.barrier.log_offset, 120)
            self.assertIn('pg_read_binary_file', query.call_args.args[0])
        with patch.dict(ONLINE.os.environ, {'ADDP_ONLINE_PG_SOURCE_PREFIX': 'foreign'}), patch.object(self.barrier, 'query') as query:
            with self.assertRaises(ONLINE.SuiteError): self.barrier.begin_observation()
            query.assert_not_called()

    def test_completed_projection_waits_for_collector_and_advances_only_complete_window(self):
        self.barrier.log_offset = 120
        empty = {'bytes': 0, 'complete': True, 'count': 0, 'events': []}
        row = PGSourceConnectionEvidenceTest().row()
        ready = {'bytes': 440, 'complete': True, 'count': 1, 'events': [row]}
        with patch.object(self.barrier, 'query', side_effect=[empty, ready]) as query, \
             patch.object(ONLINE.time, 'sleep') as sleep, patch.object(ONLINE.time, 'monotonic', return_value=0):
            evidence = self.barrier.connection_observation({'calls': {}}, {'calls': {'tables': 1}}, {'pid': 185})
        self.assertTrue(evidence['verified'])
        self.assertEqual(evidence['events'], [row])
        self.assertEqual(self.barrier.log_offset, 560)
        self.assertEqual(query.call_count, 2)
        sleep.assert_called_once_with(.05)
        sql = query.call_args.args[0]
        self.assertIn("j->>'user'='metric_reader'", sql)
        self.assertIn("j->>'dbname'='metric_fixture'", sql)
        self.assertIn('(statement|execute [^:]+)', sql)
        self.assertIn('LIMIT 257', sql)
        self.assertNotIn('parse [', sql)
        self.assertNotIn('message', json.dumps(evidence))

    def test_incomplete_oversized_or_unexpected_output_cannot_advance_cursor(self):
        base = {'bytes': 100, 'complete': True, 'count': 0, 'events': []}
        for value in (dict(base, bytes=262145), dict(base, count=1), dict(base, complete=False),
                      dict(base, complete=1), dict(base, bytes=True), dict(base, raw='private SQL'),
                      dict(base, count=257, events=[PGSourceConnectionEvidenceTest().row()] * 257)):
            self.barrier.log_offset = 120
            with self.subTest(value=value), patch.object(self.barrier, 'query', return_value=value), \
                 patch.object(ONLINE.time, 'monotonic', side_effect=[0, 3]), self.assertRaises(ONLINE.SuiteError):
                self.barrier.connection_observation({'calls': {}}, {'calls': {}})
            self.assertEqual(self.barrier.log_offset, 120)

    def test_missing_events_keep_counter_mismatch_visible_instead_of_returning_success(self):
        self.barrier.log_offset = 120
        sample = {'bytes': 0, 'complete': True, 'count': 0, 'events': []}
        with patch.object(self.barrier, 'query', return_value=sample), \
             patch.object(ONLINE.time, 'monotonic', side_effect=[0, 3]):
            evidence = self.barrier.connection_observation({'calls': {}}, {'calls': {'other': 1}})
        self.assertFalse(evidence['verified'])
        self.assertFalse(evidence['reconciled'])
        self.assertEqual(evidence['observed_calls']['other'], 0)

    def test_generated_sql_classifies_only_exact_driver_empty_pings(self):
        self.barrier.log_offset = 0
        sample = {'bytes': 0, 'complete': True, 'count': 0, 'events': []}
        with patch.object(self.barrier, 'query', return_value=sample) as query:
            self.barrier.connection_observation({'calls': {}}, {'calls': {}})
        # Execute the actual generated portable CASE expressions, not a Python
        # replica. Full JSON-log acquisition remains covered by Hosted PG T4.
        match = ONLINE.re.search(r"'kind',(CASE.*?END),\s*'category',(CASE.*?END)\) ORDER BY ordinal",
                                 query.call_args.args[0], ONLINE.re.S)
        self.assertIsNotNone(match)
        cases = {';': ('empty_query', 'protocol_empty'),
                 '-- ping': ('empty_comment_ping', 'protocol_empty'),
                 'SELECT version()': ('version_probe', 'other')}
        for value in ('', ' ;', '; ', ' -- ping', '-- ping ', '-- ping\nSELECT 1',
                      '-- ping\r\nSELECT 1', '; SELECT 1', '-- ping-other', '-- other', 'SELECT 1'):
            cases[value] = ('unclassified', 'other')
        db = sqlite3.connect(':memory:')
        self.addCleanup(db.close)
        db.create_function('btrim', 1, lambda value: value.strip(' '))
        for value, expected in cases.items():
            with self.subTest(value=value):
                actual = db.execute('SELECT ' + match[1] + ',' + match[2] + ' FROM (SELECT ? AS sql)',
                                    (value,)).fetchone()
                self.assertEqual(actual, expected)


class PGCollectionBarrierTest(unittest.TestCase):
    def setUp(self):
        self.barrier = ONLINE.PGCollectionReadBarrier()

    def test_refresh_barrier_only_accepts_exact_owned_table_set(self):
        for tables in ((), ('metric_people', 'metric_people'), ('metric_people;DROP SCHEMA public',),
                       ('other_table',), ['metric_people']):
            with self.subTest(tables=tables), patch.object(self.barrier, 'admit') as admit:
                with self.assertRaises(ONLINE.SuiteError):
                    self.barrier.open(tables=tables)
                admit.assert_not_called()
        with patch.object(self.barrier, 'admit', side_effect=RuntimeError('admitted fixed fixture')):
            with self.assertRaisesRegex(RuntimeError, 'admitted fixed fixture'):
                self.barrier.open(tables=('metric_people', 'metric_events'))

    def test_refuses_personal_context_before_any_docker_operation(self):
        with patch.dict(ONLINE.os.environ, {}, clear=True), patch.object(ONLINE.subprocess, 'run') as run:
            with self.assertRaises(ONLINE.SuiteError): self.barrier.open()
            run.assert_not_called()

    def test_source_query_is_container_bound_read_only_bounded_and_never_leaks_transport_text(self):
        self.barrier.container = 'a' * 64
        with patch.object(ONLINE.subprocess, 'run', return_value=SimpleNamespace(returncode=0, stdout='{"value":1}')) as run:
            self.assertEqual(self.barrier.query('SELECT 1;'), {'value': 1})
            args, options = run.call_args
            self.assertIn(self.barrier.container, args[0])
            self.assertIn('metric_fixture', args[0])
            self.assertIn('default_transaction_read_only=on', options['env']['PGOPTIONS'])
            self.assertEqual(options['timeout'], 6)
            self.assertEqual(options['stderr'], ONLINE.subprocess.DEVNULL)
        with patch.object(ONLINE.subprocess, 'run', side_effect=ONLINE.subprocess.TimeoutExpired('private details', 6)):
            with self.assertRaisesRegex(ONLINE.SuiteError, '^source barrier query transport failed$'):
                self.barrier.query('SELECT 1;')

    def test_foreign_container_never_creates_schema_or_opens_lock(self):
        env = {'GITHUB_ACTIONS': 'true', 'RUNNER_OS': 'Linux', 'ADDP_ONLINE_TEST': '1', 'ADDP_ONLINE_HOST': '1',
               'ADDP_ONLINE_HOSTED': '1', 'POSTGRES_DB': 'addp_online', 'ONLINE_SUITE': ONLINE.SUITE}
        owner = {'Id': 'a' * 64, 'Config': {'Labels': {'com.addp.online-fixture': 'personal'},
                 'Env': ['POSTGRES_DB=metric_fixture']}, 'State': {'Running': True}, 'NetworkSettings': {'Ports': {}}}
        with patch.dict(ONLINE.os.environ, env, clear=True), patch.object(ONLINE.sys, 'platform', 'linux'), \
             patch.object(ONLINE.Path, 'exists', return_value=False), \
             patch.object(ONLINE.subprocess, 'run', return_value=SimpleNamespace(stdout=json.dumps(owner))), \
             patch.object(self.barrier, 'query') as query, patch.object(ONLINE.subprocess, 'Popen') as popen:
            with self.assertRaises(ONLINE.SuiteError): self.barrier.open()
            query.assert_not_called()
            popen.assert_not_called()

    def test_partial_source_creation_is_owned_before_failure_and_cleanup_is_precise(self):
        env = {'GITHUB_ACTIONS': 'true', 'RUNNER_OS': 'Linux', 'ADDP_ONLINE_TEST': '1', 'ADDP_ONLINE_HOST': '1',
               'ADDP_ONLINE_HOSTED': '1', 'POSTGRES_DB': 'addp_online', 'ONLINE_SUITE': ONLINE.SUITE}
        owner = {'Id': 'a' * 64, 'Config': {'Labels': {'com.addp.online-fixture': 'metric'},
                 'Env': ['POSTGRES_DB=metric_fixture']}, 'State': {'Running': True}, 'NetworkSettings': {
                 'Ports': {'5432/tcp': [{'HostIp': '127.0.0.1', 'HostPort': '55433'}]}}}
        created, statements = [], []
        def query(sql, **kwargs):
            statements.append(sql)
            if 'CREATE SCHEMA' in sql:
                self.assertTrue(self.barrier.schema_owned)
                created.append(True)
                raise ONLINE.SuiteError('unknown committed creation')
            if 'DROP TABLE' in sql:
                self.assertIn(self.barrier.schema + '.canary', sql)
                self.assertNotIn('CASCADE', sql)
                created.clear()
                return {'dropped': True}
            if 'to_regnamespace' in sql: return {'exists': bool(created)}
            if 'pg_stat_activity' in sql: return {'sessions': 0}
            self.fail('unexpected source cleanup query')
        with patch.dict(ONLINE.os.environ, env, clear=True), patch.object(ONLINE.sys, 'platform', 'linux'), \
             patch.object(ONLINE.Path, 'exists', return_value=False), \
             patch.object(ONLINE.subprocess, 'run', return_value=SimpleNamespace(stdout=json.dumps(owner))), \
             patch.object(self.barrier, 'query', side_effect=query):
            with self.assertRaises(ONLINE.SuiteError): self.barrier.open()
            self.barrier.close()
            self.assertTrue(self.barrier.closed and self.barrier.released)
            self.assertFalse(created)
            self.barrier.close()
            self.assertEqual(sum('DROP TABLE' in s for s in statements), 1)

    def test_ambiguous_blocked_reader_and_lock_residual_are_never_passing_observations(self):
        self.barrier.pid = 123
        self.barrier.process = Mock()
        self.barrier.process.poll.return_value = None
        with patch.object(self.barrier, 'query', return_value={'at': 'time', 'blocked': [{'pid': 1}, {'pid': 2}]}):
            with self.assertRaises(ONLINE.SuiteError): self.barrier.wait_blocked()
        self.barrier.container, self.barrier.process = 'a' * 64, None
        with patch.object(self.barrier, 'query', return_value={'sessions': 1}):
            with self.assertRaises(ONLINE.SuiteError): self.barrier.release()
        self.assertFalse(self.barrier.released)

    def test_statistics_cannot_hide_invalid_counts_and_release_has_bounded_process_cleanup(self):
        with patch.object(self.barrier, 'query', return_value={'reset_at': 'same', 'calls': {'tables': -1}}):
            with self.assertRaises(ONLINE.SuiteError): self.barrier.counts()
        process = self.barrier.process = Mock()
        process.poll.side_effect = [None, None]
        process.wait.side_effect = [ONLINE.subprocess.TimeoutExpired('owned lock', 5), 0]
        with self.assertRaises(ONLINE.subprocess.TimeoutExpired): self.barrier.release()
        process.kill.assert_called_once_with()
        process.stdin.close.assert_called_once_with()
        process.stdout.close.assert_called_once_with()
        self.assertIsNone(self.barrier.process)

    def test_source_statistics_preserve_each_other_statement_without_exposing_sql(self):
        rows = [{'query_id': '-123', 'top_level': True, 'kind': 'version_probe', 'calls': 8},
                {'query_id': '456', 'top_level': False, 'kind': 'unclassified', 'calls': 1}]
        value = {'reset_at': 'same', 'calls': {'tables': 3, 'other': 9},
                 'other_statement_count': 2, 'other_statements': rows}
        with patch.object(self.barrier, 'query', return_value=value) as query:
            self.assertEqual(self.barrier.counts(), value)
        sql = query.call_args.args[0]
        self.assertIn('AS MATERIALIZED', sql)
        self.assertIn("btrim(query) = 'SELECT version()'", sql)
        self.assertIn('queryid::text', sql)
        self.assertIn('LIMIT 128', sql)
        self.assertIn("rolname='metric_reader'", sql)
        self.assertIn('datname=current_database()', sql)
        self.assertIn("COUNT(DISTINCT lower(c.relname))", sql)
        self.assertIn("lower(c.relname) IN", sql)
        self.assertNotIn('SELECT version()', json.dumps(value))

    def test_source_other_statement_diagnostics_reject_truncation_duplicates_and_raw_fields(self):
        row = {'query_id': '-123', 'top_level': True, 'kind': 'version_probe', 'calls': 1}
        base = {'reset_at': 'same', 'calls': {'other': 1}, 'other_statement_count': 1, 'other_statements': [row]}
        values = [dict(base, other_statement_count=2), dict(base, other_statements=[]),
                  dict(base, query='private SQL'),
                  dict(base, calls={'other': 2}), dict(base, other_statements=[row, row], other_statement_count=2, calls={'other': 2}),
                  dict(base, other_statements=[dict(row, query='private SQL')]),
                  dict(base, other_statements=[dict(row, query_id='private SQL')]),
                  dict(base, other_statements=[dict(row, kind='private SQL')]),
                  dict(base, other_statements=[dict(row, kind={})]),
                  dict(base, other_statements=[dict(row, calls=True)]),
                  dict(base, other_statements=[dict(row, top_level=1)]),
                  dict(base, other_statement_count=129, other_statements=[row] * 129)]
        for value in values:
            with self.subTest(value=value), patch.object(self.barrier, 'query', return_value=value), self.assertRaises(ONLINE.SuiteError):
                self.barrier.counts()



class PGConnectionProbeControlTest(unittest.TestCase):
    def setUp(self):
        self.context = {'principal': {'id': '91', 'type': 'user'},
            'context': {'type': 'tenant', 'tenant_id': '3'},
            'token': {'type': 'first_party_access_token'},
            'authorization': {'role_assignments': [{'role_key': 'tenant.infrastructure_administrator',
                'scope': {'type': 'tenant', 'tenant_id': '3'},
                'permissions': ['system.engine.read', 'system.engine.execute']}]}}
        self.engine = {'id': 2, 'tenant_id': 3, 'engine_type': 'postgresql', 'version': 1,
                       'connection_info': {'host': '127.0.0.1', 'port': 55433, 'database': 'metric_fixture', 'user': 'metric_reader'}}
        self.before = {'reset_at': 'same', 'calls': {'other': 9}, 'other_statement_count': 2,
            'other_statements': [{'query_id': '-123', 'top_level': True, 'kind': 'version_probe', 'calls': 8},
                                 {'query_id': '456', 'top_level': True, 'kind': 'unclassified', 'calls': 1}]}
        self.after = deepcopy(self.before)
        self.after['calls']['other'] += 1
        self.after['other_statements'][0]['calls'] += 1
        self.calls, self.response, self.fault = [], {'success': True}, None
        self.client = SimpleNamespace(token='provisioner-private-token', request=self.request)
        self.life = SimpleNamespace(tenant=3, engine=2, base='/api/v1/system/engines/2')
        self.scenario = ONLINE.MetaCollectionScenario(self.life, '31', 'probe-fixture')
        self.scenario.source_snapshot = Mock(return_value='unchanged source rules')
        self.barrier = Mock()
        self.connection_events = [PGSourceConnectionEvidenceTest().row('system', 'protocol_empty', 299, 'empty_query', '0'),
                                  PGSourceConnectionEvidenceTest().row('system', 'other', 299, 'version_probe', '-123')]
        self.barrier.connection_observation.return_value = ONLINE.source_connection_summary(self.connection_events, {'other': 1}, None)
        self.barrier.counts.side_effect = lambda: deepcopy(self.before if not self.calls else self.after)
        self.report = {'checks': [], 'principals': {'operator': '31', 'reader': '33'}, 'meta_collection': {}}

    def request(self, method, path, expected, body=None):
        if path.endswith('/auth/context'): return SimpleNamespace(payload=deepcopy(self.context))
        if path.endswith('/test'):
            self.calls.append((method, path, body))
            if self.fault == 'transport': raise ONLINE.SuiteError('unknown probe response')
            return SimpleNamespace(status=200, payload=self.response)
        self.assertEqual((method, path), ('GET', '/api/v1/system/engines/2'))
        return SimpleNamespace(payload=deepcopy(self.engine))

    def run_control(self):
        with patch.object(ONLINE, 'PGCollectionReadBarrier', return_value=self.barrier):
            self.scenario.run_probe_control(self.report, self.client)

    def test_one_formal_probe_is_a_separate_control_and_keeps_unknown_other_counted(self):
        self.run_control()
        self.assertEqual(self.calls, [('POST', '/api/v1/system/engines/2/test', None)])
        self.barrier.admit.assert_called_once_with()
        self.barrier.open.assert_not_called()
        self.barrier.close.assert_called_once_with()
        self.assertIn(self.barrier, self.scenario.source_barriers)
        self.assertEqual(self.report['checks'], ['pg_connection_probe_other_increment_identified'])
        evidence = self.report['meta_collection']['connection_probe_control']
        self.assertEqual(evidence['source_call_delta'], {'namespaces': 0, 'tables': 0, 'workspace_detection': 0, 'other': 1})
        self.assertEqual(evidence['statement_increments'], [{'query_id': '-123', 'top_level': True,
                                                            'kind': 'version_probe', 'calls': 1}])
        self.assertTrue(evidence['source_rules_unchanged'] and evidence['identity_unchanged'])
        self.assertNotIn('private-token', json.dumps(self.report))
        self.assertNotIn('connection_info', json.dumps(self.report))

    def test_probe_requires_exact_empty_ping_and_version_pair_without_discarding_records(self):
        for fault in ('duplicate_ping', 'missing_ping', 'different_pid', 'different_session', 'wrong_query_id',
                      'unclassified_zero', 'unknown_module', 'wrong_order'):
            with self.subTest(fault=fault):
                self.setUp()
                events = deepcopy(self.connection_events)
                if fault == 'duplicate_ping': events.insert(0, deepcopy(events[0]))
                elif fault == 'missing_ping': events.pop(0)
                elif fault == 'different_pid': events[0]['pid'] += 1
                elif fault == 'different_session': events[0]['session_id'] = 'abcdef01.456'
                elif fault == 'wrong_query_id': events[1]['query_id'] = '-999'
                elif fault == 'unclassified_zero': events[0].update(category='other', kind='unclassified')
                elif fault == 'unknown_module': events[0]['module'] = 'unknown'
                elif fault == 'wrong_order': events.reverse()
                self.barrier.connection_observation.return_value = ONLINE.source_connection_summary(events, {'other': 1}, None)
                with self.assertRaises(ONLINE.SuiteError): self.run_control()
                self.assertFalse(self.report['checks'])
                self.assertEqual(self.report['meta_collection']['connection_probe_control']['connection_observation']['events'], events)
                self.assertIn(self.barrier, self.scenario.source_barriers, 'failed probe must remain owned for finally cleanup')
                self.assertEqual(self.calls, [('POST', '/api/v1/system/engines/2/test', None)])

    def test_wrong_identity_or_engine_refused_before_probe_and_statistics(self):
        mutations = [lambda: self.context['context'].update(tenant_id='9'),
            lambda: self.context['principal'].update(type='service_principal'),
            lambda: self.context['principal'].update(id='33'),
            lambda: self.context['authorization']['role_assignments'][0].update(role_key='custom.operator'),
            lambda: self.context['authorization']['role_assignments'][0].update(permissions=['system.engine.read']),
            lambda: self.engine.update(id=99), lambda: self.engine.update(engine_type='mysql'),
            lambda: self.engine.update(tenant_id=9), lambda: self.engine.update(version=0),
            lambda: self.engine['connection_info'].update(database='personal')]
        for mutate in mutations:
            with self.subTest(mutate=mutate):
                self.setUp(); mutate()
                with self.assertRaises(ONLINE.SuiteError): self.run_control()
                self.assertFalse(self.calls)
                self.barrier.counts.assert_not_called()

    def test_no_call_extra_unknown_reset_and_counter_replacement_never_pass(self):
        mutations = [lambda: self.after.update(reset_at='reset'),
            lambda: self.after.update(calls={'other': 9}),
            lambda: self.after['calls'].update(other=11),
            lambda: self.after['calls'].update(tables=1),
            lambda: self.after['other_statements'][1].update(calls=2),
            lambda: self.after['other_statements'][0].update(kind='unclassified'),
            lambda: self.after['other_statements'][0].update(top_level=False),
            lambda: self.after['other_statements'].pop()]
        for mutate in mutations:
            with self.subTest(mutate=mutate):
                self.setUp(); mutate()
                with self.assertRaises(ONLINE.SuiteError): self.run_control()
                self.assertEqual(len(self.calls), 1)
                self.assertFalse(self.report['checks'])
                self.assertIn(self.barrier, self.scenario.source_barriers)
                self.assertIn('source_counter_observed', self.report['meta_collection']['connection_probe_control'])

    def test_unknown_or_failed_response_is_not_retried_and_remains_owned(self):
        for fault in ('transport', 'false', 'wrong_shape'):
            with self.subTest(fault=fault):
                self.setUp()
                if fault == 'transport': self.fault = fault
                else: self.response = {'success': False} if fault == 'false' else {'data': {'success': True}}
                with self.assertRaises(ONLINE.SuiteError): self.run_control()
                self.assertEqual(len(self.calls), 1)
                self.assertFalse(self.report['checks'])
                self.assertIn(self.barrier, self.scenario.source_barriers)
                self.assertIn('source_counter_observed', self.report['meta_collection']['connection_probe_control'])

    def test_failed_control_uses_original_cleanup_without_native_creation_or_rule_writes(self):
        self.fault = 'transport'
        with self.assertRaises(ONLINE.SuiteError): self.run_control()
        self.scenario.recover_tasks = Mock(return_value=[])
        self.scenario.cleanup()
        self.barrier.release.assert_called_once_with()
        self.barrier.close.assert_called_once_with()
        self.barrier.open.assert_not_called()
        self.assertEqual(self.calls, [('POST', '/api/v1/system/engines/2/test', None)])
        self.assertFalse(self.scenario.tasks or self.scenario.executions)

    def test_rules_identity_and_engine_drift_are_not_passing_controls(self):
        for kind in ('rules', 'identity', 'engine'):
            with self.subTest(kind=kind):
                self.setUp()
                original = self.request
                def request(method, path, expected, body=None):
                    result = original(method, path, expected, body)
                    if path.endswith('/test'):
                        if kind == 'rules': self.scenario.source_snapshot.return_value = 'changed'
                        if kind == 'identity': self.context['authorization']['authorization_version'] = '2'
                        if kind == 'engine': self.engine['version'] = 2
                    return result
                self.client.request = request
                with self.assertRaises(ONLINE.SuiteError): self.run_control()
                self.assertFalse(self.report['checks'])
                self.assertEqual(len(self.calls), 1)


if __name__ == '__main__':
    unittest.main()


class MetadataAccessServer(Server):
    entry_id = '553f9868-9021-4d23-bae2-43d5a9fbc030'

    def __init__(self, fault=None):
        super().__init__(fault)
        self.decisions = {}
        self.version = 1

    @staticmethod
    def facts(path):
        people = path['segments'][-1]['name'] == 'metric_people'
        return {'item_fingerprint': ('a' if people else 'c') * 64,
                'boundary_hash': ('b' if people else 'd') * 64}

    def visible(self, kind, name):
        active = [g for key, g in self.grants.items() if g['revocation'] is None and key not in self.expired_grants]
        if self.fault == 'outsider_metadata_leak' and kind == 'outsider' and active: return True
        return kind == 'reader' and any(g['recipient_type'] == 'user' and g['recipient_id'] == '33'
            and g['catalog_path']['segments'][-1]['name'] == name for g in active)

    def client(self, kind):
        client = super().client(kind)
        original = client.request
        def request(method, url, expected, body=None, **kwargs):
            path = urlsplit(url).path
            if path.startswith('/api/v1/meta/'):
                self.calls.append((kind, method, path, body))
                values = []
                for number, name in [(10, 'metric_people'), (11, 'metric_events')]:
                    if not self.visible(kind, name): continue
                    facts = self.facts(ONLINE.table_path(2, name))
                    row = {'id': number, 'tenant_id': 3, 'engine_id': 2, 'node_id': 1, 'name': name,
                           'full_name': 'public.' + name, 'item_type': 'table', 'fingerprint': facts['item_fingerprint'],
                           'scanned_depth': 'basic', 'attributes': {'schema_version': 1, 'item': {'data_type': 'table'}}}
                    if self.fault == 'metadata_stats_leak': row['row_count'] = 2
                    if self.fault == 'metadata_nested_content_leak': row['attributes']['type_info'] = {'table': {'fields': [{'name': 'id', 'comment': 'private'}]}}
                    if self.fault == 'metadata_identity_changed': row['fingerprint'] = 'f' * 64
                    values.append(row)
                status, payload = 200, values
                if path.startswith('/api/v1/meta/items/'):
                    matches = [row for row in values if str(row['id']) == path.rsplit('/', 1)[-1]]
                    status, payload = (200, matches[0]) if matches else (404, {'error': 'not found'})
                    if status == 200:
                        payload = dict(payload, engine_name='Disposable PostgreSQL')
                if status not in expected: raise ONLINE.SuiteError('unexpected metadata status')
                return SimpleNamespace(status=status, payload=payload)
            if '/api/v1/catalog/' in path:
                self.calls.append((kind, method, path, body))
                status, payload = 200, {}
                if path.endswith('/sharing_decisions'):
                    assert kind == 'business' and body['action'] == 'metadata_read'
                    self.decisions[body['decision_id']] = deepcopy(body)
                    payload, status = dict(body, id=body['decision_id'], confirmed_by='36',
                        item_fingerprint='c' * 64, boundary_hash='d' * 64), 201
                    if self.fault == 'business_action_changed': payload['action'] = 'read'
                    if self.fault == 'confirmation_creates_grant': self.issue('unrequested', body['decision_id'])
                elif path.endswith('/sharing_fulfillments'):
                    assert kind == 'operator'
                    if 'action' in body:
                        status, payload = 400, {'error': 'invalid request'}
                        if self.fault == 'action_override_accepted': status, payload = 202, {'state': 'pending'}
                    else:
                        key = body['request_id']
                        if key not in self.grants: self.issue(key, body['decision_id'])
                        elif self.fault == 'metadata_replay_restores': self.grants[key]['revocation'] = None
                        payload = {'request_id': key, 'state': 'accepted'}
                        if self.fault == 'business_wrong_receipt': payload['request_id'] = 'wrong-request'
                        if self.fault == 'business_lost_response': raise ONLINE.SuiteError('lost metadata fulfillment response')
                elif '/sharing_fulfillments/' in path:
                    payload = dict(self.grants[path.rsplit('/', 1)[-1]], state='accepted')
                    if self.fault == 'business_settled_action_changed': payload['action'] = 'read'
                else:
                    payload = {'id': self.entry_id, 'version': '2'}
                if status not in expected: raise ONLINE.SuiteError('unexpected metadata Catalog status')
                return SimpleNamespace(status=status, payload=payload)
            result = original(method, url, expected, body, **kwargs)
            if method == 'GET' and path.endswith('/history'):
                for row in result.payload['data']:
                    if row.get('approval_mode') == 'catalog':
                        if self.fault == 'business_grant_action_changed': row['action'] = 'read'
                        if self.fault == 'business_grant_recipient_changed': row['recipient_id'] = '34'
                        if self.fault == 'business_grant_boundary_changed': row['boundary_hash'] = 'f' * 64
                        if self.fault == 'business_grant_expiry_changed': row['expires_at'] = '2099-01-01T00:00:00Z'
            if method == 'POST' and path.endswith('/revoke') and self.fault == 'read_withdrawal_clears_metadata':
                for row in self.grants.values():
                    if row['action'] == 'metadata_read': row['revocation'] = {'reason': 'wrong overreach'}
            if method == 'POST' and path.endswith('/access_grants') and body['action'] == 'metadata_read' and self.fault == 'metadata_lost_response':
                raise ONLINE.SuiteError('lost metadata issuance response')
            if method == 'POST' and path.endswith('/access_grants') and body['action'] == 'metadata_read' and self.fault == 'direct_action_changed':
                result.payload['action'] = 'read'
            if method == 'GET' and path.endswith('/history') and 'state=expired' in url and self.fault == 'expiry_manually_revoked':
                for row in result.payload['data']: row['revocation'] = {'reason': 'wrong expiry'}
            if kind == 'reader' and path == '/api/v1/manager/preview' and self.fault == 'metadata_allows_content':
                active = any(g['revocation'] is None and key not in self.expired_grants for key, g in self.grants.items())
                if active and result.status == 403: return SimpleNamespace(status=200, payload={'preview_type': 'table', 'data': {'rows': [{'private': 'value'}]}})
            return result
        client.request = request
        return client

    def issue(self, key, decision_id):
        decision = self.decisions[decision_id]
        row = dict(decision, request_id=key, catalog_request_id=key, approval_mode='catalog',
            engine_id='2', operator_principal_id='35', catalog_path=ONLINE.table_path(2, 'metric_events'),
            item_fingerprint='c' * 64, boundary_hash='d' * 64, revocation=None,
            granted_at='2026-10-16T01:00:00Z')
        self.grants[key] = row


class PGMetadataAccessTest(unittest.TestCase):
    def run_flow(self, fault=None):
        server = MetadataAccessServer(fault)
        life = FixtureLifecycle(server.client('operator'), server.client('reader'), 3, 2, '33',
            {'department': '41', 'project_group': '51'}, server.client('outsider'), server.client('coordinator'),
            server.client('login'), 'external-online-consumer', 'private-password')
        report = {'checks': [], 'principals': {'operator': '35'},
                  'catalog_approval': {'entry_id': server.entry_id}}
        self.last_server, self.last_life, self.last_report = server, life, report
        counter = itertools.count()
        with patch.object(ONLINE.REGISTRATION, 'read_exact_record_authorization_facts',
                          side_effect=lambda actor, path: server.facts(path)), \
             patch.object(ONLINE.time, 'sleep'), patch.object(ONLINE.time, 'monotonic', side_effect=lambda: next(counter)):
            try:
                life.metadata_access_flow(report, server.client('business'), '36')
            finally:
                life.cleanup()
        return server, life, report

    def test_separate_metadata_and_content_and_business_approval_keep_one_identity_and_cleanup(self):
        server, life, report = self.run_flow()
        self.assertEqual(report['checks'], ONLINE.METADATA_CHECKS)
        self.assertTrue(report['metadata_access']['same_credential'])
        self.assertEqual(len(life.grants), 4)
        self.assertFalse(any(g['revocation'] is None and key not in server.expired_grants for key, g in server.grants.items()))
        commands = [row for row in server.calls if row[1] == 'POST' and row[2].endswith('/sharing_fulfillments')]
        self.assertEqual(commands[0][3]['action'], 'read')
        self.assertEqual(set(commands[1][3]), {'request_id', 'decision_id'})
        self.assertEqual(commands[1][3], commands[-1][3])
        self.assertNotIn('private-token', json.dumps(report))
        self.assertNotIn('person_id', json.dumps(report))

    def test_leaks_wrong_binding_and_replay_cannot_pass(self):
        for fault in ['metadata_stats_leak', 'metadata_nested_content_leak', 'metadata_identity_changed',
                      'metadata_allows_content', 'read_withdrawal_clears_metadata', 'never_expire',
                      'outsider_metadata_leak', 'direct_action_changed', 'expiry_manually_revoked',
                      'business_action_changed', 'business_grant_action_changed', 'business_grant_recipient_changed',
                      'business_grant_boundary_changed', 'business_grant_expiry_changed',
                      'business_wrong_receipt', 'business_settled_action_changed',
                      'confirmation_creates_grant', 'action_override_accepted', 'metadata_replay_restores']:
            with self.subTest(fault=fault), self.assertRaises(ONLINE.SuiteError):
                self.run_flow(fault)

    def test_lost_responses_preserve_pre_registered_command_and_target_cleanup(self):
        for fault in ['metadata_lost_response', 'business_lost_response']:
            with self.subTest(fault=fault):
                with self.assertRaises(ONLINE.SuiteError): self.run_flow(fault)
                self.assertTrue(self.last_life.grants)
                self.assertFalse(any(row['revocation'] is None and key not in self.last_server.expired_grants
                                     for key, row in self.last_server.grants.items()))
                if fault == 'business_lost_response':
                    self.assertIn(ONLINE.table_path(2, 'metric_events'), self.last_life.paths)

    def test_metadata_diagnostics_capture_boundary_error_without_sensitive_payload(self):
        report = {'phase': 'metadata_access_boundary', 'metadata_access': {}}
        client = Mock()
        client.request.side_effect = ONLINE.SuiteError(
            'GET /api/v1/meta/items returned HTTP 503 (authorization_service_unavailable)')
        with ONLINE.MetadataBoundaryJournal(report, [('reader', client)]):
            with self.assertRaises(ONLINE.SuiteError):
                client.request('GET', '/api/v1/meta/items?token=private-token', (200,),
                               {'access_token': 'private-token', 'catalog_path': 'secret'})
        row = report['metadata_access']['diagnostics']['boundaries'][0]
        self.assertEqual(row['phase'], 'metadata_access_boundary')
        self.assertEqual(row['status'], 503)
        self.assertEqual(row['error_code'], 'authorization_service_unavailable')
        self.assertEqual(row['path'], '/api/v1/meta/items')
        self.assertEqual(row['request_keys'], ['access_token', 'catalog_path'])
        self.assertNotIn('private-token', json.dumps(report))

    def test_metadata_entry_snapshot_records_bounded_baseline(self):
        server = MetadataAccessServer()
        life = FixtureLifecycle(server.client('operator'), server.client('reader'), 3, 2, '33',
            {'department': '41', 'project_group': '51'}, server.client('outsider'), server.client('coordinator'),
            server.client('login'), 'external-online-consumer', 'private-password')
        report = {'metadata_access': {}}
        with patch.dict(ONLINE.os.environ, {'META_URL': 'http://127.0.0.1:1'}, clear=False), \
             patch.object(ONLINE.REGISTRATION, 'read_exact_record_authorization_facts',
                          side_effect=lambda actor, path: server.facts(path)):
            life.metadata_entry_snapshot(report)
        snapshot = report['metadata_access']['diagnostics']['snapshots'][0]
        self.assertEqual(snapshot['active_grant_status'], 'ok')
        self.assertEqual(snapshot['active_grant_count'], 0)
        self.assertEqual(snapshot['authorization_facts_status'], 'ok')
        self.assertTrue(snapshot['authorization_facts']['boundary_hash_present'])
        self.assertEqual(snapshot['meta_ready_status'], 'error')
        self.assertNotIn('private-password', json.dumps(report))

    def test_metadata_flow_preserves_entry_and_boundary_diagnostics_on_failure(self):
        server = MetadataAccessServer()
        life = FixtureLifecycle(server.client('operator'), server.client('reader'), 3, 2, '33',
            {'department': '41', 'project_group': '51'}, server.client('outsider'), server.client('coordinator'),
            server.client('login'), 'external-online-consumer', 'private-password')
        report = {'checks': [], 'principals': {'operator': '35'},
                  'catalog_approval': {'entry_id': server.entry_id}}
        reader = server.client('reader')
        original = reader.request
        def fail_at_context(method, url, expected, body=None, **kwargs):
            if url.endswith('/auth/context'):
                raise ONLINE.SuiteError(
                    'GET /api/v1/system/auth/context returned HTTP 503 (authorization_facts_unavailable)')
            return original(method, url, expected, body, **kwargs)
        reader.request = fail_at_context
        life.reader = reader
        with patch.dict(ONLINE.os.environ, {'META_URL': 'http://127.0.0.1:1'}, clear=False), \
             patch.object(ONLINE.REGISTRATION, 'read_exact_record_authorization_facts',
                          side_effect=lambda actor, path: server.facts(path)):
            with self.assertRaises(ONLINE.SuiteError):
                life.metadata_access_flow(report, server.client('business'), '36')
        diagnostics = report['metadata_access']['diagnostics']
        self.assertEqual(len(diagnostics['snapshots']), 1)
        self.assertEqual(diagnostics['boundaries'][0]['status'], 503)
        self.assertEqual(diagnostics['boundaries'][0]['error_code'], 'authorization_facts_unavailable')
        self.assertEqual(report['metadata_access']['direct'], {})
        self.assertEqual(report['metadata_access']['catalog'], {})
        self.assertNotIn('private-password', json.dumps(report))


class PGPersistentNodeScopeTest(unittest.TestCase):
    def run_scope(self, fault=None):
        base=Server();life=FixtureLifecycle(base.client('operator'),base.client('reader'),3,2,'33',
            {'department':'41','project_group':'51'},base.client('outsider'),base.client('coordinator'),base.client('login'),
            'external-online-consumer','private-password')
        grants={};expired=set();report={'checks':[]}
        def covers(row,path):
            scope=row['catalog_path']['segments'];leaf=path['segments']
            return row['catalog_path']['engine_id']==path['engine_id'] and leaf[:len(scope)]==scope and (row['node_recursive'] or len(leaf)==len(scope)+1)
        def active(action,path):
            return any(not row.get('revocation') and key not in expired and covers(row,path)
                and (row['action']==action or action=='metadata_read' and row['action']=='read') for key,row in grants.items())
        def listing(*,history=False,state=None,catalog_path=None,**kwargs):
            path=catalog_path or life.path
            if state=='expired' and fault!='never_expire':
                expired.update(key for key,row in grants.items() if not row.get('revocation') and row['action']=='read')
            rows=[]
            for key,row in grants.items():
                current='revoked' if row.get('revocation') else 'expired' if key in expired else 'active'
                match=row['catalog_path']==path or covers(row,path)
                if match and (history and (not state or current==state) or not history and current=='active'): rows.append(dict(row))
            if fault=='leaf_grant' and history and path['segments'][-1]['name']=='metric_node_future':rows.append({'request_id':'unowned','catalog_path':path})
            return {'total':len(rows),'data':rows}
        def request(method,path,expected,body):
            if path.endswith('/authorization-nodes/query'):
                result={'parent':{'tenant_id':3,'target':body['target'],'exists':True},'nodes':[],'total':0,'page':1,'page_size':100}
                if fault=='items_in_node_page':result['nodes']=[{'item_id':99}]
            else:
                key=body['request_id']
                if key not in grants:grants[key]=dict(body,approval_mode='independent',granted_at='2026-11-03T00:00:00Z',revocation=None)
                result=dict(grants[key])
                if fault=='wrong_scope':result['node_recursive']=not result['node_recursive']
                if fault=='wrong_boundary':result['item_fingerprint']='unexpected'
            return SimpleNamespace(payload=result)
        def revoke(command):
            if fault!='withdrawal_ignored':grants[command]['revocation']={'reason':'Explicit fixture withdrawal'}
        def preview(client,target,allowed,expected=None,**kwargs):
            name=target.split('/path/public/',1)[1].split('?',1)[0]
            actual=client is life.reader and active('read',ONLINE.table_path(2,name))
            if actual!=allowed:raise ONLINE.SuiteError('node actual content verdict mismatch')
        def item(client,engine,name):
            if not active('metadata_read',ONLINE.table_path(engine,name)):raise ONLINE.SuiteError('node metadata hidden')
            return {'id':12 if name=='metric_node_future' else 10,'tenant_id':3,'engine_id':2,'fingerprint':'a'*64}
        def hidden(client,item_id):
            if active('metadata_read',ONLINE.table_path(2,'metric_node_future')):raise ONLINE.SuiteError('metadata remained visible')
        life.listing=listing;life.revoke=revoke;life.operator=SimpleNamespace(request=request)
        patches=[patch.object(ONLINE,'preview',side_effect=preview),patch.object(ONLINE,'item',side_effect=item),
            patch.object(ONLINE,'hidden_metadata',side_effect=hidden),patch.object(ONLINE,'hidden_metadata_list'),
            patch.object(ONLINE,'basic_scan',return_value='future-basic'),patch.object(ONLINE,'mutate_source_content'),
            patch.object(ONLINE.REGISTRATION,'read_exact_record_authorization_facts',return_value={'item_fingerprint':'a'*64}),
            patch.object(ONLINE.time,'sleep'),patch.object(ONLINE.time,'monotonic',side_effect=[0,1,100])]
        from contextlib import ExitStack
        with ExitStack() as stack:
            mocks=[stack.enter_context(p) for p in patches]
            try:
                life.node_scope_flow(report)
            except ONLINE.SuiteError:
                life.cleanup()
                self.assertTrue(all(row['revocation'] is not None or key in expired for key,row in grants.items()))
                raise
            life.cleanup()
        return life,report,grants,mocks

    def test_node_scope_future_identity_revoke_replay_and_natural_expiry(self):
        life,report,grants,mocks=self.run_scope()
        self.assertEqual(len(report['checks']),8)
        self.assertEqual(len(grants),4)
        self.assertTrue(report['node_scope']['no_leaf_grants'])
        self.assertTrue(report['node_scope']['natural_expiry_without_revocation'])
        self.assertTrue(all('node_recursive' in row and 'item_fingerprint' not in row for row in grants.values()))
        mocks[4].assert_called_once_with(life.operator,2,['metric_node_future'])
        mocks[5].assert_called_once_with('node-future-create')

    def test_bad_node_facts_binding_duplicate_or_timeout_cannot_pass(self):
        for fault in ['items_in_node_page','wrong_scope','wrong_boundary','leaf_grant','never_expire']:
            with self.subTest(fault=fault),self.assertRaises(ONLINE.SuiteError):self.run_scope(fault)


class PGEngineRootNavigationTest(unittest.TestCase):
    def run_flow(self, fault=None):
        grants, expired, calls = {}, set(), []
        clock = itertools.count(0, 10)
        engine, principal = 2, '33'
        root = ONLINE.table_path(engine, 'metric_people')
        root['segments'] = root['segments'][:1]
        def active(row):
            return not row.get('revocation') and row['request_id'] not in expired
        def allowed(name, action='read'):
            for row in grants.values():
                if not active(row): continue
                if row['action'] != action and not (action == 'metadata_read' and row['action'] == 'read'): continue
                segments = row['catalog_path']['segments']
                if len(segments) == 1 and row.get('node_recursive'): return True
                if segments[-1]['name'] == name: return True
            return False
        def listing(*, history=False, state=None, catalog_path=None, **kwargs):
            if state == 'expired' and fault != 'never_expire':
                expired.update(k for k,r in grants.items() if active(r) and r.get('expires_at') == expiring_time[0])
            rows = []
            for key,row in grants.items():
                current = 'revoked' if row.get('revocation') else 'expired' if key in expired else 'active'
                if not history and current != 'active' or history and state and current != state: continue
                rows.append(dict(row))
            return {'total': len(rows), 'data': rows}
        expiring_time = [None]
        def tree():
            children = []
            items = [name for name in ['metric_people','metric_events','metric_node_future'] if allowed(name, 'metadata_read')]
            if fault == 'adjacent_item_leak' and items == ['metric_people']: items.append('metric_events')
            if items:
                children.append({'type':'schema','metadata':{'full_name':'public'},'children':[
                    {'type':'table','metadata':{'item_id':10+i,'full_name':'public.'+name},'children':[]}
                    for i,name in enumerate(items)]})
            empty = allowed('metric_authorization_empty', 'metadata_read')
            if fault == 'empty_node_omitted': empty = False
            if empty: children.append({'type':'schema','metadata':{'full_name':'metric_authorization_empty','item_count':0},
                                       'children':[],'hasChildren':False})
            return {'metadata':{'engine_id':999 if fault == 'foreign_engine' else engine},'children':children}
        class Client:
            token = 'same-private-reader'
            def __init__(self, kind): self.kind = kind
            def request(self, method, url, expected, body=None, **kwargs):
                path = urlsplit(url).path;calls.append((self.kind,method,path,deepcopy(body)))
                status, result = 200, {}
                if path.endswith('/access_grants') and method == 'POST':
                    row = dict(body, approval_mode='independent', granted_at='2026-11-14T00:00:00Z', revocation=None)
                    if body.get('item_fingerprint'): row['boundary_hash'] = 'b'*64
                    grants[body['request_id']] = row
                    if len(grants) == 4: expiring_time[0] = body['expires_at']
                    if fault == 'lost_grant_response': raise ONLINE.SuiteError('lost response')
                    status, result = 201, dict(row)
                elif path.endswith('/revoke'):
                    key=path.split('/')[-2]
                    if fault != 'withdrawal_ignored': grants[key]['revocation']={'reason':'explicit'}
                    result=dict(grants[key])
                elif path.endswith('/scan/run/manual'):
                    status,result=201,{'execution_id':'11111111-1111-4111-8111-111111111111'}
                elif '/meta/executions/' in path:
                    result={'execution_id':'11111111-1111-4111-8111-111111111111','status':'success',
                        'scan_context':{'scan_depth':'basic'},'metadata':{'items_scanned':1 if fault=='scan_expanded' else 0,'catalog_nodes_scanned':1}}
                elif path == '/api/v1/manager/engines':
                    visible = self.kind == 'reader' and any(active(row) for row in grants.values())
                    if fault == 'ungranted_engine_leak': visible = True
                    result={'data':[{'id':engine}] if visible else []}
                elif '/meta/resource-tree/' in path:
                    visible=self.kind=='reader' and any(active(row)for row in grants.values())
                    if visible: result=tree()
                    else: status,result=404,{'error':'not found','error_code':'not_found'}
                    if fault=='hidden_target_leak' and not visible: result['target']='private'
                else: raise AssertionError((method,path))
                ONLINE.require(status in expected, 'unexpected status')
                return SimpleNamespace(payload=result,status=status)
        operator,reader,outsider=Client('operator'),Client('reader'),Client('outsider')
        life=FixtureLifecycle(operator,reader,3,engine,principal,{'department':'41','project_group':'51'},
            outsider,Client('coordinator'),Client('login'),'external-online-consumer','private-password')
        life.listing=listing
        def preview(client,target,expected,*args,**kwargs):
            name=urlsplit(target).path.rsplit('/',1)[-1]
            ONLINE.require((client is reader and allowed(name)) == expected,'incorrect source read verdict')
        def hidden(client,item_id): ONLINE.require(not allowed('metric_node_future','metadata_read'),'metadata leak')
        report={'checks':[],'node_scope':{'future_item_id':12,'recursive_grant':'prior-root-command'}}
        self.life,self.grants,self.expired=life,grants,expired
        from contextlib import ExitStack
        with ExitStack() as stack:
            stack.enter_context(patch.object(ONLINE,'mutate_source_content'))
            stack.enter_context(patch.object(ONLINE,'preview',side_effect=preview))
            stack.enter_context(patch.object(ONLINE,'hidden_metadata',side_effect=hidden))
            stack.enter_context(patch.object(ONLINE.REGISTRATION,'read_exact_record_authorization_facts',
                return_value={'item_fingerprint':'a'*64,'boundary_hash':'b'*64}))
            stack.enter_context(patch.object(ONLINE.time,'sleep'))
            stack.enter_context(patch.object(ONLINE.time,'monotonic',side_effect=lambda:next(clock)))
            try: life.engine_root_navigation_flow(report)
            finally:
                # Exercise the original finally cleanup for failed/unknown writes too.
                if fault == 'withdrawal_ignored': life.revoke=lambda k: grants[k].update(revocation={'reason':'cleanup'})
                life.cleanup()
        return report,calls

    def test_root_navigation_lifecycle_retains_empty_and_independent_sources(self):
        report,calls=self.run_flow()
        self.assertEqual(len(report['checks']),6)
        self.assertTrue(report['engine_navigation']['same_credential'])
        self.assertTrue(report['engine_navigation']['natural_expiry_without_revocation'])
        self.assertEqual(len(self.grants),4)
        self.assertEqual([x['leaf_names'] for x in report['engine_navigation']['observations'] if x['visible']][1:3],
                         [['public.metric_people'],[]])
        scan=next(x[3] for x in calls if x[2].endswith('/scan/run/manual'))
        self.assertEqual(scan['targets'],['addp://engine/2/path/metric_authorization_empty?type=schema'])
        self.assertTrue(all(r.get('revocation') or k in self.expired for k,r in self.grants.items()))

    def test_navigation_leaks_wrong_engine_scope_and_unexpired_grants_cannot_pass(self):
        for fault in ['ungranted_engine_leak','hidden_target_leak','empty_node_omitted','adjacent_item_leak',
                      'foreign_engine','scan_expanded','withdrawal_ignored','never_expire','lost_grant_response']:
            with self.subTest(fault=fault),self.assertRaises(ONLINE.SuiteError): self.run_flow(fault)
            self.assertTrue(all(r.get('revocation') or k in self.expired for k,r in self.grants.items()))


class ManagerPGWireContractTest(unittest.TestCase):
    def test_runtime_login_uses_only_the_formal_tenant_selector(self):
        original = ONLINE.API.GatewayClient('http://127.0.0.1:8000', '', 10)
        identity = {'principal': {'type': 'service_principal', 'id': '99'},
                    'client': {'client_id': 'addp-manager'},
                    'context': {'type': 'tenant', 'tenant_id': '3'},
                    'authorization': {'role_assignments': [
                        {'scope': {'type': 'tenant', 'tenant_id': '3'},
                         'permissions': ['system.manager_pg_read_check.execute']}]}}
        runtime = Mock()
        runtime.request.return_value.payload = identity
        calls = []
        def oauth(method, path, expected, **kwargs):
            calls.append((method, path, expected, kwargs))
            form = parse_qs(kwargs['encoded_body'].decode())
            # The formal OAuth Tenant Context selector accepts tenant_id alone.
            self.assertEqual(form, {'grant_type': ['client_credentials'], 'audience': ['addp.api'],
                                    'scope': ['addp.api'], 'tenant_id': ['3']})
            return SimpleNamespace(payload={'access_token': 'addp_sat_runtime', 'token_type': 'Bearer'})
        with patch.dict(ONLINE.os.environ, {'MANAGER_SERVICE_CLIENT_SECRET': 'fixture-secret'}), \
             patch.object(original, 'request', side_effect=oauth), \
             patch.object(ONLINE.API, 'GatewayClient', return_value=runtime) as create:
            self.assertEqual(ONLINE.manager_pg_runtime(original, 3), (runtime, '99'))
        self.assertEqual(len(calls), 1)
        self.assertEqual(calls[0][:3], ('POST', '/api/v1/system/oauth/token', (200,)))
        self.assertEqual(calls[0][3]['content_type'], 'application/x-www-form-urlencoded')
        self.assertEqual(calls[0][3]['authorization_header'],
                         'Basic ' + ONLINE.base64.b64encode(b'addp-manager:fixture-secret').decode())
        create.assert_called_once_with(original.base_url, 'addp_sat_runtime', original.timeout)
        runtime.request.assert_called_once_with('GET', '/api/v1/system/auth/context', (200,))
        self.assertEqual(original.token, '')

    def test_runtime_login_rejects_wrong_machine_tenant_or_permission_without_retry(self):
        identity = {'principal': {'type': 'service_principal', 'id': '99'},
                    'client': {'client_id': 'addp-manager'},
                    'context': {'type': 'tenant', 'tenant_id': '3'},
                    'authorization': {'role_assignments': [
                        {'scope': {'type': 'tenant', 'tenant_id': '3'},
                         'permissions': ['system.manager_pg_read_check.execute']}]}}
        for change in ('principal', 'client', 'tenant', 'context', 'role_scope', 'permission', 'transport'):
            with self.subTest(change=change):
                current = deepcopy(identity)
                if change == 'principal': current['principal']['type'] = 'user'
                if change == 'client': current['client']['client_id'] = 'addp-meta'
                if change == 'tenant': current['context']['tenant_id'] = '4'
                if change == 'context': current['context']['type'] = 'platform'
                if change == 'role_scope': current['authorization']['role_assignments'][0]['scope']['tenant_id'] = '4'
                if change == 'permission': current['authorization']['role_assignments'][0]['permissions'] = []
                original, runtime = Mock(), Mock()
                original.request.return_value.payload = {'access_token': 'addp_sat_runtime', 'token_type': 'Bearer'}
                runtime.request.return_value.payload = current
                if change == 'transport': original.request.side_effect = ONLINE.SuiteError('token request failed')
                with patch.dict(ONLINE.os.environ, {'MANAGER_SERVICE_CLIENT_SECRET': 'fixture-secret'}), \
                     patch.object(ONLINE.API, 'GatewayClient', return_value=runtime):
                    with self.assertRaises(ONLINE.SuiteError): ONLINE.manager_pg_runtime(original, 3)
                self.assertEqual(original.request.call_count, 1)
                self.assertEqual(runtime.request.call_count, 0 if change == 'transport' else 1)

    def test_handoff_uses_machine_transport_and_complete_frozen_sources(self):
        user=SimpleNamespace(token='addp_at_original')
        runtime=Mock()
        life=ONLINE.Lifecycle(Mock(),user,3,2,'33',{},Mock(),Mock(),Mock(),'external-online-consumer','private-password')
        life.pg_runtime=runtime
        paths=[ONLINE.table_path(2,name) for name in ('metric_people','dependency')]
        facts=[{'basis_state':'complete','boundary':{'layout':'single','native_target':path},
                'item_fingerprint':letter*64,'boundary_hash':'b'*64} for path,letter in zip(paths,('a','c'))]
        sources=ONLINE.pg_read_bindings(paths,facts)
        with patch.object(ONLINE.REGISTRATION,'read_exact_record_authorization_facts') as meta:
            life.read_check(user,paths,(200,),sources)
            meta.assert_not_called()
        runtime.request.assert_called_once_with('POST',READ_CHECK,(200,),
            {'user_credential':'addp_at_original','sources':sources})
        self.assertEqual(user.token,'addp_at_original')
        for changed in ({**facts[0],'basis_state':'incomplete'}, {**facts[0],'boundary':{'layout':'single','native_target':paths[1]}}):
            with self.assertRaises(ONLINE.SuiteError): ONLINE.pg_read_bindings([paths[0]],[changed])
