from datetime import datetime, timedelta
import base64
from copy import deepcopy
from importlib import import_module
import unittest
import os
import json
import tempfile
from unittest.mock import Mock, patch
from types import SimpleNamespace
from pathlib import Path

M = import_module('scripts.test.transfer-continuous-events-online')
UUID = 'aaaaaaaa-1111-4111-8111-111111111111'


def fact(identity, kind='progress'):
    return {'id': identity, 'execution_id': UUID, 'attempt': 1, 'occurred_at': '2026-10-12T01:00:00Z',
            'kind': kind, 'counters': {'records_read': 2, 'records_written': 2}}


def page(items, more=False):
    return {'items': items, 'next_cursor': items[-1]['id'] if items else 0,
            'has_more': more, 'retained_after': '2026-09-12T01:00:00Z'}


class Client:
    def __init__(self, pages):
        self.pages = iter(pages)
        self.calls = []
    def request(self, *args, **kwargs):
        self.calls.append(args)
        return SimpleNamespace(payload=next(self.pages))


class ContinuousRunnerTest(unittest.TestCase):
    def test_mysql_registration_requires_same_deadline_revision_and_physical_table(self):
        deadline = '2026-12-15T04:05:06.123456Z'
        approved = {'approval': {'expires_at': deadline, 'revision': 3}}
        row = ['3', '112', '1', deadline]
        M.check_mysql_registration(row, approved, True)
        row[2] = '0'
        M.check_mysql_registration(row, approved, False, '112')
        for index, value in enumerate(['2', '113', '1', '2026-12-15T04:05:06.123457Z']):
            bad = row.copy()
            bad[index] = value
            with self.assertRaises(M.SuiteError):
                M.check_mysql_registration(bad, approved, False, '112')

    def test_inflight_stops_require_both_explicit_denials_and_apply_failures(self):
        tasks = {'postgresql': 2, 'mysql': 1}
        evidence = {'tasks': tasks}
        for mode, stop in [('disable', dict(disabled=True, code='cdc_worker_authorization_denied', elapsed_ms=30000)),
                           ('expiry', dict(expired=True, apply_failure=True, elapsed_ms=5000)),
                           ('revoke', dict(revoked=True, apply_failure=True))]:
            evidence[mode] = {kind: {'stop': stop.copy()} for kind in tasks}
        M.check_inflight_stops(evidence)
        for kind in tasks:
            for mode, change in [('disable', dict(code='lease_expired')), ('disable', dict(elapsed_ms=30001)),
                                 ('expiry', dict(elapsed_ms=5001)), ('expiry', dict(apply_failure=False)),
                                 ('revoke', dict(revoked=False)), ('revoke', dict(apply_failure=False))]:
                bad = deepcopy(evidence)
                bad[mode][kind]['stop'].update(change)
                with self.subTest(kind=kind, mode=mode, change=change), self.assertRaises(M.SuiteError):
                    M.check_inflight_stops(bad)

    def test_inflight_requires_rollback_then_exactly_one_commit_in_the_original_stream(self):
        def current(offset, execution, fence):
            key = dict(partition='0', type='kafka_offset', version='v1')
            return dict(**key, generation=1, source='source', topic='topic', group='group', connector='c', apply=UUID,
                        active_execution=execution, updated_execution=execution, fencing=fence,
                        position=dict(**key, values=dict(next_offset=str(offset))))
        base = current(5, 'original', 1)
        recovered = current(6, 'recovered', 2)
        for advance, facts, marker in [(0, base, 'initial'), (1, recovered, 'disable')]:
            rows = [str(5+advance), str(advance), 'business-value-sentinel-'+marker, 'business-value-sentinel-delete']
            M.check_inflight_position(facts, base, rows, marker, advance, advance)
            for column in range(4):
                altered = rows.copy()
                altered[column] = 'incorrect'
                with self.assertRaises(M.SuiteError):
                    M.check_inflight_position(facts, base, altered, marker, advance, advance)
            for mismatch in [dict(generation=2), dict(source='other'), dict(group='changed'), dict(apply='wrong'),
                             dict(position=current(7, 'wrong', 3)['position']), dict(updated_execution='unrelated')]:
                with self.assertRaises(M.SuiteError):
                    M.check_inflight_position(dict(facts, **mismatch), base, rows, marker, advance, advance)
        for invalid in [dict(fencing=1), dict(active_execution='original', updated_execution='original')]:
            with self.assertRaises(M.SuiteError):
                M.check_inflight_position(dict(recovered, **invalid), base, rows, marker, 1, 1)

    def test_inflight_releases_both_blockers_on_interrupted_observation(self):
        with patch.object(M.subprocess, 'Popen') as start, patch.object(M.select, 'select', return_value=([1], [], [])):
            clients = [Mock(), Mock()]
            for client in clients:
                client.stdout.readline.return_value = 'held'
            start.return_value.__enter__.side_effect = clients
            with self.assertRaisesRegex(M.SuiteError, 'interrupted'):
                with M.hold_target_transactions(['fixture']):
                    raise M.SuiteError('interrupted')
            for client in clients:
                client.stdin.close.assert_called_once()

    def test_worker_disable_requires_revocation_stop_and_same_position_recovery(self):
        new = 'bbbbbbbb-1111-4111-8111-111111111111'
        first = {'apply': UUID, 'generation': 1, 'topic': 'topic', 'owner': 'one', 'fencing': 1,
                 'source': 'source', 'connector': 'connector', 'group': 'group',
                 'updated_execution': UUID, 'active_execution': UUID, 'type': 'kafka_offset',
                 'partition': '0', 'version': 'v1'}
        def position(n):
            return {'partition': '0', 'type': 'kafka_offset', 'version': 'v1',
                    'values': {'initial_snapshot_completed': 'true', 'next_offset': str(n)}}
        for fault in ('', 'late', 'lease', 'issued', 'reason', 'advanced', 'reused', 'generation'):
            stopped = {'denied': fault != 'reason', 'released': fault != 'lease', 'issued': fault == 'issued',
                       'elapsed_ms': 30001 if fault == 'late' else 30000}
            offline = dict(first, active_execution=None, position=position(7 if fault == 'advanced' else 6))
            after = dict(first, updated_execution=new, active_execution=new, position=position(7),
                         fencing=1 if fault == 'reused' else 2, generation=2 if fault == 'generation' else 1)
            platform = Mock()
            platform.sql.return_value = json.dumps(stopped)
            with self.subTest(fault=fault), patch.dict(os.environ, {'ADDP_ONLINE_SCAN_POSTGRES_ID': 'db'}), \
                    patch.object(M.subprocess, 'run') as run, patch.multiple(M,
                    import_module=Mock(return_value=platform),
                    platform_state=Mock(return_value=('one', {'StartedAt': 'original'})),
                    cdc_capture_binding=Mock(return_value={'topic': 'topic'}),
                    cdc_apply_facts=Mock(side_effect=[dict(first, position=position(6)), offline, after]),
                    cdc_broker_partition=Mock(side_effect=[{'high_watermark': 6}, {'high_watermark': 7}]),
                    read_cdc_transaction=Mock(return_value=[1])):
                report, claimed = {'checks': []}, Mock(return_value=True)
                args = (7, 9, 1, UUID, {'target': {'apply_identity': UUID}}, Mock(return_value=True),
                        claimed, report, Mock())
                if fault:
                    with self.assertRaises(M.SuiteError):
                        M.verify_worker_disable(*args)
                    continue
                self.assertEqual(M.verify_worker_disable(*args), new)
                claimed.assert_called_once_with(new)
                self.assertEqual([c.args[0][-1] for c in run.call_args_list], ['disable', 'restore'])
                self.assertEqual(report['worker_disable']['next_offset'], 7)

    def test_worker_outage_holds_lease_rows_and_positions_until_fresh_authorization(self):
        new = 'bbbbbbbb-1111-4111-8111-111111111111'
        def facts(offset, execution=UUID, fence=1):
            position = dict(partition='0', type='kafka_offset', version='v1')
            return dict(**position, apply=UUID, generation=1, topic='topic', connector='connector', group='group',
                        source='source', fencing=fence, active_execution=execution, updated_execution=execution,
                        position=dict(**position, values=dict(initial_snapshot_completed='true', next_offset=str(offset))))

        env = dict(ADDP_ONLINE_HOSTED='1', ADDP_ONLINE_CONTINUOUS_CASE='mysql-target',
                   ADDP_ONLINE_SCAN_POSTGRES_ID='db', ADDP_ONLINE_CDC_LINK_ID='proxy')
        for fault in ('', 'late', 'heartbeat', 'response', 'early', 'renewal', 'ack', 'issued',
                      'advanced', 'rows', 'target', 'fencing', 'generation', 'offset', 'restart'):
            lease = dict(now=101000, heartbeat=100000, deadline=130001 if fault == 'late' else 130000,
                         fencing=1, renewed=True, stopped=None, issued=False, retry_denied=False)
            grace = dict(lease, now=112000, stopped=111000 if fault == 'early' else None,
                         heartbeat=110000 if fault == 'renewal' else 100000)
            cutoff = dict(lease, now=130100, stopped=136000 if fault == 'ack' else 130010)
            retry = dict(cutoff, deadline=None, now=134000, retry_denied=True, issued=fault == 'issued')
            platform = Mock()
            platform.sql.side_effect = map(json.dumps, [lease, grace, cutoff, cutoff, cutoff, retry])
            blocked = dict(facts(8 if fault == 'advanced' else 7), active_execution=None)
            after = dict(facts(9 if fault == 'offset' else 8, new, 1 if fault == 'fencing' else 3),
                         generation=2 if fault == 'generation' else 1)
            responses = iter(['100 200', '100 200\n110 444',
                              '100 200\n110 444\n120 ' + ('200' if fault == 'response' else '444'),
                              '100 200\n110 444\n120 444\n133 444', '140 200'])
            def proxy(cmd, **kwargs):
                self.assertEqual(cmd[:3], ['docker', 'exec', 'proxy'])
                if cmd[3] == 'cat':
                    result = next(responses)
                    return result.replace('120 444','110 444') if fault == 'heartbeat' else result

            seen = []
            def verify(action, *args):
                seen.append(action)
                if len(seen) > 6 and fault in ('target', 'rows'):
                    return action != ('verify-mysql-position' if fault == 'target' else 'verify-mysql-grace')
                return True

            states = [('one', {'StartedAt': 'running'})]*6
            if fault == 'restart':
                states[-2] = ('one', {'StartedAt': 'restarted'})
            with self.subTest(fault=fault), patch.dict(os.environ, env), \
                    patch.object(M.subprocess, 'check_output', side_effect=proxy) as run, patch.multiple(M,
                    import_module=Mock(return_value=platform), platform_state=Mock(side_effect=states),
                    cdc_capture_binding=Mock(return_value={'topic': 'topic'}),
                    cdc_apply_facts=Mock(side_effect=[facts(6), facts(7), blocked, after]),
                    cdc_broker_partition=Mock(side_effect=[{'high_watermark': n} for n in (6, 7, 9 if fault == 'offset' else 8)]),
                    read_cdc_transaction=Mock(return_value=[1])):
                report, claimed = {'checks': []}, Mock(return_value=True)
                args = (7, 9, 1, UUID, {'target': {'apply_identity': UUID}}, verify, claimed, report, Mock())
                if fault:
                    with self.assertRaises(M.SuiteError):
                        M.verify_worker_system_outage(*args)
                else:
                    self.assertEqual(M.verify_worker_system_outage(*args), new)
                    claimed.assert_called_once_with(new)
                    self.assertEqual(report['worker_system_outage']['next_offset'], 8)
                if fault != 'late':
                    self.assertIn(['docker', 'exec', 'proxy', 'rm', '-f', '/tmp/offline', '/tmp/no-check'],
                                  [call.args[0] for call in run.call_args_list])

    def test_worker_outage_rejects_shared_deployment_before_touching_link(self):
        with patch.dict(os.environ, {'ADDP_ONLINE_HOSTED': '0'}), patch.object(M.subprocess, 'check_output') as run:
            with self.assertRaises(M.SuiteError):
                M.verify_worker_system_outage(*([None]*9))
            run.assert_not_called()

    def test_rotation_requires_this_runs_containers_before_any_stop(self):
        worker = '1' * 64
        data = {'Id': worker, 'State': {'Running': True, 'Paused': False},
                'Config': {'Labels': {'com.docker.compose.project': 'addp-platform',
                                      'com.docker.compose.service': 'transfer-continuous-worker',
                                      'com.docker.compose.project.working_dir': str(M.ROOT)},
                           'Env': ['ADDP_ONLINE_TEST_RUN_ID=cdc-mysql-42-1']}}
        with patch.dict(os.environ, {'ADDP_ONLINE_HOSTED': '1', 'ADDP_ONLINE_CONTINUOUS_CASE': 'mysql-target',
                                     'SYSTEM_URL': 'http://127.0.0.1:8180', 'ADDP_ONLINE_CDC_WORKER_ID': worker,
                                     'GITHUB_RUN_ID': '42', 'GITHUB_RUN_ATTEMPT': '2'}), \
                patch.object(M.subprocess, 'check_output', return_value=json.dumps([data])), \
                patch.object(M.subprocess, 'run') as run:
            with self.assertRaisesRegex(M.SuiteError, 'live containers'):
                M.rotate_worker_identity(7, Mock())
            run.assert_not_called()

    def test_rotation_proves_old_credentials_invalid_before_expiry_and_same_new_principal(self):
        worker, system = '1' * 64, '2' * 64
        key = 'TRANSFER_CONTINUOUS_WORKER_SERVICE_CLIENT_SECRET'
        env = {'ADDP_ONLINE_HOSTED': '1', 'ADDP_ONLINE_CONTINUOUS_CASE': 'mysql-target',
               'SYSTEM_URL': 'http://127.0.0.1:8180', 'ADDP_ONLINE_CDC_COMPOSE_FILE': 'fixture.yml', key: 'old-private'}
        identity = {'client': {'client_id': 'addp-transfer-continuous-worker'}, 'token': {'type': 'service_access_token'},
                    'principal': {'id': '11', 'type': 'service_principal'}, 'context': {'tenant_id': '7'}}
        for fault in ('', 'expired', 'wrong-tenant', 'wrong-error', 'token-still-valid', 'old-worker'):
            with self.subTest(fault=fault), patch.dict(os.environ, env), \
                    patch.object(M, 'platform_state', side_effect=[(worker, {}), (system, {})]), \
                    patch.object(M.time, 'monotonic', side_effect=[0, 300 if fault == 'expired' else 10]), \
                    patch.object(M.secrets, 'token_hex', return_value='new-private'), \
                    patch.object(M.subprocess, 'run') as run, patch.object(M.API, 'GatewayClient') as http:
                client = http.return_value
                client.request.side_effect = [SimpleNamespace(payload=p) for p in [
                    {'access_token': 'old-bearer', 'expires_in': 300}, identity,
                    {'error': 'invalid_grant' if fault == 'wrong-error' else 'invalid_client'},
                    identity if fault == 'token-still-valid' else {}, {'access_token': 'new-bearer'},
                    {**identity, 'context': {'tenant_id': '8'}} if fault == 'wrong-tenant' else identity]]
                run.side_effect = [SimpleNamespace(stdout=v) for v in
                                   [worker, system, '', '', '3'*64, '', worker if fault == 'old-worker' else '4'*64]]
                record = Mock()
                if fault:
                    with self.assertRaises(M.SuiteError):
                        M.rotate_worker_identity(7, record)()
                    continue
                M.rotate_worker_identity(7, record)()
                calls = client.request.call_args_list
                self.assertEqual([c.args[2] for c in calls], [(200,), (200,), (401,), (401,), (200,), (200,)])
                self.assertEqual(calls[0].kwargs, calls[2].kwargs)
                self.assertEqual(calls[1].kwargs, calls[3].kwargs)
                self.assertNotEqual(calls[0].kwargs, calls[4].kwargs)
                self.assertEqual(run.call_args_list[2].args[0], ['docker', 'stop', '--time', '30', worker])
                replacements = [c for c in run.call_args_list if 'up' in c.args[0]]
                self.assertEqual([c.args[0][-1] for c in replacements], ['system-backend', 'transfer-continuous-worker'])
                self.assertTrue(all(c.kwargs['env'][key] == 'new-private' for c in replacements))
                self.assertEqual(os.environ[key], 'old-private')
                self.assertNotRegex(str(record.call_args_list), 'private|bearer')

    def test_rotation_requires_original_binding_offline_checkpoint_and_exact_three_changes(self):
        new = 'bbbbbbbb-1111-4111-8111-111111111111'
        first = {'apply': UUID, 'generation': 1, 'topic': 'topic', 'owner': 'one', 'fencing': 1,
                 'source': 'source', 'connector': 'connector', 'group': 'group',
                 'updated_execution': UUID, 'active_execution': UUID, 'type': 'kafka_offset',
                 'partition': '0', 'version': 'v1'}
        def position(n):
            return {'partition': '0', 'type': 'kafka_offset', 'version': 'v1',
                    'values': {'initial_snapshot_completed': 'true', 'next_offset': str(n)}}
        for fault in ('', 'offline', 'extra-event', 'generation', 'old-lease', 'wrong-group'):
            end = 10 if fault == 'extra-event' else 9
            offline = dict(first, active_execution=None, position=position(7 if fault == 'offline' else 6))
            after = dict(first, updated_execution=new, active_execution=new, owner='two', position=position(end),
                         fencing=1 if fault == 'old-lease' else 2, generation=2 if fault == 'generation' else 1,
                         group='wrong' if fault == 'wrong-group' else 'group')
            history = [{'status': 'running', 'execution_id': new, 'metadata': {
                'recovery_reason': 'worker_shutdown', 'recovered_from_execution_id': UUID}}]
            with self.subTest(fault=fault), patch.multiple(M,
                    cdc_capture_binding=Mock(return_value={'topic': 'topic'}),
                    cdc_apply_facts=Mock(side_effect=[dict(first, position=position(6)), offline, after]),
                    cdc_broker_partition=Mock(side_effect=[{'high_watermark': 6}, {'high_watermark': end}]),
                    rotate_worker_identity=Mock(), physical=Mock(return_value=True),
                    wait_status=Mock(return_value={'metadata': {'stop_reason': 'worker_shutdown'}}),
                    read_cdc_transaction=Mock(return_value=[1, 2, 3]), history=Mock(return_value=history)):
                verify, claimed, report = Mock(return_value=True), Mock(return_value=True), {'checks': []}
                args = (Mock(), 7, 9, 1, UUID, {'target': {'apply_identity': UUID}}, verify, claimed, report, Mock())
                if fault:
                    with self.assertRaises(M.SuiteError):
                        M.verify_worker_rotation(*args)
                    continue
                self.assertEqual(M.verify_worker_rotation(*args), new)
                claimed.assert_called_once_with(new)
                verify.assert_any_call('verify-mysql-position', UUID, 6)
                verify.assert_any_call('verify-mysql-position', UUID, 9)
                self.assertEqual(report['worker_rotation']['final_platform_next_offset'], 9)

    def test_cdc_connect_source_offset_distinguishes_empty_from_own_persisted_partition(self):
        connector = 'addp-cdc-fixture-g1'
        with patch.object(M.subprocess, 'run') as run:
            run.return_value = SimpleNamespace(stdout='{"offsets":[]}')
            self.assertIsNone(M.cdc_connect_source_offset('owned-container', connector))
            command, = run.call_args.args
            self.assertEqual(command[:4], ['docker', 'exec', 'owned-container', 'curl'])
            self.assertEqual(command[-1], f'https://localhost:8083/connectors/{connector}/offsets')
            self.assertIn('/run/addp-connect/health.netrc', command)
            own = {'partition': {'server': connector}, 'offset': {'lsn': 123, 'ts_usec': 5, 'private': 'fixture'}}
            run.return_value.stdout = json.dumps({'offsets': [own]})
            self.assertEqual(M.cdc_connect_source_offset('owned-container', connector),
                             {'partition': {'server': connector}, 'offset': {'lsn': 123, 'ts_usec': 5}})
            unfinished = dict(own, offset=dict(own['offset'], snapshot='INITIAL', last_snapshot_record=False))
            run.return_value.stdout = json.dumps({'offsets': [unfinished]})
            self.assertIsNone(M.cdc_connect_source_offset('owned-container', connector))
            for completed in ('last_snapshot_record', 'snapshot_completed'):
                finished = dict(unfinished, offset={**unfinished['offset'], completed: True})
                run.return_value.stdout = json.dumps({'offsets': [finished]})
                self.assertEqual(M.cdc_connect_source_offset('owned-container', connector),
                                 {'partition': {'server': connector}, 'offset': {'lsn': 123, 'ts_usec': 5}})
            for entries in ([dict(own, partition={'server': 'foreign'})], [own, own], [dict(own, offset={'lsn': True})]):
                run.return_value.stdout = json.dumps({'offsets': entries})
                with self.assertRaises(M.SuiteError):
                    M.cdc_connect_source_offset('owned-container', connector)

    def test_mysql_rotation_reads_only_its_connect_partition_before_source_resume(self):
        connector = 'addp-cdc-fixture-g1'
        entry = {'partition': {'server': connector}, 'offset': {'lsn': 123}}
        with patch.dict(os.environ, {'ADDP_ONLINE_CONTINUOUS_CASE': 'mysql-target'}), \
                patch.object(M.subprocess, 'run') as run:
            run.return_value.stdout = '{"offsets":[]}'
            self.assertIsNone(M.cdc_connect_source_offset('fixture', connector))
            run.return_value.stdout = json.dumps({'offsets': [entry]})
            self.assertEqual(M.cdc_connect_source_offset('fixture', connector), entry)
            self.assertEqual(run.call_args.args[0], ['docker', 'exec', 'fixture', 'curl', '-fsS', '--max-time', '8',
                                                    f'http://127.0.0.1:8083/connectors/{connector}/offsets'])
            with self.assertRaises(M.SuiteError):
                M.cdc_connect_source_offset('fixture', 'different-connector')

    def test_source_grant_revocation_waits_for_persisted_offset_before_mutating(self):
        connector = 'addp-cdc-fixture-g1'
        persisted = {'partition': {'server': connector}, 'offset': {'lsn': 123}}
        controller = 'b' * 64
        process = {'Id': controller, 'State': {'Running': True, 'Paused': False}, 'Config': {'Labels': {
            'com.docker.compose.project': 'addp-platform',
            'com.docker.compose.service': 'transfer-backend',
            'com.docker.compose.project.working_dir': str(M.ROOT),
        }}}
        facts = json.dumps({'position': {'values': {'initial_snapshot_completed': 'true'}}, 'updated_execution': UUID})
        for observed, message in (
            (None, 'resumable Connect source offset was not persisted before Grant revocation'),
            (persisted, 'System and the original source session must be active before revocation'),
        ):
            with self.subTest(observed=observed):
                report = {}
                revoke_sources, mutate, phase = Mock(), Mock(), Mock()
                observer = Mock(side_effect=[None, observed])
                clock = SimpleNamespace(monotonic=Mock(side_effect=[0, 0, 0, 0, 0, 0, 1, 120]), sleep=Mock())
                with patch.dict(os.environ, {
                    'ADDP_ONLINE_SCAN_POSTGRES_ID': 'c' * 64, 'ADDP_ONLINE_CDC_CONTROL_ID': controller,
                    'GITHUB_SHA': 'd' * 40, 'SYSTEM_URL': 'http://127.0.0.1',
                }), patch.multiple(
                    M, time=clock, cdc_connect_source_offset=observer,
                    cdc_capture_binding=Mock(return_value={'connector': connector, 'slot': 'original', 'topic': 'original'}),
                    cdc_connect_container=Mock(return_value='connect'),
                    cdc_source_session=Mock(return_value=('active', [21, 'start'])),
                    cdc_broker_partition=Mock(return_value={'high_watermark': 7}),
                    import_module=Mock(return_value=SimpleNamespace(sql=Mock(return_value=facts))),
                    kafka_checkpoint_offset=Mock(return_value=7), kafka_target_offset=Mock(return_value=7),
                    physical=Mock(return_value=True), require_transfer_fixture=Mock(), wait_status=Mock(),
                ), patch.object(M.subprocess, 'check_output', side_effect=['started', json.dumps([process])]), \
                        patch.object(M.subprocess, 'run', side_effect=[
                            SimpleNamespace(stdout='2026-12-06T00:00:00+00:00 start 21'),
                            SimpleNamespace(returncode=1),
                        ]):
                    with self.assertRaisesRegex(M.SuiteError, message) as failure:
                        M.verify_postgres_source_lease(
                            object(), 2, 3, Mock(return_value=4), Mock(return_value=UUID), mutate, phase,
                            Mock(), revoke_sources, report, Mock(), continuous_case='pg-source-grant-revocation',
                        )
                phase.assert_called_once_with('cdc_grant_revocation')
                revoke_sources.assert_not_called()
                mutate.assert_called_once()
                self.assertTrue(mutate.call_args.args[1].endswith('/pause'))
                self.assertEqual(observer.call_count, 2)
                offsets = report['postgres_source_grant_revocation']['connect_source_offsets']
                self.assertEqual(offsets, {'before_revocation': observed})
                if observed is None:
                    self.assertEqual(M.failure_diagnostic('cdc_grant_revocation', failure.exception)['reason'],
                                     'cdc_source_offset_missing_before_revocation')

    def test_unexpected_cdc_count_remains_a_failure_and_reports_only_the_event_sequence(self):
        records = [
            {'type': 'STARTED', 'aggregate_type': 'Initial Snapshot'},
            {'type': 'IN_PROGRESS', 'aggregate_type': 'Initial Snapshot'},
            {'op': 'r', 'after': {'id': 1, 'label': 'private fixture row'}},
            {'type': 'TABLE_SCAN_COMPLETED', 'aggregate_type': 'Initial Snapshot'},
            {'op': 'r', 'after': {'id': 3, 'label': 'private fixture row'}},
            {'type': 'COMPLETED', 'aggregate_type': 'Initial Snapshot'},
        ]
        raw = '\n'.join(f"0\t{6 + index}\t{json.dumps(record)}" for index, record in enumerate(records))
        evidence = []
        with patch.object(M, 'cdc_broker_partition', return_value={'high_watermark': 12}), \
                patch.object(M, 'infra_broker_command', return_value=raw):
            with self.assertRaisesRegex(M.SuiteError, 'unexpected messages in the owned CDC transaction'):
                M.read_cdc_transaction('owned', 6, [('u', 1), ('d', 2), ('c', 3)],
                                       snapshot_skip_connector='original', observe_excess=evidence.append)
        self.assertEqual(evidence, [{'count': 6, 'truncated': False, 'events': [
            {'partition': 0, 'offset': 6, 'snapshot_notification': 'STARTED'},
            {'partition': 0, 'offset': 7, 'snapshot_notification': 'IN_PROGRESS'},
            {'partition': 0, 'offset': 8, 'op': 'r'},
            {'partition': 0, 'offset': 9, 'snapshot_notification': 'TABLE_SCAN_COMPLETED'},
            {'partition': 0, 'offset': 10, 'op': 'r'},
            {'partition': 0, 'offset': 11, 'snapshot_notification': 'COMPLETED'},
        ]}])

    def test_cdc_close_receipt_requires_current_backend_and_exact_capture(self):
        revoked = datetime.fromisoformat('2026-12-06T01:19:27.696878+08:00')
        event = {'msg': 'CDC source close acknowledged after authorization denial',
                 'tenant_id': 2, 'task_id': 1, 'generation': 1,
                 'denied_at': '2026-12-05T17:19:29.90246359Z',
                 'time': '2026-12-06T01:19:29.906299275+08:00'}
        record = {'module_name': 'transfer', 'role': 'backend', 'instance_id': UUID,
                  'message': json.dumps(event)}
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            logs = root / 'transfer' / UUID
            logs.mkdir(parents=True)
            other = logs.parent / 'bbbbbbbb-1111-4111-8111-111111111111'
            other.mkdir()
            (other / 'first.jsonl').write_text(json.dumps(record) + '\n')
            segment = logs / 'first.jsonl'
            unrelated = [
                dict(record, role='worker'),
                dict(record, instance_id=other.name),
                dict(record, message=json.dumps(dict(event, tenant_id=3))),
                dict(record, message=json.dumps(dict(event, task_id=4))),
                dict(record, message=json.dumps(dict(event, generation=2))),
                dict(record, message=json.dumps(dict(event, time='2026-12-06T01:19:26+08:00'))),
            ]
            segment.write_text(''.join(json.dumps(row) + '\n' for row in unrelated) + json.dumps(record))
            self.assertIsNone(M.cdc_source_close_receipt(root, UUID, 2, 1, 1, revoked))
            with segment.open('a') as output:
                output.write('\n')
            self.assertEqual(
                M.cdc_source_close_receipt(root, UUID, 2, 1, 1, revoked),
                (datetime.fromisoformat(event['denied_at']), datetime.fromisoformat(event['time'])),
            )

    def test_revoked_source_session_observation_requires_exact_active_sender(self):
        with patch.object(M, 'cdc_source_observation') as observe:
            for data, expected in [(None, ('binding_absent', None)),
                                   ({'identity_matches': True, 'slot_active': False, 'capture_session': None}, ('inactive', None)),
                                   ({'identity_matches': True, 'slot_active': True, 'capture_session': [21, 'start']},
                                    ('active', [21, 'start']))]:
                observe.return_value = data
                self.assertEqual(M.cdc_source_session({}), expected)
            for matches, session in [(False, [21, 'start']), (True, None), (True, [21, None])]:
                observe.return_value = {'identity_matches': matches, 'slot_active': True, 'capture_session': session}
                with self.assertRaises(M.SuiteError):
                    M.cdc_source_session({})

    def test_cdc_approval_checks_target_before_posting_and_uses_review_revision(self):
        target = {'tenant_id': 2, 'task_id': 3, 'engine_id': 4,
                  'parent_locator': 'addp://engine/4/path/public?type=schema', 'table_name': 'orders'}
        review = {'target': target, 'approval': {'revision': 7}}
        wrong = Client([review])
        with self.assertRaises(M.SuiteError):
            M.approve_cdc_target(wrong, 2, 3, 4, 'customers')
        self.assertEqual([call[0] for call in wrong.calls], ['GET'])
        client = Client([review, {'target': target, 'approval': {'revision': 8}}])
        M.approve_cdc_target(client, 2, 3, 4, 'orders')
        self.assertEqual(client.calls[1][3]['reviewed_revision'], 7)
        self.assertEqual(client.calls[1][3]['target'], target)

    def test_mysql_approval_requires_exact_database_locator(self):
        target = {'tenant_id': 2, 'task_id': 3, 'engine_id': 4, 'engine_version': 9,
                  'parent_locator': 'addp://engine/4/path/cdc_business?type=database', 'table_name': 'orders'}
        for locator in ('addp://engine/4/path/cdc_business?type=schema', 'addp://engine/4/path/other?type=database'):
            client = Client([{'target': dict(target, parent_locator=locator)}])
            with self.assertRaises(M.SuiteError):
                M.approve_cdc_target(client, 2, 3, 4, 'orders', namespace='cdc_business', namespace_type='database')
            self.assertEqual([call[0] for call in client.calls], ['GET'])
        response = {'target': target, 'approval': {'revision': 1}}
        client = Client([{'target': target}, response])
        self.assertEqual(M.approve_cdc_target(client, 2, 3, 4, 'orders', namespace='cdc_business',
                                              namespace_type='database'), response)

    def test_cdc_transaction_requires_exact_partition_offset_operation_and_key(self):
        expected = [('u', 1), ('d', 3), ('c', 4)]
        watermark = self.enterContext(patch.object(M, 'cdc_broker_partition', return_value={'high_watermark': 9}))
        consume = self.enterContext(patch.object(M, 'infra_broker_command'))
        self.assertIsNone(M.read_cdc_transaction('owned', 7, expected))
        consume.assert_not_called()
        watermark.return_value = {'high_watermark': 10}
        for change in (None, 'partition', 'offset', 'operation', 'key'):
            with self.subTest(change=change):
                lines = []
                for n, (op, key) in enumerate(expected):
                    event = {'op': 'c' if change == 'operation' and n == 0 else op,
                             'before': {'id': key}, 'after': {'id': key + int(change == 'key')}}
                    lines.append(f"{int(change == 'partition')}\t{7+n+int(change == 'offset')}\t{json.dumps(event)}")
                consume.return_value = '\n'.join(lines)
                if change:
                    with self.assertRaises(M.SuiteError):
                        M.read_cdc_transaction('owned', 7, expected)
                else:
                    self.assertEqual(len(M.read_cdc_transaction('owned', 7, expected)), 3)

    def test_cdc_restart_accepts_only_the_original_connectors_skipped_snapshot_notification(self):
        expected = [('u', 1), ('d', 2), ('c', 3)]
        watermark = self.enterContext(patch.object(M, 'cdc_broker_partition', return_value={'high_watermark': 10}))
        consume = self.enterContext(patch.object(M, 'infra_broker_command'))
        changes = [{'op': op, 'before': {'id': key}, 'after': {'id': key}} for op, key in expected]
        notification = {'id': 'note', 'type': 'SKIPPED', 'aggregate_type': 'Initial Snapshot',
                        'additional_data': {'connector_name': 'original'}, 'timestamp': 1}

        def serialize(records):
            return '\n'.join(f"0\t{7 + index}\t{json.dumps(record)}" for index, record in enumerate(records))

        consume.return_value = serialize([notification, *changes[:2]])
        self.assertIsNone(M.read_cdc_transaction('owned', 7, expected, snapshot_skip_connector='original'))
        watermark.return_value = {'high_watermark': 11}
        consume.return_value = serialize([notification, *changes])
        events = M.read_cdc_transaction('owned', 7, expected, snapshot_skip_connector='original')
        self.assertEqual(events[0], {'partition': 0, 'offset': 7, 'snapshot_notification': 'SKIPPED'})
        self.assertEqual([(event['offset'], event['op'], event['key']) for event in events[1:]],
                         [(8, 'u', 1), (9, 'd', 2), (10, 'c', 3)])
        for invalid in ({**notification, 'type': 'COMPLETED'},
                        {**notification, 'additional_data': {'connector_name': 'other'}},
                        {'op': 'r', 'after': {'id': 1}}):
            with self.subTest(record=invalid):
                consume.return_value = serialize([invalid, *changes])
                with self.assertRaises(M.SuiteError):
                    M.read_cdc_transaction('owned', 7, expected, snapshot_skip_connector='original')

    def mock_scan_observer(self, snapshot):
        self.enterContext(patch.dict(os.environ, {
            'ONLINE_SUITE': M.SUITE, 'ADDP_ONLINE_TEST_TENANT_ID': '2',
            'ADDP_ONLINE_CONTINUOUS_PG_ENGINE_ID': '10', 'ADDP_ONLINE_SCAN_POSTGRES_ID': 'a' * 64,
        }))
        postgres = import_module('scripts.test.execution-retention-readonly-online')
        return self.enterContext(patch.object(postgres, 'sql', side_effect=lambda *args, **kwargs: json.dumps(snapshot)))

    def test_scan_observer_reads_only_the_bound_fixture(self):
        _, sibling, _, observer = self.scan_fixture()
        items, boundary = M.read_scan_catalog(10, 2)
        self.assertEqual(items[M.SCAN_SIBLING], sibling)
        self.assertEqual([node['id'] for node in boundary['ancestors']], [9, 1])
        observer.assert_called_once()
        query, = observer.call_args.args
        self.assertEqual(observer.call_args.kwargs, {
            'expected_suite': M.SUITE, 'postgres_id': 'a' * 64, 'variables': {'tenant': 2, 'engine': 10},
        })
        self.assertTrue(query.startswith('BEGIN READ ONLY;'))
        self.assertIn("tenant_id = :'tenant'::bigint AND engine_id = :'engine'::bigint", query)
        self.assertIn("full_name IN ('public.continuous_cdc_target', 'public.continuous_kafka_target', "
                      "'public.continuous_scan_sibling', 'public.continuous_scheduled_target')", query)
        self.assertIn("jsonb_agg(field->>'name')", query)
        observer.reset_mock()
        for key, invalid in [('ONLINE_SUITE', 'other'), ('ADDP_ONLINE_TEST_TENANT_ID', '3'),
                             ('ADDP_ONLINE_CONTINUOUS_PG_ENGINE_ID', '11'), ('ADDP_ONLINE_SCAN_POSTGRES_ID', 'local')]:
            with self.subTest(key=key), patch.dict(os.environ, {key: invalid}), self.assertRaises(M.SuiteError):
                M.read_scan_catalog(10, 2)
        observer.assert_not_called()

    def test_scan_baseline_diagnostics_exclude_private_values(self):
        private = 'business-value-sentinel password=private'
        for items, reason in [
            ([], 'source_catalog_sibling_unavailable'),
            ([{'full_name': 'public.continuous_scan_sibling', 'tenant_id': 3, 'metadata': private}],
             'source_catalog_identity_invalid'),
        ]:
            evidence = {}
            self.mock_scan_observer({'items': items, 'ancestors': []})
            with self.assertRaises(M.SuiteError) as caught:
                M.read_scan_catalog(10, 2, evidence=evidence)
            self.assertEqual(evidence, {'source': 'hosted_postgres_readonly', 'state': 'identity_check',
                                        'matching_items': len(items)})
            self.assertEqual(M.failure_diagnostic('source_catalog', caught.exception)['reason'], reason)
        observer = self.mock_scan_observer({})
        observer.side_effect = OSError(private)
        with self.assertRaises(M.SuiteError) as caught:
            M.read_scan_catalog(10, 2)
        diagnostic = M.failure_diagnostic('source_catalog', caught.exception)
        self.assertEqual(diagnostic['reason'], 'source_catalog_observer_unavailable')
        self.assertNotIn(private, json.dumps(diagnostic))

    def test_professional_initial_authorization_is_closed_status_only(self):
        for initial in [{'status': 'pending'}, {'status': 'pending', 'code': 'scan_pending'},
                        {'status': 'issued'}, {'status': 'denied', 'code': 'source_access_denied'}]:
            item = {'execution_id': UUID, 'metadata': {'initial_authorization': initial}}
            M.assert_projection(item, UUID)
        for initial in [None, {'status': []}, {'status': 'unknown'}, {'status': 'pending', 'code': {}},
                        {'status': 'pending', 'code': None}, {'status': 'pending', 'code': 'business-value-sentinel'},
                        {'status': 'issued', 'code': 'scan_pending'}, {'status': 'denied'},
                        {'status': 'pending', 'attempts': 1}, {'status': 'issued', 'grant_request_id': UUID},
                        {'status': 'pending', 'next_attempt_unix': 1}]:
            with self.subTest(initial=initial), self.assertRaises(M.SuiteError):
                M.assert_projection({'execution_id': UUID, 'metadata': {'initial_authorization': initial}}, UUID)
        monitor = {'execution_id': UUID, 'module': 'transfer', 'task_type': 'sync',
                   'execution_boundary': 'continuous', 'queue_duration_ms': 0, 'run_duration_ms': 1,
                   'lease_state': 'none', 'metadata': {'initial_authorization': {'status': 'pending'}}}
        with self.assertRaisesRegex(M.SuiteError, 'generic diagnostic'):
            M.assert_projection(monitor, UUID, monitor=True)

    def test_failure_diagnostic_keeps_phase_without_exception_text_or_subprocess_output(self):
        self.assertEqual(M.failure_diagnostic('scheduled_completion', M.SuiteError('Owner exposed arbitrary metadata')),
                         {'phase': 'scheduled_completion', 'reason': 'owner_metadata_contract_mismatch'})
        private = 'Bearer private-token business-value-sentinel raw_response'
        for error, reason in [(M.SuiteError(private), 'request_or_contract_failed'),
                              (M.subprocess.CalledProcessError(1, private, output=private), 'subprocess_failed'),
                              (OSError(private), 'io_failed')]:
            receipt = M.failure_diagnostic('scheduled_scan', error)
            self.assertEqual(receipt, {'phase': 'scheduled_scan', 'reason': reason})
            self.assertNotIn('private-token', json.dumps(receipt))
        self.assertEqual(M.failure_diagnostic(private, ValueError(private))['phase'], 'preflight')

    def test_cleanup_records_each_owned_task_and_verifies_deletion_after_safe_history(self):
        for fail_history in [False, True]:
            calls, report = [], {}
            class Actor:
                def request(self, method, path, expected):
                    calls.append((method, path, expected))
                    if path.endswith('/executions?page_size=100'):
                        if fail_history and '/3/' in path:
                            raise M.SuiteError('Bearer private-token business-value-sentinel')
                        return SimpleNamespace(payload={'total': 1, 'data': [{'execution_id': UUID, 'status': 'success',
                            'metadata': {'initial_authorization': {'status': 'pending'}}}]})
                    if method == 'GET' and expected == (200,):
                        return SimpleNamespace(payload={'enabled': False, 'desired_state': 'stopped'})
                    return SimpleNamespace(payload={'error': 'private-token'})
            complete = M.cleanup_owned_tasks(Actor(), [(2, 'kafka', 'owned-kafka'), (3, 'scheduled', 'owned-scheduled')],
                                             lambda *args: self.fail('already quiescent'), report, lambda: None)
            self.assertEqual(complete, not fail_history)
            self.assertEqual(report['residual_resources'], int(fail_history))
            self.assertEqual([r['task_id'] for r in report['cleanup_tasks']], [3, 2])
            self.assertEqual(report['cleanup_tasks'][-1]['step'], 'verified_absent')
            self.assertIn(('DELETE', M.OWNER + '/task-definitions/2', (200,)), calls)
            self.assertIn(('GET', M.OWNER + '/task-definitions/2', (404,)), calls)
            if fail_history:
                self.assertEqual(report['cleanup_tasks'][0]['step'], 'wait_terminal_history')
                self.assertEqual(report['cleanup_tasks'][0]['failure']['reason'], 'request_or_contract_failed')
            else:
                self.assertEqual(report['cleanup'], 'passed')
                self.assertIn(('DELETE', M.OWNER + '/task-definitions/3', (200,)), calls)
                self.assertIn(('GET', M.OWNER + '/task-definitions/3', (404,)), calls)
            self.assertNotIn('private-token', json.dumps(report))

    def test_hard_delete_wait_covers_runtime_stop_but_definition_read_keeps_original_timeout(self):
        import io
        import urllib.error
        actor=M.API.GatewayClient('http://127.0.0.1:8000','private-token',10)
        before={'task_present':True,'sessions':3,'open':1,'selected':1,'selected_open':1,'operations':0}
        calls=[]
        def urlopen(request,timeout):
            method=request.get_method();calls.append((method,timeout,request.get_header('Authorization')))
            if method=='DELETE':
                if timeout<=45:raise TimeoutError('simulated server stop response needs the 45 second window')
                raise urllib.error.HTTPError(request.full_url,503,'unavailable',{},io.BytesIO(b'{"error":"unavailable"}'))
            response=io.BytesIO(b'{"id":7,"tenant_id":2,"desired_state":"stopped"}')
            response.status=200
            return response
        with patch.object(M.API.urllib.request,'urlopen',side_effect=urlopen), \
                patch.object(M,'runtime_cleanup_facts',side_effect=[before,before]):
            result=M.verify_kafka_hard_delete(actor,2,7,UUID)
        self.assertEqual([(method,timeout)for method,timeout,_ in calls],[('DELETE',60),('GET',10)])
        self.assertTrue(all(auth=='Bearer private-token' for _,_,auth in calls))
        self.assertEqual(actor.timeout,10)
        self.assertEqual(result['delete_status'],503)
        self.assertTrue(result['task_retained']and result['no_delete_dispatch'])

    def test_cdc_cleanup_allows_formal_stop_and_preserves_timeout_as_failure(self):
        import io

        for timed_out in (False, True):
            with self.subTest(timed_out=timed_out):
                chosen = M.API.GatewayClient('http://127.0.0.1:8000', 'private-token', 10)
                calls, report = [], {}

                def urlopen(request, timeout):
                    method = request.get_method()
                    calls.append((method, request.selector, timeout, request.get_header('Authorization')))
                    if method == 'POST':
                        self.assertGreater(timeout, 45)
                        self.assertEqual(json.loads(request.data), {'confirmed': True, 'confirmation_text': 'owned'})
                        if timed_out:
                            raise TimeoutError('private-timeout')
                    payload = {'total': 0, 'data': []} if 'executions' in request.selector else {'desired_state': 'running'}
                    response = io.BytesIO(json.dumps(payload).encode())
                    response.status = 404 if len(calls) == 5 else 200
                    return response

                def mutate(actor, path, body):
                    actor.request('POST', path, (200,), body)

                with patch.object(M.API.urllib.request, 'urlopen', side_effect=urlopen):
                    self.assertEqual(M.cleanup_owned_tasks(chosen, [(7, 'cdc', 'owned')], mutate,
                                                          report, lambda: None), not timed_out)
                self.assertEqual([(method, timeout) for method, _, timeout, _ in calls],
                                 [('GET', 10), ('POST', 60)] if timed_out else
                                 [('GET', 10), ('POST', 60), ('GET', 10), ('DELETE', 10), ('GET', 10)])
                self.assertTrue(all(auth == 'Bearer private-token' for _, _, _, auth in calls))
                self.assertEqual(calls[1][1], M.OWNER + '/task-definitions/7/stop')
                outcome, = report['cleanup_tasks']
                self.assertEqual(outcome['cdc_stop']['request_timeout_seconds'], 60)
                self.assertGreaterEqual(outcome['cdc_stop']['elapsed_ms'], 0)
                if timed_out:
                    self.assertEqual(outcome['failure']['reason'], 'transport_timeout')
                    self.assertNotIn('http_status', outcome['cdc_stop'])
                else:
                    self.assertEqual(outcome['cdc_stop']['http_status'], 200)
                    self.assertEqual(outcome['step'], 'verified_absent')
                self.assertNotIn('private-', json.dumps(report))

    def test_cdc_hard_exit_requires_the_exact_stop_rejection_and_no_capture_cleanup(self):
        recovered = 'bbbbbbbb-2222-4222-8222-222222222222'
        topic, connector = '__addp_cdc.owned', 'owned'
        binding = {'topic': topic, 'connector': connector, 'slot': 'owned', 'publication': 'owned'}
        before = {'task_present': True, 'sessions': 2, 'open': 2, 'selected': 1,
                  'selected_open': 1, 'operations': 0}
        after = {**before, 'open': 1}
        error = {'error': 'wait for database CDC target apply runtime to stop: '
                          'timed out waiting for continuous runtime of task 7 to stop'}
        for change in ('none', 'other_error', 'early', 'old_also_closed', 'cleanup_dispatched',
                       'capture_changed', 'extra_slot', 'missing_publication_count'):
            with self.subTest(change=change):
                client = M.API.GatewayClient('http://127.0.0.1:8000', 'private-token', 10)
                read = unittest.mock.Mock(return_value=SimpleNamespace(
                    payload={'id': 7, 'tenant_id': 2, 'desired_state': 'stopped'}))
                mutate = unittest.mock.Mock(return_value=error if change != 'other_error' else {'error': 'unrelated'})
                original = {**after, 'selected_open': 0} if change == 'old_also_closed' else after
                replacement = {**after, 'selected_open': 0, 'operations': int(change == 'cleanup_dispatched')}
                final_binding = {**binding, 'slot': 'changed'} if change == 'capture_changed' else binding
                inventory = {'slot_count': 2 if change == 'extra_slot' else 1}
                if change != 'missing_publication_count':
                    inventory['publication_count'] = 1
                with patch.object(client, 'request', read), \
                        patch.object(M.time, 'monotonic', side_effect=[0, 44 if change == 'early' else 45.01]), \
                        patch.object(M, 'runtime_cleanup_facts', side_effect=[before, original, replacement]) as witness, \
                        patch.object(M, 'cdc_capture_binding', side_effect=[binding, final_binding]), \
                        patch.object(M, 'cdc_broker_partition', return_value={'high_watermark': 9}), \
                        patch.object(M, 'physical', return_value=True), \
                        patch.object(M, 'cdc_native_observation', return_value=(inventory, {})) as native, \
                        patch.object(M, 'wait_status') as terminal:
                    args = (client, mutate, 2, 7, 10, 'owned', (topic, connector), UUID, recovered)
                    if change == 'none':
                        proof = M.verify_cdc_hard_exit_stop(*args)
                        self.assertEqual(proof['stop_http_status'], 500)
                        self.assertEqual(proof['stop_elapsed_ms'], 45010)
                        self.assertTrue(proof['no_destructive_cleanup'])
                        self.assertEqual((proof['source_slot_count'], proof['source_publication_count']), (1, 1))
                        self.assertEqual(proof['after']['selected_open'], 1)
                        self.assertEqual(proof['replacement']['selected_open'], 0)
                        self.assertEqual(witness.call_args_list, [unittest.mock.call(2, 7, execution)
                                                                  for execution in (UUID, UUID, recovered)])
                        native.assert_called_once_with(binding)
                        terminal.assert_called_once_with(client, recovered, 'cancelled')
                    else:
                        with self.assertRaises(M.SuiteError):
                            M.verify_cdc_hard_exit_stop(*args)
                mutate.assert_called_once()
                actor, path, confirmation, expected = mutate.call_args.args
                self.assertEqual((actor.base_url, actor.token, actor.timeout), (client.base_url, client.token, 60))
                self.assertEqual((path, confirmation, expected), (M.OWNER + '/task-definitions/7/stop',
                    {'confirmed': True, 'confirmation_text': 'owned'}, (500,)))

    def test_cdc_hard_exit_retains_resources_for_deployment_only_with_verified_proof(self):
        tasks = [(7, 'cdc', 'owned')]
        for verified in (False, True):
            report = {'cdc_hard_exit': {'task_id': 7}} if verified else {}
            actor = SimpleNamespace(request=unittest.mock.Mock())
            self.assertEqual(M.cleanup_owned_tasks(actor, tasks, None, report, lambda: None, hard_task=7), verified)
            self.assertEqual(report['cleanup_tasks'][0]['result'], 'retained_for_deployment' if verified else 'failed')
            actor.request.assert_not_called()

    def test_graceful_cdc_stop_checks_exit_order_and_isolated_physical_effects(self):
        selected = {'id': 7, 'execution': UUID, 'name': 'owned', 'source': 'continuous_source'}
        peer = {'id': 8, 'execution': 'bbbbbbbb-2222-4222-8222-222222222222', 'name': 'peer',
                'source': 'continuous_scan_sibling'}
        owned_binding, peer_binding = [
            dict(slot=f'slot_{task}', publication=f'pub_{task}', connector=f'connect_{task}', topic=f'__addp_cdc.2.{task}.1')
            for task in (7, 8)]
        present = dict.fromkeys(('slot_present', 'publication_present', 'bound'), True)
        active = {'task_present': True, 'sessions': 1, 'open': 1, 'selected': 1, 'selected_open': 1, 'operations': 0}
        shared = {'KAFKA_CONNECT_CONFIG_TOPIC': 'configs', 'KAFKA_CONNECT_STATUS_TOPIC': 'status',
                  'KAFKA_CONNECT_OFFSET_TOPIC': 'offsets'}

        for change in ('none', 'early_cleanup', 'peer_connector_gone', 'shared_topic_gone', 'target_topic_retained'):
            with self.subTest(change=change):
                client = M.API.GatewayClient('http://127.0.0.1:8000', 'private-token', 10)
                mutate, compare = unittest.mock.Mock(), unittest.mock.Mock()
                receipts = {'capture_status': 'stopped', 'worker_exited_at': 'time-worker', 'capture_stopped_at': 'time-stop',
                    'operations': [{'kind': 'capture_' + kind, 'status': 'succeeded',
                                    'after_worker_exit': change != 'early_cleanup', 'exact_capture': True, 'completed_at': 'time-op'}
                                   for kind in ('connector', 'source', 'group', 'topic', 'acl')]}
                read = SimpleNamespace(payload={'id': 7, 'tenant_id': 2, 'desired_state': 'stopped',
                                                'capture': {'status': 'stopped'}})
                topics = [{'name': name, 'partitions': 1, 'replicas': 1}
                          for name in (*shared.values(), owned_binding['topic'], peer_binding['topic'])]
                after = [topic for topic in topics if not
                         (topic['name'] == owned_binding['topic'] and change != 'target_topic_retained') and not
                         (topic['name'] == 'configs' and change == 'shared_topic_gone')]
                poll = [json.dumps(value) for value in
                        [[owned_binding['connector'], peer_binding['connector']], present, present,
                         [] if change == 'peer_connector_gone' else [peer_binding['connector']],
                         dict.fromkeys(present, False), present]]
                calls = [SimpleNamespace(stdout=value) for value in poll]
                with patch.dict(os.environ, shared), patch.object(client, 'request', return_value=read), \
                        patch.object(M, 'cdc_capture_binding', side_effect=[owned_binding, peer_binding, peer_binding]), \
                        patch.object(M, 'runtime_cleanup_facts', return_value=active), \
                        patch.object(M, 'cdc_connect_container', return_value='c' * 64), \
                        patch.object(M, 'infra_broker_command', side_effect=[json.dumps(topics), json.dumps(after)]), \
                        patch.object(M.subprocess, 'run', side_effect=calls), patch.object(M, 'wait_status'), \
                        patch.object(M, 'cdc_stop_receipts', return_value=receipts), \
                        patch.object(M, 'physical', return_value=True) as physical:
                    args = (client, mutate, compare, 2, 10, selected, peer)
                    if change == 'none':
                        proof = M.verify_cdc_graceful_stop(*args)
                        self.assertEqual(proof['stop_http_status'], 200)
                        self.assertTrue(proof['peer']['marker_target_rows_verified'])
                        self.assertTrue(all(proof['stopped']['before'].values()))
                        self.assertFalse(any(proof['stopped']['after'].values()))
                        self.assertEqual(set(proof['connect_shared_topics']), set(shared.values()))
                        self.assertEqual(physical.call_args_list, [unittest.mock.call(name) for name in
                           ('insert-cdc-peer-marker', 'verify-cdc-peer-marker', 'verify-cdc-initial')])
                    else:
                        with self.assertRaises(M.SuiteError):
                            M.verify_cdc_graceful_stop(*args)
                        physical.assert_not_called()
                mutate.assert_called_once()
                actor, path, request = mutate.call_args.args
                self.assertEqual(actor.timeout, 60)
                self.assertEqual((path, request), (M.OWNER + '/task-definitions/7/stop',
                                                  {'confirmed': True, 'confirmation_text': 'owned'}))

    def test_graceful_stop_reads_receipts_only_for_the_exact_task_and_invocation(self):
        sample = {'operations': [], 'worker_exited_at': None}
        sql = self.mock_scan_observer(sample)
        self.assertEqual(M.cdc_stop_receipts(2, 7, UUID), sample)
        query, = sql.call_args.args
        self.assertIn('BEGIN READ ONLY;', query)
        self.assertIn('s.stopped_at < o.created_at', query)
        self.assertIn('o.capture_resource_id = r.id', query)
        self.assertEqual(sql.call_args.kwargs['variables'], {'tenant': 2, 'task': 7, 'execution': UUID})
        with self.assertRaises(M.SuiteError):
            M.cdc_stop_receipts(3, 7, UUID)
        sql.assert_called_once()

    def test_dlq_exact_reference_and_original_bytes_never_enter_the_summary(self):
        source_identity = 'addp://engine/10/path/continuous_events?type=topic'
        identity = '557ff775-8c07-5d85-81c3-e2559a11ab46'
        stamp = '2026-11-29T00:00:00.123Z'
        source = {'topic': 'continuous_events', 'partition': 0, 'offset': 0,
                  'timestamp': 1795910400123, 'key': 'private-key', 'value': 'private-value',
                  'headers': [{'key': 'header', 'value': 'private-header'}]}
        facts = {'apply': UUID, 'source': source_identity}
        letter = {**facts, 'identity': identity, 'first_execution_id': UUID, 'last_execution_id': UUID,
                  'source_topic': source['topic'], 'source_partition': '0', 'source_offset': 0, 'source_timestamp': stamp,
                  'payload_topic': '__addp_dlq.2.7', 'payload_partition': 0, 'payload_offset': 8, 'payload_available': True,
                  'error_code': 'incompatible_field_type', 'error_category': 'type_conversion', 'occurrence_count': 1}
        schema = 'transfer.dead_letter/v1'
        record = {'key_base64': base64.b64encode(source['key'].encode()).decode(),
                  'value_base64': base64.b64encode(source['value'].encode()).decode(),
                  'headers': [{'key': 'header', 'value_base64': base64.b64encode(b'private-header').decode()}]}
        envelope = {'schema': schema, 'identity': identity, 'tenant_id': 2, 'task_id': 7, 'execution_id': UUID,
                    'apply_identity': UUID, 'source': {'identity': source_identity, 'topic': source['topic'],
                        'partition': '0', 'offset': 0, 'timestamp': stamp}, 'record': record,
                    'error': {'code': letter['error_code'], 'category': letter['error_category']}}
        payload = {'topic': letter['payload_topic'], 'partition': 0, 'offset': 8, 'key': identity,
                   'headers': [{'key': 'addp-schema', 'value': schema}], 'value': json.dumps(envelope)}
        proof = M.verify_kafka_dlq_payload(2, 7, UUID, facts, letter, source, payload)
        self.assertEqual((proof['source_offset'], proof['payload_offset'], proof['value_bytes']), (0, 8, 13))
        self.assertEqual(len(proof['identity_sha256']), 64)
        serialized = json.dumps(proof)
        for private in (identity, source_identity, 'private-key', 'private-value', 'private-header', '__addp_dlq'):
            self.assertNotIn(private, serialized)
        for changed in ({'key': UUID}, {'offset': 9},
                        {'value': json.dumps({**envelope, 'record': {**record, 'headers': []}})},
                        {'value': json.dumps({**envelope, 'source': {**envelope['source'], 'offset': 1}})},
                        {'value': json.dumps({**envelope, 'record': {**record, 'value_base64': 'eA=='}})}):
            with self.subTest(changed=list(changed)), self.assertRaises(M.SuiteError):
                M.verify_kafka_dlq_payload(2, 7, UUID, facts, letter, source, {**payload, **changed})

    def test_dlq_observer_reads_control_reference_and_checkpoint_in_exact_scope(self):
        sample = {'letters': [], 'checkpoint': None}
        sql = self.mock_scan_observer(sample)
        self.assertEqual(M.kafka_dlq_state(2, 7), sample)
        query, = sql.call_args.args
        self.assertTrue(query.startswith('BEGIN READ ONLY;'))
        self.assertIn("d.tenant_id=:'tenant'::bigint AND d.task_id=:'task'::bigint", query)
        self.assertIn("'payload_offset', d.payload_offset", query)
        self.assertEqual(sql.call_args.kwargs['variables'], {'tenant': 2, 'task': 7})
        with self.assertRaises(M.SuiteError):
            M.kafka_dlq_state(3, 7)
        sql.assert_called_once()

    def test_hard_exit_requires_exact_old_session_refusal_and_no_delete_intent(self):
        path = M.OWNER + '/task-definitions/7'
        before = {'task_present': True, 'sessions': 3, 'open': 1, 'selected': 1,
                  'selected_open': 1, 'operations': 0}
        for status in (502, 503):
            actor = SimpleNamespace(base_url='http://127.0.0.1:8000', token='private-token', request=unittest.mock.Mock(side_effect=[
                SimpleNamespace(status=status, payload={'error': 'unavailable'}),
                SimpleNamespace(payload={'id': 7, 'tenant_id': 2, 'desired_state': 'stopped'}),
            ]))
            with patch.object(M.API, 'GatewayClient', return_value=actor) as factory, \
                    patch.object(M, 'runtime_cleanup_facts', side_effect=[before, before]):
                result = M.verify_kafka_hard_delete(actor, 2, 7, UUID)
            factory.assert_called_once_with(actor.base_url, actor.token, 60)
            self.assertEqual(result, {'task_id': 7, 'execution_id': UUID, 'delete_status': status,
                'original_invocation_unconfirmed': True, 'task_retained': True, 'no_delete_dispatch': True})
            self.assertEqual(actor.request.call_args_list, [
                unittest.mock.call('DELETE', path, (502, 503)), unittest.mock.call('GET', path, (200,)),
            ])
        actor.request.reset_mock()
        with patch.object(M, 'runtime_cleanup_facts', return_value={**before, 'selected_open': 0}), self.assertRaises(M.SuiteError):
            M.verify_kafka_hard_delete(actor, 2, 7, UUID)
        actor.request.assert_not_called()
        actor.request.side_effect = [SimpleNamespace(status=503, payload={}),
                                     SimpleNamespace(payload={'id': 7, 'tenant_id': 2, 'desired_state': 'stopped'})]
        with patch.object(M.API, 'GatewayClient', return_value=actor), \
                patch.object(M, 'runtime_cleanup_facts', side_effect=[before, {**before, 'operations': 1}]), \
                self.assertRaises(M.KafkaHardDeleteFailure) as caught:
            M.verify_kafka_hard_delete(actor, 2, 7, UUID)
        self.assertEqual(caught.exception.diagnostic['step'], 'post_delete_verify')

    def test_hard_delete_failure_locates_each_boundary_without_private_error_text(self):
        private='Bearer private-token business-value-sentinel raw_response'
        before={'task_present':True,'sessions':3,'open':1,'selected':1,'selected_open':1,'operations':0}
        for step in ['pre_delete_facts','delete_request','delete_response','definition_read',
                     'definition_verify','post_delete_facts','post_delete_verify']:
            actor=SimpleNamespace(base_url='http://127.0.0.1:8000',token='private-token',
                request=unittest.mock.Mock(return_value=SimpleNamespace(payload={
                    'id':8 if step=='definition_verify' else 7,'tenant_id':2,'desired_state':'stopped'})))
            response=SimpleNamespace(status=503,payload={'raw_response':private}if step=='delete_response'else{})
            deletion=SimpleNamespace(request=unittest.mock.Mock(return_value=response))
            facts=[M.SuiteError(private)if step=='pre_delete_facts'else before,
                   M.SuiteError(private)if step=='post_delete_facts'else {**before,'operations':1}if step=='post_delete_verify'else before]
            if step=='delete_request':deletion.request.side_effect=M.SuiteError(private)
            if step=='definition_read':actor.request.side_effect=M.SuiteError(private)
            with self.subTest(step=step), patch.object(M.API,'GatewayClient',return_value=deletion), \
                    patch.object(M,'runtime_cleanup_facts',side_effect=facts), \
                    self.assertRaises(M.KafkaHardDeleteFailure)as caught:
                M.verify_kafka_hard_delete(actor,2,7,UUID)
            value=caught.exception.diagnostic
            self.assertEqual(value['step'],step)
            self.assertEqual(value['reason'],'contract_failed')
            self.assertEqual(value['delete_request_timeout_seconds'],60)
            self.assertNotIn('private',json.dumps(value))
            self.assertNotIn('business-value-sentinel',json.dumps(value))
            self.assertLessEqual(deletion.request.call_count,1)
            if step not in ['pre_delete_facts','delete_request']:self.assertEqual(value['delete_http_status'],503)

    def test_hard_delete_transport_and_response_causes_have_closed_safe_categories(self):
        import urllib.error
        for cause,reason in [(TimeoutError('private'),'transport_timeout'),
                (urllib.error.URLError(TimeoutError('private')),'transport_timeout'),
                (urllib.error.URLError('private'),'transport_unavailable'),
                (json.JSONDecodeError('private','private',0),'invalid_response')]:
            error=M.SuiteError('private raw response');error.__cause__=cause
            value=M.KafkaHardDeleteFailure('delete_request',error,None)
            self.assertEqual(value.diagnostic,{'step':'delete_request','reason':reason,'delete_request_timeout_seconds':60})
            self.assertEqual(M.failure_diagnostic('kafka_hard_delete',value),
                             {'phase':'kafka_hard_delete','reason':'kafka_hard_delete_'+reason})

    def test_cleanup_only_deletes_graceful_task_and_requires_physical_dlq_absence(self):
        stopped = {'task_present': True, 'sessions': 1, 'open': 0, 'selected': 1,
                   'selected_open': 0, 'operations': 0}
        path = M.OWNER + '/task-definitions/8'
        tasks = [(7, 'kafka', 'hard'), (8, 'kafka-graceful', 'normal')]
        for topic_after in (False, True):
            report = {'kafka_hard_exit': {'task_id': 7}}
            actor = SimpleNamespace(request=unittest.mock.Mock(return_value=SimpleNamespace(
                payload={'desired_state': 'stopped'})))
            with patch.object(M, 'history', return_value=[{'status': 'cancelled'}]), \
                    patch.object(M, 'runtime_cleanup_facts', return_value=stopped) as facts, \
                    patch.object(M, 'kafka_dlq_exists', side_effect=[True, topic_after]) as dlq:
                success = M.cleanup_owned_tasks(actor, tasks, None, report, lambda: None,
                                               hard_task=7, graceful=(2, 8, UUID))
            self.assertEqual(success, not topic_after)
            self.assertEqual(report['expected_deployment_residuals'], 1)
            self.assertEqual(report['residual_resources'], 1 + int(topic_after))
            self.assertEqual(report['cleanup_tasks'][-1]['result'], 'retained_for_deployment')
            self.assertEqual(actor.request.call_args_list, [unittest.mock.call('GET', path, (200,)),
                unittest.mock.call('DELETE', path, (200,)), unittest.mock.call('GET', path, (404,))])
            facts.assert_called_once_with(2, 8, UUID)
            self.assertEqual(dlq.call_count, 2)
            self.assertEqual('kafka_graceful_exit' in report, not topic_after)
        actor.request.reset_mock()
        report = {}
        self.assertFalse(M.cleanup_owned_tasks(actor, tasks[:1], None, report, lambda: None, hard_task=7))
        actor.request.assert_not_called()
        self.assertEqual(report['expected_deployment_residuals'], 0)

    def test_kafka_observer_returns_only_bound_counts_and_reads_exact_topic(self):
        facts = {'task_present': True, 'sessions': 1, 'open': 0, 'selected': 1,
                 'selected_open': 0, 'operations': 0}
        sql = self.mock_scan_observer(facts)
        self.assertEqual(M.runtime_cleanup_facts(2, 7, UUID), facts)
        self.assertTrue(sql.call_args.args[0].startswith('BEGIN READ ONLY;'))
        self.assertEqual(sql.call_args.kwargs['variables'], {'tenant': 2, 'task': 7, 'execution': UUID})
        sql.reset_mock()
        with self.assertRaises(M.SuiteError):
            M.runtime_cleanup_facts(3, 7, UUID)
        sql.assert_not_called()

        broker_id = 'b' * 64
        broker = {'Id': broker_id, 'State': {'Running': True}, 'Config': {'Labels': {
            'com.docker.compose.project': 'addp-infra', 'com.docker.compose.service': 'redpanda',
            'com.docker.compose.project.working_dir': str(M.ROOT),
        }}}
        with patch.dict(os.environ, {'ADDP_ONLINE_DLQ_REDPANDA_ID': broker_id,
                                    'INFRA_KAFKA_TRANSFER_PASSWORD': 'private-sentinel'}), \
                patch.object(M.FAULTS.SUPPORT, 'deployment_secret'), \
                patch.object(M.subprocess, 'run') as command:
            for names, present in [(['__addp_dlq.2.7', '__addp_dlq.2.70'], True),
                                   (['__addp_dlq.2.70', '__addp_dlq.3.7'], False)]:
                command.side_effect = [SimpleNamespace(stdout=json.dumps([broker])),
                    SimpleNamespace(stdout=json.dumps([{'name': name} for name in names]))]
                self.assertIs(M.kafka_dlq_exists(2, 7), present)
                self.assertEqual(command.call_args.args[0][1:5],
                                 ['exec', '-e', 'INFRA_KAFKA_TRANSFER_PASSWORD', broker_id])
                self.assertNotIn('private-sentinel', str(command.call_args))
            command.reset_mock()
            command.side_effect = [SimpleNamespace(stdout=json.dumps([{**broker, 'Id': 'c' * 64}]))]
            with self.assertRaises(M.SuiteError):
                M.kafka_dlq_exists(2, 7)
            command.assert_called_once()

    def test_scenario_error_survives_a_second_history_failure_during_cleanup(self):
        calls, report = [], {}
        self_case = self
        class Actor:
            def request(self, method, path, expected, body=None):
                calls.append((method, path))
                if path.endswith('/scan/run/manual') or path.endswith('/start'):
                    return SimpleNamespace(payload={'execution_id': UUID, 'metadata': {}})
                if path == '/api/v1/meta/executions/' + UUID:
                    self_case.assertEqual(expected, (404,))
                    return SimpleNamespace(payload={'status': 'success'})
                if path == M.OWNER + '/task-definitions':
                    return SimpleNamespace(payload={'id': 1, 'tenant_id': 2})
                if path.endswith('/executions?page_size=100'):
                    return SimpleNamespace(payload={'total': 1, 'data': [{'execution_id': UUID, 'status': 'success',
                        'metadata': {'initial_authorization': {'status': 'issued', 'grant_request_id': UUID}}}]})
                if path == M.OWNER + '/task-definitions/1':
                    return SimpleNamespace(payload={'desired_state': 'stopped'})
                raise AssertionError('unexpected fixture operation')
        class Preparer(Actor):
            def request(self, method, path, expected, body=None):
                if path == '/api/v1/meta/executions/' + UUID:
                    return SimpleNamespace(payload={'status': 'success', 'triggered_by': 34})
                return super().request(method, path, expected, body)
        with patch.object(M.REGISTRATION, 'source_grant_participants', return_value=('34', '31')), \
                patch.object(M, 'prepare_topic_source'), \
                patch.object(M, 'read_scan_catalog', return_value=({}, {'sibling': {'id': 9}, 'ancestors': [{}, {}]})), \
                patch.object(M.API, 'wait_meta_scan_tick'), \
                patch.object(M, 'wait_status', side_effect=M.SuiteError('execution reached an unexpected terminal status')), \
                self.assertRaisesRegex(M.SuiteError, 'unexpected terminal status'):
            M.run_suite(Actor(), None, None, Actor(), None, None, None, 2, 'run-1', 10, 11,
                        report, lambda: None, None, preparer=Preparer())
        self.assertEqual(report['failure']['phase'], 'kafka_initial')
        self.assertEqual(report['failure']['reason'], 'unexpected_terminal_status')
        self.assertEqual(report['cleanup'], 'failed')
        self.assertEqual(report['cleanup_tasks'][0]['step'], 'wait_terminal_history')
        self.assertEqual(report['cleanup_tasks'][0]['failure']['reason'], 'owner_authorization_status_contract_mismatch')
        self.assertFalse(any(method == 'DELETE' for method, _ in calls))

    def test_owner_browser_control_requires_bound_observation_and_restored_process_proof(self):
        with tempfile.TemporaryDirectory() as directory:
            control = Path(directory)
            marker = {'run_id': 'run-1', 'phase': 'owner_unavailable', 'execution_id': UUID}
            process = SimpleNamespace(poll=lambda: None)
            def stopped(operation):
                M.write_browser_marker(control, 'owner_failure_observed', marker)
                operation()
                self.assertEqual(json.loads((control / 'owner_stopped.json').read_text()), marker)
                return {'owner_pid': 42, 'stopped_verified': True, 'resumed_verified': True}
            faults = SimpleNamespace(stop_owner_during=stopped)
            self.assertTrue(M.observe_browser_owner_outage(control, marker, process, faults)['resumed_verified'])
            M.write_browser_marker(control, 'owner_failure_observed', {**marker, 'execution_id': 'other'})
            def wrong_marker(operation):
                operation()
            with self.assertRaisesRegex(M.SuiteError, 'control identity'):
                M.observe_browser_owner_outage(control, marker, process, SimpleNamespace(stop_owner_during=wrong_marker))
            for proof in [None, {'owner_pid': 42, 'stopped_verified': True, 'resumed_verified': False},
                          {'owner_pid': True, 'stopped_verified': True, 'resumed_verified': True},
                          {'owner_pid': 42, 'stopped_verified': True, 'resumed_verified': True, 'raw_response': {}}]:
                with self.subTest(proof=proof), self.assertRaisesRegex(M.SuiteError, 'process identity'):
                    M.observe_browser_owner_outage(control, marker, process,
                        SimpleNamespace(stop_owner_during=lambda action: proof))

    def test_owner_browser_control_does_not_wait_after_failed_browser(self):
        with tempfile.TemporaryDirectory() as directory, self.assertRaisesRegex(M.SuiteError, 'controlled observation'):
            M.wait_browser_marker(Path(directory), 'owner_failure_observed', {}, SimpleNamespace(poll=lambda: 1))

    def test_owner_browser_receipt_binds_two_real_executions_current_user_and_external_fault(self):
        second = 'bbbbbbbb-1111-4111-8111-111111111111'
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            artifacts, secrets = root / 'artifacts', root / 'private'
            artifacts.mkdir(); secrets.mkdir()
            subject = {'tenant_id': '2', 'principal_id': '33'}
            marker = {'run_id': 'run-1', 'phase': 'owner_unavailable', 'execution_id': UUID}
            proof = {'owner_pid': 42, 'stopped_verified': True, 'resumed_verified': True}
            env = {'ADDP_ONLINE_ARTIFACT_DIR': str(artifacts),
                   'ADDP_ONLINE_TEST_USER_USERNAME': 'external-online-consumer',
                   'ADDP_ONLINE_TEST_USER_PASSWORD': 'private-password'}
            class Process:
                pid = 999999
                def __init__(self, args, **kwargs):
                    self.ended = False
                    self.control = Path(kwargs['env']['ADDP_CONTINUOUS_BROWSER_CONTROL'])
                    M.write_browser_marker(self.control, 'ready', marker)
                    M.write_browser_marker(self.control, 'owner_failure_observed', marker)
                def poll(self): return 0 if self.ended else None
                def wait(self, timeout):
                    assert json.loads((self.control / 'owner_stopped.json').read_text()) == marker
                    assert json.loads((self.control / 'release.json').read_text()) == marker
                    report = {'schema_version': 'addp.continuous-execution-browser/v1', 'phase': 'owner_unavailable',
                              'run_id': 'run-1', 'tenant_id': '2', 'principal_id': '33',
                              'execution_ids': [UUID, second], 'checks': M.OWNER_OUTAGE_CHECKS, 'result': 'passed'}
                    (artifacts / 'continuous-browser-owner_unavailable.json').write_text(json.dumps(report))
                    self.ended = True
                    return 0
            class Faults:
                def stop_owner_during(self, operation):
                    operation()
                    return proof
            with patch.dict(os.environ, env), patch.object(M.subprocess, 'Popen', Process):
                result = M.run_browser('owner_unavailable', [UUID, second], subject, 'run-1', secrets, faults=Faults())
            self.assertEqual(result['owner_process'], proof)
            self.assertEqual(result['execution_ids'], [UUID, second])
            receipt = artifacts / 'continuous-browser-owner_unavailable.json'
            self.assertEqual(json.loads(receipt.read_text()), result)
            self.assertNotIn('private-password', receipt.read_text())
            self.assertEqual(list(secrets.iterdir()), [])
        for ids in [[UUID], [UUID, UUID], [UUID, 'invalid']]:
            with self.subTest(ids=ids), self.assertRaises(M.SuiteError):
                M.run_browser('owner_unavailable', ids, {}, 'run-1', '/not-used', faults=object())
        with self.assertRaisesRegex(M.SuiteError, 'fault binding'):
            M.run_browser('owner_unavailable', [UUID, second], {}, 'run-1', '/not-used')

    def test_scheduled_scan_requires_exact_parent_user_and_peer_isolation(self):
        execution = {'execution_id': UUID, 'status': 'success', 'trigger_type': 'scheduled', 'trigger_by': 31, 'metadata': {}}
        scan_id = 'bbbbbbbb-1111-4111-8111-111111111111'
        scan = {'execution_id': scan_id, 'status': 'success', 'triggered_by': 31, 'parent_execution_id': UUID}
        owner, peer = Client([scan]), Client([execution, {'error': 'not found'}])
        self.assertTrue(M.assert_scheduled_scan_origin(owner, peer, execution, scan_id, 31))
        self.assertEqual(peer.calls[0][2], (200,))
        self.assertEqual(peer.calls[1][2], (404,))
        for changed in [{**scan, 'triggered_by': 32}, {**scan, 'parent_execution_id': scan_id},
                        {**scan, 'status': 'failed'}]:
            with self.subTest(scan=changed), self.assertRaises(M.SuiteError):
                M.assert_scheduled_scan_origin(Client([changed]), Client([{}]), execution, scan_id, 31)
        for changed in [{**execution, 'trigger_type': 'manual'}, {**execution, 'trigger_by': 32}]:
            with self.assertRaises(M.SuiteError):
                M.assert_scheduled_scan_origin(Client([scan]), Client([{}]), changed, scan_id, 31)
        with self.assertRaises(M.SuiteError):
            M.assert_scheduled_scan_origin(Client([scan]), Client([execution, {'execution_id': scan_id}]), execution, scan_id, 31)

    def test_scheduled_body_uses_existing_scanned_source_and_a_single_new_target(self):
        body = M.scheduled_task_body('scheduled', 10)
        self.assertTrue(body['enabled'] and body['auto_scan_metadata'])
        self.assertEqual(body['schedule'], '*/15 * * * * *')
        self.assertEqual(body['config']['runtime'], {'boundary': 'bounded'})
        self.assertEqual(body['config']['source']['locator'], 'addp://engine/10/path/public/continuous_scan_sibling?type=table')
        self.assertEqual(body['config']['target']['name'], 'continuous_scheduled_target')

    def test_failed_scheduled_phase_pauses_future_ticks_before_cleanup(self):
        calls = []
        def mutate(*args):
            calls.append(args)
        actor = object()
        M.quiesce_task_for_cleanup(actor, 7, 'scheduled', 'scheduled',
                                  {'enabled': True, 'desired_state': 'stopped'}, mutate, {})
        self.assertEqual(calls, [(actor, M.OWNER + '/task-definitions/7/pause')])
        calls.clear()
        M.quiesce_task_for_cleanup(actor, 7, 'scheduled', 'scheduled',
                                  {'enabled': False, 'desired_state': 'stopped'}, mutate, {})
        self.assertEqual(calls, [])
        with self.assertRaises(M.SuiteError):
            M.quiesce_task_for_cleanup(actor, 9, 'unknown', 'foreign', {}, mutate, {})

    def scan_fixture(self):
        sibling = {'id': 5, 'engine_id': 10, 'tenant_id': 2, 'node_id': 9, 'item_type': 'table',
                   'full_name': 'public.continuous_scan_sibling', 'fingerprint': 'sibling',
                   'scanned_at': '2026-10-16T09:00:00Z', 'scanned_depth': 'deep', 'row_count': 2}
        schema = {'id': 9, 'engine_id': 10, 'tenant_id': 2, 'parent_node_id': 1,
                  'scan_status': 'completed', 'scanned_depth': 'deep', 'scanned_at': sibling['scanned_at']}
        root = {**schema, 'id': 1, 'parent_node_id': None}
        target = {**sibling, 'id': 6, 'full_name': 'public.continuous_cdc_target', 'fingerprint': 'target',
                  'scanned_at': '2026-10-16T09:00:02Z', 'fields': ['id', 'label']}
        snapshot = {'items': [sibling, target], 'ancestors': [schema, root]}
        return snapshot, sibling, target, self.mock_scan_observer(snapshot)

    def test_target_scan_requires_fresh_deep_schema_and_preserves_outside_facts(self):
        snapshot, sibling, target, _ = self.scan_fixture()
        _, boundary = M.read_scan_catalog(10, 2)
        def wait(fields):
            return M.wait_target_scan(10, 2, 'continuous_cdc_target', fields, boundary)

        proof = wait({'id', 'label'})
        self.assertEqual(proof['target_locator'], 'addp://engine/10/path/public/continuous_cdc_target?type=table')
        self.assertEqual(proof['item_id'], 6)
        with patch.object(M, 'until', side_effect=lambda check: self.assertIsNone(check())):
            wait({'id', 'label', 'scan_extra'})
        target['fields'].append('scan_extra')
        target['scanned_at'] = '2026-10-16T09:00:04Z'
        self.assertEqual(wait({'id', 'label', 'scan_extra'})['fields'], ['id', 'label', 'scan_extra'])
        for item, field, value in [(sibling, 'scanned_at', '2026-10-16T09:00:03Z'),
                                   (snapshot['ancestors'][0], 'scan_status', 'running'),
                                   (snapshot['ancestors'][1], 'scanned_depth', 'basic')]:
            old = item[field]
            item[field] = value
            with self.subTest(field=field), self.assertRaisesRegex(M.SuiteError, 'sibling facts or ancestor'):
                wait({'id', 'label', 'scan_extra'})
            item[field] = old

    def test_target_scan_rejects_wrong_identity_duplicates_and_incomplete_scan(self):
        snapshot, sibling, target, _ = self.scan_fixture()
        _, boundary = M.read_scan_catalog(10, 2)
        def wait():
            return M.wait_target_scan(10, 2, 'continuous_cdc_target', {'id', 'label'}, boundary)

        for key, value in [('tenant_id', 3), ('engine_id', 11), ('node_id', 99), ('item_type', 'file'),
                           ('fingerprint', ''), ('full_name', 'public.foreign_table'), ('id', sibling['id'])]:
            with self.subTest(key=key), patch.dict(target, {key: value}), self.assertRaises(M.SuiteError):
                wait()
        for key, value in [('scanned_at', None), ('scanned_at', sibling['scanned_at']),
                           ('scanned_depth', 'basic'), ('fields', ['id', 'id'])]:
            with self.subTest(key=key), patch.dict(target, {key: value}), \
                    patch.object(M, 'until', side_effect=lambda check: self.assertIsNone(check())):
                wait()
        snapshot['items'].append(target)
        with self.assertRaisesRegex(M.SuiteError, 'identity is duplicated'):
            wait()

    def test_scan_baseline_requires_the_exact_connected_ancestor_chain(self):
        snapshot, _, _, _ = self.scan_fixture()
        schema, root = snapshot['ancestors']
        for ancestors in [[schema], [root, schema], [schema, {**root, 'parent_node_id': schema['id']}],
                          [schema, {**root, 'tenant_id': 3}]]:
            with self.subTest(ancestors=ancestors), patch.dict(snapshot, {'ancestors': ancestors}), \
                    self.assertRaises(M.SuiteError):
                M.read_scan_catalog(10, 2)

    def test_kafka_manager_requires_real_offsets_and_no_denied_content(self):
        row = dict(partition='0', offset=0, value={'id': 1, 'label': 'business-value-sentinel-1'})
        client = Mock()
        for sample in [row, dict(row, partition='1'), dict(row, offset=1), dict(row, value={})]:
            payload = dict(data=dict(rows=[sample], preview_kind='event_stream_topic'))
            client.request.return_value = SimpleNamespace(status=200, payload=payload)
            if sample == row:
                self.assertEqual(M.kafka_preview(client, 'locator', 1), 200)
            else:
                with self.assertRaises(M.SuiteError):
                    M.kafka_preview(client, 'locator', 1)
        client.request.return_value = SimpleNamespace(status=403, payload={'data': [row]})
        with self.assertRaises(M.SuiteError):
            M.kafka_preview(client, 'locator', 0)
        self.assertEqual(client.request.call_args.args[2], (403,))

    def test_kafka_owner_checkpoint_must_match_target_ledger_and_rows(self):
        base = dict(partition='0', type='kafka_offset', version='v1')
        point = dict(base, updated_execution=UUID, position=dict(base, values={'next_offset': '2'}))
        with patch.object(M, 'kafka_dlq_state', return_value={'checkpoint': point}), \
                patch.object(M, 'kafka_target_offset', return_value=2) as ledger, \
                patch.object(M, 'physical', return_value=True) as physical:
            self.assertIs(M.kafka_grant_position(2, 8, UUID, 2), point)
            self.assertIsNone(M.kafka_grant_position(2, 8, 'other', 2))
            self.assertIsNone(M.kafka_grant_position(2, 8, UUID, 1))
            ledger.return_value = 3
            self.assertIsNone(M.kafka_grant_position(2, 8, UUID, 2))
            ledger.return_value = 2
            physical.return_value = False
            self.assertIsNone(M.kafka_grant_position(2, 8, UUID, 2))

    def test_kafka_engine_cleanup_checks_original_command_and_empty_current_rules(self):
        grants = Mock()
        for revoked, total in [([UUID], 0), (['other'], 0), ([UUID], 1)]:
            state = {'rounds': [dict(node_recursive=True, request_id=UUID, confirmed=True)]}
            grants.authorizer.request.side_effect = [
                SimpleNamespace(status=200, payload={'revoked_request_ids': revoked}),
                SimpleNamespace(payload={'total': total, 'data': []})]
            if total or revoked != [UUID]:
                with self.assertRaises(M.SuiteError):
                    M.cleanup_kafka_engine(grants, 11, state)
                self.assertNotIn('active_grants', state)
            else:
                M.cleanup_kafka_engine(grants, 11, state)
                self.assertEqual(state['active_grants'], 0)
                self.assertEqual(grants.authorizer.request.call_args_list[0].args[1],
                                 f'/api/v1/system/engines/11/access_grants/{UUID}/revoke')

    def test_kafka_two_distinct_grants_replay_and_expiry_order(self):
        grants = Mock(operator='34', recipient='35')
        grants.target = M.TransferTopicGrants.target
        grants.pending = [dict(request_id=UUID, target=grants.target(11, None, 'continuous_events', 'topic', 'service'))]
        grants.cleanup.side_effect = lambda on_revocation: on_revocation(grants.pending[0], SimpleNamespace(
            status=200, payload=dict(request_id=UUID, revoked_request_ids=[UUID])), None)
        primary = dict(item_type='topic', full_name='continuous_events', id=7)
        future = dict(item_type='topic', full_name='future.events', id=8)
        grants.consumer.request.side_effect = [SimpleNamespace(payload=x) for x in [
            [primary], {'desired_state': 'paused'}, [], [primary, future], {'desired_state': 'paused'}, []]]
        log = []
        def mutate(actor, path, body, statuses):
            log.append((path.split('/')[-1], statuses))
            if path.endswith('/access_grants'):
                self.assertEqual(body['catalog_path']['segments'], [{'term': 'service', 'kind': 'service', 'name': ''}])
                self.assertIs(body['node_recursive'], True)
                self.assertEqual(body['expiry_mode'], 'at_time')
                return dict(body, engine_id='11', operator_principal_id='34', approval_mode='independent')
            if path.endswith('/revoke'):
                return {'error_code': 'engine_access_grant_expired'}
            if statuses == (202,):
                return {'execution_id': str(M.uuid.uuid4())}
            self.assertEqual(statuses, (403,))
            return {}
        class Clock(datetime):
            seconds = 0
            @classmethod
            def now(cls, tz):
                cls.seconds += 35
                return datetime(2026, 1, 1, tzinfo=tz) + timedelta(seconds=cls.seconds)
        def position(tenant, task, execution, count):
            return dict(apply=UUID, source='continuous_events', updated_execution=execution, count=count)
        def outcome(client, execution, expected):
            if expected == 'failed':
                return {'error_details': {'code': 'transfer_topic_read_denied'}}
            count = sum(status == (202,) for _, status in log)
            return dict(records_written=count, records_read=count)
        launch = Mock(side_effect=['first', 'second'])
        report = dict(executions=[], checks=[])
        with patch.object(M, 'datetime', Clock), patch.object(M, 'scan_topics', return_value=UUID), \
                patch.object(M, 'check_kafka_rule'), patch.object(M, 'physical', return_value=True), \
                patch.object(M, 'kafka_preview', side_effect=lambda c, l, n, **kw: 200 if n else 403), \
                patch.object(M, 'kafka_grant_position', side_effect=position), patch.object(M, 'history', return_value=[]), \
                patch.object(M, 'wait_status', side_effect=outcome), patch.object(M, 'time') as timer, \
                patch.object(M, 'detail', return_value={'status': 'running', 'records_written': 1}):
            timer.monotonic.return_value = 0
            M.verify_kafka_grants(grants, 11, 10, 2, lambda kind: 8, launch, mutate, report, Mock())
        self.assertEqual([call.args for call in launch.call_args_list], [(8, 'start'), (8, 'resume')])
        self.assertEqual([action for action, expected in log if expected == (403,)], ['start', 'resume', 'replay'] * 2)
        self.assertEqual([x['close_http'] for x in report['kafka_grants']['rounds']], [200, 409])
        self.assertEqual([x['frozen_next_offset'] for x in report['kafka_grants']['rounds']], [1, 2])
        self.assertEqual(report['kafka_grants']['rounds'][1]['new_topic_http'], 200)
        M.assert_safe(report)

    def test_topic_preparation_uses_physical_scan_then_exact_topic(self):
        grants = Mock(operator="34")
        grants.authorizer.request.return_value = SimpleNamespace(payload={'status':'success','triggered_by':34})
        mutate = Mock(return_value={'execution_id':UUID})
        M.prepare_topic_source(grants, mutate, 11)
        mutate.assert_called_once_with(grants.authorizer, '/api/v1/meta/scan/run/manual',
            {'engine_id':11, 'scan_depth':'deep', 'trigger_type':'manual', 'force':True}, (201,))
        grants.grant.assert_called_once_with(11, None, 'continuous_events', 'topic', namespace_term='service')
        grants.reset_mock()
        grants.authorizer.request.return_value = SimpleNamespace(payload={'status':'failed','triggered_by':34})
        with self.assertRaises(M.SuiteError):
            M.prepare_topic_source(grants, mutate, 11)
        grants.grant.assert_not_called()

    def test_suite_enables_auto_scan_only_after_complete_absent_target_baseline(self):
        snapshot, sibling, _, observer = self.scan_fixture()
        snapshot['items'] = [sibling]
        calls = []
        class FixtureClient:
            def request(self, method, path, expected, body=None, **kwargs):
                calls.append((method, path, body))
                if path == '/api/v1/meta/scan/run/manual':
                    raise AssertionError('log consumer must not prepare the source scan')
                if path == '/api/v1/meta/executions/' + UUID:
                    self_case.assertEqual(expected, (404,))
                    return SimpleNamespace(payload={'status': 'success'})
                if path == M.OWNER + '/task-definitions':
                    self_payload = body
                    if not self_payload.get('auto_scan_metadata'):
                        raise AssertionError('continuous fixture disabled automatic scanning')
                    raise M.SuiteError('stop after verified creation request')
                raise AssertionError(f'unexpected fixture operation: {method} {path}')
        report = {}
        class Preparer(FixtureClient):
            def request(self, method, path, expected, body=None, **kwargs):
                if path == '/api/v1/meta/executions/' + UUID:
                    self_case.assertEqual(expected, (200,))
                    return SimpleNamespace(payload={'status': 'success', 'triggered_by': 34})
                self_case.assertEqual(path, '/api/v1/meta/scan/run/manual')
                calls.append((method, path, body))
                return SimpleNamespace(payload={'execution_id': UUID})
        self_case = self
        with patch.object(M.REGISTRATION, 'source_grant_participants', return_value=('34', '31')), \
                patch.object(M, 'prepare_topic_source'), patch.object(M.API, 'wait_meta_scan_tick') as tick, self.assertRaisesRegex(M.SuiteError, 'verified creation'):
            M.run_suite(FixtureClient(), None, None, FixtureClient(), None, None, None, 2, 'run-1', 10, 11,
                        report, lambda: None, None, preparer=Preparer())
        tick.assert_called_once()
        self.assertEqual(len(tick.call_args.args[0]), 3)
        self.assertEqual(report['cleanup'], 'passed')
        self.assertEqual(report['precise_scan_scope']['scans'], [])
        self.assertEqual(report['source_scan_preparation'], {'execution_id': UUID, 'principal_id': '34',
            'consumer_read_denied': True, 'peer_read_denied': True})
        before = calls[:-1]
        self.assertTrue(all(method == 'GET' or path.endswith('/manual') for method, path, _ in before))
        self.assertEqual(sum(path == '/api/v1/meta/executions/' + UUID for _, path, _ in before), 2)
        observer.assert_called_once()
        self.assertEqual(report['source_catalog_baseline'], {
            'source': 'hosted_postgres_readonly', 'state': 'identity_verified', 'matching_items': 1,
        })

    def test_schema_approval_preserves_distinct_users_and_rejects_cross_reads(self):
        initial_id = '00000000-0000-4000-8000-000000000002'
        scan_id = '00000000-0000-4000-8000-000000000003'
        fields = [{'source': 'scan_extra', 'target': 'scan_extra', 'target_type': 'string', 'nullable': True}]
        pending = {'id': 61, 'task_id': 57, 'execution_id': UUID, 'status': 'pending',
                   'approvable': True, 'suggested_fields': fields, 'from_revision': 1}
        applied = {'id': 61, 'status': 'applied', 'metadata_scan_status': 'success',
                   'metadata_scan_attempt': 1, 'to_revision': 2, 'metadata_scan_execution_id': scan_id}
        scan = {'execution_id': scan_id, 'status': 'success', 'triggered_by': 32}
        original = {'execution_id': UUID, 'status': 'failed', 'metadata': {}, 'trigger_by': 31}
        def scenario(*, result=None, scan_change=None, initial_actor=34, historical_actor=31,
                     historical_actor_after=31, source_visible_to_approver=False, approval_visible_to_initiator=False):
            calls = []
            class Actor:
                def __init__(self, principal): self.principal = principal
                def request(self, method, path, expected, body=None):
                    calls.append((self.principal, method, path, expected))
                    status = 200
                    if path == '/api/v1/meta/executions/' + initial_id:
                        status = 200 if self.principal == 34 or source_visible_to_approver else 404
                        payload = {'triggered_by': initial_actor}
                    elif path == '/api/v1/meta/executions/' + scan_id:
                        status = 200 if self.principal == 32 or approval_visible_to_initiator else 404
                        payload = {**scan, **(scan_change or {})}
                    elif path == M.OWNER + '/executions/' + UUID:
                        reads = sum(p == path for _, _, p, _ in calls)
                        payload = {**original, 'trigger_by': historical_actor if reads == 1 else historical_actor_after}
                    elif path == M.OWNER + '/task-definitions/57/schema-change':
                        payload = pending
                    else: raise AssertionError(path)
                    if status not in expected: raise M.SuiteError('unexpected cross-user read result')
                    return SimpleNamespace(payload=payload)
            initiator, approver = Actor(31), Actor(32)
            def approve(actor, path, body):
                self.assertIs(actor, approver)
                self.assertEqual(body, {'fields': fields})
                return {**applied, **(result or {})}
            output = M.apply_cdc_schema_approval(approver, 57, UUID, approve, initiator=initiator,
                initial_scan_id=initial_id, initial_reader=Actor(34), initial_principal='34',
                initiator_id='31', approver_id='32')
            return output, calls
        output, calls = scenario()
        self.assertEqual(output[2], scan_id)
        self.assertIn((32, 'GET', '/api/v1/meta/executions/' + initial_id, (404,)), calls)
        self.assertIn((31, 'GET', '/api/v1/meta/executions/' + scan_id, (404,)), calls)
        self.assertEqual(sum(path == M.OWNER + '/executions/' + UUID for _, _, path, _ in calls), 2)
        for change in [{'metadata_scan_status': 'failed'}, {'metadata_scan_attempt': 2}, {'to_revision': 1}, {'id': 62}]:
            with self.subTest(change=change), self.assertRaises(M.SuiteError): scenario(result=change)
        for change in [{'parent_execution_id': UUID}, {'triggered_by': 31}, {'status': 'failed'}]:
            with self.subTest(change=change), self.assertRaises(M.SuiteError): scenario(scan_change=change)
        for kwargs in [{'initial_actor': 31}, {'historical_actor': 32}, {'historical_actor_after': 32},
                       {'source_visible_to_approver': True}, {'approval_visible_to_initiator': True}]:
            with self.subTest(change=kwargs), self.assertRaises(M.SuiteError): scenario(**kwargs)

    def test_schema_approval_refuses_reusing_the_initiating_user(self):
        for approver in ('31', 31):
            with self.subTest(approver=approver), self.assertRaisesRegex(M.SuiteError, 'two distinct User'):
                M.apply_cdc_schema_approval(None, 57, UUID, None, initiator=None,
                    initial_scan_id=UUID, initial_reader=None, initial_principal='34', initiator_id='31', approver_id=approver)

    def test_scan_clock_crosses_latest_ancestor_tick_and_has_bounded_wait(self):
        stamps = [{'scanned_at': '1970-01-01T00:00:01Z'}, {'scanned_at': '1970-01-01T00:00:02Z'}]
        with patch.object(M.API.time, 'time', side_effect=[2.5, 3]), \
                patch.object(M.API.time, 'monotonic', return_value=0), patch.object(M.API.time, 'sleep') as sleep:
            M.API.wait_meta_scan_tick(stamps)
            sleep.assert_called_once_with(.05)
        with patch.object(M.API.time, 'time', return_value=2.5), \
                patch.object(M.API.time, 'monotonic', side_effect=[0, 31]), self.assertRaises(M.SuiteError):
            M.API.wait_meta_scan_tick(stamps)

    def test_browser_uses_private_controls_and_only_closed_public_evidence(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            artifacts, secrets = root / 'artifacts', root / 'private'
            artifacts.mkdir(); secrets.mkdir()
            subject = {'tenant_id': '2', 'principal_id': '33'}
            env = {'ADDP_ONLINE_ARTIFACT_DIR': str(artifacts),
                   'ADDP_ONLINE_TEST_USER_USERNAME': 'external-online-consumer',
                   'ADDP_ONLINE_TEST_USER_PASSWORD': 'private-password'}
            instances = []
            class Process:
                pid = 999999
                def __init__(self, args, **kwargs):
                    self.ended = False
                    self.env = kwargs['env']
                    control = Path(self.env['ADDP_CONTINUOUS_BROWSER_CONTROL'])
                    self.control = control
                    self.assert_args = args
                    instances.append(self)
                    marker = {'run_id': 'run-1', 'phase': 'live', 'execution_id': UUID}
                    for name in ('ready', 'live_progress_observed'):
                        (control / f'{name}.json').write_text(json.dumps(marker))
                    report = {'schema_version': 'addp.continuous-execution-browser/v1', 'phase': 'live',
                              'run_id': 'run-1', 'tenant_id': '2', 'principal_id': '33',
                              'execution_ids': [UUID], 'checks': ['timeline', 'automatic_committed_progress',
                                  'cursor_and_refresh_match', 'same_page_terminal_convergence', 'no_samples'], 'result': 'passed'}
                    (artifacts / 'continuous-browser-live.json').write_text(json.dumps(report))
                def poll(self): return 0 if self.ended else None
                def wait(self, timeout):
                    assert json.loads((self.control / 'release.json').read_text())['execution_id'] == UUID
                    self.ended = True
                    return 0
            action = []
            def finish():
                self.assertTrue((instances[-1].control / 'release.json').is_file())
                action.append('finish')
            with patch.dict(os.environ, env), patch.object(M.subprocess, 'Popen', Process):
                result = M.run_browser('live', [UUID], subject, 'run-1', secrets, lambda: action.append('publish'), finish=finish)
            self.assertEqual(action, ['publish', 'finish'])
            self.assertEqual(result['principal_id'], '33')
            self.assertIn('--output=' + str(instances[0].control / 'playwright'), instances[0].assert_args)
            self.assertFalse(instances[0].control.exists())
            self.assertNotIn('private-password', (artifacts / 'continuous-browser-live.json').read_text())
            for change in [{'principal_id': '999'}, {'execution_ids': ['other']}, {'checks': []},
                           {'access_token': 'private'}, {'raw_response': {}}]:
                class Incorrect(Process):
                    def __init__(self, args, **kwargs):
                        super().__init__(args, **kwargs)
                        path = artifacts / 'continuous-browser-live.json'
                        payload = json.loads(path.read_text()); payload.update(change)
                        path.write_text(json.dumps(payload))
                with self.subTest(change=change), patch.dict(os.environ, env), patch.object(M.subprocess, 'Popen', Incorrect), self.assertRaises(M.SuiteError):
                    M.run_browser('live', [UUID], subject, 'run-1', secrets, lambda: None, finish=finish)
            self.assertFalse(list(secrets.iterdir()))

    def test_cdc_browser_binds_only_task_observations_and_rejects_foreign_evidence(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory); artifacts = root/'artifacts'; artifacts.mkdir()
            secret = root/'private'; secret.mkdir()
            subject = {'tenant_id':'2', 'principal_id':'33'}
            env = {'ADDP_ONLINE_ARTIFACT_DIR':str(artifacts), 'ADDP_ONLINE_TEST_USER_USERNAME':'consumer', 'ADDP_ONLINE_TEST_USER_PASSWORD':'private-password'}
            checks = ['task_identity','task_source_slot_wal','task_capture_delay','task_buffer_positions','execution_binding','no_samples']
            binding = {'task_id':7,'engine_id':10,'generation':1,'desired_state':'running','committed_offset':'6','latest_offset':'6','lag_offsets':'0'}
            class Process:
                def __init__(self, args, **kwargs):
                    self.ended = False
                    environment = kwargs['env']; phase = environment['ADDP_CONTINUOUS_BROWSER_PHASE']
                    assert json.loads(environment['ADDP_CONTINUOUS_BROWSER_CDC']) == binding
                    receipt = {'schema_version':'addp.continuous-execution-browser/v1','phase':phase,'run_id':'run-1',
                        'tenant_id':'2','principal_id':'33','execution_ids':[UUID],'checks':checks,'result':'passed'}
                    (artifacts/f'continuous-browser-{phase}.json').write_text(json.dumps(receipt))
                def poll(self): return 0 if self.ended else None
                def wait(self, timeout): self.ended=True; return 0
            with patch.dict(os.environ,env), patch.object(M.subprocess,'Popen',Process):
                for phase in ['cdc_initial','cdc_growth','cdc_resumed']:
                    binding.update(desired_state='paused' if phase=='cdc_growth' else 'running',
                        committed_offset='9' if phase=='cdc_resumed' else '6',latest_offset='6' if phase=='cdc_initial' else '9',lag_offsets='3' if phase=='cdc_growth' else '0')
                    proof=M.run_browser(phase,[UUID],subject,'run-1',secret,cdc=binding)
                    self.assertEqual(proof['checks'],checks)
            for change in [{'task_id':0},{'engine_id':'10'},{'lag_offsets':'1'},{'desired_state':'paused'},{'raw_response':{}}]:
                with self.subTest(change=change), patch.object(M.subprocess,'Popen') as launch, self.assertRaises(M.SuiteError):
                    M.run_browser('cdc_resumed',[UUID],subject,'run-1',secret,cdc={**binding,**change})
                launch.assert_not_called()
            self.assertFalse(list(secret.iterdir()))

    def test_history_browser_binds_generation_gap_and_requires_all_chart_checks(self):
        with tempfile.TemporaryDirectory() as directory:
            root=Path(directory); artifacts=root/'artifacts'; artifacts.mkdir()
            secret=root/'private'; secret.mkdir()
            subject={'tenant_id':'2','principal_id':'33'}
            binding={'task_id':7,'generation':1,'gap_timestamp':'2026-11-15T03:07:00Z'}
            checks=['task_identity','history_api_matches_chart','history_backlog_growth_then_zero',
                    'history_fault_gap_not_connected','history_tooltips','no_samples']
            receipt={'schema_version':'addp.continuous-execution-browser/v1','phase':'cdc_history','run_id':'run-1',
                     'tenant_id':'2','principal_id':'33','execution_ids':[UUID],'checks':checks,'result':'passed'}
            class Process:
                def __init__(self,args,**kwargs):
                    environment=kwargs['env']
                    assert json.loads(environment['ADDP_CONTINUOUS_BROWSER_HISTORY'])==binding
                    assert 'ADDP_CONTINUOUS_BROWSER_CDC' not in environment
                    (artifacts/'continuous-browser-cdc_history.json').write_text(json.dumps(receipt))
                def poll(self): return 0
                def wait(self,timeout): return 0
            env={'ADDP_ONLINE_ARTIFACT_DIR':str(artifacts),'ADDP_ONLINE_TEST_USER_USERNAME':'consumer',
                 'ADDP_ONLINE_TEST_USER_PASSWORD':'private-password'}
            with patch.dict(os.environ,env),patch.object(M.subprocess,'Popen',Process):
                proof=M.run_browser('cdc_history',[UUID],subject,'run-1',secret,metric_history=binding)
                self.assertEqual(proof['checks'],checks)
                for change in [{'tenant_id':'9'},{'checks':checks[:-1]},{'result':'failed'}]:
                    original=receipt.copy();receipt.update(change)
                    with self.subTest(change=change),self.assertRaises(M.SuiteError):
                        M.run_browser('cdc_history',[UUID],subject,'run-1',secret,metric_history=binding)
                    receipt.clear();receipt.update(original)
            for invalid in [None,{**binding,'generation':0},{**binding,'raw_response':{}}]:
                with patch.object(M.subprocess,'Popen') as launch,self.assertRaises(M.SuiteError):
                    M.run_browser('cdc_history',[UUID],subject,'run-1',secret,metric_history=invalid)
                launch.assert_not_called()
            self.assertFalse(list(secret.iterdir()))

    def test_alert_browser_pins_task_incidents_deliveries_and_rejects_incomplete_receipts(self):
        with tempfile.TemporaryDirectory() as directory:
            root=Path(directory);artifacts=root/'artifacts';artifacts.mkdir();secret=root/'private';secret.mkdir()
            subject={'tenant_id':'2','principal_id':'33'}
            env={'ADDP_ONLINE_ARTIFACT_DIR':str(artifacts),'ADDP_ONLINE_TEST_USER_USERNAME':'consumer',
                 'ADDP_ONLINE_TEST_USER_PASSWORD':'private-password'}
            binding={'task_id':7,'generation':1,'destination_id':9,
                'incidents':{code:i for i,code in enumerate(sorted(M.CDC_PERFORMANCE_CODES),1)},
                'delivery_ids':[f'aaaaaaaa-1111-4111-8111-{i:012d}' for i in range(1,4)],'last_observed_at':{}}
            required={phase: {
                'open':['alert_task_generation','opened_rows_match_api','ui_acknowledge_confirmed','opened_delivery_rows_match_api','no_samples'],
                'unknown':['alert_task_generation','unknown_rows_match_api','last_observed_preserved','no_recovery_delivery','no_samples'],
                'resolved':['alert_task_generation','resolved_rows_match_api','original_incident_ids','resolved_delivery_rows_match_api','no_samples']
            }[state] for phase,(_,state) in M.CDC_ALERT_BROWSER_PHASES.items()}
            change={}
            class Process:
                def __init__(self,args,**kwargs):
                    e=kwargs['env'];phase=e['ADDP_CONTINUOUS_BROWSER_PHASE']
                    self.ended=False
                    self_binding=json.loads(e['ADDP_CONTINUOUS_BROWSER_ALERTS'])
                    assert self_binding==binding
                    receipt={'schema_version':'addp.continuous-execution-browser/v1','phase':phase,'run_id':'run-1',
                        'tenant_id':'2','principal_id':'33','execution_ids':[UUID],
                        'checks':required[phase],'result':'passed','alert_binding':self_binding}
                    receipt.update(change)
                    (artifacts/f'continuous-browser-{phase}.json').write_text(json.dumps(receipt))
                def poll(self):return 0 if self.ended else None
                def wait(self,timeout):self.ended=True;return 0
            with patch.dict(os.environ,env),patch.object(M.subprocess,'Popen',Process):
                for phase in required:
                    codes,state=M.CDC_ALERT_BROWSER_PHASES[phase]
                    binding['incidents']={code:i for i,code in enumerate(sorted(codes),1)}
                    binding['last_observed_at']={code:'2026-11-17T01:02:03Z' for code in codes} if state=='unknown' else {}
                    binding['delivery_ids']=[f'aaaaaaaa-1111-4111-8111-{i:012d}' for i in range(1,len(codes)*(2 if state=='resolved' else 1)+1)]
                    result=M.run_browser(phase,[UUID],subject,'run-1',secret,alert_observation=binding)
                    self.assertEqual(result['alert_binding'],binding)
                    for alteration in [{'tenant_id':'3'},{'checks':required[phase][:-1]},
                                       {'alert_binding':{**binding,'task_id':8}},{'result':'failed'}]:
                        change.update(alteration)
                        with self.subTest(phase=phase,change=alteration),self.assertRaises(M.SuiteError):
                            M.run_browser(phase,[UUID],subject,'run-1',secret,alert_observation=binding)
                        change.clear()
            for changed in [{'task_id':0},{'generation':True},{'destination_id':'9'},{'incidents':{}},
                            {'delivery_ids':[UUID]*6},{'raw_response':{}},{'last_observed_at':{'foreign':'2026-11-17T00:00:00Z'}}]:
                with self.subTest(changed=changed),patch.object(M.subprocess,'Popen') as launch,self.assertRaises(M.SuiteError):
                    M.run_browser('cdc_alert_risk_resolved',[UUID],subject,'run-1',secret,alert_observation={**binding,**changed})
                launch.assert_not_called()
            self.assertFalse(list(secret.iterdir()))

    def test_actual_signed_page_retains_alert_api_until_outer_cleanup_and_disposes_other_phases(self):
        # Execute the real closure with only browser/network edges replaced; no copied lifecycle implementation.
        program = r"""
import assert from 'node:assert/strict';import {readFileSync} from 'node:fs';
const source=readFileSync('console/frontend/e2e/online/continuous-execution-events.spec.js','utf8');
const start=source.indexOf('  async function signedPage('),end=source.indexOf('  async function timeline(',start);
assert(start>0 && end>start);
const AsyncFunction=Object.getPrototypeOf(async function(){}).constructor;
for(const mode of ['cdc_alert_open','cdc_alert_unknown','cdc_alert_resolved','cdc_alert_capture_open','cdc_alert_capture_unknown','cdc_alert_capture_resolved','cdc_alert_risk_open','cdc_alert_risk_unknown','cdc_alert_risk_resolved','live']) {
 let disposed=false,reads=0;
 const page={addInitScript:async()=>{},frameLocator:()=>({})};
 const api={get:async()=>{assert.equal(disposed,false);reads++;return{}},dispose:async()=>{disposed=true}};
 const run=new AsyncFunction('browser','request','login','identity','json','expect','phase',`
  let stage;let alertAPI;const alertBinding=phase.startsWith('cdc_alert_')?{}:null;
  const contexts=[],credentials=['ordinary','private'],principalID='33',tenantID='2';
  ${source.slice(start,end)}
  await signedPage('owned',true,'/monitor/alerts');return {alertAPI,contexts};`);
 const result=await run({newContext:async()=>({newPage:async()=>page})},{newContext:async()=>api},async()=> 'opaque',
  ()=>({principalType:'user',contextType:'tenant',principalID:'33',tenantID:'2',permissions:new Set(['monitor.execution.read','transfer.task.read'])}),
  async value=>value,value=>({toBe:expected=>assert.equal(value,expected)}),mode);
 assert.equal(reads,1);
 if(mode.startsWith('cdc_alert_')) {
  assert.equal(result.alertAPI,api);assert.equal(disposed,false);
  await result.alertAPI.get('/alerts');assert.equal(reads,2);
  await result.alertAPI.dispose();assert.equal(disposed,true);
 } else {assert.equal(result.alertAPI,undefined);assert.equal(disposed,true)}
}
"""
        M.subprocess.run(['node','--input-type=module','-e',program],cwd=M.ROOT,check=True,capture_output=True,text=True,timeout=15)

    def test_actual_delivery_page_checks_signed_ids_with_unrelated_destination_rows(self):
        program = r"""
import assert from 'node:assert/strict';import {readFileSync} from 'node:fs';
const source=readFileSync('console/frontend/e2e/online/continuous-execution-events.spec.js','utf8');
const start=source.indexOf('      // This owned destination'),end=source.indexOf("      checks.push(alertState==='open'?",start);
assert(start>0 && end>start);
const selected=[1,2,3].map(id=>({delivery_id:`signed-${id}`,status:'delivered',last_http_status:202,event_type:'opened'}));
const rendered=[...selected,{delivery_id:'other-task',status:'pending',last_http_status:0,event_type:'opened'}];
const card={getByRole:()=>({click:async()=>{}}),locator:selector=>({
 count:async()=>selector==='.el-loading-mask'?0:rendered.length,
 filter:({hasText})=>({count:async()=>rendered.filter(r=>r.delivery_id===hasText).length,
  text:()=>`${hasText} 告警打开 已送达 202 owned-target`})})};
const page={waitForResponse:async()=>({ok:()=>true})};
const expect=value=>({toBe:expected=>assert.equal(value,expected),
 toHaveCount:async expected=>assert.equal(await value.count(),expected),
 toContainText:async expected=>assert(value.text().includes(expected))});
const AsyncFunction=Object.getPrototypeOf(async function(){}).constructor;
const run=new AsyncFunction('selected','card','page','expect','destination','binding',`let stage;${source.slice(start,end)}`);
await run(selected,card,page,expect,{name:'owned-target'},{destination_id:9});
"""
        M.subprocess.run(['node','--input-type=module','-e',program],cwd=M.ROOT,check=True,capture_output=True,text=True,timeout=15)

    def test_browser_rejects_invalid_phase_identity_and_action_before_launch(self):
        with patch.object(M.subprocess, 'Popen') as launch:
            for phase, ids, action in [('unknown', [UUID], None), ('live', [UUID], None), ('live', [UUID], lambda: None),
                                       ('revocation', ['other'], lambda: None), ('recovery', [UUID], None)]:
                with self.subTest(phase=phase), self.assertRaises(M.SuiteError):
                    M.run_browser(phase, ids, {}, 'run-1', '/not-used', action)
            launch.assert_not_called()

    def test_drains_cursor_pages_without_offset_payloads(self):
        items = [fact(4, 'started'), fact(9), fact(12, 'cancelled')]
        client = Client([page(items[:2], True), page(items[2:])])
        evidence = {}
        self.assertEqual(M.events(client, M.MONITOR, UUID, evidence=evidence), items)
        self.assertEqual(evidence, {'page_size': 2, 'page_count': 2, 'event_count': 3,
                                    'first_cursor': 9, 'last_cursor': 12})
        self.assertIn('after=9&limit=2', client.calls[1][1])
        M.lifecycle_events(items, 'cancelled')

    def test_live_cursor_continues_from_pre_commit_tail(self):
        before = [fact(4, 'started'), fact(9)]
        after = fact(13)
        client = Client([page(before), page([after])])
        observations = []
        def publish():
            observations.append(len(client.calls))
        evidence = {}
        self.assertEqual(M.events(client, M.MONITOR, UUID, after_first=publish, evidence=evidence), [*before, after])
        self.assertEqual(observations, [1])
        self.assertTrue(client.calls[1][1].endswith('after=9&limit=2'))
        self.assertEqual(evidence, {'page_size': 2, 'page_count': 2, 'event_count': 3,
                                    'first_cursor': 9, 'last_cursor': 13})

    def test_rejects_unknown_fields_counters_samples_attempts_and_cursor_replay(self):
        base = page([fact(1, 'started')])
        mutations = [lambda p: p['items'][0].update(execution_config={}),
                     lambda p: p['items'][0]['counters'].update(next_offset=1),
                     lambda p: p['items'][0]['counters'].update(records_read=-1),
                     lambda p: p['items'][0]['counters'].update(records_read=True),
                     lambda p: p['items'][0].update(step_id='business-value-sentinel-invalid'),
                     lambda p: p['items'][0].update(execution_id='other'),
                     lambda p: p['items'][0].update(attempt=0),
                     lambda p: p.update(next_cursor=0),
                     lambda p: p.update(has_more=1),
                     lambda p: p.update(retained_after='yesterday'),
                     lambda p: p['items'][0].update(occurred_at='yesterday'),
                     lambda p: p['items'][0].update(occurred_at='2026-10-12T01:00:00'),
                     lambda p: p['items'][0].update(occurred_at='2026-09-01T01:00:00Z'),
                     lambda p: p['items'].append(deepcopy(p['items'][0]))]
        for mutate in mutations:
            p = deepcopy(base)
            mutate(p)
            with self.subTest(p=p), self.assertRaises(M.SuiteError):
                M.events(Client([p]), M.MONITOR, UUID)

    def test_running_lifecycle_requires_committed_progress_without_terminal_events(self):
        running = [fact(1, 'started'), fact(2)]
        M.lifecycle_events(running)
        for terminal in ['completed', 'failed', 'cancelled', 'timeout']:
            with self.subTest(terminal=terminal), self.assertRaises(M.SuiteError):
                M.lifecycle_events(running + [fact(3, terminal)])

    def test_requires_worker_progress_and_one_terminal(self):
        valid = [fact(1, 'started'), fact(2), fact(3, 'failed')]
        M.lifecycle_events(valid, 'failed')
        for invalid in [valid[1:], valid[:1] + valid[2:], valid + [fact(4, 'failed')], valid + [fact(4)]]:
            with self.assertRaises(M.SuiteError):
                M.lifecycle_events(invalid, 'failed')

    def test_diagnostic_excludes_ownership_credentials_and_business_values(self):
        for key in M.PRIVATE:
            with self.subTest(key=key), self.assertRaises(M.SuiteError):
                M.assert_safe({'continuous': {key: 'private'}})
        with self.assertRaises(M.SuiteError):
            M.assert_safe({'error_details': {'message': 'business-value-sentinel-unknown'}})
        M.assert_safe({'continuous': {'partitions': {'0': {'values': {'next_offset': '12'}}}}})
        item = {'execution_id': UUID, 'module': 'transfer', 'task_type': 'sync',
                'execution_boundary': 'continuous', 'queue_duration_ms': 10, 'run_duration_ms': 20,
                'lease_state': 'none', 'metadata': {'continuous': {'diagnostics': {'health': 'healthy'}}}}
        M.assert_projection(item, UUID, monitor=True, tenant=2)
        item['metadata']['arbitrary_response'] = {}
        with self.assertRaises(M.SuiteError):
            M.assert_projection(item, UUID, monitor=True, tenant=2)

    def test_monitor_continuous_projection_accepts_observation_not_private_runtime(self):
        item = {'execution_id': UUID, 'module': 'transfer', 'task_type': 'sync',
                'execution_boundary': 'continuous', 'queue_duration_ms': 12, 'run_duration_ms': 340,
                'lease_state': 'none', 'recovery_reason': 'lease_expired', 'metadata': {}}
        M.assert_projection(item, UUID, monitor=True, tenant=2)
        mutations = [lambda p: p.update(queue_duration_ms=-1),
                     lambda p: p.update(run_duration_ms=True),
                     lambda p: p.pop('queue_duration_ms'),
                     lambda p: p.update(lease_state='active'),
                     lambda p: p.update(lease_owner='private-worker'),
                     lambda p: p.update(lease_expires_at='2026-10-12T01:00:00Z'),
                     lambda p: p.update(fencing_token=1),
                     lambda p: p.update(runtime_response={}),
                     lambda p: p.update(unreviewed_field='private')]
        for mutate in mutations:
            projection = deepcopy(item)
            mutate(projection)
            with self.subTest(mutation=mutate), self.assertRaises(M.SuiteError):
                M.assert_projection(projection, UUID, monitor=True, tenant=2)

    def test_cdc_position_uses_the_persisted_versioned_values_object(self):
        identity = {'partition': '0', 'type': 'kafka_offset', 'version': 'v1'}
        position = {**identity, 'values': {'next_offset': '9007199254740993', 'initial_snapshot_completed': 'true'}}
        facts = {**identity, 'position': position}
        self.assertEqual(M.kafka_checkpoint_offset(facts), 9007199254740993)
        for wrong in ({**identity, 'next_offset': '2'}, dict(position, partition='1'),
                      dict(position, values={'next_offset': 2}), dict(position, values={'next_offset': '02'})):
            with self.subTest(wrong=wrong), self.assertRaises(M.SuiteError):
                M.kafka_checkpoint_offset(dict(facts, position=wrong))
        self.assertEqual(M.failure_diagnostic('cdc_initial', M.SuiteError('CDC platform checkpoint shape differs')),
                         {'phase': 'cdc_initial', 'reason': 'cdc_platform_checkpoint_shape_mismatch'})

    def test_native_cdc_group_requires_the_selected_assignment_and_no_broker_commit(self):
        group = '__addp_cdc_consumer.8.12.1'
        topic = '__addp_cdc.8.12.1'
        rows = (
            f'GROUP {group}\nCOORDINATOR 0\nSTATE Stable\nBALANCER range\nMEMBERS 1\nTOTAL-LAG 4\n\n'
            'TOPIC PARTITION CURRENT-OFFSET LOG-START-OFFSET LOG-END-OFFSET LAG MEMBER-ID CLIENT-ID HOST\n'
            f'{topic} 0 - 0 4 4 actual-member kgo /127.0.0.1\n'
        )
        report = M.parse_cdc_broker_group(rows, group, topic)
        self.assertEqual({key: report[key] for key in ('partition', 'broker_commit', 'earliest', 'latest')},
                         {'partition': 0, 'broker_commit': None, 'earliest': 0, 'latest': 4})
        self.assertIsNone(M.parse_cdc_broker_group(rows.replace('STATE Stable', 'STATE PreparingRebalance'), group, topic))
        for changed in [rows.replace(group, 'someone-else'), rows.replace('0 - 0 4', '0 2 0 4'),
                        rows.replace(topic, 'another-topic'), rows.replace('0 - 0 4', '1 - 0 4')]:
            with self.subTest(changed=changed), self.assertRaises(M.SuiteError):
                M.parse_cdc_broker_group(changed, group, topic)

    def test_source_configs_preserve_distinct_business_kafka_and_cdc_contracts(self):
        kafka = M.task_config('kafka', 10, 11)
        cdc = M.task_config('cdc', 10, None)
        normal = M.task_config('kafka-graceful', 10, 11)
        self.assertEqual(normal['source'], kafka['source'])
        self.assertEqual(normal['target']['name'], 'continuous_kafka_graceful_target')
        self.assertEqual(normal['runtime']['record_failure']['mode'], 'dead_letter')
        self.assertEqual(kafka['runtime']['record_failure']['mode'], 'block')
        self.assertEqual(kafka['source']['locator'], 'addp://engine/11/path/continuous_events?type=topic')
        self.assertEqual(kafka['source']['change_stream']['start'], {'mode': 'committed', 'initial': 'earliest'})
        self.assertEqual(cdc['load']['change_detection'], {'type': 'cdc', 'bootstrap': 'initial_snapshot'})
        self.assertEqual(cdc['target']['policy'], {'apply_mode': 'upsert_delete', 'keys': ['id']})
        for config in (kafka, cdc):
            self.assertEqual(config['runtime'], {'boundary': 'continuous', 'record_failure': {'mode': 'block'}})
            self.assertNotIn('connection_info', str(config))

    def test_failed_physical_truth_never_publishes_samples_or_sql_output(self):
        with patch.object(M.subprocess, 'run', return_value=SimpleNamespace(returncode=1, stdout=b'sensitive', stderr=b'sensitive')) as run:
            self.assertFalse(M.physical('verify-cdc-mutated'))
            self.assertTrue(run.call_args.kwargs['capture_output'])
        with self.assertRaises(M.SuiteError):
            M.physical('drop-all')

    def test_denial_covers_owner_detail_progress_events_monitor_detail_events_tree(self):
        client = Client([{'error': 'denied'}] * 6)
        M.invisible(client, UUID, 403, 404, cursor=9)
        self.assertEqual(len(client.calls), 6)
        self.assertEqual([call[2] for call in client.calls], [(403,)] * 3 + [(404,)] * 3)
        event_paths = [call[1] for call in client.calls if '/events?' in call[1]]
        self.assertEqual(len(event_paths), 2)
        self.assertTrue(all('after=9&limit=2' in path for path in event_paths))
        client = Client([{'execution_id': UUID}])
        with self.assertRaises(M.SuiteError):
            M.invisible(client, UUID, 403, 404)

    def test_hidden_monitor_total_requires_a_closed_empty_page_and_integer_zero(self):
        empty = {'executions': [], 'total': 0, 'page': 1, 'page_size': 1}
        self.assertEqual(M.hidden_monitor_total(Client([empty])), 0)
        for changed in [{'total': 1}, {'total': False}, {'total': 0.0}, {'executions': [{'execution_id': UUID}]},
                        {'page': True}, {'page_size': 20}, {'execution_config': {}}]:
            with self.subTest(changed=changed), self.assertRaises(M.SuiteError):
                M.hidden_monitor_total(Client([{**empty, **changed}]))

    def test_owner_revocation_uses_formal_iam_and_fresh_monitor_only_session(self):
        context = {'principal': {'type': 'user', 'id': '17'},
                   'context': {'type': 'tenant', 'tenant_id': '2', 'tenant_membership_id': '27'}}
        assignment = {'id': '37', 'principal_type': 'user', 'principal_id': '17', 'membership_id': '27',
                      'username': 'external-online-transfer-reader', 'role_key': 'online.external_online_transfer_reader',
                      'scope_type': 'tenant', 'status': 'active'}
        admin_context = {'principal': {'type': 'user', 'id': '99'},
                         'context': {'type': 'tenant', 'tenant_id': '2'},
                         'authorization': {'role_assignments': [{'role_key': 'tenant.administrator',
                             'permissions': ['iam.tenant_role_assignment.read', 'iam.tenant_role_assignment.revoke']}]}}
        fresh_context = {**context, 'authorization': {'role_assignments': [
            {'role_key': 'online.execution_monitor_reader', 'permissions': ['monitor.execution.read']}]}}
        items = [fact(4, 'started'), fact(9), fact(12, 'failed')]
        pages = [page(items[:2], True), page(items[2:])]
        reader, admin = Client([context] + pages * 2 + [{'error': 'denied'}] * 6), Client([admin_context, assignment])
        fresh = Client([fresh_context, fresh_context] + [{'error': 'denied'}] * 6 +
                       [{'executions': [], 'total': 0, 'page': 1, 'page_size': 1}])
        reader.base_url, reader.timeout, reader.token = 'http://localhost:8000', 10, 'old-token'
        mutations = []
        def mutate(actor, path, body=None, expected=(200,)):
            mutations.append(path)
            if path.endswith('/revoke'):
                return {**assignment, 'status': 'revoked'}
            return {'next_action': 'session_issued', 'session': {'access_token': 'fresh-token'}}
        with patch.dict(os.environ, {'ADDP_ONLINE_PARENT_ASSIGNMENT_ID': '37',
                'ADDP_ONLINE_PARENT_USER_USERNAME': 'external-online-transfer-reader',
                'ADDP_ONLINE_PARENT_USER_PASSWORD': 'private'}), patch.object(M.API, 'validate_user_identity', return_value={}), \
                patch.object(M.API, 'GatewayClient', return_value=fresh):
            receipt = M.revoke(reader, admin, object(), 2, UUID, mutate)
        self.assertEqual(mutations, ['/api/v1/system/tenant/role_assignments/37/revoke', '/api/v1/system/login'])
        self.assertEqual([call[2] for call in reader.calls[5:]], [(401,)] * 6)
        self.assertEqual([call[2] for call in fresh.calls[2:8]], [(403,)] * 3 + [(404,)] * 3)
        self.assertTrue(all('after=9&limit=2' in call[1] for call in reader.calls[5:] if '/events?' in call[1]))
        self.assertTrue(all('after=9&limit=2' in call[1] for call in fresh.calls[2:8] if '/events?' in call[1]))
        self.assertEqual(receipt['principal_id'], '17')
        self.assertEqual(receipt['execution_id'], UUID)
        self.assertEqual(receipt['owner_pages'], receipt['monitor_pages'])
        self.assertEqual(receipt['monitor_pages']['page_count'], 2)
        self.assertEqual(receipt['fresh_monitor_only_total'], 0)
        self.assertTrue(receipt['saved_cursor_denied_with_old_token'] and receipt['saved_cursor_denied_with_fresh_token'])

    def test_revocation_requires_real_multiple_pages_before_mutating_iam(self):
        context = {'principal': {'id': '17'}, 'context': {'tenant_membership_id': '27'}}
        one_page = page([fact(4, 'started'), fact(9, 'failed')])
        reader = Client([context, one_page, one_page])
        with patch.object(M.API, 'validate_user_identity', return_value={}), \
                self.assertRaisesRegex(M.SuiteError, 'real multi-page'):
            M.revoke(reader, None, None, 2, UUID, lambda *args: self.fail('must not mutate IAM'))

    def test_manual_only_registry_and_workflow_use_owned_hosted_lifecycle(self):
        gate = import_module('scripts.test.online-gate')
        suite = gate.SUITES[M.SUITE]
        self.assertFalse(suite.nightly)
        self.assertEqual({name for name, _ in suite.services}, {'gateway', 'system', 'meta', 'security', 'transfer', 'monitor'})
        workflow = (M.ROOT / '.github/workflows/online-t4-gates.yml').read_text()
        self.assertIn("inputs.suite != 'transfer-continuous-events'", workflow)
        job = workflow.split('  continuous-hosted-t4:', 1)[1].split('\n  redis-hosted-t4:', 1)[0]
        for fragment in ["inputs.suite == 'transfer-continuous-events'", 'runs-on: ubuntu-24.04',
                         'online-hosted-continuous-gate.sh --check-only', 'ADDP_ONLINE_SECRET_DIR:', 'if: always()']:
            self.assertIn(fragment, job)
        self.assertNotIn('secrets.', job)
        self.assertIn('test-transfer-continuous-online-runner', (M.ROOT / 'Makefile').read_text())
        hosted = (M.ROOT / 'scripts/test/online-hosted-continuous-gate.sh').read_text()
        self.assertIn('playwright install --with-deps chromium', hosted)
        makefile = (M.ROOT / 'Makefile').read_text().split('test-transfer-continuous-online-runner:', 1)[1].split('\n\n', 1)[0]
        self.assertIn('node --check --input-type=module < console/frontend/e2e/online/continuous-execution-events.spec.js', makefile)
        browser = (M.ROOT / 'console/frontend/e2e/online/continuous-execution-events.spec.js').read_text()
        self.assertNotIn('page.route(', browser)
        self.assertIn('setOffline(true)', browser)
        self.assertIn("body.error_code).toBe('execution_owner_unavailable')", browser)
        self.assertIn("signal('owner_failure_observed')", browser)
        self.assertIn("checks.push('old_list_and_total_cleared')", browser)
        self.assertIn('transfer-browser-support.js', browser)
        self.assertIn("localStorage.setItem('addp-lang', 'zh-cn')", browser)
        self.assertIn("locale: 'zh-CN'", browser)


class CDCTaskObservationTest(unittest.TestCase):
    def task(self):
        now = M.datetime.now(M.timezone.utc)
        times = {'sampled_at': (now - timedelta(seconds=1)).isoformat(),
                 'expires_at': (now + timedelta(seconds=29)).isoformat()}
        pg = {'status': 'available', **times, 'slot_active': True, 'wal_status': 'reserved',
              'retained_wal_bytes': '9007199254740993', 'unacknowledged_wal_bytes': '42',
              'safe_wal_size_bytes': None, 'wal_keep_unlimited': True, 'risk_state': 'reserved'}
        delay = {'status': 'available', **times, 'connected': True, 'event_count': '1', 'last_event_age_seconds': 0.1, 'delay_seconds': None}
        buffer = {'status': 'available', **times, 'earliest_offset': '0', 'latest_offset': '4',
                  'committed_offset': '4', 'lag_offsets': '0', 'initial_snapshot_completed': True, 'recovery_state': 'available'}
        return {'id': 7, 'last_execution_id': UUID, 'desired_state': 'running',
                'config': {'source': {'locator': 'addp://engine/10/path/public/continuous_source?type=table'}},
                'capture': {'source_type': 'postgresql', 'generation': 1, 'status': 'running',
                    'postgresql_observation': pg, 'delay_observation': delay, 'buffer_observation': buffer}}

    def native(self, task, ms=-1):
        pg = deepcopy(task['capture']['postgresql_observation'])
        return ({'identity_matches': True, **{key: pg[key] for key in ['slot_active', 'wal_status',
                 'retained_wal_bytes', 'unacknowledged_wal_bytes', 'safe_wal_size_bytes', 'wal_keep_unlimited']}},
                {'Connected': True, 'MilliSecondsBehindSource': ms})

    def test_current_task_sample_preserves_exact_bytes_and_no_event_delay(self):
        task = self.task()
        sample = M.cdc_task_sample(Client([task]), 7, 10, 1)
        self.assertEqual(sample['source']['retained_wal_bytes'], '9007199254740993')
        self.assertIsNone(sample['delay']['delay_seconds'])
        self.assertEqual(sample['buffer']['lag_offsets'], '0')

    def test_old_generation_foreign_task_source_and_private_fields_are_rejected(self):
        for mutation in ['generation', 'task', 'source', 'private', 'nested_private']:
            task = self.task()
            if mutation == 'generation': task['capture']['generation'] = 2
            elif mutation == 'task': task['id'] = 8
            elif mutation == 'source': task['config']['source']['locator'] = 'addp://engine/11/path/public/continuous_source?type=table'
            elif mutation == 'private': task['capture']['connector_name'] = 'private-connector'
            else: task['capture']['delay_observation']['error'] = 'private-error'
            with self.subTest(mutation=mutation), self.assertRaises(M.SuiteError):
                M.cdc_task_sample(Client([task]), 7, 10, 1)

    def test_each_observation_must_be_fresh_and_post_phase(self):
        for field in ['postgresql_observation', 'delay_observation', 'buffer_observation']:
            task = self.task()
            task['capture'][field]['expires_at'] = task['capture'][field]['sampled_at']
            with self.subTest(field=field), self.assertRaises(M.SuiteError):
                M.cdc_task_sample(Client([task]), 7, 10, 1)
            task = self.task()
            value = task['capture'][field]
            value['sampled_at'] = '2020-01-01T00:00:00Z'; value['expires_at'] = '2020-01-01T00:00:30Z'
            self.assertIsNone(M.cdc_task_sample(Client([task]), 7, 10, 1))
        self.assertIsNone(M.cdc_task_sample(Client([self.task()]), 7, 10, 1, after=M.datetime.now(M.timezone.utc)))

    def test_byte_and_buffer_precision_and_arithmetic_fail_closed(self):
        for field, value in [('retained_wal_bytes', 42), ('retained_wal_bytes', '-1'),
                             ('safe_wal_size_bytes', '18446744073709551616')]:
            task = self.task(); task['capture']['postgresql_observation'][field] = value
            with self.subTest(field=field, value=value), self.assertRaises(M.SuiteError):
                M.cdc_task_sample(Client([task]), 7, 10, 1)
        task = self.task(); task['capture']['buffer_observation']['lag_offsets'] = '1'
        with self.assertRaises(M.SuiteError): M.cdc_task_sample(Client([task]), 7, 10, 1)

    def test_exact_native_delay_sentinel_negative_and_changed_event_sample(self):
        for ms in [-1, -2, 125]:
            task = self.task(); task['capture']['delay_observation']['delay_seconds'] = None if ms == -1 else ms / 1000
            binding = {'slot': 'owned_slot', 'publication': 'owned_pub', 'connector': 'owned-connector'}
            with patch.object(M, 'cdc_capture_binding', return_value=binding), \
                    patch.object(M, 'cdc_native_observation', return_value=self.native(task, ms)):
                sample = M.cdc_observation(Client([task]), 7, 2, 10, 1)
                self.assertTrue(sample['exact_connector_delay_verified'])
                self.assertNotIn('owned', json.dumps(sample))
                value = M.cdc_observation(Client([task]), 7, 2, 10, 1, event_delay=True)
                self.assertEqual(value is None, ms == -1)
        task = self.task()
        with patch.object(M, 'cdc_capture_binding', return_value=binding), \
                patch.object(M, 'cdc_native_observation', return_value=self.native(task, 125)):
            self.assertIsNone(M.cdc_observation(Client([task]), 7, 2, 10, 1))

    def test_sample_expiring_during_independent_native_reads_cannot_pass(self):
        task=self.task();native=self.native(task);start=M.datetime.now(M.timezone.utc)
        class Clock(M.datetime):
            calls=0
            @classmethod
            def now(cls,tz=None):
                cls.calls+=1
                return start if cls.calls==1 else start+timedelta(seconds=31)
        with patch.object(M,'datetime',Clock), patch.object(M,'cdc_capture_binding',return_value={
                'slot':'owned_slot','publication':'owned_pub','connector':'owned-connector'}), \
                patch.object(M,'cdc_native_observation',return_value=native):
            self.assertIsNone(M.cdc_observation(Client([task]),7,2,10,1))

    def test_native_wal_state_and_headroom_must_agree_without_equating_lag_to_bytes(self):
        task = self.task(); native = self.native(task)
        native[0]['retained_wal_bytes'] = '9007199254741000'  # WAL can advance after the task sample.
        with patch.object(M, 'cdc_capture_binding', return_value={'slot':'owned_slot', 'publication':'owned_pub', 'connector':'owned-connector'}), \
                patch.object(M, 'cdc_native_observation', return_value=native):
            self.assertIsNotNone(M.cdc_observation(Client([task]), 7, 2, 10, 1))
            native[0]['wal_status'] = 'lost'
            with self.assertRaises(M.SuiteError): M.cdc_observation(Client([task]), 7, 2, 10, 1)
            native[0]['wal_status'] = 'reserved'; native[0]['safe_wal_size_bytes'] = '0'
            with self.assertRaises(M.SuiteError): M.cdc_observation(Client([task]), 7, 2, 10, 1)

    def test_all_native_wal_risk_states_preserve_their_exact_meaning(self):
        for risk in ['reserved','extended','unreserved','lost']:
            task = self.task()
            task['capture']['postgresql_observation'].update(wal_status=risk,risk_state=risk)
            with self.subTest(risk=risk), patch.object(M,'cdc_capture_binding',return_value={
                    'slot':'owned_slot','publication':'owned_pub','connector':'owned-connector'}), \
                    patch.object(M,'cdc_native_observation',return_value=self.native(task)):
                self.assertEqual(M.cdc_observation(Client([task]),7,2,10,1)['source']['risk_state'],risk)
        task = self.task();task['capture']['postgresql_observation']['risk_state']='lost'
        with self.assertRaises(M.SuiteError):M.cdc_task_sample(Client([task]),7,10,1)

    def test_binding_reads_only_exact_owned_generation_in_pinned_hosted_database(self):
        env = {'ONLINE_SUITE': M.SUITE, 'ADDP_ONLINE_TEST_TENANT_ID':'2',
               'ADDP_ONLINE_SCAN_POSTGRES_ID':'a'*64, 'ADDP_ONLINE_CONTINUOUS_PG_ENGINE_ID':'10'}
        postgres = import_module('scripts.test.execution-retention-readonly-online')
        binding = {'slot':'owned_slot', 'publication':'owned_pub', 'connector':'owned-connector', 'topic':'__addp_cdc.2.7.1'}
        with patch.dict(os.environ, env), patch.object(postgres, 'sql', return_value=json.dumps(binding)) as sql:
            self.assertEqual(M.cdc_capture_binding(2, 7, 10, 1), binding)
            self.assertEqual(sql.call_args.kwargs, {'expected_suite':M.SUITE, 'postgres_id':'a'*64,
                'variables':{'tenant':2,'task':7,'engine':10,'generation':1,'source_table':'continuous_source'}})
            query = sql.call_args.args[0]
            for text in ['BEGIN READ ONLY', 'p.slot_owned AND p.publication_owned', "r.generation=:'generation'", "r.source_engine_id=:'engine'", "r.source_table=:'source_table'"]:
                self.assertIn(text, query)
            for args in [(1,7,10,1),(2,7,11,1),(2,7,10,0)]:
                with self.assertRaises(M.SuiteError): M.cdc_capture_binding(*args)
            sql.assert_called_once()
            self.assertEqual(M.cdc_capture_binding(2, 7, 10, 1, source_table='continuous_scan_sibling'), binding)
            self.assertEqual(sql.call_args.kwargs['variables']['source_table'], 'continuous_scan_sibling')

    def test_native_probe_pins_connect_and_reads_only_exact_two_attributes(self):
        binding = {'slot':'owned_slot', 'publication':'owned_pub', 'connector':'owned-connector'}
        container = {'Id':'c'*64,'State':{'Running':True},'Config':{'Labels':{
            'com.docker.compose.project':'addp-infra','com.docker.compose.service':'kafka-connect',
            'com.docker.compose.project.working_dir':str(M.ROOT)}}}
        task = self.task(); pg, value = self.native(task, 125)
        bean = 'debezium.postgres:context=streaming,server=owned-connector,type=connector-metrics'
        replies = [json.dumps([container]),json.dumps(pg),json.dumps({'status':200,'request':{'mbean':bean},'value':value})]
        with patch.dict(os.environ, {'ADDP_ONLINE_CDC_CONNECT_ID':'c'*64}), \
                patch.object(M.subprocess,'run',side_effect=[SimpleNamespace(stdout=v) for v in replies]) as run:
            self.assertEqual(M.cdc_native_observation(binding),(pg,value))
            self.assertEqual(run.call_args_list[1].args[0][-3:],['observe-cdc-source','owned_slot','owned_pub'])
            command = run.call_args.args[0]
            self.assertEqual(command[:4],['docker','exec','-i','c'*64])
            request = json.loads(run.call_args.kwargs['input'])
            self.assertEqual(request,{'type':'read','mbean':bean,'attribute':['Connected','MilliSecondsBehindSource']})
            self.assertNotIn('Authorization',json.dumps(command))
        container['Config']['Labels']['com.docker.compose.project'] = 'foreign'
        with patch.dict(os.environ, {'ADDP_ONLINE_CDC_CONNECT_ID':'c'*64}), \
                patch.object(M.subprocess,'run',return_value=SimpleNamespace(stdout=json.dumps([container]))) as run, \
                self.assertRaises(M.SuiteError):
            M.cdc_native_observation(binding)
        run.assert_called_once()

    def test_native_source_or_connector_response_from_another_identity_is_rejected(self):
        binding = {'slot':'owned_slot','publication':'owned_pub','connector':'owned-connector'}
        container = {'Id':'c'*64,'State':{'Running':True},'Config':{'Labels':{
            'com.docker.compose.project':'addp-infra','com.docker.compose.service':'kafka-connect',
            'com.docker.compose.project.working_dir':str(M.ROOT)}}}
        for wrong in ['source','connector']:
            pg, value = self.native(self.task(),125)
            if wrong=='source':pg['identity_matches']=False
            bean='debezium.postgres:context=streaming,server='+('other' if wrong=='connector' else 'owned-connector')+',type=connector-metrics'
            replies=[json.dumps([container]),json.dumps(pg),json.dumps({'status':200,'request':{'mbean':bean},'value':value})]
            with self.subTest(wrong=wrong), patch.dict(os.environ,{'ADDP_ONLINE_CDC_CONNECT_ID':'c'*64}), \
                    patch.object(M.subprocess,'run',side_effect=[SimpleNamespace(stdout=v)for v in replies]), \
                    self.assertRaises(M.SuiteError):
                M.cdc_native_observation(binding)

    def test_pause_resume_orchestration_requires_unchanged_target_and_two_new_zero_samples(self):
        task = self.task(); initial = M.cdc_task_sample(Client([task]),7,10,1)
        paused = deepcopy(initial); paused['desired_state']='paused'
        growth = deepcopy(paused); growth['buffer'].update(latest_offset='7',lag_offsets='3')
        resumed = deepcopy(initial); resumed['execution_id']='bbbbbbbb-2222-4222-8222-222222222222'
        resumed['buffer'].update(latest_offset='7',committed_offset='7')
        sustained = deepcopy(resumed)
        calls=[]; phases=[]; pages=[]
        def observe_page(phase, sample):
            pages.append((phase, deepcopy(sample)));return {'result':'passed', 'phase':phase}
        def mutate(actor,path): calls.append(path)
        def launch(task_id,action): calls.append(action); return resumed['execution_id']
        with patch.object(M,'cdc_observation',side_effect=[initial,paused,growth,resumed,sustained]) as observe, \
                patch.object(M,'wait_status') as wait, patch.object(M,'physical',return_value=True) as physical:
            execution, proof = M.verify_cdc_task_monitoring(None,7,2,10,UUID,launch,mutate,phases.append,observe_page)
        self.assertEqual(calls,[M.OWNER+'/task-definitions/7/pause','resume'])
        wait.assert_called_once_with(None,UUID,'cancelled')
        self.assertEqual([c.args[0] for c in physical.call_args_list],
                         ['mutate-cdc','verify-cdc-initial','verify-cdc-mutated','verify-cdc-mutated'])
        self.assertEqual(execution,resumed['execution_id']);self.assertEqual(proof['event_count'],3)
        self.assertEqual(list(proof['samples']),['initial','paused','growth','resumed','sustained'])
        self.assertEqual([p[0] for p in pages], ['cdc_initial','cdc_growth','cdc_resumed'])
        self.assertEqual([p[1]['buffer']['lag_offsets'] for p in pages], ['0','3','0'])
        self.assertEqual(list(proof['browser']), ['initial','growth','resumed'])
        self.assertEqual(observe.call_count,5)
        self.assertTrue(all(c.kwargs.get('after') is not None for c in observe.call_args_list[1:]))
        self.assertEqual(phases,['cdc_monitor_initial','cdc_pause','cdc_mutation','cdc_buffer_growth','cdc_monitor_resume'])

    def test_pause_changed_commit_target_or_reused_execution_cannot_pass(self):
        initial = M.cdc_task_sample(Client([self.task()]),7,10,1)
        paused = deepcopy(initial);paused['desired_state']='paused'
        growth = deepcopy(paused);growth['buffer'].update(latest_offset='7',lag_offsets='3')
        for case in ['commit','target','execution']:
            bad = deepcopy(growth)
            if case=='commit':bad['buffer']['committed_offset']='5'
            if case=='execution':bad['execution_id']='bbbbbbbb-2222-4222-8222-222222222222'
            with self.subTest(case=case), patch.object(M,'cdc_observation',side_effect=[initial,paused,bad]), \
                    patch.object(M,'wait_status'), patch.object(M,'physical',side_effect=[True,case!='target']), \
                    self.assertRaises(M.SuiteError):
                M.verify_cdc_task_monitoring(None,7,2,10,UUID,lambda *args:self.fail('must not resume'),lambda *args:None,lambda *args:None,lambda *args:None)


class CDCRiskAcceptanceTest(unittest.TestCase):
    def test_capture_failure_pages_own_confirmation_hold_missing_time_and_restore_on_page_failure(self):
        for fail_phase in (None, 'cdc_alert_capture_open', 'cdc_alert_capture_unknown', 'cdc_alert_capture_resolved', 'unknown_drift'):
            with self.subTest(fail_phase=fail_phase):
                state={'connector':False,'component':False,'status':'open'}; pages=[]; commands=[]
                proof={'destination_id':9,'paused_execution_id':UUID};frozen='2026-11-17T01:02:03Z'
                def request(*args,**kwargs):
                    now=M.datetime.now(M.timezone.utc)
                    health='unknown' if state['component'] else 'failed' if state['connector'] else 'healthy'
                    return SimpleNamespace(payload={'capture':{'generation':1,'health_observation':{
                        'state':health,'sampled_at':now.isoformat(),'expires_at':(now+timedelta(seconds=30)).isoformat(),
                        'failed_since':(now-timedelta(seconds=65)).isoformat()}}})
                def alerts(*args,**kwargs):
                    if not state['connector'] and not pages:return {}
                    now=M.datetime.now(M.timezone.utc)
                    return {'cdc_capture_failed':{'id':8,'status':state['status'],'severity':'warning',
                        'last_observed_at':state.get('observed',frozen),'details':{'trigger_seconds':60,'sampled_at':now.isoformat()}}}
                def command(args,**kwargs):
                    commands.append(args)
                    if args[:2]==['docker','pause']:state['component']=True
                    elif args[:2]==['docker','unpause']:state['component']=False
                    elif args[-1].endswith('/pause'):state['connector']=True
                    elif args[-1].endswith('/resume'):state['connector']=False;state['status']='resolved'
                    return SimpleNamespace()
                def observe(phase,execution,binding):
                    pages.append(phase);self.assertEqual(execution,UUID)
                    self.assertEqual(binding['incidents'],{'cdc_capture_failed':8})
                    self.assertEqual(len(binding['delivery_ids']),2 if phase.endswith('resolved') else 1)
                    if phase.endswith('unknown'):
                        self.assertTrue(state['component']);self.assertEqual(binding['last_observed_at'],{'cdc_capture_failed':frozen})
                    if phase==fail_phase:raise M.SuiteError('actual page rejected')
                    if phase.endswith('unknown') and fail_phase=='unknown_drift':state['observed']='2026-11-17T01:02:04Z'
                    if phase.endswith('open'):state['status']='acknowledged'
                    return {'result':'passed','phase':phase}
                def immediate(fn,**kwargs):
                    value=fn();self.assertTrue(value);return value
                clock=iter(range(0,1000,20))
                with patch.object(M,'cdc_risk_container',return_value='a'*64),patch.object(M,'cdc_risk_alerts',side_effect=alerts), \
                     patch.object(M.subprocess,'run',side_effect=command),patch.object(M,'until',side_effect=immediate), \
                     patch.object(M.time,'monotonic',side_effect=lambda:next(clock)),patch.object(M.time,'sleep'):
                    args=(SimpleNamespace(request=request),7,1,{'connector':'owned'},
                        lambda incidents,event:[{'delivery_id':event}],SimpleNamespace(snapshot=lambda:[]),proof,lambda _:None,observe)
                    if fail_phase:
                        with self.assertRaisesRegex(M.SuiteError,'capture unknown page changed warning' if fail_phase=='unknown_drift' else 'actual page rejected'):M.verify_capture_failure(*args)
                    else:
                        M.verify_capture_failure(*args)
                        self.assertEqual(pages,['cdc_alert_capture_open','cdc_alert_capture_unknown','cdc_alert_capture_resolved'])
                        self.assertEqual(proof['capture_failure']['result'],'passed')
                self.assertFalse(state['component']);self.assertFalse(state['connector'])
                self.assertEqual(proof['capture_failure']['fault_cleanup'],'passed')
                self.assertEqual(len(pages),len(set(pages)))

    def test_two_loss_pages_confirm_both_hold_source_and_broker_fault_and_cleanup_after_failure(self):
        for fail_phase in (None,'cdc_alert_risk_open','cdc_alert_risk_unknown','cdc_alert_risk_resolved','unknown_drift'):
            with self.subTest(fail_phase=fail_phase):
                report={};state={'ack':False,'source_paused':False,'broker_paused':False};pages=[];receipts=[]
                timestamp='2026-11-17T01:02:03Z';codes=sorted(M.CDC_RISK_CODES)
                replacement='bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb'
                def alerts(client,task,generation,**kwargs):
                    if task!=7:return {}
                    stage=report['cdc_risk_closure']['stage']
                    if stage not in {'buffer_alert_and_delivery','source_fault','missing_sample','confirmed_close','replacement_task','completed'}:return {}
                    wanted={'cdc_buffer_recovery_lost'} if stage=='buffer_alert_and_delivery' else set(codes)
                    return {code:{'id':codes.index(code)+20,'status':'resolved' if stage in {'confirmed_close','replacement_task'} else 'acknowledged' if state['ack'] else 'open',
                        'last_observed_at':state.get('observed',timestamp),'details':{'reason':'slot_missing' if 'source' in code else 'buffer_position_lost'}} for code in wanted}
                def request(method,path,*args,**kwargs):
                    if path.startswith(M.DELIVERIES):
                        for code,row in alerts(None,7,1).items():
                            event='resolved' if row['status']=='resolved' else 'opened'
                            key=code+event
                            if not any(v['delivery_id']==key for v in receipts):
                                receipts.append({'delivery_id':key,'incident_id':row['id'],'event_type':event,'signal_code':code,'http_status':202})
                        return SimpleNamespace(payload={'data':[{**v,'status':'delivered','last_http_status':202} for v in receipts],'total':len(receipts)})
                    if method=='DELETE':return SimpleNamespace(payload={})
                    if path==M.DESTINATIONS:return SimpleNamespace(payload=[])
                    return SimpleNamespace(payload={'id':7,'desired_state':'paused','last_execution_id':UUID,'capture':{'generation':1},'name':'rebuilt'})
                def physical(action):
                    if action=='risk-pause-source':state['source_paused']=True
                    if action=='risk-unpause-source':state['source_paused']=False
                    return True
                def command(args,**kwargs):
                    if args[:2]==['docker','pause']:state['broker_paused']=True
                    if args[:2]==['docker','unpause']:state['broker_paused']=False
                    return SimpleNamespace(stdout=json.dumps({'identity_matches':True,'slot_active':False}))
                def sample(client,task,engine,generation=None,**kwargs):
                    return {'generation':2 if task!=7 else 1,'execution_id':replacement if task!=7 else UUID,
                        'buffer':{'committed_offset':'9','latest_offset':'12','lag_offsets':'0' if task!=7 else '3'}}
                def risk_sample(client,task,generation,field,status,**kwargs):
                    if status=='unavailable':
                        self.assertTrue(state['source_paused']);self.assertTrue(state['broker_paused'])
                        self.assertIsInstance(kwargs['after'],M.datetime)
                    return {'status':status,'recovery_state':'lost','earliest_offset':'10','committed_offset':'9'}
                def observe(phase,execution,binding):
                    pages.append(phase);self.assertEqual(execution,UUID)
                    self.assertEqual(set(binding['incidents']),M.CDC_RISK_CODES)
                    self.assertEqual(len(binding['delivery_ids']),4 if phase.endswith('resolved') else 2)
                    if phase.endswith('unknown'):
                        self.assertTrue(state['source_paused']);self.assertTrue(state['broker_paused'])
                        self.assertEqual(binding['last_observed_at'],{code:timestamp for code in codes})
                        self.assertFalse(any(v['event_type']=='resolved' for v in receipts))
                    if phase==fail_phase:raise M.SuiteError('actual loss page rejected')
                    if phase.endswith('unknown') and fail_phase=='unknown_drift':state['observed']='2026-11-17T01:02:04Z'
                    if phase.endswith('open'):state['ack']=True
                    return {'result':'passed','phase':phase}
                def immediate(fn,**kwargs):
                    value=fn();self.assertTrue(value);return value
                clock=iter(range(0,1000,20));receiver=SimpleNamespace(url='private',secret='private',snapshot=lambda:receipts,close=lambda:None)
                with patch.object(M,'cdc_task_sample',side_effect=sample),patch.object(M,'cdc_capture_binding',return_value={'connector':'owned','slot':'owned','publication':'owned'}), \
                     patch.object(M,'CDCRiskReceiver',return_value=receiver),patch.object(M,'cdc_risk_alerts',side_effect=alerts), \
                     patch.object(M,'verify_cdc_performance',return_value=UUID),patch.object(M,'verify_capture_failure'),patch.object(M,'cdc_risk_trim'), \
                     patch.object(M,'cdc_risk_sample',side_effect=risk_sample),patch.object(M,'wait_status',return_value={}), \
                     patch.object(M,'cdc_risk_container',return_value='b'*64),patch.object(M.subprocess,'run',side_effect=command), \
                     patch.object(M,'physical',side_effect=physical),patch.object(M,'until',side_effect=immediate), \
                     patch.object(M.time,'monotonic',side_effect=lambda:next(clock)),patch.object(M.time,'sleep'):
                    args=(SimpleNamespace(request=request),2,7,10,UUID,'owned','run-1',lambda *a:{'id':9},lambda *a:99,
                          lambda *a:replacement,report,lambda:None,None,observe)
                    if fail_phase:
                        with self.assertRaisesRegex(M.SuiteError,'unknown sample changed acknowledged risk' if fail_phase=='unknown_drift' else 'actual loss page rejected'):M.verify_cdc_risk_closure(*args)
                    else:
                        M.verify_cdc_risk_closure(*args)
                        self.assertEqual(pages,['cdc_alert_risk_open','cdc_alert_risk_unknown','cdc_alert_risk_resolved'])
                        self.assertEqual(report['cdc_risk_closure']['result'],'passed')
                        self.assertEqual(set(report['cdc_risk_closure']['missing_samples']),{'postgresql_observation','buffer_observation'})
                self.assertFalse(state['source_paused']);self.assertFalse(state['broker_paused'])
                self.assertEqual(report['cdc_risk_closure']['cleanup'],'passed')
                self.assertEqual(len(pages),len(set(pages)))

    def test_pretrigger_oracle_is_readonly_and_bound_to_owned_rules_and_destination(self):
        postgres=import_module('scripts.test.execution-retention-readonly-online')
        row={'window':{'generation':'1','state':'pending','active':False},'incidents':0,'events':0,'deliveries':0}
        env={'ONLINE_SUITE':M.SUITE,'ADDP_ONLINE_TEST_TENANT_ID':'2','ADDP_ONLINE_SCAN_POSTGRES_ID':'a'*64}
        rules={'cdc_consumer_stalled':11,'cdc_backlog_high':12}
        with patch.dict(os.environ,env),patch.object(postgres,'sql',return_value=json.dumps({k:row for k in rules})) as sql:
            self.assertEqual(set(M.cdc_performance_lifecycle(2,7,1,rules,9)),set(rules))
            query=sql.call_args.args[0]
            self.assertTrue(query.startswith('BEGIN READ ONLY;'))
            self.assertNotRegex(query,r'\b(INSERT|UPDATE|DELETE|ALTER|DROP)\b')
            self.assertEqual(sql.call_args.kwargs,{'expected_suite':M.SUITE,'postgres_id':'a'*64,
                'variables':{'tenant':2,'task':7,'generation':1,'rules':json.dumps(rules),'destination':9}})
            for args in [(3,7,1,rules,9),(2,7,0,rules,9),(2,7,1,{'other':11},9),(2,7,1,rules,0)]:
                with self.subTest(args=args),self.assertRaises(M.SuiteError):
                    M.cdc_performance_lifecycle(*args)
            self.assertEqual(sql.call_count,1)

    def test_pretrigger_oracle_rejects_missing_scope_private_fields_and_invalid_counts(self):
        postgres=import_module('scripts.test.execution-retention-readonly-online')
        code='cdc_consumer_stalled'
        row={'window':{'generation':'1','state':'pending','active':False},'incidents':0,'events':0,'deliveries':0}
        values=[{}, {code:{**row,'events':-1}}, {code:{**row,'events':False}},
                {code:{**row,'window':{**row['window'],'connector':'private'}}}]
        env={'ONLINE_SUITE':M.SUITE,'ADDP_ONLINE_TEST_TENANT_ID':'2','ADDP_ONLINE_SCAN_POSTGRES_ID':'a'*64}
        for value in values:
            with self.subTest(value=value),patch.dict(os.environ,env),patch.object(postgres,'sql',return_value=json.dumps(value)),self.assertRaises(M.SuiteError):
                M.cdc_performance_lifecycle(2,7,1,{code:11},9)

    def test_cleanup_risk_readback_rejects_cached_zero_before_clear_and_accepts_fresh_sample(self):
        now=M.datetime.now(M.timezone.utc)
        cleared=now-timedelta(seconds=10)
        stale={'status':'available','lag_offsets':'0','sampled_at':(cleared-timedelta(seconds=1)).isoformat(),
               'expires_at':(now+timedelta(seconds=30)).isoformat()}
        fresh={**stale,'sampled_at':(cleared+timedelta(seconds=1)).isoformat()}
        expired={**stale,'sampled_at':(now-timedelta(seconds=60)).isoformat(),
                 'expires_at':(now-timedelta(seconds=30)).isoformat()}
        replies=[SimpleNamespace(payload={'capture':{'generation':1,'buffer_observation':value}})
                 for value in (stale,fresh,expired)]
        request=unittest.mock.Mock(side_effect=replies)
        client=SimpleNamespace(request=request)
        read=lambda:M.cdc_risk_sample(client,7,1,'buffer_observation','available',after=cleared)
        self.assertIsNone(read())
        self.assertEqual(read(),fresh)
        self.assertIsNone(read())
        self.assertTrue(all(call.args[:2]==('GET',M.OWNER+'/task-definitions/7') for call in request.call_args_list))

    def test_capture_fault_failure_restores_connector_and_preserves_original_error(self):
        for cleanup_fails in [False, True]:
            proof = {}
            with self.subTest(cleanup_fails=cleanup_fails), \
                 patch.object(M, 'cdc_risk_container', return_value='a' * 64), \
                 patch.object(M, 'cdc_risk_alerts', return_value={}), \
                 patch.object(M, 'until', side_effect=[{}, M.SuiteError('original observation failure')]), \
                 patch.object(M.subprocess, 'run', side_effect=[None, OSError('private') if cleanup_fails else None]) as run, \
                 self.assertRaisesRegex(M.SuiteError, 'original observation failure'):
                M.verify_capture_failure(object(), 7, 1, {'connector': 'owned'}, None, None, proof, lambda _: None, None)
            self.assertTrue(run.call_args_list[0].args[0][-1].endswith('/owned/pause'))
            self.assertTrue(run.call_args_list[1].args[0][-1].endswith('/owned/resume'))
            self.assertEqual(proof['capture_failure']['result'], 'failed')
            self.assertEqual(proof['capture_failure']['fault_cleanup'], 'failed' if cleanup_fails else 'passed')
            self.assertNotIn('private', json.dumps(proof))

    def test_fault_batch_waits_for_a_sample_after_pause_and_preserves_failure_during_cleanup(self):
        from types import SimpleNamespace
        client = unittest.mock.Mock()
        client.request.side_effect = [SimpleNamespace(payload={'id':7,'desired_state':'paused',
            'last_execution_id':UUID,'capture':{'generation':1}}),
            SimpleNamespace(payload={}), SimpleNamespace(payload=[])]
        receiver = unittest.mock.Mock(secret='private', url='http://127.0.0.1:12345/cdc-risk')
        healthy = {'generation':1, 'buffer':{'committed_offset':'9'}}
        settled = {'generation':1, 'buffer':{'committed_offset':'10'}}
        report = {}
        with patch.object(M,'cdc_task_sample',side_effect=[healthy,settled]) as sample, \
             patch.object(M,'cdc_capture_binding',return_value={}), \
             patch.object(M,'CDCRiskReceiver',return_value=receiver), \
             patch.object(M,'cdc_risk_alerts',return_value={}), patch.object(M,'wait_status'), \
             patch.object(M,'verify_capture_failure'), patch.object(M,'verify_cdc_performance',return_value=UUID), \
             patch.object(M,'physical',side_effect=M.SuiteError('injected mutation failure')), \
             self.assertRaisesRegex(M.SuiteError,'injected mutation failure'):
            M.verify_cdc_risk_closure(client,2,7,10,UUID,'owned','run-1',
                lambda *args:{'id':1},lambda *args:None,lambda *args:None,report,lambda:None,None,None)
        self.assertIsInstance(sample.call_args_list[1].kwargs['after'],M.datetime)
        self.assertEqual(report['cdc_risk_closure']['paused_buffer']['committed_offset'],'10')
        self.assertEqual(report['cdc_risk_closure']['stage'],'buffer_growth')
        self.assertEqual(report['cdc_risk_closure']['cleanup'],'passed')
        receiver.close.assert_called_once()

    def test_risk_pause_uses_recovered_execution_and_refuses_unrelated_origin(self):
        manual='cccccccc-3333-4333-8333-cccccccccccc'
        recovered='bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb'
        for wrong_origin in (False,True):
            with self.subTest(wrong_origin=wrong_origin):
                client=unittest.mock.Mock()
                client.request.side_effect=[SimpleNamespace(payload={'id':7,'desired_state':'paused',
                    'last_execution_id':recovered,'capture':{'generation':1}}),
                    SimpleNamespace(payload={}),SimpleNamespace(payload=[])]
                receiver=unittest.mock.Mock(secret='private',url='http://127.0.0.1:12345/cdc-risk')
                cancelled={'task_id':7,'status':'cancelled','metadata':
                    {'recovered_from_execution_id':recovered if wrong_origin else manual,'recovery_reason':'execution_failed'}}
                report={'executions':[UUID,manual]}
                with patch.object(M,'cdc_task_sample',return_value={'generation':1}), \
                     patch.object(M,'cdc_capture_binding',return_value={}), \
                     patch.object(M,'CDCRiskReceiver',return_value=receiver), \
                     patch.object(M,'cdc_risk_alerts',return_value={}), \
                     patch.object(M,'verify_cdc_performance',return_value=manual), \
                     patch.object(M,'wait_status',return_value=cancelled) as wait, \
                     patch.object(M,'detail',return_value={'task_id':7,'status':'failed'}) as original, \
                     patch.object(M,'verify_capture_failure',side_effect=M.SuiteError('injected next phase')), \
                     self.assertRaisesRegex(M.SuiteError,'exact recovery origin' if wrong_origin else 'injected next phase'):
                    M.verify_cdc_risk_closure(client,2,7,10,UUID,'owned','run-1',
                        lambda *args:{'id':1},None,None,report,lambda:None,None,None)
                wait.assert_called_once_with(client,recovered,'cancelled')
                original.assert_called_once_with(client,manual)
                self.assertEqual(report['cdc_risk_closure']['paused_execution_id'],recovered)
                self.assertEqual(report['cdc_risk_closure']['cleanup'],'passed')
                if not wrong_origin:
                    self.assertEqual(report['cdc_risk_closure']['execution_recovery'],
                        {'from_execution_id':manual,'execution_id':recovered,'previous_status':'failed','reason':'execution_failed'})
                    self.assertEqual(report['executions'],[UUID,manual,recovered])
                else:
                    self.assertNotIn('execution_recovery',report['cdc_risk_closure'])
                    self.assertEqual(report['executions'],[UUID,manual])
                self.assertNotIn('private',json.dumps(report))
                receiver.close.assert_called_once()

    def test_replacement_uses_new_target_and_irreversible_cdc_cleanup_confirmation(self):
        original = M.task_config('cdc', 10, 11)
        replacement = M.task_config('cdc-rebuilt', 10, 11)
        self.assertEqual(replacement['source'], original['source'])
        self.assertEqual(replacement['load']['change_detection']['type'], 'cdc')
        self.assertEqual(replacement['target']['name'], 'continuous_cdc_rebuilt_target')
        self.assertNotEqual(replacement['target']['name'], original['target']['name'])
        self.assertEqual(replacement['target']['policy']['apply_mode'], 'upsert_delete')
        self.assertEqual(replacement['transforms'][0]['fields'], [*original['transforms'][0]['fields'],
            {'source':'scan_extra','target':'scan_extra','target_type':'string','nullable':True}])
        mutate = unittest.mock.Mock()
        actor = M.API.GatewayClient('http://127.0.0.1:8000', 'private-token', 10)
        M.quiesce_task_for_cleanup(actor, 9, 'cdc-rebuilt', 'owned-rebuild', {'desired_state':'paused'}, mutate, {})
        self.assertEqual(mutate.call_count, 1)
        stop_client, path, confirmation = mutate.call_args.args
        self.assertEqual((stop_client.base_url, stop_client.token, stop_client.timeout),
                         (actor.base_url, actor.token, 60))
        self.assertEqual(path, M.OWNER+'/task-definitions/9/stop')
        self.assertEqual(confirmation, {'confirmed':True,'confirmation_text':'owned-rebuild'})

    def performance_native_driver(self, *, restore_cpu=True, applied_cpu='3000 100000'):
        commands = []
        state = {'cpu': 'max 100000', 'config': {'name':'owned','database.password':'private-performance-sentinel'}}
        def command(args, **kwargs):
            commands.append(args)
            if args[1] == 'inspect':
                output = json.dumps({'NanoCpus':0,'CpuQuota':0,'CpuPeriod':0}).encode()
            elif args[1] == 'update':
                if args[3] == '3000':
                    state['cpu'] = applied_cpu
                elif restore_cpu:
                    state['cpu'] = 'max 100000'
                output = b''
            elif args[-1] == '/sys/fs/cgroup/cpu.max':
                output = state['cpu'].encode()
            elif args[1] in ('pause','unpause'):
                output = b''
            else:
                self.assertIn('curl', args)
                self.assertTrue(args[-1].endswith('/connectors/owned/config'))
                if '-X' in args:
                    self.assertIn('@-', args)
                    state['config'] = json.loads(kwargs['input'])
                output = json.dumps(state['config']).encode()
            return SimpleNamespace(stdout=output)
        return command, commands, state

    def test_performance_preparation_failure_deletes_rules_and_restores_connector(self):
        calls = []
        def request(method, path, *args, **kwargs):
            calls.append((method, path))
            return SimpleNamespace(payload=[])
        client = SimpleNamespace(request=request)
        definitions = []
        def mutate(actor, path, body, status):
            definitions.append(body)
            return {'id': len(definitions)}
        proof = {}
        command, commands, state = self.performance_native_driver()
        with patch.object(M,'cdc_risk_container',side_effect=['owned-connect','owned-broker']), \
             patch.object(M,'until',return_value={'initial_snapshot_completed':True,'lag_offsets':'0'}), \
             patch.object(M.subprocess,'run',side_effect=command), \
             patch.object(M.subprocess,'Popen',side_effect=OSError('private process failure')), \
             self.assertRaises(OSError):
            M.verify_cdc_performance(client,7,1,10,{'connector':'owned'},9,mutate,None,None,proof,lambda _:None,None,None,None)
        self.assertEqual({v['rule_type'] for v in definitions}, M.CDC_PERFORMANCE_CODES)
        self.assertTrue(all(v['severity']=='warning' and v['enabled'] is True and
                            v['routes']==[{'channel':'webhook','destination_id':9}] for v in definitions))
        self.assertEqual([v['backlog_threshold'] for v in definitions if v['rule_type']=='cdc_backlog_high'],['256'])
        self.assertTrue(all('backlog_threshold' not in v for v in definitions if v['rule_type']!='cdc_backlog_high'))
        self.assertEqual(proof['performance']['cleanup'],'passed')
        self.assertEqual([p for method,p in calls if method=='DELETE'],[M.RULES+'/1',M.RULES+'/2',M.RULES+'/3'])
        self.assertNotEqual(proof['performance']['result'],'passed')
        self.assertEqual(state['config'],{'name':'owned','database.password':'private-performance-sentinel'})
        self.assertTrue(proof['performance']['connector_config_restored'])
        self.assertNotIn('private-performance-sentinel',json.dumps(proof))
        self.assertNotIn('private-performance-sentinel',json.dumps(commands))

    def performance_interrupted_backpressure(self, *, restore_cpu=True, applied_cpu='3000 100000'):
        import io
        actions, definitions = [], []
        state={'done':False}
        lock=SimpleNamespace(stdin=io.BytesIO(),stdout=io.BytesIO(b'ADDP_CDC_PERFORMANCE_LOCKED\n'),
            poll=lambda:0 if state['done'] else None,
            wait=lambda **kwargs:state.update(done=True))
        command, commands, native = self.performance_native_driver(restore_cpu=restore_cpu, applied_cpu=applied_cpu)
        client=SimpleNamespace(request=lambda *args,**kwargs:SimpleNamespace(payload=[]))
        def mutate(actor,path,body,status):
            definitions.append(body);return {'id':len(definitions)}
        def stage(value):
            if value=='performance_pending':raise M.SuiteError('stop after native backpressure')
        proof={}
        with patch.object(M,'cdc_risk_container',side_effect=['owned-connect','owned-broker']), \
             patch.object(M,'until',return_value={'initial_snapshot_completed':True,'lag_offsets':'0'}), \
             patch.object(M.subprocess,'run',side_effect=command),patch.object(M.subprocess,'Popen',return_value=lock), \
             patch.object(M.select,'select',return_value=([lock.stdout],[],[])), \
             patch.object(M.time,'monotonic',side_effect=[0,100]), \
             patch.object(M,'physical',side_effect=lambda action:actions.append(action) or True), \
             self.assertRaisesRegex(M.SuiteError,'stop after native backpressure' if applied_cpu=='3000 100000' else 'CPU fault not applied'):
            M.verify_cdc_performance(client,7,1,10,{'connector':'owned'},9,mutate,None,None,proof,stage,None,None,None)
        self.assertFalse(any(args[1] == 'pause' or args[-1].endswith('/pause') for args in commands))
        self.assertIn(['docker','update','--cpu-quota','3000','owned-connect'],commands)
        self.assertIn(['docker','update','--cpu-quota','-1','owned-connect'],commands)
        self.assertEqual(actions,['performance-fill','performance-clear'] if applied_cpu=='3000 100000' else [])
        self.assertTrue(state['done'])
        self.assertEqual(native['config'],{'name':'owned','database.password':'private-performance-sentinel'})
        self.assertNotIn('private-performance-sentinel',json.dumps(proof))
        return proof

    def test_performance_backpressure_keeps_capture_running_and_restores_native_faults(self):
        proof = self.performance_interrupted_backpressure()
        self.assertEqual(proof['performance']['cleanup'],'passed')
        self.assertTrue(proof['performance']['cpu_restored'])
        self.assertTrue(proof['performance']['rules_deleted'])

    def test_performance_cpu_readback_failure_does_not_hide_other_cleanup(self):
        proof = self.performance_interrupted_backpressure(restore_cpu=False)
        self.assertEqual(proof['performance']['cleanup'],'failed')
        self.assertEqual(proof['performance']['cleanup_failures'],['cpu_restore_failed'])
        self.assertTrue(proof['performance']['connector_config_restored'])
        self.assertTrue(proof['performance']['rules_deleted'])

    def test_performance_fault_readback_is_saved_before_rejecting_wrong_quota(self):
        proof = self.performance_interrupted_backpressure(applied_cpu='4000 100000')
        self.assertEqual(proof['performance']['fault_cpu_max'],'4000 100000')
        self.assertEqual(proof['performance']['cleanup'],'passed')
        self.assertNotIn('source_fill_succeeded',proof['performance'])

    def performance_orchestration(self, *, invalid=None, reset_during_trigger=False):
        import io
        state = {'phase':'', 'clock':0, 'trigger_reads':0, 'missing_reads':0,
                 'ack':False, 'deleted':False, 'lock_done':False, 'recovery_reads':0}
        resumed = 'bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb'
        pending_resumed = 'cccccccc-3333-4333-8333-cccccccccccc'
        state['running_execution'] = UUID
        command, commands, native = self.performance_native_driver()
        lock = SimpleNamespace(stdin=io.BytesIO(),stdout=io.BytesIO(b'ADDP_CDC_PERFORMANCE_LOCKED\n'),
            poll=lambda:0 if state['lock_done'] else None,
            wait=lambda **kwargs:state.update(lock_done=True))
        proof = {}; definitions = []
        base = M.datetime.now(M.timezone.utc)
        class Clock(M.datetime):
            @classmethod
            def now(cls, tz=None):
                return base + timedelta(seconds=state['clock'])
        observed = base.isoformat()
        def stage(value):
            state['phase'] = value
            if value == 'performance_trigger':
                state['resumed_since'] = Clock.now() + timedelta(seconds=1)
        def rules():
            now = Clock.now()
            phase = state['phase']
            values = []
            for index,code in enumerate(sorted(M.CDC_PERFORMANCE_CODES),1):
                window = {'state':'active','active':True,
                          'trigger_since':(now-timedelta(seconds=M.CDC_PERFORMANCE_SECONDS[code]+1)).isoformat()}
                if phase in ('performance_pending','performance_trigger'):
                    since = base if phase == 'performance_pending' or code == 'cdc_capture_delayed' else state.get('window_restarted_at',state['resumed_since'])
                    if invalid == 'resume_old_window' and code != 'cdc_capture_delayed':
                        since = base
                    active = (now-since).total_seconds() >= M.CDC_PERFORMANCE_SECONDS[code]
                    window = {'state':'active' if active else 'pending','active':active,'generation':'1',
                              'trigger_since':since.isoformat(),'sampled_at':now.isoformat(),
                              'expires_at':(now+timedelta(seconds=30)).isoformat()}
                if invalid == 'early' and code == 'cdc_backlog_high' and phase == 'performance_trigger':
                    window.update(state='active',active=True)
                if phase in ('performance_pretrigger_pause','performance_evaluator_rebuild') and code != 'cdc_capture_delayed':
                    window = {'state':'paused','active':False,'generation':'1','reset_at':now.isoformat()}
                    if invalid == 'pause_retains_pending' or invalid == 'rebuild_retains_pending' and phase == 'performance_evaluator_rebuild':
                        window['trigger_since'] = base.isoformat()
                if phase == 'performance_task_pause' and code != 'cdc_capture_delayed':
                    window = {'state':'paused','active':True}
                if phase == 'performance_unknown':
                    window = {'state':'unknown','active':True}
                if phase.startswith('performance_recovery') or phase.startswith('performance_source') or phase.startswith('performance_cleanup'):
                    window = {'state':'healthy','active':False,'sampled_at':now.isoformat(),
                              'recovery_since':(now-timedelta(seconds=90)).isoformat()}
                values.append({'id':index,'rule_type':code,'cdc_evaluation':window,
                    **({'backlog_threshold':'257' if invalid=='threshold' else '256'} if code=='cdc_backlog_high' else {})})
            return values
        def alerts(*args, **kwargs):
            if state['phase'].startswith('performance_pretrigger') or state['phase'] == 'performance_pending' or state['trigger_reads'] < 2:
                return {}
            status = 'acknowledged' if state['ack'] else 'open'
            if state['phase'] == 'performance_recovery' and state['recovery_reads'] >= 7:
                status = 'resolved'
            return {r['rule_type']:{'id':r['id'],'severity':'warning','status':status,
                'last_observed_at':Clock.now().isoformat() if invalid=='pause_changed' and state['phase']=='performance_task_pause' else observed,
                'details':{'trigger_seconds':M.CDC_PERFORMANCE_SECONDS[r['rule_type']],
                           'sampled_at':Clock.now().isoformat(),
                           **({'backlog_threshold':'256','lag_offsets':'1000'} if r['rule_type']=='cdc_backlog_high' else {})}}
                for r in rules() if state['phase'] != 'performance_trigger' or r['cdc_evaluation']['active']}
        def lifecycle(tenant, task_id, generation, selected, destination_id):
            if state['phase'] in ('performance_pending','performance_evaluator_rebuild'):
                state['clock'] += 15
            result = {}
            for rule in rules():
                code = rule['rule_type']
                if code not in selected:
                    continue
                window = rule['cdc_evaluation']
                if invalid=='rebuild_no_evaluation' and state['phase']=='performance_evaluator_rebuild':
                    window['reset_at']=base.isoformat()
                if state['phase']=='performance_trigger' and state['trigger_reads']==1:
                    window={'state':'unknown','generation':'1','active':False,'reset_at':Clock.now().isoformat()}
                if invalid == 'boundary_missing' and state['phase']=='performance_trigger' and code != 'cdc_capture_delayed' and not window['active']:
                    age=(Clock.now()-state['resumed_since']).total_seconds()
                    if age >= M.CDC_PERFORMANCE_SECONDS[code]-30:
                        window={**window,'sampled_at':(Clock.now()-timedelta(seconds=60)).isoformat(),
                                'expires_at':(Clock.now()-timedelta(seconds=30)).isoformat()}
                count = int(window.get('active',False)) if state['phase']=='performance_trigger' else 0
                if invalid == 'premature_lifecycle' and state['phase']=='performance_trigger':
                    count = 1
                if invalid == 'preexisting_lifecycle' and state['phase']=='performance_pending' or invalid == 'rebuild_emits_lifecycle' and state['phase']=='performance_evaluator_rebuild':
                    count = 1
                result[code] = {'window':deepcopy(window),'incidents':count,'events':count,'deliveries':count}
            return result
        def request(method, path, *args, **kwargs):
            if method == 'DELETE':
                state['deleted'] = True
                return SimpleNamespace(payload={})
            if path == M.RULES:
                return SimpleNamespace(payload=[] if state['deleted'] else rules())
            if '/cdc-metric-history?' in path:
                state['clock'] += 60
                q = M.urllib.parse.parse_qs(M.urllib.parse.urlparse(path).query)
                end = M.datetime.fromisoformat(q['end'][0])
                at = end - timedelta(seconds=1)
                if invalid == 'history_pre_fault':
                    at = base - timedelta(seconds=1)
                return SimpleNamespace(payload={'task_id':8 if invalid=='history_identity' else 7,'generation':1,
                    'points':[{'timestamp':at.replace(second=0,microsecond=0).isoformat(),
                               'recorded_at':at.isoformat(),'buffer_observation':None}]})
            self.assertEqual(path,M.OWNER+'/task-definitions/7')
            state['clock'] += 0.01
            if state['phase'] == 'performance_recovery':
                state['clock'] += 15
                state['recovery_reads'] += 1
            now = Clock.now()
            fresh = {'sampled_at':now.isoformat(),'expires_at':(now+timedelta(seconds=30)).isoformat()}
            stale = {'sampled_at':(now-timedelta(seconds=60)).isoformat(),
                     'expires_at':(now-timedelta(seconds=30)).isoformat()}
            buffer = {**fresh,'status':'available','initial_snapshot_completed':True,'lag_offsets':'0','committed_offset':'0'}
            delay = {**fresh,'status':'available','delay_seconds':70,'event_count':'0'}
            if state['phase'] == 'performance_pending':
                buffer['lag_offsets'] = '1000'
                buffer['committed_offset'] = '1'
            if state['phase'] == 'performance_trigger':
                state['clock'] += 15
                now = Clock.now()
                fresh = {'sampled_at':now.isoformat(),'expires_at':(now+timedelta(seconds=30)).isoformat()}
                buffer.update(fresh);delay.update(fresh)
                state['trigger_reads'] += 1
                if reset_during_trigger and state['trigger_reads']==11:
                    state['window_restarted_at']=now
                delay['event_count'] = str(state['trigger_reads'])
                buffer['lag_offsets'] = '1000'
            if state['phase'] == 'performance_unknown':
                state['missing_reads'] += 1
                if state['missing_reads'] == 1:
                    buffer = {**stale,'status':'available'}
                    delay = {**fresh,'status':'unavailable'}
                else:
                    buffer = {**fresh,'status':'unavailable'}
                    delay = {**stale,'status':'unavailable'}
            if state['phase'] == 'performance_recovery':
                delay.update(delay_seconds=20,event_count=str(state['recovery_reads']))
                buffer['lag_offsets'] = '128' if invalid=='half' else '127'
            return SimpleNamespace(payload={'desired_state':'paused' if state['phase'] in ('performance_task_pause','performance_pretrigger_pause','performance_evaluator_rebuild') else 'running',
                'last_execution_id':(pending_resumed if invalid=='rebuild_changes_execution' and state['phase']=='performance_evaluator_rebuild' else state['running_execution']),'capture':{'generation':1,'buffer_observation':buffer,'delay_observation':delay}})
        def mutate(actor, path, body=None, status=None):
            self.assertFalse(path.endswith('/acknowledge'),'performance confirmation belongs to the browser')
            if path.endswith('/pause'):
                return {}
            definitions.append(body)
            return {'id':len(definitions)}
        delivered = unittest.mock.Mock(side_effect=lambda values,event:[{'delivery_id':f'aaaaaaaa-1111-4111-8111-{i+(10 if event=="resolved" else 0):012d}',
                         'signed_receipt_verified':True} for i in range(1,4)])
        def observe_page(phase,execution_id,binding):
            state.setdefault('alert_pages',[]).append(phase)
            self.assertEqual(binding['task_id'],7)
            self.assertEqual(binding['generation'],1)
            self.assertEqual(set(binding['incidents']),M.CDC_PERFORMANCE_CODES)
            self.assertEqual(len(binding['delivery_ids']),6 if phase=='cdc_alert_resolved' else 3)
            if invalid=='alert_page_failed':raise M.SuiteError('bound alert page failed')
            if phase=='cdc_alert_open':state['ack']=True
            return {'result':'passed','phase':phase,'alert_binding':binding}
        def launch_execution(*args,**kwargs):
            self.assertEqual(kwargs,{'http_timeout':60})
            if invalid=='resume_control_failure':
                raise M.SuiteError('resume native control failed')
            state['running_execution'] = pending_resumed if state['phase']=='performance_pretrigger_resume' else resumed
            return state['running_execution']
        launch = unittest.mock.Mock(side_effect=launch_execution)
        def rebuild_evaluator():
            self.assertEqual(state['phase'],'performance_evaluator_rebuild')
            self.assertEqual(launch.call_count,0)
            state['rebuilt'] = True
            if invalid == 'rebuild_failed':
                raise M.SuiteError('owned Monitor reconstruction failed')
            return {'old_pid':42,'replacement_pid':42 if invalid=='rebuild_same_process' else 43,
                    'executable_sha256':'a'*64,**({'secret':'private-performance-sentinel'} if invalid=='rebuild_private_proof' else {})}
        rebuild = unittest.mock.Mock(side_effect=rebuild_evaluator)
        def received():
            return [{'signal_code':'cdc_consumer_stalled'}] if invalid=='rebuild_sends_notification' and state['phase']=='performance_evaluator_rebuild' else []
        error = {'early':'full resumed window','threshold':'optional threshold',
                 'pause_changed':'pause changed confirmed','half':'did not converge before the deadline',
                 'history_identity':'fault history task identity changed',
                 'history_pre_fault':'did not converge before the deadline',
                 'preexisting_lifecycle':'lifecycle was not empty','premature_lifecycle':'lifecycle was not empty',
                 'pause_retains_pending':'did not converge before the deadline',
                 'resume_old_window':'reused its pre-pause window',
                 'boundary_missing':'original threshold boundary',
                 'rebuild_same_process':'distinct owned Monitor process','rebuild_private_proof':'distinct owned Monitor process',
                 'rebuild_retains_pending':'did not converge before the deadline','rebuild_emits_lifecycle':'lifecycle was not empty',
                 'rebuild_changes_execution':'changed the paused task execution','rebuild_sends_notification':'emitted a performance notification',
                 'rebuild_failed':'owned Monitor reconstruction failed','rebuild_no_evaluation':'did not converge before the deadline',
                 'resume_control_failure':'resume native control failed','alert_page_failed':'bound alert page failed'}.get(invalid)
        with patch.object(M,'cdc_risk_container',side_effect=['owned-connect','owned-broker']), \
             patch.object(M.subprocess,'run',side_effect=command),patch.object(M.subprocess,'Popen',return_value=lock), \
             patch.object(M.select,'select',return_value=([lock.stdout],[],[])), \
             patch.object(M,'datetime',Clock), patch.object(M,'wait_status',return_value={'status':'cancelled'}), \
             patch.dict(os.environ,{'ADDP_ONLINE_TEST_TENANT_ID':'2'}), \
             patch.object(M,'cdc_performance_lifecycle',side_effect=lifecycle), \
             patch.object(M.time,'monotonic',side_effect=lambda:state['clock']), \
             patch.object(M.time,'sleep',side_effect=lambda seconds:state.update(clock=state['clock']+seconds)), \
             patch.object(M,'cdc_risk_alerts',side_effect=alerts),patch.object(M,'physical',return_value=True):
            if error:
                with self.assertRaisesRegex(M.SuiteError,error):
                    M.verify_cdc_performance(SimpleNamespace(request=request),7,1,10,{'connector':'owned'},9,
                        mutate,delivered,SimpleNamespace(snapshot=received),proof,stage,launch,rebuild,observe_page)
            else:
                result = M.verify_cdc_performance(SimpleNamespace(request=request),7,1,10,{'connector':'owned'},9,
                    mutate,delivered,SimpleNamespace(snapshot=received),proof,stage,launch,rebuild,observe_page)
                self.assertEqual(result,resumed)
        self.assertEqual(proof['performance']['cleanup'],'passed')
        self.assertNotIn('private-performance-sentinel',json.dumps(proof))
        return proof['performance'], state, delivered, launch

    def test_optional_backlog_real_fault_orchestration_covers_pause_missing_recovery_and_delivery(self):
        value,state,delivered,launch = self.performance_orchestration()
        self.assertEqual(state['missing_reads'],2)
        self.assertEqual(value['unknown_hold_checks'],16)
        self.assertEqual(value['pause_hold_checks'],16)
        self.assertEqual(set(value['missing_samples']),{'buffer_observation','delay_observation'})
        self.assertIn('recorded_at',value['history_gap'])
        self.assertEqual(value['trigger_seconds']['cdc_backlog_high'],300)
        self.assertEqual(value['resumed_execution_id'],'bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb')
        self.assertEqual(launch.call_args_list,[unittest.mock.call(7,'resume',http_timeout=60)]*2)
        self.assertEqual(value['pretrigger_pause']['result'],'passed')
        self.assertEqual(value['baseline']['committed_offset'],'0')
        self.assertEqual(value['pretrigger_pause']['buffer_before_pause']['committed_offset'],'1')
        self.assertEqual(value['pretrigger_pause']['pause_hold_checks'],8)
        self.assertTrue(state['rebuilt'])
        self.assertEqual(value['pretrigger_pause']['evaluator_rebuild'],
                         {'old_pid':42,'replacement_pid':43,'executable_sha256':'a'*64})
        self.assertTrue(all(v['window']['state']=='paused' for v in value['pretrigger_pause']['after_rebuild'].values()))
        self.assertEqual(set(value['pretrigger_pause']['insufficient_last']),M.CDC_PERFORMANCE_CODES-{'cdc_capture_delayed'})
        self.assertEqual(delivered.call_count,2)
        self.assertEqual(value['result'],'passed')
        self.assertEqual(state['alert_pages'],['cdc_alert_open','cdc_alert_unknown','cdc_alert_resolved'])
        self.assertEqual(set(value['browser']),set(state['alert_pages']))
        self.assertEqual(value['backlog_threshold'],'256')
        self.assertGreaterEqual(len(value['backlog_recovery_samples']),5)

    def test_rebuilt_evaluator_waits_for_a_complete_window_after_a_mid_trigger_reset(self):
        value,state,delivered,_=self.performance_orchestration(reset_during_trigger=True)
        pre=value['pretrigger_pause']
        self.assertEqual(value['result'],'passed')
        self.assertEqual(pre['result'],'passed')
        for code in ('cdc_consumer_stalled','cdc_backlog_high'):
            self.assertNotEqual(pre['resumed_pending'][code]['window']['trigger_since'],
                                pre['insufficient_last'][code]['window']['trigger_since'])
        self.assertIn('window_restarted_at',state)
        self.assertEqual(delivered.call_count,2)

    def test_backlog_guards_refuse_short_window_wrong_threshold_changed_pause_and_half_boundary(self):
        for invalid in ('early','threshold','pause_changed','half','history_identity','history_pre_fault'):
            with self.subTest(invalid=invalid):
                value,*_ = self.performance_orchestration(invalid=invalid)
                self.assertEqual(value['result'],'failed')

    def test_pretrigger_guards_reject_events_retained_pending_old_windows_and_premature_delivery(self):
        for invalid in ('preexisting_lifecycle','pause_retains_pending','resume_old_window','premature_lifecycle','boundary_missing'):
            with self.subTest(invalid=invalid):
                value,*_ = self.performance_orchestration(invalid=invalid)
                self.assertEqual(value['result'],'failed')

    def test_evaluator_reconstruction_rejects_bad_identity_lifecycle_and_task_changes(self):
        for invalid in ('rebuild_same_process','rebuild_private_proof','rebuild_retains_pending',
                        'rebuild_emits_lifecycle','rebuild_changes_execution','rebuild_sends_notification','rebuild_failed','rebuild_no_evaluation'):
            with self.subTest(invalid=invalid):
                value,_,delivered,launch = self.performance_orchestration(invalid=invalid)
                self.assertEqual(value['result'],'failed')
                self.assertEqual(value['pretrigger_pause']['result'],'failed')
                launch.assert_not_called()
                delivered.assert_not_called()

    def test_resume_control_failure_is_not_retried_and_restores_the_faults(self):
        value,_,delivered,launch=self.performance_orchestration(invalid='resume_control_failure')
        self.assertEqual(value['result'],'failed')
        self.assertEqual(value['cleanup'],'passed')
        launch.assert_called_once_with(7,'resume',http_timeout=60)
        delivered.assert_not_called()

    def test_failed_alert_page_cleans_native_faults_without_repeating_confirmation(self):
        value,state,delivered,launch=self.performance_orchestration(invalid='alert_page_failed')
        self.assertEqual(value['result'],'failed')
        self.assertEqual(value['cleanup'],'passed')
        self.assertEqual(state['alert_pages'],['cdc_alert_open'])
        self.assertEqual(delivered.call_count,1)
        self.assertEqual(launch.call_count,1)

    def test_performance_faults_reject_personal_environment_before_actions(self):
        with patch.dict(os.environ,{},clear=True), patch.object(M.subprocess,'run') as run, \
             self.assertRaises(Exception):
            M.verify_cdc_performance(None,7,1,10,{},9,None,None,None,{},lambda _:None,None,None,None)
        run.assert_not_called()

    def test_real_signed_performance_open_and_close_are_warning_receipts(self):
        import urllib.request
        for code in sorted(M.CDC_PERFORMANCE_CODES):
            receiver=M.CDCRiskReceiver(7)
            try:
                for index,kind in enumerate(('opened','resolved')):
                    body=self.payload(receiver,kind)
                    body['delivery_id']=str(M.uuid.uuid4());body['event']['event_id']=str(M.uuid.uuid4())
                    body['event']['to_severity']='warning'
                    body['incident'].update(signal_code=code,severity='warning')
                    raw,headers=self.signed(receiver,body)
                    with urllib.request.urlopen(urllib.request.Request(receiver.url,data=raw,headers=headers),timeout=5) as response:
                        self.assertEqual(response.status,202)
                self.assertEqual({v['event_type'] for v in receiver.snapshot()},{'opened','resolved'})
                self.assertEqual({v['signal_code'] for v in receiver.snapshot()},{code})
            finally:
                receiver.close()

    def payload(self, receiver, kind='opened'):
        return {'schema_version': 'monitor.alert.webhook/v1', 'delivery_id': UUID,
                'event': {'event_id': 'bbbbbbbb-2222-4222-8222-222222222222', 'type': kind,
                          'occurred_at': '2026-11-13T12:00:00Z', 'from_severity': '', 'to_severity': 'critical'},
                'incident': {'id': 3, 'module': 'transfer', 'task_type': 'sync', 'source_task_id': str(receiver.task_id),
                             'execution_id': UUID, 'signal_code': 'cdc_source_recovery_lost', 'severity': 'critical',
                             'status': 'open' if kind == 'opened' else 'resolved', 'opened_at': '2026-11-13T12:00:00Z',
                             'resolved_at': None}, 'console_url': 'http://127.0.0.1:5170/monitor/alerts'}

    def signed(self, receiver, body):
        raw = json.dumps(body).encode()
        timestamp = str(int(M.time.time()))
        signature = 'v1=' + M.hmac.new(receiver.secret.encode(), timestamp.encode() + b'.' + raw, M.hashlib.sha256).hexdigest()
        return raw, {'Content-Type': 'application/json', 'X-ADDP-Webhook-Timestamp': timestamp,
                     'X-ADDP-Webhook-ID': body['delivery_id'], 'X-ADDP-Webhook-Signature': signature}

    def test_real_signed_receiver_acknowledges_once_and_closes_listener(self):
        import urllib.request
        receiver = M.CDCRiskReceiver(7)
        try:
            raw, headers = self.signed(receiver, self.payload(receiver))
            for _ in range(2):
                with urllib.request.urlopen(urllib.request.Request(receiver.url, data=raw, headers=headers), timeout=5) as response:
                    self.assertEqual(response.status, 202)
            receipt, = receiver.snapshot()
            self.assertEqual(receipt, {'delivery_id': UUID, 'event_id': 'bbbbbbbb-2222-4222-8222-222222222222',
                'incident_id': 3, 'event_type': 'opened', 'signal_code': 'cdc_source_recovery_lost', 'http_status': 202})
            self.assertNotIn(receiver.secret, json.dumps(receipt))
        finally:
            receiver.close()
        self.assertEqual(receiver.server.socket.fileno(), -1)

    def test_capture_warning_uses_signed_warning_severity_and_retains_fixed_code(self):
        receiver=M.CDCRiskReceiver(7)
        try:
            body=self.payload(receiver)
            body['incident'].update(signal_code='cdc_capture_failed',severity='warning')
            body['event']['to_severity']='warning'
            receiver.accept(*self.signed(receiver,body))
            receipt,=receiver.snapshot()
            self.assertEqual(receipt['signal_code'],'cdc_capture_failed')
            body['event']['to_severity']='critical'
            with self.assertRaises(M.SuiteError):receiver.accept(*self.signed(receiver,body))
        finally:receiver.close()

    def test_signature_task_and_transition_cannot_be_forged(self):
        receiver = M.CDCRiskReceiver(7)
        try:
            for change in ['signature', 'timestamp', 'task', 'status', 'duplicate']:
                body = self.payload(receiver)
                if change == 'task': body['incident']['source_task_id'] = '8'
                if change == 'status': body['incident']['status'] = 'resolved'
                raw, headers = self.signed(receiver, body)
                if change == 'signature': headers['X-ADDP-Webhook-Signature'] = 'v1=' + '0'*64
                if change == 'timestamp': headers['X-ADDP-Webhook-Timestamp'] = '1000000000'
                if change == 'duplicate':
                    raw = raw.replace(b'"id": 3', b'"id": 3, "id": 4')
                    timestamp = headers['X-ADDP-Webhook-Timestamp']
                    headers['X-ADDP-Webhook-Signature'] = 'v1=' + M.hmac.new(receiver.secret.encode(), timestamp.encode()+b'.'+raw,M.hashlib.sha256).hexdigest()
                with self.subTest(change=change), self.assertRaises(M.SuiteError): receiver.accept(raw, headers)
            self.assertEqual(receiver.snapshot(), [])
        finally:
            receiver.close()

    def test_unrelated_tenant_signal_is_accepted_without_publishing_its_body(self):
        receiver = M.CDCRiskReceiver(7)
        try:
            body = self.payload(receiver)
            body['incident']['signal_code'] = 'checkpoint_stalled'
            receiver.accept(*self.signed(receiver, body))
            self.assertEqual(receiver.snapshot(), [])
        finally:
            receiver.close()

    def test_trim_uses_only_pinned_hosted_owner_and_positional_topic(self):
        with patch.object(M, 'cdc_risk_container', return_value='c'*64) as pin, \
             patch.dict(os.environ, {'INFRA_KAFKA_ADMIN_PASSWORD':'private'}), \
             patch.object(M.subprocess, 'run') as run:
            M.cdc_risk_trim({'topic':'__addp_cdc.2.7.1'}, 9)
            pin.assert_called_once_with('ADDP_ONLINE_DLQ_REDPANDA_ID','redpanda')
            command = run.call_args.args[0]
            self.assertEqual(command[-2:], ['__addp_cdc.2.7.1','9'])
            self.assertNotIn('private', str(command))
            self.assertIn('trim-prefix "$1"', command[-4])
        with patch.object(M, 'cdc_risk_container') as pin, self.assertRaises(M.SuiteError):
            M.cdc_risk_trim({'topic':'foreign'}, 0)
        pin.assert_not_called()

    def test_alert_inventory_rejects_duplicates_foreign_tenant_and_generation(self):
        from types import SimpleNamespace
        item = {'id':1,'tenant_id':2,'module':'transfer','task_type':'sync','source_task_id':'7',
                'signal_code':'cdc_source_recovery_lost','severity':'critical','status':'open',
                'details':{'generation':'1','reason':'slot_missing'}}
        client = unittest.mock.Mock()
        for rows in [[item,item], [{**item,'tenant_id':3}], [{**item,'details':{'generation':'2'}}]]:
            client.request.return_value = SimpleNamespace(payload={'data':rows,'total':len(rows)})
            with patch.dict(os.environ,{'ADDP_ONLINE_TEST_TENANT_ID':'2'}), self.assertRaises(M.SuiteError):
                M.cdc_risk_alerts(client,7,1)
        client.request.return_value = SimpleNamespace(payload={'data':[item],'total':1})
        with patch.dict(os.environ,{'ADDP_ONLINE_TEST_TENANT_ID':'2'}):
            self.assertEqual(M.cdc_risk_alerts(client,7,1),{'cdc_source_recovery_lost':item})




class CDCMetricHistoryTests(unittest.TestCase):
    def verify_history(self, mutate=None):
        def request(method, path, expected):
            q = M.urllib.parse.parse_qs(M.urllib.parse.urlparse(path).query)
            start = M.datetime.fromisoformat(q['start'][0])
            points = []
            for index in range(60):
                at = start + timedelta(minutes=index)
                point = {'timestamp': at.isoformat(), 'recorded_at': None, 'consumption_state': '',
                         'buffer_observation': None, 'postgresql_observation': None, 'delay_observation': None}
                if index < 2:
                    sample = (at + timedelta(seconds=5)).isoformat()
                    expires = (at + timedelta(seconds=35)).isoformat()
                    point.update(recorded_at=sample, consumption_state='paused' if index == 0 else 'running',
                        buffer_observation={'status':'available','sampled_at':sample,'expires_at':expires,
                            'initial_snapshot_completed':True,'earliest_offset':'0','latest_offset':'300' if index==0 else '0',
                            'committed_offset':'0','lag_offsets':'300' if index==0 else '0','recovery_state':'available'},
                        postgresql_observation={'status':'available','sampled_at':sample,'expires_at':expires,
                            'slot_active':True,'wal_status':'reserved','retained_wal_bytes':'100','unacknowledged_wal_bytes':'0',
                            'safe_wal_size_bytes':None,'wal_keep_unlimited':True,'risk_state':'reserved'},
                        delay_observation={'status':'available','sampled_at':sample,'expires_at':expires,
                            'connected':True,'delay_seconds':.1,'event_count':'100','last_event_age_seconds':0})
                points.append(point)
            value = {'task_id':7,'generation':1,'start':q['start'][0],'end':q['end'][0],
                     'step_seconds':60,'queried_at':q['end'][0],'points':points}
            if mutate:
                mutate(value)
            return SimpleNamespace(payload=value)
        return M.verify_cdc_metric_history(SimpleNamespace(request=request),7,1)

    def test_history_requires_real_safe_task_samples_and_backlog_recovery(self):
        value = self.verify_history()
        self.assertEqual(value['result'],'passed')
        self.assertEqual(value['recorded_samples'],2)

    def test_history_rejects_wrong_identity_private_fields_missing_recovery_and_fabricated_gaps(self):
        mutations = [lambda v:v.update(generation=2), lambda v:v.update(task_id=8),
            lambda v:v['points'][0]['buffer_observation'].update(topic='private'),
            lambda v:v['points'][1]['buffer_observation'].update(lag_offsets='300'),
            lambda v:v['points'][2].update(consumption_state='paused'),
            lambda v:v['points'][0].update(timestamp=v['end'])]
        for mutate in mutations:
            with self.subTest(mutate=mutate), self.assertRaises(M.SuiteError):
                self.verify_history(mutate)


if __name__ == '__main__':
    unittest.main()
