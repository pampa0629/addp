import hashlib
import importlib.util
from pathlib import Path
import unittest
import json
import os
import tempfile
from unittest.mock import patch
from copy import deepcopy
import io
from types import SimpleNamespace

path = Path(__file__).with_name('elasticsearch-consumer-flow-online.py')
spec = importlib.util.spec_from_file_location('elasticsearch_online_test_target', path)
MODULE = importlib.util.module_from_spec(spec)
spec.loader.exec_module(MODULE)


class ElasticsearchConsumerContractTest(unittest.TestCase):
    def test_lost_second_receipt_revokes_both_indices_before_teardown(self):
        reg = MODULE.REGISTRATION
        targets = {}
        live = set()

        def issuer(method, path, statuses, body=None):
            if method == 'GET':
                name = MODULE.INDICES[len(targets)]
                target = reg.ExactRecordGrants.target(17, None, name, 'index', 'service')
                fingerprint = hashlib.sha256(f'17:{name}'.encode()).hexdigest()
                self.assertTrue(path.endswith(f'/{fingerprint}/authorization-facts'))
                metadata = dict(target=target, layout='single', data_type='table', format='', composition_digest='b'*64)
                return SimpleNamespace(payload=dict(schema_version='meta.data_item_authorization_facts/v1',
                    item_fingerprint=fingerprint, engine_id='17', item_type='index', full_name=name,
                    basis_state='complete', observed_at='2026-12-15T00:00:00Z', boundary_hash='a'*64,
                    boundary=dict(layout='single', metadata_target=metadata),
                    index_read=dict(item_fingerprint=fingerprint, native_target=target, boundary_hash='d'*64)))
            if path.endswith('/revoke'):
                live.remove(targets[path.split('/')[-2]])
                return SimpleNamespace(payload={})
            self.assertEqual(body['expected_boundary_hash'], 'd'*64)
            self.assertEqual(body['action'], 'read')
            targets[body['request_id']] = body['catalog_path']['segments'][1]['name']
            live.add(targets[body['request_id']])
            if len(targets) == 2:
                raise MODULE.SuiteError('lost receipt')
            return SimpleNamespace(payload=dict(body, engine_id='17', operator_principal_id='8',
                approval_mode='independent', boundary_hash='d'*64))

        def observe(method, path, statuses, body):
            target, = body['targets']
            allowed = target['segments'][1]['name'] in live
            if path.endswith('/meta-query'):
                return SimpleNamespace(payload=dict(observed_at='now', targets=[dict(target=target, visible=allowed)]))
            self.assertTrue(path.endswith('/current-source'))
            self.assertEqual(statuses, (200,) if allowed else (403,))
            return SimpleNamespace(payload=dict(observed_at='now'))

        client = SimpleNamespace(request=observe)
        with patch.object(reg, 'source_grant_participants', return_value=('8', '7')):
            pending = []
            grants = reg.ExactRecordGrants(SimpleNamespace(request=issuer), client, 2, action='read',
                                           on_change=lambda rows: pending.append(deepcopy(rows)))
            with self.assertRaisesRegex(MODULE.SuiteError, 'lost receipt'):
                for name in MODULE.INDICES:
                    grants.grant(17, None, name, 'index', namespace_term='service')
            self.assertEqual(live, set(MODULE.INDICES))
            self.assertEqual([row['confirmed'] for row in pending[-1]], [True, False])
            grants.pending = pending[-1]
            grants.cleanup()
            self.assertFalse(live)

    def test_dotted_index_locator_round_trip(self):
        self.assertEqual(MODULE.locator(91, {'id': 7, 'full_name': 'addp_orders.v1'}),
                         'addp://engine/91/path/addp_orders.v1?type=index&item_id=7')

    def test_precision_and_projection_must_be_verified(self):
        row = {'order_id': '9007199254740993', 'customer': {'name': 'customer-0'}}
        MODULE.validate_rows([row], 1, projected=True)
        for bad in [dict(row, order_id=9007199254740992), dict(row, private='leak'),
                    dict(row, order_id='9007199254740994'), dict(row, customer={'name': 'wrong'})]:
            with self.assertRaises(MODULE.SuiteError):
                MODULE.validate_rows([bad], 1, projected=True)

    def test_full_fixture_detects_duplicate_records_and_incorrect_sorting(self):
        rows = [{'order_id': str(9007199254740993 + number),
                 'customer': {'name': 'customer-' + str(number)}} for number in range(25)]
        MODULE.validate_rows(rows, 25, projected=True, ordered=True)
        MODULE.validate_rows(list(reversed(rows)), 25, projected=True)
        for invalid in [rows[:-1] + [rows[0]], list(reversed(rows))]:
            with self.assertRaises(MODULE.SuiteError):
                MODULE.validate_rows(invalid, 25, projected=True, ordered=True)

    def test_nested_array_must_retain_fixture_contents(self):
        row = {'order_id': '9007199254740993', 'customer': {'name': 'customer-0'},
               'items': [{'sku': 'SKU-001', 'quantity': 1}]}
        MODULE.validate_rows([row], 1)
        for items in [[], {'sku': 'SKU-001', 'quantity': 1}, [{'sku': 'SKU-001', 'quantity': 2}]]:
            with self.assertRaises(MODULE.SuiteError):
                MODULE.validate_rows([dict(row, items=items)], 1)


