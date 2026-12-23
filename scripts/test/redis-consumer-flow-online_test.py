import copy
from contextlib import nullcontext
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch
from urllib.parse import parse_qs, urlsplit

spec = importlib.util.spec_from_file_location('redis_online_target', Path(__file__).with_name('redis-consumer-flow-online.py'))
MODULE = importlib.util.module_from_spec(spec)
spec.loader.exec_module(MODULE)


def preview(sample):
    native = {'facts': {'native_type': sample['native_type'], 'length': sample['length'],
                       'ttl_millis': 123456 if sample['sample'] == 'ttl' else -1}, 'entries': [], 'truncated': False}
    native.update({key: copy.deepcopy(sample[key]) for key in ('value', 'entries') if key in sample})
    return {'preview_type': 'key_value', 'data': {'mode': 'key_value', 'columns': [], 'rows': [], 'key_value': native}}


class FakeClient:
    def __init__(self):
        self.calls = []
        self.samples = MODULE.sample_contract()
        self.items = [{'id': 1, 'node_id': 10, 'item_type': 'keyspace', 'full_name': 'keyspace', 'fingerprint': 'fp-1',
                       'attributes': {'schema_version': 1, 'item': {'layout': 'single', 'data_type': 'key_value'}}}]
        self.context = {'principal': {'id': 8, 'type': 'user'}, 'context': {'type': 'tenant', 'tenant_id': '2'},
                        'authorization': {'role_assignments': [{'role_key': 'online.redis_consumer_flow'}]}}
        self.selectors = [{'id': 17, 'engine_type': 'redis', 'capabilities': {'storage': {'catalog': {'supported': True, 'real_time': True}}}}]

    def request(self, method, path, statuses, body=None):
        self.calls.append((method, path, statuses, body))
        url = urlsplit(path)
        if url.path.endswith('/auth/context'): payload = self.context
        elif url.path.endswith('/engine-catalog/engines'): payload = self.selectors
        elif url.path.endswith('/catalog/children'):
            if not body['path']['segments']:
                payload = {'nodes': [{'kind': 'server', 'path': {'version': 'catalog.path/v1', 'segments': [{'term': 'server', 'kind': 'server', 'name': ''}]}}]}
            else:
                payload = {'nodes': [{'name': 'keyspace', 'kind': 'keyspace', 'role': 'leaf', 'path': {'segments': [{'name': 'keyspace'}]}}]}
        elif url.path.endswith('/catalog/facts'):
            payload = {'keyspace': {'database': 0}}
        elif url.path.endswith('/scan/run/manual'): payload = {'execution_id': 'redis-scan'}
        elif url.path.endswith('/executions/redis-scan'): payload = {'status': 'success'}
        elif url.path.endswith('/items'): payload = self.items
        elif url.path.endswith('/manager/preview'):
            query = parse_qs(url.query)
            if query.get('page') == ['2'] or ('key_name' in query and query.get('key_prefix')):
                assert statuses == (400,)
                payload = {'error_code': 'invalid_preview_page'}
            else:
                if 'key_name' in query:
                    payload = preview(next(sample for sample in self.samples if sample['key'] == query['key_name'][0]))
                else:
                    prefix = query.get('key_prefix', [''])[0]
                    selected = [sample for sample in self.samples if ('addp:sample:' + sample['sample']).startswith(prefix)]
                    payload = {'preview_type': 'key_value', 'data': {'keyspace': {'database': 0, 'keys': [{'key': sample['key'], **preview(sample)['data']['key_value']} for sample in selected], 'complete': True, 'next_cursor': '0'}}}
        else: raise AssertionError(f'unexpected route {method} {url.path}')
        return SimpleNamespace(payload=copy.deepcopy(payload))


