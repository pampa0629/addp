#!/usr/bin/env python3
"""Verify an authenticated ES index through System, Meta, Manager and Develop."""
from __future__ import annotations
import argparse
from datetime import datetime, timedelta, timezone
import importlib.util
import tempfile
import uuid
import json
import os
from pathlib import Path
import sys
import subprocess
import time
import urllib.parse

if not __package__:
    sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
from scripts.test import online_browser

path = Path(__file__).with_name('security-transfer-protection-online.py')
spec = importlib.util.spec_from_file_location('elasticsearch_online_support', path)
SUPPORT = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = SUPPORT
spec.loader.exec_module(SUPPORT)
SuiteError = SUPPORT.SuiteError
spec = importlib.util.spec_from_file_location('es_spark_online_evidence', Path(__file__).with_name('spark-online-evidence.py'))
SPARK = importlib.util.module_from_spec(spec)
spec.loader.exec_module(SPARK)
spec = importlib.util.spec_from_file_location('es_online_registration', Path(__file__).with_name('online-engine-registration.py'))
REGISTRATION = importlib.util.module_from_spec(spec)
spec.loader.exec_module(REGISTRATION)

FUTURE = 'addp_future.v1'
INDICES = ('addp_orders.v1', 'addp_empty.v1')


def locator(engine_id, item):
    # A concrete index name, including its dots, is one catalog path component.
    name = urllib.parse.quote(item['full_name'], safe='')
    query = urllib.parse.urlencode({'type': 'index', 'item_id': item['id']})
    return f'addp://engine/{engine_id}/path/{name}?{query}'


def validate_rows(rows, expected_count, projected=False, ordered=False):
    if len(rows) != expected_count:
        raise SuiteError('Elasticsearch result count differs from the sample fixture')
    expected_ids = [str(9007199254740993 + number) for number in range(expected_count)]
    actual_ids = []
    for row in rows:
        number = row.get('order_id')
        if not isinstance(number, str) or number not in expected_ids:
            raise SuiteError('Elasticsearch long precision was lost')
        actual_ids.append(number)
        sample_number = int(number) - 9007199254740993
        if row.get('customer') != {'name': 'customer-' + str(sample_number)}:
            raise SuiteError('Elasticsearch object shape was lost')
        if projected and set(row) - {'order_id', 'customer'}:
            raise SuiteError('Elasticsearch source projection exposed extra fields')
        if not projected and row.get('items') != [{'sku': 'SKU-001', 'quantity': sample_number + 1}]:
            raise SuiteError('Elasticsearch nested array shape was lost')
    if len(set(actual_ids)) != expected_count:
        raise SuiteError('Elasticsearch result repeats or omits sample records')
    if ordered and actual_ids != expected_ids:
        raise SuiteError('Elasticsearch sorting differs from fixture')


def execute_query(client, engine_id, target, query, deadline, *, denied=False):
    content = {'query_type': 'es_dsl', 'query': json.dumps(query), 'target_locator': target, 'query_parameters': []}
    preflight = SUPPORT._object(client.request('POST', '/api/v1/develop/query-preflight', (200,),
        dict(content, engine_id=engine_id, parameters={})).payload, 'Develop query preflight')
    if preflight.get('allowed') is not True or preflight.get('effect') != 'read' or preflight.get('requires_confirmation') is not False:
        raise SuiteError('Develop Elasticsearch preflight must allow the read-only sample query')
    if any(diagnostic.get('severity') == 'error' for diagnostic in SUPPORT._array(preflight.get('diagnostics'), 'query diagnostics')):
        raise SuiteError('Develop Elasticsearch preflight returned query errors')
    started = SUPPORT._object(client.request('POST', '/api/v1/develop/executions', (200,), {
        'dev_type': 'query', 'trigger_type': 'manual',
        'content': content,
        'execution_config': {'engine_id': engine_id}, 'parameters': {}, 'timeout': 120,
    }).payload, 'Develop execution')
    execution_id = started.get('execution_id')
    if not isinstance(execution_id, str) or not execution_id:
        raise SuiteError('Develop execution ID is missing')
    while time.monotonic() < deadline:
        execution = SUPPORT._object(client.request('GET', '/api/v1/develop/executions/' + urllib.parse.quote(execution_id), (200,)).payload, 'Develop execution')
        if denied and execution.get('status') in SUPPORT.TERMINAL_STATUSES:
            details = execution.get('error_details') or {}
            diagnostic = details.get('diagnostic') or {}
            if (execution.get('status') != 'failed' or details.get('code') != 'develop.query.source_read_denied'
                    or diagnostic.get('stage') != 'authorization' or diagnostic.get('reason') != 'permission_denied'
                    or (execution.get('metadata') or {}).get('result') is not None or execution.get('rows_affected')
                    or execution.get('outputs')):
                raise SuiteError(f'Develop execution {execution_id} did not prove a source authorization denial')
            return execution_id, []
        if execution.get('status') == 'success':
            result = SUPPORT._object(execution.get('metadata', {}).get('result'), 'Develop result')
            summary = SUPPORT._object(result.get('summary'), 'Develop summary')
            return execution_id, SUPPORT._array(summary.get('preview_rows'), 'Develop rows')
        if execution.get('status') in {'failed', 'timeout', 'cancelled'}:
            raise SuiteError('Develop Elasticsearch query did not succeed')
        time.sleep(1)
    raise SuiteError('Develop Elasticsearch query timed out')


