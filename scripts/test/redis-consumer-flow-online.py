#!/usr/bin/env python3
"""Authenticated Redis keyspace dataset, cursor browsing and native Console preview."""
from __future__ import annotations
import base64
from importlib import import_module
import importlib.util
import tempfile
import uuid
import json
import os
from pathlib import Path
import subprocess
import sys
import time
import urllib.parse

if not __package__:
    sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
from scripts.test import online_browser

path = Path(__file__).with_name('security-transfer-protection-online.py')
spec = importlib.util.spec_from_file_location('redis_online_support', path)
SUPPORT = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = SUPPORT
spec.loader.exec_module(SUPPORT)
SuiteError = SUPPORT.SuiteError
REGISTRATION = import_module('scripts.test.online-engine-registration')


def require(condition, message):
    if not condition:
        raise SuiteError(message)


def bytes_value(value):
    raw = value if isinstance(value, bytes) else value.encode('utf8')
    binary = b'\x00' in raw
    try:
        text = raw.decode('utf8')
    except UnicodeDecodeError:
        binary = True
    return {'encoding': 'base64' if binary else 'utf8',
            'value': base64.b64encode(raw).decode('ascii') if binary else text,
            'byte_length': len(raw)}


def sample_contract():
    scalar = {'string': 'ADDP Redis sample', 'counter': '9007199254740993',
              'ttl': 'expires', 'binary': b'\x00\xffADDP'}
    entries = {
        'hash': [{'field': bytes_value('name'), 'value': bytes_value('customer-0')},
                 {'field': bytes_value('order_id'), 'value': bytes_value('9007199254740993')}],
        'list': [{'index': n, 'value': bytes_value(v)} for n, v in enumerate(['one', 'two'])],
        'set': [{'value': bytes_value(v)} for v in ['north', 'south']],
        'zset': [{'value': bytes_value(v), 'score': str(n)} for n, v in enumerate(['first', 'second'], 1)],
        'stream': [{'id': '1-0', 'fields': [{'name': bytes_value('event'), 'value': bytes_value('created')}]}],
    }
    result = []
    for name in ['string', 'counter', 'hash', 'list', 'set', 'zset', 'stream', 'ttl', 'binary']:
        raw_key = ('addp:sample:' + name).encode() + (b'\x00\xff' if name == 'binary' else b'')
        sample = {'sample': name, 'key': 'k:' + base64.urlsafe_b64encode(raw_key).decode().rstrip('='),
                  'native_type': 'string' if name in scalar else name,
                  'length': 0 if name in scalar else len(entries[name])}
        if name in scalar:
            sample['value'] = bytes_value(scalar[name])
            sample['length'] = sample['value']['byte_length']
        else:
            sample['entries'] = entries[name]
        result.append(sample)
    return result


def validate_facts(facts, sample):
    require(isinstance(facts, dict), 'Redis live facts must be an object')
    require(facts.get('native_type') == sample['native_type'] and
            type(facts.get('length')) is int and facts['length'] == sample['length'],
            'Redis native type or length differs from the Business sample')
    ttl = facts.get('ttl_millis')
    require(type(ttl) is int and (0 < ttl <= 3600000 if sample['sample'] == 'ttl' else ttl == -1),
            'Redis TTL must preserve live milliseconds or persistent -1')


def validate_preview(payload, sample):
    preview = SUPPORT._object(payload, 'Manager preview')
    require(preview.get('preview_type') == 'key_value', 'Manager preview must use the native key renderer')
    data = SUPPORT._object(preview.get('data'), 'Manager native preview')
    require(data.get('mode') == 'key_value' and not data.get('columns') and not data.get('rows'),
            'Redis must use native key_value mode without synthetic table records')
    native = SUPPORT._object(data.get('key_value'), 'key value preview')
    return validate_native_sample(native, sample)