class ElasticsearchRootGrantTest(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.enterContext(patch.dict(os.environ, {
            'ADDP_ONLINE_SECRET_DIR': str(self.root), 'ADDP_ONLINE_ARTIFACT_DIR': str(self.root),
            'ADDP_ONLINE_TEST_RUN_ID': 'run', 'GATEWAY_URL': 'http://localhost',
            'ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN': 'issuer'}))
        self.enterContext(patch.object(MODULE.REGISTRATION, 'require_external_environment'))
        self.enterContext(patch.object(MODULE.REGISTRATION, 'source_grant_participants', return_value=('8', '7')))
        self.enterContext(patch.object(MODULE, 'verify_consumer', return_value=('7', 18)))
        self.enterContext(patch.object(MODULE.SUPPORT, 'GatewayClient', return_value=SimpleNamespace(request=self.issue)))
        self.enterContext(patch.object(MODULE.SUPPORT, 'wait_for_scan', return_value='scan'))
        self.enterContext(patch.object(MODULE.time, 'sleep', side_effect=self.expire))
        self.enterContext(patch.object(MODULE.SUPPORT, 'preview_rows', side_effect=self.rows))
        self.client = SimpleNamespace(request=self.consume)
        self.items = [dict(full_name=name, item_type='index', id=i+1, node_id=9, fingerprint='f'*64)
                      for i, name in enumerate((*MODULE.INDICES, MODULE.FUTURE))]
        self.native = dict(indices=[dict(name=MODULE.FUTURE, attributes=['open']),
                                    dict(name='addp_hidden.v1', attributes=['hidden', 'open']),
                                    dict(name='.security-7', attributes=['system', 'hidden', 'open'])],
                           aliases=[dict(name='addp_alias.v1', indices=[MODULE.INDICES[0]])])
        self.history, self.live, self.expired, self.queries = [], [], False, []
        self.lost = None
        self.bad_error = False

    def issue(self, method, path, statuses, body=None):
        if method == 'GET':
            rows = self.history if path.endswith('/history') else self.live
            return SimpleNamespace(payload=dict(total=len(rows), data=rows))
        if path.endswith('/revoke'):
            command = path.split('/')[-2]
            self.assertEqual(command, self.history[-1]['request_id'])
            if self.expired:
                self.assertIn(409, statuses)
                self.assertEqual(len(self.queries), 12, 'all expiry probes must precede cleanup')
                return SimpleNamespace(status=409, payload=dict(error_code='engine_access_grant_expired'))
            self.assertIn(200, statuses)
            self.live.clear()
            self.history[-1]['revocation'] = dict(request_id=command)
            return SimpleNamespace(status=200, payload=dict(request_id=command, revoked_request_ids=[command]))
        self.assertFalse(self.live)
        self.assertEqual(len(body['catalog_path']['segments']), 1)
        self.assertEqual(body['catalog_path']['segments'][0], dict(term='service', kind='service', name=''))
        self.assertIs(body['node_recursive'], True)
        self.assertNotIn('item_fingerprint', body)
        self.assertEqual(body['expiry_mode'], 'at_time' if self.history else 'until_revoked')
        self.assertEqual(body['recipient_id'], '7')
        self.assertEqual(body['action'], 'read')
        row = dict(body, operator_principal_id='8', engine_id='17', approval_mode='independent', granted_at='now')
        self.history.append(row)
        self.live.append(dict(row, grant_count=1))
        if self.lost == len(self.history):
            raise MODULE.SuiteError('lost receipt')
        return SimpleNamespace(payload=row)

    def expire(self, seconds):
        self.assertTrue(0 < seconds <= 61)
        self.assertEqual(len(self.queries), 9)
        self.expired = True
        self.live.clear()

    def rows(self, client, target):
        self.assertIs(client, self.client)
        self.assertTrue(self.live)
        if MODULE.FUTURE in target:
            return [], [dict(marker='after-root-grant')]
        return [], [dict(order_id=str(9007199254740993+i), customer=dict(name=f'customer-{i}'),
                         items=[dict(sku='SKU-001', quantity=i+1)]) for i in range(25 if MODULE.INDICES[0] in target else 0)]

    def consume(self, method, path, statuses, body=None):
        if path.endswith('/catalog/children'):
            return SimpleNamespace(payload=dict(nodes=[dict(name=row['full_name']) for row in self.items]))
        if path.endswith('/items'):
            return SimpleNamespace(payload=self.items)
        if path.endswith('/meta-query'):
            return SimpleNamespace(payload=dict(observed_at='2099-01-01T00:00:00Z',
                                                 targets=[dict(target=body['targets'][0], visible=bool(self.live))]))
        if path.endswith('/current-source'):
            if body['targets'][0]['segments'][-1]['name'] not in (*MODULE.INDICES, MODULE.FUTURE):
                self.assertEqual(statuses, (409,))
                return SimpleNamespace(status=409, payload=dict(error_code='authorization_boundary_changed'))
            self.assertEqual(statuses, (200,) if self.live else (403,))
            return SimpleNamespace(payload=dict(observed_at='now'))
        if '/manager/preview?' in path:
            self.assertFalse(self.live)
            self.assertEqual(statuses, (404,))
            return SimpleNamespace(status=404, payload=dict(error='hidden'))
        if path.endswith('/query-preflight'):
            return SimpleNamespace(payload=dict(allowed=True, effect='read', requires_confirmation=False, diagnostics=[]))
        if path.endswith('/executions'):
            self.queries.append(body['content'])
            return SimpleNamespace(payload=dict(execution_id=str(len(self.queries))))
        self.assertTrue(path.endswith('/executions/' + str(len(self.queries))))
        if self.live:
            _, rows = self.rows(self.client, self.queries[-1]['target_locator'])
            return SimpleNamespace(payload=dict(status='success', metadata=dict(result=dict(summary=dict(preview_rows=rows)))))
        return SimpleNamespace(payload=dict(status='failed', error_details=dict(
            code='timeout' if self.bad_error else 'develop.query.source_read_denied',
            diagnostic=dict(stage='authorization', reason='permission_denied'))))

    def flow(self):
        try:
            MODULE.data_access(self.client, 2, 17, 900, prepare=True)
            (self.root / 'es-resolved.json').write_text(json.dumps(self.native))
            (self.root / 'elasticsearch-consumer-flow.json').write_text(json.dumps(dict(
                index_locator=MODULE.locator(17, self.items[0]), empty_index_locator=MODULE.locator(17, self.items[1]),
                principal_id='7', read_grants=[self.history[0]['request_id']])))
            MODULE.data_access(self.client, 2, 17, 900, verify=True)
        finally:
            MODULE.data_access(self.client, 2, 17, 900, cleanup=True)

    def test_only_one_root_replays_same_queries_after_revoke_and_expiry(self):
        self.flow()
        self.assertEqual(len(self.history), 2)
        self.assertEqual(self.queries, self.queries[:3]*4)
        self.assertEqual(len(self.queries), 12)
        self.assertFalse(self.live)
        result = json.loads((self.root / 'elasticsearch-node-read.json').read_text())
        self.assertEqual(set(result['excluded']), {'hidden', 'system', 'alias'})
        self.assertEqual(result['result'], 'passed')
        cleanup = json.loads((self.root / 'elasticsearch-cleanup.json').read_text())
        self.assertEqual((cleanup['revoked'], cleanup['expired'], cleanup['current_count']), (1, 1, 0))

    def test_lost_receipts_use_the_original_command_for_cleanup(self):
        for self.lost in (1, 2):
            with self.subTest(position=self.lost):
                self.history.clear()
                with self.assertRaisesRegex(MODULE.SuiteError, 'lost receipt'):
                    self.flow()
                self.assertFalse(self.live)
                self.assertTrue(all(row['revocation'] for row in self.history))
                (self.root / 'elasticsearch-grants.json').unlink()

    def test_unrelated_failure_cannot_satisfy_denial(self):
        self.bad_error = True
        with self.assertRaisesRegex(MODULE.SuiteError, 'source authorization denial'):
            self.flow()
        self.assertEqual(len(self.history), 1)
        self.assertFalse(self.live)

    def test_missing_physical_proof_or_leaked_alias_fails(self):
        for invalid in ('hidden', 'system', 'alias', 'visible'):
            with self.subTest(invalid=invalid), self.assertRaises(MODULE.SuiteError):
                physical = deepcopy(self.native)
                if invalid == 'visible':
                    self.items.append(dict(full_name='addp_alias.v1'))
                elif invalid == 'alias':
                    physical['aliases'].clear()
                else:
                    physical['indices'] = [row for row in physical['indices'] if invalid not in row['attributes']]
                MODULE.excluded_indices(self.client, 17, physical)


class ElasticsearchPreflightTest(unittest.TestCase):
    def test_query_execution_requires_allowed_read_only_preflight(self):
        for allowed in (True, False):
            with self.subTest(allowed=allowed):
                calls = []
                def request(method, path, statuses, body=None):
                    calls.append(path)
                    if len(calls) == 1:
                        self.assertEqual(path, '/api/v1/develop/query-preflight')
                        self.assertEqual(body['query_type'], 'es_dsl')
                        self.assertEqual(body['target_locator'], 'target')
                        return SimpleNamespace(payload={'allowed': allowed, 'effect': 'read',
                            'requires_confirmation': False, 'diagnostics': []})
                    self.assertTrue(allowed, 'denied preflight must not create an execution')
                    if method == 'POST': return SimpleNamespace(payload={'execution_id': 'es-execution'})
                    return SimpleNamespace(payload={'status': 'success', 'metadata': {'result': {'summary': {'preview_rows': []}}}})
                client = SimpleNamespace(request=request)
                if allowed:
                    self.assertEqual(MODULE.execute_query(client, 7, 'target', {'query': {'match_all': {}}}, MODULE.time.monotonic() + 10), ('es-execution', []))
                    self.assertEqual(calls, ['/api/v1/develop/query-preflight', '/api/v1/develop/executions', '/api/v1/develop/executions/es-execution'])
                else:
                    with self.assertRaises(MODULE.SuiteError):
                        MODULE.execute_query(client, 7, 'target', {'query': {'match_all': {}}}, MODULE.time.monotonic() + 10)
                    self.assertEqual(calls, ['/api/v1/develop/query-preflight'])


class ElasticsearchSparkWorkflowTest(unittest.TestCase):
    def fixture(self):
        final = {'type': 'spark_dataframe', 'preview_rows': [{'rows': 25, 'amount_sum': 562.5,
                 'minimum_order_id': '9007199254740993'}]}
        nodes = {'orders': {'type': 'spark_dataframe', 'schema': [
                    {'name': 'order_id', 'type': 'bigint'}, {'name': 'tags', 'type': 'array<string>'},
                    {'name': 'items', 'type': 'array<struct<quantity:int,sku:string>>'}],
                  'preview_rows': [{'order_id': '9007199254740993', 'tags': ['sample', 'business'],
                    'customer': {'name': 'customer-0'}, 'items': [{'quantity': 1, 'sku': 'SKU-001'}]}]},
                 'empty': {'type': 'spark_dataframe', 'preview_rows': []},
                 'empty_total': {'type': 'spark_dataframe', 'preview_rows': [{'rows': 0}]}, 'summary': final}
        execution = {'status': 'success', 'metadata': {'result': {'runtime_execution_id': 'runtime-execution', 'final_result': final}}}
        return execution, nodes

    def test_workflow_uses_index_locators_and_explicit_arrays_without_connections(self):
        definition = MODULE.workflow('orders-locator', 'empty-locator')
        self.assertEqual(len(definition['tasks']), 4)
        for node in definition['tasks'][:2]:
            self.assertEqual(set(node['params']), {'source_type', 'locator', 'array_fields'})
            self.assertEqual(node['params']['source_type'], 'index')
            self.assertEqual(node['params']['array_fields'], ['tags'])
        self.assertEqual(definition['tasks'][-1]['depends_on'], ['orders', 'empty_total'])

    def test_formal_result_has_only_final_summary_and_runtime_reference(self):
        execution, _ = self.fixture()
        MODULE.validate_workflow_result(execution)
        for mutate in (lambda x: x.update(status='failed'), lambda x: x.update(outputs=[{}]),
                       lambda x: x['metadata']['result']['final_result']['preview_rows'][0].update(minimum_order_id=9007199254740992),
                       lambda x: x['metadata']['result'].update(produced_targets=[{}])):
            bad = deepcopy(execution); mutate(bad)
            with self.assertRaises(MODULE.SuiteError): MODULE.validate_workflow_result(bad)

    def test_all_eight_runtime_requests_preserve_typed_nodes_and_precision(self):
        execution, nodes = self.fixture()
        final = MODULE.validate_workflow_result(execution)
        snapshot = {'execution_id': 'runtime-execution', 'status': 'success', 'progress': 100,
                    'result': final, 'task_order': list(nodes), 'all_results': nodes}
        def response(*args, **kwargs): return io.BytesIO(json.dumps(snapshot).encode())
        with patch.object(MODULE.SPARK.urllib.request, 'urlopen', side_effect=response) as call:
            evidence = MODULE.SPARK.runtime_status_evidence('http://runtime', 'runtime-execution', final, 4, MODULE.validate_workflow_nodes)
            self.assertEqual((evidence['queries'], call.call_count), (8, 8))
        for mutate in (lambda x: x['orders']['preview_rows'][0].update(order_id=9007199254740992),
                       lambda x: x['orders']['preview_rows'][0].update(tags='sample'),
                       lambda x: x['orders']['schema'][0].update(type='double'),
                       lambda x: x['empty_total'].update(preview_rows=[{'rows': 1}])):
            bad = deepcopy(nodes); mutate(bad)
            with self.assertRaises(MODULE.SuiteError): MODULE.validate_workflow_nodes(bad)

    def test_operator_envelope_and_formal_submission_use_distinct_cluster(self):
        execution, _ = self.fixture()
        calls = []
        def request(method, path, statuses, body=None):
            calls.append(path)
            if path.endswith('workflow-engines'):
                payload = [{'id': 8, 'engine_type': 'spark_workflow', 'connection_status': 'online'}]
            elif path.endswith('operators'):
                payload = {'operators': [{'id': 'load', 'public_parameters': [{'name': 'source_resource',
                            'ui_config': {'selectable_node_types': ['table', 'file', 'index']}}]}]}
            elif method == 'POST':
                self.assertEqual(body['execution_config'], {'engine_id': 8, 'engine_specific': {'spark_cluster_id': 9}})
                payload = {'execution_id': 'formal-execution'}
            else: payload = execution
            return SimpleNamespace(payload=payload)
        with patch.dict(os.environ, ADDP_ONLINE_SPARK_RUNTIME_URL='http://runtime'), patch.object(MODULE.SPARK, 'runtime_status_evidence', return_value={}), patch.object(MODULE.SPARK, 'application_snapshot', return_value={'completedapps': []}), patch.object(MODULE.SPARK, 'worker_evidence', return_value={}):
            report = MODULE.execute_workflow(SimpleNamespace(request=request), 'orders', 'empty', 9, MODULE.time.monotonic()+10)
        self.assertEqual(report['execution_id'], 'formal-execution')
        self.assertEqual(calls, ['/api/v1/develop/workflow-engines', '/api/v1/develop/workflow-engines/8/operators',
                               '/api/v1/develop/executions', '/api/v1/develop/executions/formal-execution'])


class ElasticsearchBrowserEvidenceTest(unittest.TestCase):
    def test_browser_requires_success_matching_identity_and_all_screenshots(self):
        report = {'engine_id': 7, 'tenant_id': 2, 'principal_id': '42', 'spark': {'execution_id': 'spark-execution'}}
        for failure in ('process', 'missing_report', 'identity', 'missing_screenshot', ''):
            with self.subTest(failure=failure), tempfile.TemporaryDirectory() as temporary:
                directory = Path(temporary)
                evidence = dict(engine_id=7, tenant_id=2, principal_id='42', run_id='es-run', manager_rows=25, develop_rows=25,
                                empty_index=True, meta_ui_scan=True, develop_ui_query=True,
                                spark_execution_id='spark-execution', spark_workflow_result=True)
                if failure == 'identity': evidence['principal_id'] = 'other'
                def browser(command, cwd, env):
                    self.assertIn('e2e/online/elasticsearch-consumer-flow.spec.js', command)
                    self.assertEqual(json.loads(env['ADDP_ONLINE_ELASTICSEARCH_EXPECTATIONS']), report)
                    if failure != 'missing_report':
                        Path(env['ADDP_ONLINE_ELASTICSEARCH_BROWSER_REPORT']).write_text(json.dumps(evidence))
                    for name in ('meta', 'orders', 'empty', 'query', 'workflow'):
                        if failure != 'missing_screenshot' or name != 'query':
                            (directory / f'elasticsearch-{name}-console.png').write_bytes(b'screenshot')
                    return SimpleNamespace(returncode=1 if failure == 'process' else 0)
                with patch.dict(os.environ, ADDP_ONLINE_ARTIFACT_DIR=temporary, ADDP_ONLINE_TEST_RUN_ID='es-run'), patch.object(MODULE.subprocess, 'run', side_effect=browser):
                    if failure:
                        with self.assertRaises(MODULE.SuiteError): MODULE.run_browser(report)
                    else:
                        self.assertEqual(MODULE.run_browser(report), evidence)

if __name__ == '__main__':
    unittest.main()