def workflow(target, empty):
    reference = lambda node: {'$ref': node, 'port': 'default'}
    return {'tasks': [
        {'id': 'orders', 'operator': 'load', 'depends_on': [], 'params': {'source_type': 'index', 'locator': target, 'array_fields': ['tags']}},
        {'id': 'empty', 'operator': 'load', 'depends_on': [], 'params': {'source_type': 'index', 'locator': empty, 'array_fields': ['tags']}},
        {'id': 'empty_total', 'operator': 'group_by', 'depends_on': ['empty'], 'params': {
            'input_df': reference('empty'), 'group_columns': [], 'agg_exprs': {'rows': 'count(*)'}}},
        {'id': 'summary', 'operator': 'group_by', 'depends_on': ['orders', 'empty_total'], 'params': {
            'input_df': reference('orders'), 'group_columns': [],
            'agg_exprs': {'rows': 'count(*)', 'amount_sum': 'sum(amount)', 'minimum_order_id': 'min(order_id)'}}},
    ]}


def validate_workflow_result(execution):
    if execution.get('status') != 'success' or execution.get('outputs'):
        raise SuiteError('ES Spark read workflow must succeed without persistent outputs')
    result = SUPPORT._object(execution.get('metadata', {}).get('result'), 'Spark result')
    final = SUPPORT._object(result.get('final_result'), 'final DataFrame')
    expected = [{'rows': 25, 'amount_sum': 562.5, 'minimum_order_id': '9007199254740993'}]
    if (final.get('type') != 'spark_dataframe' or final.get('preview_rows') != expected
            or not result.get('runtime_execution_id') or result.get('produced_targets') or result.get('meta_scan_runs')):
        raise SuiteError('ES Spark aggregate or bigint JSON precision differs from the fixture')
    return final


def validate_workflow_nodes(results):
    results = SUPPORT._object(results, 'node summaries')
    if set(results) != {'orders', 'empty', 'empty_total', 'summary'} or results['empty'].get('preview_rows') != [] or results['empty_total'].get('preview_rows') != [{'rows': 0}]:
        raise SuiteError('ES Spark empty index or node summaries differ from the fixture')
    orders = results['orders']
    fields = {field['name']: field['type'] for field in orders.get('schema', [])}
    if fields.get('order_id') != 'bigint' or fields.get('tags') != 'array<string>' or not fields.get('items', '').startswith('array<struct<'):
        raise SuiteError('ES Spark Mapping types were lost')
    rows = orders.get('preview_rows', [])
    if not rows: raise SuiteError('ES Spark load summary has no rows')
    for row in rows:
        identifier = row.get('order_id')
        if not isinstance(identifier, str): raise SuiteError('ES Spark bigint precision was lost')
        number = int(identifier) - 9007199254740993
        if (not 0 <= number < 25 or row.get('tags') != ['sample', 'business'] or row.get('customer') != {'name': 'customer-' + str(number)}
                or row.get('items') != [{'quantity': number + 1, 'sku': 'SKU-001'}]):
            raise SuiteError('ES Spark nested/object/array structure was lost')