def validate_native_sample(native, sample):
    validate_facts(native.get('facts'), sample)
    require(native.get('truncated') is False, 'Small Business Redis sample was truncated')
    if 'value' in sample:
        require(native.get('value') == sample['value'] and native.get('entries') == [],
                'Redis scalar bytes or big integer text changed')
    else:
        require(native.get('value') is None, 'Redis collection unexpectedly returned a scalar')
        actual = SUPPORT._array(native.get('entries'), 'Redis native entries')
        expected = sample['entries']
        if sample['sample'] in {'hash', 'set'}:
            actual = sorted(actual, key=lambda entry: json.dumps(entry, sort_keys=True))
            expected = sorted(expected, key=lambda entry: json.dumps(entry, sort_keys=True))
        require(actual == expected, 'Redis entries lost values, order, score strings or stream field pairs')
    return native


def locator(engine_id, item):
    name = urllib.parse.quote(item['full_name'], safe=':')
    query = urllib.parse.urlencode({'type': 'keyspace', 'item_id': item['id']})
    return f'addp://engine/{engine_id}/path/{name}?{query}'


def validate_items(items, samples):
    require(isinstance(items, list) and len(items) == 1, 'Meta must retain exactly one Redis keyspace DataItem')
    item = items[0]
    SUPPORT.positive_int(item.get('id'), 'keyspace DataItem ID')
    SUPPORT.positive_int(item.get('node_id'), 'keyspace node ID')
    require(item.get('full_name') == 'keyspace' and item.get('item_type') == 'keyspace' and bool(item.get('fingerprint')), 'Meta keyspace identity is missing')
    require(item.get('attributes') == {'item': {'layout': 'single', 'data_type': 'key_value'}, 'schema_version': 1}, 'Meta must not persist key contents, counts or TTL')
    return {'keyspace': item}


def browse_keys(client, target, prefix='', *, pages=None):
    seen = {}
    cursor = ''
    for _ in range(1000):
        query = dict(locator=target, key_cursor=cursor, key_prefix=prefix)
        if pages is not None:
            query['page_size'] = 1
        url = '/api/v1/manager/preview?' + urllib.parse.urlencode(query)
        payload = client.request('GET', url, (200,)).payload
        if pages is not None:
            pages.append(url)
        dataset = SUPPORT._object(payload.get('data', {}).get('keyspace'), 'keyspace contents')
        require(dataset.get('database') == 0 and type(dataset.get('complete')) is bool and isinstance(dataset.get('next_cursor'), str), 'Invalid keyspace cursor response')
        for key in SUPPORT._array(dataset.get('keys'), 'keyspace keys'):
            seen[key['key']] = key
        if dataset['complete']:
            return seen
        cursor = dataset['next_cursor']
        require(cursor.isdecimal() and int(cursor) > 0, 'Incomplete Redis page lost its cursor')
    raise SuiteError('Keyspace cursor did not complete within budget')


