#!/usr/bin/env python3
"""Verify an authenticated ES index through System, Meta, Manager and Develop."""
from __future__ import annotations
import argparse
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


def execute_query(client, engine_id, target, query, deadline):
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


def data_access(client, tenant, engine, timeout, *, prepare=False, cleanup=False):
    require = SUPPORT.required_environment
    path = Path(require('ADDP_ONLINE_SECRET_DIR'), 'elasticsearch-grants.json')
    identity = dict(run_id=require('ADDP_ONLINE_TEST_RUN_ID'), engine_id=engine, tenant_id=tenant)
    targets = [REGISTRATION.ExactRecordGrants.target(engine, None, name, 'index', 'service') for name in INDICES]

    def checkpoint(pending):
        state['pending'] = pending
        with tempfile.NamedTemporaryFile(dir=path.parent, mode='w', delete=False) as stream:
            json.dump(state, stream)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(stream.name, path)

    if prepare or cleanup:
        REGISTRATION.require_external_environment(os.environ)
        if cleanup and not path.exists():
            return  # Preparation failed before the first possible Grant write.
        issuer = SUPPORT.GatewayClient(require('GATEWAY_URL'), require('ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN'), min(timeout, 30))
        grants = REGISTRATION.ExactRecordGrants(issuer, client, tenant, action='read', on_change=checkpoint)
        identity.update(operator=grants.operator, principal=grants.recipient)
    else:
        if any(os.environ.get(key) for key in ('ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN', 'ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN')):
            raise SuiteError('consumer must run without provisioning or issuer credentials')
        identity['principal'], cluster = verify_consumer(client, tenant, engine)

    if prepare:
        if path.exists() or verify_consumer(client, tenant, engine)[0] != grants.recipient:
            raise SuiteError('preparation must be new and bound to the same consumer')
        deadline = time.monotonic() + timeout
        state = dict(identity, deadline=deadline, scan=SUPPORT.wait_for_scan(client, engine, deadline))
        for name in INDICES:
            grants.grant(engine, None, name, 'index', namespace_term='service')
        return

    state = json.loads(path.read_text())
    if any(state.get(k) != v for k, v in identity.items()):
        raise SuiteError('Elasticsearch preparation identity changed')
    pending = state['pending']
    commands = [row['request_id'] for row in pending]
    if (len(set(commands)) != len(commands) or len(pending) > len(targets)
            or any(row['engine'] != engine or row['action'] != 'read' or row['target'] not in targets
                   or str(uuid.UUID(row['request_id'])) != row['request_id'] for row in pending)):
        raise SuiteError('invalid Elasticsearch Grant checkpoint')
    if cleanup:
        grants.pending = pending
        result = grants.cleanup()
        result.update(request_ids=commands, read_denied=True)
        Path(require('ADDP_ONLINE_ARTIFACT_DIR'), 'elasticsearch-cleanup.json').write_text(json.dumps(result))
        return
    if ([row['target'] for row in pending] != targets or not all(row['confirmed'] for row in pending)
            or time.monotonic() >= state['deadline']):
        raise SuiteError('both confirmed index Grants must be available within the original budget')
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
    environment = dict(os.environ, ADDP_ONLINE_ELASTICSEARCH_EXPECTATIONS=json.dumps(report),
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
    args = parser.parse_args()
    if args.prepare_data_access or args.cleanup_data_access:
        data_access(client, tenant, engine, timeout, prepare=args.prepare_data_access, cleanup=args.cleanup_data_access)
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