def execute_workflow(client, target, empty, cluster_id, deadline):
    runtimes = SUPPORT._array(client.request('GET', '/api/v1/develop/workflow-engines', (200,)).payload, 'runtimes')
    selected = [runtime for runtime in runtimes if runtime.get('engine_type') == 'spark_workflow' and runtime.get('connection_status') == 'online']
    if len(selected) != 1: raise SuiteError('Exactly one online self-registered Spark Runtime is required')
    runtime_id = SUPPORT.positive_int(selected[0]['id'], 'Runtime')
    response = SUPPORT._object(client.request('GET', f'/api/v1/develop/workflow-engines/{runtime_id}/operators', (200,)).payload, 'operator response')
    operators = SUPPORT._array(response.get('operators'), 'operators')
    load = next(operator for operator in operators if operator['id'] == 'load')
    picker = next(parameter for parameter in load['public_parameters'] if parameter['name'] == 'source_resource')
    if 'index' not in picker['ui_config']['selectable_node_types'] or any(p['name'] in ('index', 'connection_info') for p in load['public_parameters']):
        raise SuiteError('Spark load must expose index selection and hide derived connection/index')
    before = SPARK.application_ids(SPARK.application_snapshot('http://127.0.0.1:18080'))
    started = SUPPORT._object(client.request('POST', '/api/v1/develop/executions', (200,), {
        'dev_type': 'workflow', 'trigger_type': 'manual', 'timeout': 300,
        'content': {'workflow_definition': workflow(target, empty)},
        'execution_config': {'engine_id': runtime_id, 'engine_specific': {'spark_cluster_id': cluster_id}},
    }).payload, 'Spark submission')
    execution_id = started.get('execution_id')
    if not isinstance(execution_id, str) or not execution_id: raise SuiteError('Develop omitted execution ID')
    while time.monotonic() < deadline:
        execution = SUPPORT._object(client.request('GET', '/api/v1/develop/executions/' + urllib.parse.quote(execution_id), (200,)).payload, 'Spark execution')
        if execution.get('status') in SUPPORT.TERMINAL_STATUSES:
            final = validate_workflow_result(execution)
            result = execution['metadata']['result']
            return {'execution_id': execution_id, 'runtime_id': runtime_id, 'cluster_id': cluster_id,
                    'runtime_execution_id': result['runtime_execution_id'], 'final_result': final,
                    'runtime_status': SPARK.runtime_status_evidence(SUPPORT.required_environment('ADDP_ONLINE_SPARK_RUNTIME_URL'), result['runtime_execution_id'], final, 4, validate_workflow_nodes),
                    'worker': SPARK.worker_evidence(cluster_id, 'elasticsearch-consumer-flow', 'addp-elasticsearch-online-worker', 'http://127.0.0.1:18080', before)}
        time.sleep(1)
    raise SuiteError('ES Spark workflow did not converge')


def verify_consumer(client, tenant_id, engine_id):
    # The standard Online runner enforces a dedicated tenant and deployment.
    context = SUPPORT._object(client.request('GET', '/api/v1/system/auth/context', (200,)).payload, 'identity')
    principal = SUPPORT._object(context.get('principal'), 'principal')
    tenant = SUPPORT._object(context.get('context'), 'tenant context')
    authorization = SUPPORT._object(context.get('authorization'), 'authorization')
    if principal.get('type') != 'user' or tenant.get('type') != 'tenant' or tenant.get('tenant_id') != str(tenant_id):
        raise SuiteError('Elasticsearch Online user or tenant mismatch')
    assignments = SUPPORT._array(authorization.get('role_assignments'), 'role assignments')
    if any(role.get('role_key') in SUPPORT.FORBIDDEN_ADMIN_ROLES for role in assignments if isinstance(role, dict)):
        raise SuiteError('Online consumer must use a regular user')
    engines = SUPPORT._array(client.request('GET', '/api/v1/system/engine-catalog/engines', (200,)).payload, 'catalog engines')
    selected = [engine for engine in engines if int(engine.get('id', 0)) == engine_id]
    if len(selected) != 1 or selected[0].get('engine_type') != 'elasticsearch':
        raise SuiteError('Online catalog must contain the dedicated Elasticsearch engine')
    cluster_id = SUPPORT.positive_int(SUPPORT.required_environment('ADDP_ONLINE_SPARK_ENGINE_ID'), 'Spark')
    if cluster_id == engine_id:
        raise SuiteError('ES source and Spark compute target must be distinct Engines')
    clusters = SUPPORT._array(client.request('GET', '/api/v1/develop/spark-runtimes', (200,)).payload, 'Spark cluster selectors')
    try:
        SPARK.require_compute_cluster(cluster_id, engines, clusters)
    except ValueError as error:
        raise SuiteError(str(error)) from error
    return str(principal['id']), cluster_id