def run(client, tenant_id, engine_id, timeout):
    require(tenant_id > 1, 'Redis Online requires a nondefault tenant')
    context = SUPPORT._object(client.request('GET', '/api/v1/system/auth/context', (200,)).payload, 'identity')
    principal = SUPPORT._object(context.get('principal'), 'principal')
    tenant = SUPPORT._object(context.get('context'), 'tenant context')
    roles = SUPPORT._array(context.get('authorization', {}).get('role_assignments'), 'roles')
    require(principal.get('type') == 'user' and tenant.get('type') == 'tenant' and str(tenant.get('tenant_id')) == str(tenant_id),
            'Redis Online consumer identity mismatch')
    require(roles and not any(role.get('role_key') in SUPPORT.FORBIDDEN_ADMIN_ROLES for role in roles),
            'Redis Online must use a regular consumer user')
    selectors = SUPPORT._array(client.request('GET', '/api/v1/system/engine-catalog/engines', (200,)).payload, 'catalog selectors')
    selected = [entry for entry in selectors if entry.get('id') == engine_id]
    require(len(selected) == 1 and selected[0].get('engine_type') == 'redis', 'Registered Redis is missing from live catalog selectors')
    require('connection_info' not in selected[0], 'Catalog selector exposed engine credentials')
    catalog = selected[0].get('capabilities', {}).get('storage', {}).get('catalog', {})
    require(catalog.get('supported') is True and catalog.get('real_time') is True, 'Redis must advertise live catalog support')
    samples = sample_contract()
    root = SUPPORT._object(client.request('POST', f'/api/v1/system/engines/{engine_id}/catalog/children', (200,),
        {'path': {'version': 'catalog.path/v1', 'segments': []}}).payload, 'root catalog').get('nodes')
    require(isinstance(root, list) and len(root) == 1 and root[0].get('kind') == 'server', 'Redis must expose one structural server root')
    leaves = SUPPORT._object(client.request('POST', f'/api/v1/system/engines/{engine_id}/catalog/children', (200,),
        {'path': root[0]['path']}).payload, 'key catalog').get('nodes')
    require(isinstance(leaves, list) and len(leaves) == 1 and leaves[0].get('name') == 'keyspace' and leaves[0].get('kind') == 'keyspace' and leaves[0].get('role') == 'leaf', 'Live catalog must expose one keyspace dataset')
    facts = client.request('POST', f'/api/v1/system/engines/{engine_id}/catalog/facts', (200,), {'path': leaves[0]['path']}).payload
    require(SUPPORT._object(facts, 'live facts').get('keyspace') == {'database': 0}, 'Keyspace database fact is missing')
    scan = SUPPORT.wait_for_scan(client, engine_id, time.monotonic() + timeout)
    items = validate_items(client.request('GET', f'/api/v1/meta/engines/{engine_id}/items', (200,)).payload, samples)
    target = locator(engine_id, items['keyspace'])
    seen = browse_keys(client, target)
    require(set(seen) == {sample['key'] for sample in samples}, 'Keyspace browse lost sample keys')
    for sample in samples:
        validate_native_sample(seen[sample['key']], sample)
        item = items['keyspace']
        target = locator(engine_id, item)
        validate_preview(client.request('GET', '/api/v1/manager/preview?' + urllib.parse.urlencode({'locator': target, 'key_name': sample['key']}), (200,)).payload, sample)
        sample.update(item_id=item['id'], locator=target)
    # Native previews are bounded samples, not a repeatable table pagination contract.
    client.request('GET', '/api/v1/manager/preview?' + urllib.parse.urlencode({'locator': samples[0]['locator'], 'page': 2}), (400,))
    for prefix in ('addp:sample:counter', 'addp:sample:binary', 'addp:sample:*', ' addp:sample:'):
        expected = {key for key in seen if base64.urlsafe_b64decode(
            key[2:] + '=' * (-len(key[2:]) % 4)).startswith(prefix.encode('utf8'))}
        require(set(browse_keys(client, target, prefix)) == expected, 'Literal key prefix lost keys or interpreted wildcards/whitespace')
    client.request('GET', '/api/v1/manager/preview?' + urllib.parse.urlencode(
        {'locator': target, 'key_name': samples[0]['key'], 'key_prefix': 'addp:'}), (400,))
    return {'engine_id': engine_id, 'tenant_id': tenant_id, 'principal_id': principal['id'],
            'scan_execution_id': scan, 'samples': samples, 'table_pagination_rejected': True, 'prefix_filter': True}


def run_browser(report):
    artifacts = Path(SUPPORT.required_environment('ADDP_ONLINE_ARTIFACT_DIR')).resolve()
    report_file = artifacts / 'redis-console.json'
    report_file.unlink(missing_ok=True)
    environment = dict(online_browser.browser_env(os.environ, *online_browser.USER_API), ADDP_ONLINE_REDIS_EXPECTATIONS=json.dumps(report), ADDP_ONLINE_REDIS_BROWSER_REPORT=str(report_file))
    result = subprocess.run(['npm', 'exec', '--', 'playwright', 'test', 'e2e/online/redis-consumer-flow.spec.js',
                             '--config=playwright.online.config.js'], cwd=Path(__file__).resolve().parents[2] / 'console/frontend', env=environment)
    require(result.returncode == 0 and report_file.is_file(), 'Real Console Redis browser acceptance failed or omitted evidence')
    evidence = json.loads(report_file.read_text())
    require(evidence == {'run_id': SUPPORT.required_environment('ADDP_ONLINE_TEST_RUN_ID'),
                        'engine_id': report['engine_id'], 'tenant_id': report['tenant_id'], 'principal_id': str(report['principal_id']),
                        'samples': [sample['sample'] for sample in report['samples']], 'meta_ui_scan': True, 'prefix_filter': True},
            'Console browser evidence does not match the API identity and samples')
    return evidence