class RedisConsumerContractTest(unittest.TestCase):
    def test_exact_read_lifecycle_and_uncertain_post_cleanup(self):
        reg = MODULE.REGISTRATION
        target = reg.ExactRecordGrants.target(17, None, 'keyspace', 'keyspace', 'server')
        for name in ('', 'customer', 'keyspace/user'):
            with self.assertRaises(reg.MetadataGrantError):
                reg.ExactRecordGrants.target(17, None, name, 'keyspace', 'server')
        fingerprint = hashlib.sha256(b'17:keyspace').hexdigest()
        meta = dict(target=target, layout='single', data_type='key_value', composition_digest='a'*64)
        facts = dict(schema_version='meta.data_item_authorization_facts/v1', engine_id='17',
                     item_fingerprint=fingerprint, item_type='keyspace', full_name='keyspace', basis_state='complete',
                     boundary=dict(layout='single', metadata_target=meta), observed_at='now', boundary_hash='b'*64)
        for case in ('success', 'lost_receipt', 'metadata_only'):
            with self.subTest(case=case), tempfile.TemporaryDirectory() as directory:
                client = FakeClient()
                client.items[0]['fingerprint'] = fingerprint
                original = client.request
                state = Path(directory, 'redis-grants.json')
                denied = []
                reads = []
                active = []
                def consume(method, url, statuses, body=None):
                    if url.endswith('/meta-query'):
                        self.assertEqual(body['targets'], [target])
                        return SimpleNamespace(payload=dict(observed_at='now', targets=[dict(target=target, visible=bool(active))]))
                    if url.endswith('/current-source'):
                        self.assertEqual(body['targets'], [target])
                        self.assertEqual(statuses, (200,) if active else (403,))
                        reads.append(bool(active))
                        return SimpleNamespace(payload=dict(observed_at='now'))
                    if '/manager/preview?' in url:
                        self.assertEqual(statuses, (403,))
                        self.assertFalse(active)
                        denied.append(url)
                        return SimpleNamespace(payload=dict(error='denied'))
                    return original(method, url, statuses, body)

                def issue(method, url, statuses, body=None):
                    if url.endswith('/authorization-facts'):
                        self.assertIn(fingerprint, url)
                        if case == 'metadata_only':
                            return SimpleNamespace(payload=facts)
                        return SimpleNamespace(payload=dict(facts, keyspace_read=dict(item_fingerprint=fingerprint,
                                                   native_target=target, boundary_hash='c'*64)))
                    if url.endswith('/access_grants'):
                        self.assertEqual(body['expected_boundary_hash'], 'c'*64)
                        self.assertEqual(body['catalog_path'], target)
                        self.assertEqual(json.loads(state.read_text())['grants'][0]['confirmed'], False)
                        active.append(body['request_id'])
                        if case == 'lost_receipt':
                            raise MODULE.SuiteError('lost receipt')
                        return SimpleNamespace(payload=dict(body, engine_id='17', boundary_hash='c'*64,
                            approval_mode='independent', operator_principal_id='9', revocation=None, expires_at=None))
                    self.assertTrue(url.endswith('/' + active.pop() + '/revoke'))
                    return SimpleNamespace(payload={})

                client.request = consume
                with patch.dict(os.environ, ADDP_ONLINE_SECRET_DIR=directory, ADDP_ONLINE_ARTIFACT_DIR=directory,
                        GATEWAY_URL='http://localhost', ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN='fixture'), \
                        patch.object(reg, 'require_external_environment'), \
                        patch.object(reg, 'source_grant_participants', return_value=('9', '8')), \
                        patch.object(MODULE.SUPPORT, 'GatewayClient', return_value=SimpleNamespace(request=issue)), \
                        patch.object(MODULE.SUPPORT, 'wait_for_scan'):
                    if case == 'success':
                        MODULE.data_access(client, 2, 17, 30, cleanup=False)
                    else:
                        error = reg.MetadataGrantError if case == 'metadata_only' else MODULE.SuiteError
                        with self.assertRaises(error):
                            MODULE.data_access(client, 2, 17, 30, cleanup=False)
                    MODULE.data_access(client, 2, 17, 30, cleanup=True)
                    self.assertFalse(active)
                    self.assertEqual(reads, {'success': [False, True, False], 'lost_receipt': [False, False], 'metadata_only': []}[case])
                    self.assertEqual(len(set(denied)), 3 if case == 'success' else 0)
                    if case != 'metadata_only':
                        self.assertEqual(json.loads(state.read_text())['grants'], [])
                        self.assertTrue(json.loads(Path(directory, 'redis-cleanup.json').read_text())['content_read_denied'])

    def test_root_reuses_live_cursor_and_denies_old_and_new_keys_on_both_endings(self):
        for fault in ('', 'stale', 'wrong_value', 'no_cursor', 'leak', 'protection'):
            with self.subTest(fault=fault):
                client = FakeClient()
                original = client.request
                allowed, denied = [], []
                def request(method, url, statuses, body=None):
                    if statuses == (403,):
                        self.assertIn(url, allowed)
                        denied.append(url)
                        payload = {'error': 'denied'}
                        if fault == 'leak':
                            payload['data'] = 1
                        if fault == 'protection':
                            payload['error_code'] = 'security_protection_required'
                        return SimpleNamespace(payload=payload)
                    allowed.append(url)
                    result = original(method, url, statuses)
                    query = parse_qs(urlsplit(url).query)
                    if 'page_size' in query and fault != 'no_cursor':
                        dataset = result.payload['data']['keyspace']
                        if 'key_cursor' not in query:
                            dataset.update(complete=False, next_cursor='37', keys=dataset['keys'][:1])
                        else:
                            self.assertEqual(query['key_cursor'], ['37'])
                            dataset['keys'] = dataset['keys'][1:]
                    return result
                def seed(*args, **kwargs):
                    if fault != 'stale':
                        client.samples.append(dict(sample='future', key='k:YWRkcDpzYW1wbGU6ZnV0dXJl',
                            native_type='string', value=MODULE.bytes_value('other-root' if fault == 'wrong_value' else 'after-root'),
                            length=10))
                client.request = request
                grants = Mock(consumer=client)
                grants.target = MODULE.REGISTRATION.ExactRecordGrants.target
                with patch.object(MODULE.subprocess, 'run', side_effect=seed) as fixture, patch.object(
                        MODULE.REGISTRATION, 'sole_node_read', side_effect=[nullcontext({}), nullcontext({})]) as scope:
                    if fault:
                        with self.assertRaises(MODULE.SuiteError):
                            MODULE.verify_redis_root(grants, 17, 1)
                        continue
                    proof = MODULE.verify_redis_root(grants, 17, 1)
                    self.assertEqual([c.args[1] for c in grants.observe.call_args_list], [False, True, False, True, False])
                    self.assertEqual([c.kwargs['lifetime'] for c in scope.call_args_list], [None, 30])
                    for c in scope.call_args_list:
                        self.assertTrue(c.kwargs['recursive'])
                        self.assertEqual(c.args[1]['segments'], [dict(kind='server', term='server', name='')])
                    fixture.assert_called_once()
                    self.assertEqual(len(denied), 8)
                    self.assertEqual(denied[:4], denied[4:])
                    self.assertIn('key_cursor=37', denied[1])
                    self.assertEqual(proof['expiry']['verified_keys'], 10)

    def test_key_list_must_include_native_value_samples(self):
        client = FakeClient()
        original = client.request
        def missing_sample(method, path, statuses, body=None):
            response = original(method, path, statuses, body)
            dataset = response.payload.get('data', {}).get('keyspace') if urlsplit(path).path.endswith('/manager/preview') else None
            if dataset:
                for key in dataset['keys']:
                    key.pop('value', None)
                    key.pop('entries', None)
            return response
        client.request = missing_sample
        with self.assertRaises(MODULE.SuiteError): MODULE.run(client, 2, 17, 10)

    def test_prefix_filter_checks_literal_matching_and_cannot_accept_unfiltered_results(self):
        client = FakeClient()
        self.assertTrue(MODULE.run(client, 2, 17, 10)['prefix_filter'])
        browse_calls = [parse_qs(urlsplit(call[1]).query) for call in client.calls if '/manager/preview?' in call[1]]
        self.assertTrue(any(call.get('key_prefix') == ['addp:sample:*'] for call in browse_calls))
        original = client.request
        def ignoring_prefix(method, path, statuses, body=None):
            response = original(method, path, statuses, body)
            if parse_qs(urlsplit(path).query).get('key_prefix') == ['addp:sample:counter']:
                response.payload['data']['keyspace']['keys'] = [{'key': s['key']} for s in client.samples]
            return response
        client.request = ignoring_prefix
        with self.assertRaises(MODULE.SuiteError): MODULE.run(client, 2, 17, 10)

    def test_full_consumer_flow_checks_all_live_facts_and_previews_without_management_access(self):
        client = FakeClient()
        report = MODULE.run(client, 2, 17, 10)
        self.assertEqual(len(report['samples']), 9)
        self.assertEqual(report['scan_execution_id'], 'redis-scan')
        facts = [call for call in client.calls if call[1].endswith('/catalog/facts')]
        self.assertEqual(len(facts), 1)
        self.assertTrue(report['table_pagination_rejected'])
        self.assertFalse(any(path == '/api/v1/system/engines/17' for _, path, _, _ in client.calls))
        self.assertEqual([call[3]['force'] for call in client.calls if call[1].endswith('/scan/run/manual')], [True])

    def test_consumer_identity_and_live_catalog_fail_closed(self):
        for mutation in ('admin', 'tenant', 'machine', 'capability', 'credentials'):
            with self.subTest(mutation=mutation):
                client = FakeClient()
                if mutation == 'admin': client.context['authorization']['role_assignments'][0]['role_key'] = next(iter(MODULE.SUPPORT.FORBIDDEN_ADMIN_ROLES))
                if mutation == 'tenant': client.context['context']['tenant_id'] = '3'
                if mutation == 'machine': client.context['principal']['type'] = 'service'
                if mutation == 'capability': client.selectors[0]['capabilities']['storage']['catalog']['real_time'] = False
                if mutation == 'credentials': client.selectors[0]['connection_info'] = {}
                with self.assertRaises(MODULE.SuiteError): MODULE.run(client, 2, 17, 10)
        with self.assertRaises(MODULE.SuiteError): MODULE.run(FakeClient(), 1, 17, 10)

    def test_native_shapes_precision_binary_order_and_ttl_are_verified(self):
        for sample in MODULE.sample_contract(): MODULE.validate_preview(preview(sample), sample)
        samples = {sample['sample']: sample for sample in MODULE.sample_contract()}
        for name, mutate in [
            ('counter', lambda p: p['data']['key_value']['value'].update(value=9007199254740992)),
            ('binary', lambda p: p['data']['key_value']['value'].update(encoding='utf8')),
            ('ttl', lambda p: p['data']['key_value']['facts'].update(ttl_millis=-1)),
            ('list', lambda p: p['data']['key_value']['entries'].reverse()),
            ('set', lambda p: p['data']['key_value']['entries'].__setitem__(1, p['data']['key_value']['entries'][0])),
            ('zset', lambda p: p['data']['key_value']['entries'][0].update(score=1)),
            ('stream', lambda p: p['data']['key_value']['entries'][0].update(fields={'event': 'created'})),
            ('hash', lambda p: p['data'].update(mode='table')),
            ('string', lambda p: p['data']['key_value'].update(truncated=True))]:
            with self.subTest(name=name):
                payload = preview(samples[name]); mutate(payload)
                with self.assertRaises(MODULE.SuiteError): MODULE.validate_preview(payload, samples[name])
        for name in ('hash', 'set'):
            payload = preview(samples[name]); payload['data']['key_value']['entries'].reverse()
            MODULE.validate_preview(payload, samples[name])

    def test_meta_keyspace_identity_rejects_duplicates_values_or_native_type_persistence(self):
        client = FakeClient()
        for mutate in [lambda v: v.append(copy.deepcopy(v[0])),
                       lambda v: v[0]['attributes']['item'].update(data_type='unknown'),
                       lambda v: v[0]['attributes'].update(native_type='string'),
                       lambda v: v[0].update(fingerprint=''), lambda v: v.pop()]:
            items = copy.deepcopy(client.items); mutate(items)
            with self.assertRaises(MODULE.SuiteError): MODULE.validate_items(items, client.samples)

    def test_binary_key_locator_round_trip_is_one_canonical_component(self):
        sample = MODULE.sample_contract()[-1]
        self.assertEqual(sample['value'], {'encoding': 'base64', 'value': 'AP9BRERQ', 'byte_length': 6})
        target = MODULE.locator(17, {'id': 1, 'full_name': 'keyspace'})
        self.assertEqual(parse_qs(urlsplit(target).query), {'type': ['keyspace'], 'item_id': ['1']})
        self.assertNotIn('=', sample['key'])
        self.assertIn('/path/keyspace', target)

    def test_browser_success_requires_matching_evidence_and_cannot_reuse_stale_report(self):
        report = MODULE.run(FakeClient(), 2, 17, 10)
        with tempfile.TemporaryDirectory() as temporary, patch.dict(os.environ, ADDP_ONLINE_ARTIFACT_DIR=temporary, ADDP_ONLINE_TEST_RUN_ID='r1'):
            target = Path(temporary, 'redis-console.json')
            target.write_text('{}')
            with patch.object(MODULE.subprocess, 'run', return_value=SimpleNamespace(returncode=0)):
                with self.assertRaises(MODULE.SuiteError): MODULE.run_browser(report)
            self.assertFalse(target.exists())
            def browser(*args, **kwargs):
                evidence = {'run_id': 'r1', 'engine_id': 17, 'tenant_id': 2, 'principal_id': '8',
                            'samples': [s['sample'] for s in report['samples']], 'meta_ui_scan': True, 'prefix_filter': True}
                Path(kwargs['env']['ADDP_ONLINE_REDIS_BROWSER_REPORT']).write_text(json.dumps(evidence))
                return SimpleNamespace(returncode=0)
            with patch.object(MODULE.subprocess, 'run', side_effect=browser):
                self.assertTrue(MODULE.run_browser(report)['meta_ui_scan'])


if __name__ == '__main__': unittest.main()