def index_path(engine, name):
    return REGISTRATION.ExactRecordGrants.target(engine, None, name, 'index', 'service')


def scope(engine):
    target = index_path(engine, INDICES[0])
    return dict(target, segments=target['segments'][:1])


def current(grants, engine, request_id=None):
    # Unfiltered direct relations include every recipient and every action on
    # this otherwise empty, disposable engine. A merged row can hide duplicates.
    page = grants.authorizer.request('GET', f'/api/v1/system/engines/{engine}/access_grants', (200,)).payload
    count = int(request_id is not None)
    if page.get('total') != count or len(page['data']) != count:
        raise SuiteError('unexpected current Elasticsearch Grant count')
    if request_id:
        row, = page['data']
        expected = dict(request_id=request_id, catalog_path=scope(engine), grant_count=1,
                        action='read', recipient_type='user', recipient_id=grants.recipient)
        if any(row.get(k) != v for k, v in expected.items()) or row.get('node_recursive') is not True or row.get('item_fingerprint'):
            raise SuiteError('sole current rule must be the confirmed recursive engine read')


def issue_root(grants, state, save, *, expiry=False):
    engine = state['engine_id']
    current(grants, engine)
    command = str(uuid.uuid4())
    body = dict(request_id=command, catalog_path=scope(engine), action='read', node_recursive=True,
                recipient_type='user', recipient_id=grants.recipient, expiry_mode='until_revoked',
                reason='Disposable Elasticsearch service root acceptance')
    expires = None
    if expiry:
        expires = datetime.now(timezone.utc).replace(microsecond=0) + timedelta(seconds=60)
        body.update(expiry_mode='at_time', expires_at=expires.isoformat())
    entry = dict(request_id=command, expires_at=body.get('expires_at'), confirmed=False)
    state['grants'].append(entry)
    save()  # Also cover a committed request whose response never arrives.
    receipt = grants.authorizer.request('POST', f'/api/v1/system/engines/{engine}/access_grants', (201,), body).payload
    actual_expiry = receipt.get('expires_at')
    if actual_expiry:
        actual_expiry = datetime.fromisoformat(actual_expiry.replace('Z', '+00:00'))
    if (any(receipt.get(k) != v for k, v in body.items() if k not in ('expires_at', 'reason'))
            or receipt.get('node_recursive') is not True or receipt.get('engine_id') != str(engine)
            or receipt.get('operator_principal_id') != grants.operator or receipt.get('approval_mode') != 'independent'
            or receipt.get('item_fingerprint') or receipt.get('boundary_hash') or receipt.get('revocation')
            or actual_expiry != expires):
        raise SuiteError('unexpected Elasticsearch root Grant receipt')
    entry.update(confirmed=True, granted_at=receipt['granted_at'], catalog_path=receipt['catalog_path'],
                 node_recursive=receipt['node_recursive'], action=receipt['action'], operator=receipt['operator_principal_id'])
    save()
    current(grants, engine, command)