def verify_redis_root(grants, engine, item_id):
    client = grants.consumer
    target = grants.target(engine, None, 'keyspace', 'keyspace', 'server')
    root = dict(target, segments=target['segments'][:1])
    resource = locator(engine, dict(full_name='keyspace', id=item_id))
    samples = sample_contract()
    value = bytes_value('after-root')
    future = dict(sample='future', key='k:' + base64.urlsafe_b64encode(b'addp:sample:future').decode().rstrip('='),
                  native_type='string', value=value, length=value['byte_length'])
    proof = dict(engine_id=engine, item_id=item_id)
    grants.observe(target, False)
    for stage, lifetime in [('withdrawal', None), ('expiry', 30)]:
        with REGISTRATION.sole_node_read(grants, root, recursive=True, lifetime=lifetime) as evidence:
            grants.observe(target, True)
            item = validate_items(client.request('GET', f'/api/v1/meta/engines/{engine}/items', (200,)).payload, samples)['keyspace']
            require(item['id'] == item_id, 'Redis root changed the scanned keyspace')
            if stage == 'withdrawal':
                require(set(browse_keys(client, resource)) == {s['key'] for s in samples}, 'Unexpected initial Redis keys')
                subprocess.run(['bash', 'business/scripts/online-redis-consumer-fixture.sh', 'seed-future'],
                               cwd=Path(__file__).resolve().parents[2], check=True, timeout=30)
            pages = []
            keys = browse_keys(client, resource, pages=pages)
            require(len(pages) > 1 and set(keys) == {s['key'] for s in samples + [future]},
                    'Expected Redis cursor continuation and new key')
            for sample in samples + [future]:
                validate_native_sample(keys[sample['key']], sample)
            urls = [pages[0], pages[1]]
            for sample in (samples[0], future):
                url = '/api/v1/manager/preview?' + urllib.parse.urlencode(dict(locator=resource, key_name=sample['key']))
                validate_preview(client.request('GET', url, (200,)).payload, sample)
                urls.append(url)
            evidence.update(verified_keys=len(keys), pages=len(pages), details=['string', 'future'])
        grants.observe(target, False)
        for url in urls:
            denied = client.request('GET', url, (403,)).payload
            require(REGISTRATION.manager_source_denied(denied), 'Redis Manager did not prove source denial')
        evidence.update(list_cursor_and_both_details_denied=True, metadata_hidden=True)
        proof[stage] = evidence
    return proof