def close_root(grants, state, save, *, cleanup=False):
    engine = state['engine_id']
    entry = state['grants'][-1]
    command = entry['request_id']
    expiry = entry['expires_at']
    statuses = [409 if expiry else 200]
    if cleanup and expiry:
        statuses.append(200)
    if cleanup and not entry['confirmed']:
        statuses.append(404)
    reply = grants.authorizer.request('POST', f'/api/v1/system/engines/{engine}/access_grants/{command}/revoke',
                                      tuple(statuses), {'reason': 'Disposable Elasticsearch acceptance finished'})
    if reply.status == 200 and (reply.payload.get('request_id') != command or reply.payload.get('revoked_request_ids') != [command]):
        raise SuiteError('unexpected Elasticsearch revocation receipt')
    if reply.status == 409 and reply.payload.get('error_code') != 'engine_access_grant_expired':
        raise SuiteError('expected natural Elasticsearch Grant expiry')
    entry['close_http'] = reply.status
    save()
    current(grants, engine)


def excluded_indices(client, engine, physical):
    native = {row['name']: row['attributes'] for row in physical['indices']}
    systems = sorted(name for name, attrs in native.items() if 'system' in attrs)
    aliases = {row['name']: row['indices'] for row in physical['aliases']}
    if (not systems or 'hidden' not in native.get('addp_hidden.v1', [])
            or aliases.get('addp_alias.v1') != [INDICES[0]] or 'open' not in native.get(FUTURE, [])):
        raise SuiteError('missing real Elasticsearch exclusion fixtures')
    leaves = client.request('POST', f'/api/v1/system/engines/{engine}/catalog/children', (200,),
                            {'path': scope(engine)}).payload['nodes']
    items = client.request('GET', f'/api/v1/meta/engines/{engine}/items', (200,)).payload
    expected = sorted((*INDICES, FUTURE))
    if sorted(row['name'] for row in leaves) != expected or sorted(row['full_name'] for row in items) != expected:
        raise SuiteError('live catalog and authorized Meta items must contain only the ordinary indices')
    evidence = {}
    for kind, name in [('hidden', 'addp_hidden.v1'), ('alias', 'addp_alias.v1'), ('system', systems[0])]:
        # A real system index is not a valid ordinary index name. Send its
        # actual path as a negative observation, never invent a Meta item ID.
        target = scope(engine)
        target['segments'].append(dict(term='index', kind='index', name=name))
        reply = client.request('POST', REGISTRATION.ExactRecordGrants.read_check_path, (409,), {'targets': [target]})
        if reply.payload.get('error_code') != 'authorization_boundary_changed' or reply.payload.get('observed_at'):
            raise SuiteError(f'{kind} must have no registered index read boundary')
        evidence[kind] = dict(name=name, system_http=reply.status, error_code=reply.payload['error_code'])
    return evidence


def probe_indices(grants, state, locators, allowed):
    client, engine = grants.consumer, state['engine_id']
    checks = {}
    for name, target in locators.items():
        grants.observe(index_path(engine, name), allowed)
        if allowed:
            _, rows = SUPPORT.preview_rows(client, target)
            manager_http = 200
        else:
            query = urllib.parse.urlencode(dict(locator=target, page=1, page_size=100))
            response = client.request('GET', '/api/v1/manager/preview?' + query, (404,))
            if 'data' in response.payload or 'rows' in response.payload:
                raise SuiteError('hidden Elasticsearch preview returned data')
            manager_http, rows = response.status, []
        dsl = {'query': {'match_all': {}}, 'size': 25}
        execution, queried = execute_query(client, engine, target, dsl, state['deadline'], denied=not allowed)
        if allowed:
            for result in (rows, queried):
                if name == FUTURE:
                    if [row.get('marker') for row in result] != ['after-root-grant']:
                        raise SuiteError('new index document differs from the seed')
                else:
                    validate_rows(result, 25 if name == INDICES[0] else 0)
        checks[name] = dict(locator=target, manager_http=manager_http, manager_rows=len(rows),
                            execution_id=execution, develop_rows=len(queried), system_http=200 if allowed else 403,
                            develop_status='success' if allowed else 'develop.query.source_read_denied')
    return checks


def verify_node(grants, state, save, directory):
    engine = state['engine_id']
    report = dict(engine_id=engine, principal_id=grants.recipient, run_id=state['run_id'], grants=state['grants'])
    def record():
        (directory / 'elasticsearch-node-read.json').write_text(json.dumps(report, indent=2))

    current(grants, engine, state['grants'][0]['request_id'])
    report['scan'] = SUPPORT.wait_for_scan(grants.consumer, engine, state['deadline'])
    physical = json.loads(Path(SUPPORT.required_environment('ADDP_ONLINE_SECRET_DIR'), 'es-resolved.json').read_text())
    report['excluded'] = excluded_indices(grants.consumer, engine, physical)
    locators = {name: locator(engine, SUPPORT.find_item(grants.consumer, engine, name, 'index')) for name in (*INDICES, FUTURE)}
    baseline = json.loads((directory / 'elasticsearch-consumer-flow.json').read_text())
    if (locators[INDICES[0]] != baseline['index_locator'] or locators[INDICES[1]] != baseline['empty_index_locator']
            or baseline['read_grants'] != [state['grants'][0]['request_id']] or baseline['principal_id'] != grants.recipient):
        raise SuiteError('consumer, original indices or Grant changed on rescan')
    state['rescanned'] = True
    save()
    record()
    report['granted'] = probe_indices(grants, state, locators, True)
    record()
    close_root(grants, state, save)
    report['revoked'] = probe_indices(grants, state, locators, False)
    record()

    issue_root(grants, state, save, expiry=True)
    report['time_limited'] = probe_indices(grants, state, locators, True)
    record()
    expires = datetime.fromisoformat(state['grants'][-1]['expires_at'])
    delay = (expires - datetime.now(timezone.utc)).total_seconds() + 1
    if delay <= 0 or time.monotonic() + delay >= state['deadline']:
        raise SuiteError('natural expiry is outside the remaining test window')
    time.sleep(delay)
    # No revoke call until the same consumer has failed both real reads and
    # the database clock has crossed the deadline.
    report['expired'] = probe_indices(grants, state, locators, False)
    target = index_path(engine, FUTURE)
    observed = grants.consumer.request('POST', '/api/v1/system/engine-access/metadata-checks/meta-query',
                                       (200,), {'targets': [target]}).payload
    if (observed['targets'] != [dict(target=target, visible=False)]
            or datetime.fromisoformat(observed['observed_at'].replace('Z', '+00:00')) < expires):
        raise SuiteError('System has not confirmed expiry')
    report['observed_at'] = observed['observed_at']
    current(grants, engine)
    close_root(grants, state, save)
    history = grants.authorizer.request('GET', f'/api/v1/system/engines/{engine}/access_grants/history', (200,)).payload
    rows = {row['request_id']: row for row in history['data']}
    first, second = [rows[g['request_id']] for g in state['grants']]
    if (history['total'] != 2 or len(rows) != 2 or not first['revocation'] or second.get('revocation') is not None
            or first['revocation']['request_id'] != first['request_id']
            or datetime.fromisoformat(second['expires_at'].replace('Z', '+00:00')) != expires):
        raise SuiteError('expected exactly one revoked and one naturally expired Grant')
    ids = [item['execution_id'] for phase in ('granted', 'revoked', 'time_limited', 'expired') for item in report[phase].values()]
    if len(set(ids)) != len(ids) or time.monotonic() >= state['deadline']:
        raise SuiteError('expected independent executions inside the original budget')
    report.update(history_count=2, current_count=0, natural_expiry_without_revocation=True, result='passed')
    record()