def data_access(client, tenant, engine, timeout, *, cleanup, verify_root=False):
    REGISTRATION.require_external_environment(os.environ)
    env = SUPPORT.required_environment
    path = Path(env('ADDP_ONLINE_SECRET_DIR'), 'redis-grants.json')
    if cleanup and not verify_root and not path.exists():
        return  # No POST was attempted.
    issuer = SUPPORT.GatewayClient(env('GATEWAY_URL'), env('ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN'), min(timeout, 30))
    grants = REGISTRATION.ExactRecordGrants(issuer, client, tenant, action='read')
    identity = dict(tenant=tenant, engine=engine, operator=grants.operator, principal=grants.recipient)
    state = dict(identity)

    def save(rows):
        state['grants'] = rows
        with tempfile.NamedTemporaryFile(dir=path.parent, mode='w', delete=False) as stream:
            json.dump(state, stream)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(stream.name, path)

    grants.on_change = save
    if not cleanup:
        require(not path.exists(), 'Redis preparation must be new')
        SUPPORT.wait_for_scan(client, engine, time.monotonic() + timeout)
        receipt = grants.grant(engine, None, 'keyspace', 'keyspace', namespace_term='server')
        items = client.request('GET', f'/api/v1/meta/engines/{engine}/items', (200,)).payload
        item = validate_items(items, sample_contract())['keyspace']
        require(item['fingerprint'] == receipt['item_fingerprint'], 'Redis Grant and scanned item differ')
        state['item_id'] = item['id']
        grants.checkpoint()
        return

    state = json.loads(path.read_text())
    require(all(state.get(k) == v for k, v in identity.items()), 'Redis cleanup identity mismatch')
    if verify_root:
        require(cleanup and state['grants'] == [], 'Redis exact Grant must be withdrawn before root checks')
        proof = verify_redis_root(grants, engine, SUPPORT.positive_int(state['item_id'], 'Redis scanned item ID'))
        Path(env('ADDP_ONLINE_ARTIFACT_DIR'), 'redis-node-read.json').write_text(json.dumps(proof, indent=2))
        return
    rows = state['grants']
    require(isinstance(rows, list) and len(rows) == 1, 'Expected one Redis Grant')
    row = rows[0]
    target = grants.target(engine, None, 'keyspace', 'keyspace', 'server')
    require(row['engine'] == engine and row['target'] == target and row['action'] == 'read'
            and type(row['confirmed']) is bool and str(uuid.UUID(row['request_id'])) == row['request_id'],
            'Unexpected Redis cleanup target')
    grants.pending = rows
    evidence = grants.cleanup()
    evidence.update(identity, request_id=row['request_id'], confirmed=row['confirmed'], content_read_denied=True)
    if 'item_id' in state:
        item_id = SUPPORT.positive_int(state['item_id'], 'Redis cleanup DataItem ID')
        resource = locator(engine, dict(full_name='keyspace', id=item_id))
        for query in ({}, {'key_cursor': '2'}, {'key_name': sample_contract()[0]['key']}):
            url = '/api/v1/manager/preview?' + urllib.parse.urlencode(dict(query, locator=resource))
            denied = client.request('GET', url, (403,))
            require(REGISTRATION.manager_source_denied(denied.payload), 'Revoked Redis preview did not prove source denial')
        evidence.update(item_id=item_id, list_cursor_detail_denied=True)
    Path(env('ADDP_ONLINE_ARTIFACT_DIR'), 'redis-cleanup.json').write_text(json.dumps(evidence, indent=2))


def main():
    require(os.environ.get('ADDP_ONLINE_TEST') == '1' and os.environ.get('ADDP_ONLINE_HOSTED') == '1', 'Redis suite requires the Hosted Online entry')
    tenant = SUPPORT.positive_int(SUPPORT.required_environment('ADDP_ONLINE_TEST_TENANT_ID'), 'tenant')
    engine = SUPPORT.positive_int(SUPPORT.required_environment('ADDP_ONLINE_REDIS_ENGINE_ID'), 'engine')
    timeout = float(os.environ.get('ADDP_ONLINE_TEST_TIMEOUT_SECONDS', '900'))
    client = SUPPORT.GatewayClient(SUPPORT.required_environment('GATEWAY_URL'), SUPPORT.required_environment('ADDP_ONLINE_TEST_USER_ACCESS_TOKEN'), min(timeout, 30))
    if sys.argv[1:] in (['--prepare-data-access'], ['--cleanup-data-access'], ['--verify-root']):
        data_access(client, tenant, engine, timeout, cleanup=sys.argv[1] != '--prepare-data-access',
                    verify_root=sys.argv[1] == '--verify-root')
        return 0
    require(not sys.argv[1:] and not any(os.environ.get(key) for key in
            ('ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN', 'ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN')),
            'Redis consumer must run without issuer credentials')
    report = run(client, tenant, engine, timeout)
    report['browser'] = run_browser(report)
    Path(SUPPORT.required_environment('ADDP_ONLINE_ARTIFACT_DIR'), 'redis-consumer-flow.json').write_text(json.dumps(report, ensure_ascii=False, indent=2))
    print(json.dumps(report, ensure_ascii=False, sort_keys=True))
    return 0


if __name__ == '__main__':
    try:
        raise SystemExit(main())
    except (SuiteError, REGISTRATION.RegistrationError, OSError, ValueError, KeyError) as error:
        print(str(error), file=sys.stderr)
        raise SystemExit(1)