def data_access(client, tenant, engine, timeout, *, prepare=False, cleanup=False, verify=False):
    require = SUPPORT.required_environment
    path = Path(require('ADDP_ONLINE_SECRET_DIR'), 'elasticsearch-grants.json')
    identity = dict(run_id=require('ADDP_ONLINE_TEST_RUN_ID'), engine_id=engine, tenant_id=tenant)

    def save():
        with tempfile.NamedTemporaryFile(dir=path.parent, mode='w', delete=False) as stream:
            json.dump(state, stream)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(stream.name, path)

    if prepare or cleanup or verify:
        REGISTRATION.require_external_environment(os.environ)
        if cleanup and not path.exists():
            return
        issuer = SUPPORT.GatewayClient(require('GATEWAY_URL'), require('ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN'), min(timeout, 30))
        grants = REGISTRATION.ExactRecordGrants(issuer, client, tenant, action='read')
        identity.update(operator=grants.operator, principal=grants.recipient)
    else:
        if any(os.environ.get(key) for key in ('ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN', 'ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN')):
            raise SuiteError('consumer must run without provisioning or issuer credentials')
        identity['principal'], cluster = verify_consumer(client, tenant, engine)

    if prepare:
        if path.exists() or verify_consumer(client, tenant, engine)[0] != grants.recipient:
            raise SuiteError('preparation must be new and bound to the same consumer')
        deadline = time.monotonic() + timeout
        state = dict(identity, deadline=deadline, scan=SUPPORT.wait_for_scan(client, engine, deadline), grants=[])
        for name in INDICES:
            grants.observe(index_path(engine, name), False)
        issue_root(grants, state, save)
        for name in INDICES:
            grants.observe(index_path(engine, name), True)
        return

    state = json.loads(path.read_text())
    if any(state.get(k) != v for k, v in identity.items()):
        raise SuiteError('Elasticsearch preparation identity changed')
    entries = state['grants']
    commands = [row['request_id'] for row in entries]
    if (not 1 <= len(commands) <= 2 or len(set(commands)) != len(commands)
            or any(str(uuid.UUID(key)) != key for key in commands)
            or entries[0]['expires_at'] or (len(entries) == 2 and (entries[0].get('close_http') != 200 or not entries[1]['expires_at']))):
        raise SuiteError('invalid Elasticsearch Grant checkpoint')
    if cleanup:
        if 'close_http' not in entries[-1]:
            close_root(grants, state, save, cleanup=True)
        current(grants, engine)
        names = (*INDICES, FUTURE) if state.get('rescanned') else INDICES
        for name in names:
            grants.observe(index_path(engine, name), False)
        result = dict(request_ids=commands, revoked=sum(g['close_http'] == 200 for g in entries),
                      expired=sum(g['close_http'] == 409 for g in entries), checked_indices=names,
                      read_denied=True, metadata_hidden=True, current_count=0)
        Path(require('ADDP_ONLINE_ARTIFACT_DIR'), 'elasticsearch-cleanup.json').write_text(json.dumps(result))
        return
    if len(entries) != 1 or not entries[0]['confirmed'] or 'close_http' in entries[0] or time.monotonic() >= state['deadline']:
        raise SuiteError('one confirmed engine Grant must be available within the original budget')
    if verify:
        if verify_consumer(client, tenant, engine)[0] != grants.recipient:
            raise SuiteError('node verification requires the original consumer')
        return verify_node(grants, state, save, Path(require('ADDP_ONLINE_ARTIFACT_DIR')))
    return identity['principal'], cluster, state['scan'], state['deadline'], commands


def run(client, tenant_id, engine_id, timeout):
    principal, cluster_id, scan, deadline, commands = data_access(client, tenant_id, engine_id, timeout)
    item = SUPPORT.find_item(client, engine_id, 'addp_orders.v1', 'index')
    empty = SUPPORT.find_item(client, engine_id, 'addp_empty.v1', 'index')
    target = locator(engine_id, item)
    _, rows = SUPPORT.preview_rows(client, target)
    validate_rows(rows, 25)
    _, empty_rows = SUPPORT.preview_rows(client, locator(engine_id, empty))
    if empty_rows:
        raise SuiteError('Empty index preview contains records')
    execution, queried = execute_query(client, engine_id, target, {
        'query': {'term': {'tags': 'sample'}}, 'size': 25,
        'sort': [{'order_id': 'asc'}], '_source': ['order_id', 'customer'],
    }, deadline)
    validate_rows(queried, 25, projected=True, ordered=True)
    spark = execute_workflow(client, target, locator(engine_id, empty), cluster_id, deadline)
    return {'engine_id': engine_id, 'tenant_id': tenant_id, 'principal_id': principal, 'spark': spark, 'read_grants': commands,
            'scan_execution_id': scan, 'query_execution_id': execution,
            'index_locator': target, 'empty_index_locator': locator(engine_id, empty),
            'index_item_id': item['id'], 'empty_item_id': empty['id'],
            'manager_rows': len(rows), 'develop_rows': len(queried), 'empty_index': True}


def run_browser(report):
    artifacts = Path(SUPPORT.required_environment('ADDP_ONLINE_ARTIFACT_DIR')).resolve()
    report_file = artifacts / 'elasticsearch-console.json'
    report_file.unlink(missing_ok=True)
    environment = dict(online_browser.browser_env(os.environ, *online_browser.USER_API), ADDP_ONLINE_ELASTICSEARCH_EXPECTATIONS=json.dumps(report),
                       ADDP_ONLINE_ELASTICSEARCH_BROWSER_REPORT=str(report_file))
    result = subprocess.run(['npm', 'exec', '--', 'playwright', 'test', 'e2e/online/elasticsearch-consumer-flow.spec.js',
                             '--config=playwright.online.config.js'], cwd=Path(__file__).resolve().parents[2] / 'console/frontend', env=environment)
    if result.returncode != 0 or not report_file.is_file():
        raise SuiteError('Real Console Elasticsearch browser acceptance failed or omitted evidence')
    evidence = json.loads(report_file.read_text())
    expected = {'run_id': SUPPORT.required_environment('ADDP_ONLINE_TEST_RUN_ID'),
                'engine_id': report['engine_id'], 'tenant_id': report['tenant_id'], 'principal_id': report['principal_id'],
                'manager_rows': 25, 'develop_rows': 25, 'empty_index': True, 'meta_ui_scan': True, 'develop_ui_query': True,
                'spark_execution_id': report['spark']['execution_id'], 'spark_workflow_result': True}
    if evidence != expected:
        raise SuiteError('Console browser evidence does not match API identity and results')
    for name in ('meta', 'orders', 'empty', 'query', 'workflow'):
        if not (artifacts / f'elasticsearch-{name}-console.png').is_file():
            raise SuiteError('Console Elasticsearch screenshot evidence is missing')
    return evidence


def main():
    if os.environ.get('ADDP_ONLINE_TEST') != '1' or os.environ.get('ADDP_ONLINE_HOSTED') != '1':
        raise SuiteError('Elasticsearch suite requires the Hosted Online entry')
    tenant = SUPPORT.positive_int(SUPPORT.required_environment('ADDP_ONLINE_TEST_TENANT_ID'), 'tenant')
    engine = SUPPORT.positive_int(SUPPORT.required_environment('ADDP_ONLINE_ELASTICSEARCH_ENGINE_ID'), 'engine')
    timeout = float(os.environ.get('ADDP_ONLINE_TEST_TIMEOUT_SECONDS', '900'))
    client = SUPPORT.GatewayClient(SUPPORT.required_environment('GATEWAY_URL'), SUPPORT.required_environment('ADDP_ONLINE_TEST_USER_ACCESS_TOKEN'), min(timeout, 30))
    parser = argparse.ArgumentParser()
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument('--prepare-data-access', action='store_true')
    mode.add_argument('--cleanup-data-access', action='store_true')
    mode.add_argument('--verify-node-access', action='store_true')
    args = parser.parse_args()
    if args.prepare_data_access or args.cleanup_data_access or args.verify_node_access:
        data_access(client, tenant, engine, timeout, prepare=args.prepare_data_access, cleanup=args.cleanup_data_access, verify=args.verify_node_access)
        return 0
    report = run(client, tenant, engine, timeout)
    report['browser'] = run_browser(report)
    Path(SUPPORT.required_environment('ADDP_ONLINE_ARTIFACT_DIR'), 'elasticsearch-consumer-flow.json').write_text(json.dumps(report, ensure_ascii=False, indent=2))
    print(json.dumps(report, ensure_ascii=False, sort_keys=True))
    return 0


if __name__ == '__main__':
    try:
        raise SystemExit(main())
    except (SuiteError, REGISTRATION.RegistrationError, OSError, ValueError, KeyError, subprocess.CalledProcessError) as error:
        print(str(error), file=sys.stderr)
        raise SystemExit(1)
