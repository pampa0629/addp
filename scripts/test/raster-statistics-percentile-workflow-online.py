#!/usr/bin/env python3
"""Sixteen read-only full-raster results and 24 exact submitted-language failures."""
from __future__ import annotations

import copy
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
from types import SimpleNamespace

raster = importlib.import_module('scripts.test.raster-workflow-online')
rasterize = importlib.import_module('scripts.test.vector-rasterize-persistence-online')
readonly = importlib.import_module('scripts.test.raster-band-recommendation-workflow-online')
fixture = importlib.import_module('business.scripts.online-raster-statistics-percentile-fixture')
SubmittedLanguageClient = importlib.import_module('scripts.test.raster-disk-pressure-online').SubmittedLanguageClient
scan_ids = importlib.import_module('scripts.test.vector-pmtiles-workflow-online').scan_ids
validate_scan = importlib.import_module('scripts.test.raster-nibble-capacity-online').validate_scan
support = raster.support
obj, array, positive, SuiteError = raster.obj, raster.array, raster.positive, raster.SuiteError
SUITE = fixture.SUITE
FAILURES = fixture.FAILURES
CLEANUP_RESERVE_SECONDS = 45
PERCENTILE_MESSAGES = ('percentile必须为0至100之间的有限数值，且不能为布尔值',
                       'percentile must be a finite number from 0 to 100, excluding booleans')
PERCENTILES_MESSAGES = ('percentiles必须为非空、严格递增且不重复的列表，各项为0至100之间的有限实数且不能为布尔值',
                       'percentiles must be a nonempty, strictly increasing list without duplicates of finite real numbers from 0 to 100, excluding booleans')
MESSAGES = {**{name: PERCENTILES_MESSAGES for name in FAILURES if name.startswith('percentile_')},
            **{name: ('band must be a valid one-based index',)*2 for name in FAILURES if name.startswith('band_')},
            'complex': ('Complex-valued bands are not supported by numeric analysis',)*2}


ENTRY_PARAMETERS = {
    'band_boolean': 'band',
    'band_string': 'band',
    'percentile_array': 'percentiles',
    'percentile_boolean': 'percentiles',
    'percentile_null': 'percentiles',
    'percentile_object': 'percentiles',
    'percentile_string': 'percentiles',
}

class DiagnosticClient(rasterize.DiagnosticClient):
    diagnostic_name = 'statistics-percentile-submission-error.json'
    diagnostic_schema = 'addp.raster-statistics-percentile-submission-diagnostic/v1'


def encoded(value):
    return (json.dumps(value, sort_keys=True, ensure_ascii=False, allow_nan=False, indent=2)+'\n').encode()


def stored_failure_snapshot(execution):
    """Compare the same execution across display languages, preserving JSON types."""
    fields = ('execution_id', 'status', 'error_msg', 'error_details', 'execution_config')
    return encoded({field: execution[field] for field in fields if field in execution})


def immutable(path, raw):
    if path.is_symlink(): raise SuiteError('symlink evidence is forbidden')
    if path.exists():
        if not path.is_file() or path.read_bytes() != raw: raise SuiteError('previous archived evidence changed')
    else:
        with path.open('xb') as stream: stream.write(raw)
        path.chmod(0o444)
    return {'path': path.name, 'size_bytes': len(raw), 'sha256': hashlib.sha256(raw).hexdigest()}


def definition(sources, name, *, invalid=None):
    if name not in fixture.CASES or invalid not in (None, *FAILURES) or (invalid and name != 'p25'):
        raise SuiteError('unknown exact whole-raster statistics case')
    case = fixture.CASES[name]; source = 'complex.tif' if invalid == 'complex' else case['source']
    params = {'input_raster': {'$ref': 'source'}, 'band': case['band']}
    if 'percentiles' in case: params['percentiles'] = case['percentiles']
    if invalid and invalid.startswith('percentile_'):
        params['percentiles'] = {'percentile_null': None, 'percentile_boolean': [True], 'percentile_string': ['25'],
                                'percentile_array': [[25]], 'percentile_object': [{'p': 25}],
                                'percentile_low': [-1], 'percentile_high': [101]}[invalid]
    if invalid and invalid.startswith('band_'):
        params['band'] = {'band_zero': 0, 'band_high': 99, 'band_boolean': True, 'band_string': '2'}[invalid]
    tasks = [{'id': 'source', 'operator': 'raster_load', 'depends_on': [], 'params': {'locator': sources[source]}}]
    if case.get('stage') == 'reclassify':
        tasks.append({'id': 'classes', 'operator': 'raster_reclassify', 'depends_on': ['source'],
                      'params': {'input_raster': {'$ref': 'source'}, 'band': 2, 'rules': fixture.class_rules()}})
        params.update(input_raster={'$ref': 'classes'}, band=1)
    tasks.append({'id': 'analysis', 'operator': 'raster_statistics', 'depends_on': ['classes' if case.get('stage') else 'source'], 'params': params})
    return {'tasks': tasks}


def compare(actual, expected):
    if not isinstance(actual, dict) or actual.keys() != expected.keys(): raise SuiteError('complete statistics object keys differ')
    for key, target in expected.items():
        value = actual[key]
        if type(target) is float:
            if type(value) not in (int, float) or not math.isfinite(value): raise SuiteError('nonfinite or nonnumeric statistic')
            if key in ('min', 'max'):
                # The runtime's Float64 may be written as an integral JSON number.
                equal = float(value) == target
            else:
                equal = math.isclose(value, target, rel_tol=1e-10, abs_tol=1e-12)
            if not equal: raise SuiteError('independent full-domain statistic differs: '+key)
        elif key == 'percentiles':
            if type(value) is not list or len(value) != len(target):
                raise SuiteError('complete ordered percentile list differs')
            for actual_item, expected_item in zip(value, target):
                if (type(actual_item) is not dict or actual_item.keys() != {'percentile', 'value'}
                    or type(actual_item['percentile']) not in (int, float)
                    or actual_item['percentile'] != expected_item['percentile']):
                    raise SuiteError('exact requested percentile differs')
                actual_value, expected_value = actual_item['value'], expected_item['value']
                if expected_value is None:
                    if actual_value is not None: raise SuiteError('percentile null differs')
                elif (type(actual_value) not in (int, float) or not math.isfinite(actual_value)
                      or not (float(actual_value) == expected_value if expected_value == 0 or expected_item['percentile'] in (0., 50., 100.)
                              else math.isclose(actual_value, expected_value, rel_tol=4e-15, abs_tol=0.))):
                    raise SuiteError('independent full-domain percentile differs')
        elif type(value) is not type(target) or value != target:
            raise SuiteError('exact statistic/count/null differs: '+key)


def fixture_call(repository, env, action, timeout):
    if action not in {'oracle', 'verify'}: raise SuiteError('unknown read-only physical action')
    result = subprocess.run([sys.executable, 'business/scripts/online-raster-statistics-percentile-fixture.py', action],
                            cwd=repository, env=dict(env), text=True, capture_output=True, timeout=min(150, timeout))
    if result.returncode: raise SuiteError('independent statistics physical verification failed: '+result.stderr[-1000:])
    return obj(json.loads(result.stdout), 'physical statistics evidence')


def check_physical(native, baseline=None):
    if native.get('no_outputs') is not True or native.get('runtime_workspaces_removed') is not True:
        raise SuiteError('read-only publication or Runtime workspace residual')
    sources = obj(native.get('sources'), 'source hashes'); physical = obj(native.get('source_physical'), 'physical sources')
    archive = obj(native.get('archived_sources'), 'archived original sources')
    if set(sources) != set(fixture.SOURCES) or set(physical) != set(sources) or set(archive) != set(sources):
        raise SuiteError('complete source inventory differs')
    for name, fact in sources.items():
        if (set(fact) != {'size_bytes', 'sha256'} or type(fact['size_bytes']) is not int or fact['size_bytes'] <= 0
            or not isinstance(fact['sha256'], str) or not re.fullmatch('[0-9a-f]{64}', fact['sha256'])
            or physical[name] != {**fact, 'full_pixels_and_mask_verified': True, 'grid_crs_scale_verified': True}
            or any(physical[name].get(flag) is not True for flag in ('full_pixels_and_mask_verified', 'grid_crs_scale_verified'))
            or archive[name] != {'path': 'statistics-sources/'+name, **fact}):
            raise SuiteError('full source pixels/mask/grid/hash/archive evidence differs')
    if baseline is not None and any(native[key] != baseline[key] for key in ('sources', 'source_physical', 'archived_sources')):
        raise SuiteError('source or previous archived source changed')


def invalid_diagnostic(repository, env, identifier, problem, language, timeout):
    cause = MESSAGES[problem][language == 'en']
    root = Path(env.get('ADDP_RUNTIME_LOG_ROOT', repository/'logs/runtime'))
    if not root.is_absolute(): root = repository/root
    deadline = time.monotonic()+timeout
    while time.monotonic() < deadline:
        for path in (root/'develop').glob('*/*.jsonl'):
            for line in path.read_text().splitlines():
                try: event = json.loads(line)
                except json.JSONDecodeError: continue
                message = event.get('message', '')
                if (event.get('module_name') == 'develop' and event.get('role') == 'backend'
                    and f'[DevExecutor] 工作流引擎调用失败: execution_id={identifier} err=' in message
                    and message.endswith('任务 analysis 执行失败: '+cause)):
                    return {'execution_id': identifier, 'task': 'analysis', 'problem': problem, 'language': language,
                            'exact_cause': cause, 'source': 'develop_runtime_log'}
        time.sleep(min(1, max(0, deadline-time.monotonic())))
    raise SuiteError('missing exact statistics operator and submitted-language cause')


def current_execution(execution, identity, identifier, dag, runtime, language, status):
    readonly.actor(execution, identity, 'develop')
    if (execution.get('execution_id') != identifier or 'tenant_id' in execution
        or execution.get('task_type') != 'workflow' or execution.get('status') != status):
        raise SuiteError('current execution identity/type/status differs')
    readonly.execution_snapshot(execution, dag, runtime)
    if execution['execution_config'].get('display_language') != language: raise SuiteError('submitted language snapshot differs')
    readonly.no_publication(execution)


WORKFLOW_ENTRY_MESSAGES = {
    'zh-cn': ('工作流参数无效，请检查节点参数', '参数类型与算子声明不符：'),
    'en': ('Invalid workflow parameters. Review the node parameters',
           'Parameter type differs from the operator declaration: '),
}


def reject_workflow_parameter(client, runtime, dag, task_id, parameter, language, execution_timeout,
                              *, issue_code='parameter_type_invalid', issue_message=None, additional_issues=()):
    index = next(index for index, task in enumerate(dag['tasks']) if task['id'] == task_id)
    message, issue_prefix = WORKFLOW_ENTRY_MESSAGES[language]
    expected_issues = []
    for name, code, detail in ((parameter, issue_code, issue_message), *additional_issues):
        field = f'workflow_definition.tasks[{index}].params.{name}'
        expected_issues.append({'code': code, 'path': field,
                                'message': issue_prefix + field if detail is None else detail})
    response = SubmittedLanguageClient(client, language).request('POST', '/api/v1/develop/executions', (400,), {
        'dev_type': 'workflow', 'trigger_type': 'manual', 'timeout': execution_timeout,
        'content': {'workflow_definition': dag}, 'execution_config': {'engine_id': runtime},
    })
    raw = response.raw
    payload = response.payload
    if (response.status != 400 or not isinstance(raw, bytes) or not 0 < len(raw) <= 4096
        or not isinstance(payload, dict) or set(payload) != {'error', 'error_code', 'errors'}
        or payload['error'] != message or payload['error_code'] != 'invalid_workflow_parameters'):
        raise SuiteError('entry rejection status, localized message, issue or parameter path differs')
    # Develop discovers invalid fields from a parameter map, so issue order is not contractual.
    issues = payload['errors']
    if (not isinstance(issues, list) or len(issues) != len(expected_issues)
        or any(issues.count(issue) != 1 for issue in expected_issues)):
        raise SuiteError('entry rejection status, localized message, issue or parameter path differs')
    try:
        observed = json.loads(raw)
    except (ValueError, TypeError) as error:
        raise SuiteError('entry rejection original JSON is invalid') from error
    if observed != payload:
        raise SuiteError('entry rejection original JSON differs from its exact receipt')
    return raw

def check_workflow_execution_inventory(client, identity, expected):
    response = obj(client.request(
        'GET', '/api/v1/develop/executions?page=1&page_size=100&dev_type=workflow', (200,),
    ).payload, 'current User workflow execution inventory')
    entries = array(response.get('executions'), 'current User workflow executions')
    if type(response.get('total')) is not int or response['total'] != len(entries):
        raise SuiteError('current User workflow execution inventory is incomplete')
    identifiers = []
    for entry in entries:
        entry = obj(entry, 'workflow execution')
        readonly.actor(entry, identity, 'develop')
        identifier = entry.get('execution_id')
        if entry.get('task_type') != 'workflow' or 'tenant_id' in entry or not isinstance(identifier, str) or not identifier:
            raise SuiteError('current User workflow execution inventory has an invalid entry')
        identifiers.append(identifier)
    if sorted(identifiers) != sorted(expected):
        raise SuiteError('current User workflow execution inventory differs')


def archive_response(directory, label, response):
    raw = response.raw
    def invalid_constant(value): raise SuiteError('nonfinite JSON constant in original response')
    if type(response.status) is not int or response.status != 200 or not isinstance(raw, bytes) or not raw:
        raise SuiteError('original response bytes are missing or differ from the parsed response')
    try: parsed = json.loads(raw, parse_constant=invalid_constant)
    except (ValueError, TypeError) as error: raise SuiteError('original response is not strict JSON') from error
    if parsed != response.payload: raise SuiteError('original response bytes differ from the parsed response')
    # Never archive headers/tokens or accept a credential-bearing professional projection.
    if any(word in raw.lower() for word in (b'access_token', b'secret_key', b'password', b'access_plan', b'workspace')):
        raise SuiteError('private fields in professional response')
    receipt = immutable(directory/(label+'.json'), raw)
    return {**receipt, 'http_status': response.status}


def archive_develop_terminal(client, identifier, timeout, directory, label, *, expected='success'):
    return raster.wait_execution(client, 'develop', identifier, timeout, expected=expected,
                                 on_terminal_response=lambda response: archive_response(directory, label, response))


class BudgetClient:
    def __init__(self, client, remaining): self.client, self.remaining = client, remaining

    def request(self, *args, **kwargs):
        left = self.remaining(); original = getattr(self.client, 'timeout', None)
        if original is not None: self.client.timeout = min(original, left)
        try: response = self.client.request(*args, **kwargs)
        finally:
            if original is not None: self.client.timeout = original
        self.remaining()
        return response


def prepared_metadata(env, client, engine, identity, scan, remaining, *, grant_remaining):
    view = importlib.import_module('scripts.test.raster-viewshed-persistence-online')
    source_fixture = fixture

    class SourceMetadata(view.PreparedViewshedMetadata):
        prefix = source_fixture.PREFIX
        suite = SUITE
        fixture = SimpleNamespace(SOURCES=source_fixture.SOURCES, TARGETS=())

        def file_contract(self, name):
            return 'media', 'tiff', ('single',)

    return SourceMetadata(env, client, engine, identity, scan, remaining, grant_remaining=grant_remaining)


def run_scenario(repository, env, client, physical_runner=fixture_call, diagnostic_runner=invalid_diagnostic):
    started = time.monotonic(); budget = float(env.get('ADDP_ONLINE_TEST_TIMEOUT_SECONDS', '600'))
    if not math.isfinite(budget) or budget != 600: raise SuiteError('statistics business budget must be exactly 600 seconds')
    deadline = float(env.get('ADDP_ONLINE_STATISTICS_PERCENTILE_DEADLINE', 'nan'))
    if not 0 < deadline-started <= budget:
        raise SuiteError('statistics requires the current Online gate deadline')
    operation_deadline = deadline-CLEANUP_RESERVE_SECONDS

    def remaining():
        value = operation_deadline-time.monotonic()
        if value <= 0: raise SuiteError('statistics business budget exhausted')
        return value

    remaining()
    view = importlib.import_module('scripts.test.raster-viewshed-persistence-online')
    client = BudgetClient(client, remaining)
    directory = Path(env['ADDP_ONLINE_ARTIFACT_DIR']); directory.mkdir(parents=True, exist_ok=True)
    responses = directory/'statistics-responses'; responses.mkdir(exist_ok=False)
    stages, receipts = [], {}
    metadata = None
    producer_env = {key: value for key, value in env.items() if key != 'ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN'}
    def progress(status):
        (directory/'statistics-percentile-progress.json').write_bytes(encoded({'suite': SUITE, 'result': status,
            'elapsed_ms': round((time.monotonic()-started)*1000), 'budget_ms': 600000, 'stages': stages}))
    progress('running')
    try:
        tenant = positive(env['ADDP_ONLINE_TEST_TENANT_ID'], 'tenant')
        if tenant <= 1: raise SuiteError('statistics acceptance forbids the default tenant')
        identity = raster.validate_identity(client, tenant, required_permissions=raster.EDITOR_PERMISSIONS)
        engine = positive(env['ADDP_ONLINE_STATISTICS_PERCENTILE_NFS_ENGINE_ID'], 'NFS engine')
        scopes = {name: f'addp://engine/{engine}/path/{name}?type=file' for name in fixture.SOURCES}
        initializer, source_identity = view.source_scan_client(env, client, identity, remaining)
        scan = support.wait_for_meta_scan(initializer, engine, operation_deadline, scope={'targets': list(scopes.values())})
        scanned = raster.wait_execution(initializer, 'meta', scan, remaining())
        scan_identity = validate_scan(scanned, scan, None, tenant, int(source_identity['principal_id']), engine)
        immutable(directory/'meta-source-scan.json', encoded(scanned))
        view.check_scan_inventory(client, initializer, scan, [])
        metadata = prepared_metadata(env, client, engine, identity, scan, remaining,
                                     grant_remaining=lambda: deadline-time.monotonic())
        items = {name: metadata.find(name) for name in fixture.SOURCES}
        sources = {name: scopes[name]+f'&item_id={items[name]["id"]}' for name in fixture.SOURCES}
        before = {name: metadata.snapshot(item['id']) for name, item in items.items()}
        immutable(directory/'source-meta-before.json', encoded(before))
        if len(metadata.report['issued']) != len(scopes):
            raise SuiteError('statistics requires exactly one timed metadata Grant per source')
        runtimes = array(client.request('GET', '/api/v1/develop/workflow-engines', (200,)).payload, 'workflow engines')
        selected = [v for v in runtimes if v.get('engine_type') == 'geopython_workflow' and v.get('connection_status') == 'online']
        if len(selected) != 1: raise SuiteError('exactly one same-source product Runtime is required')
        runtime = positive(selected[0].get('id'), 'Runtime')
        graphs = {name: readonly.graph(client, item['id']) for name, item in items.items()}
        baseline = physical_runner(repository, producer_env, 'oracle', remaining()); remaining(); check_physical(baseline)
        expectations = copy.deepcopy(obj(baseline.get('expectations'), 'independent expectations'))
        if set(expectations) != set(fixture.CASES): raise SuiteError('fixed sixteen oracle objects are required')
        oracle_receipt = immutable(directory/'statistics-expectations.json', encoded(expectations))
        for name in fixture.SOURCES:
            if type(before[name].get('size_bytes')) is not int or before[name]['size_bytes'] != baseline['sources'][name]['size_bytes']:
                raise SuiteError('positive physical/Meta source size differs')
        cases, failures, prior = [], [], []
        physical_calls, previous_checks = 1, 0
        known_executions = []
        check_workflow_execution_inventory(client, identity, known_executions)
        matrix = [(name, None, 'zh-cn' if index % 2 == 0 else 'en') for index, name in enumerate(fixture.CASES)]
        matrix += [('p25', problem, language) for problem in FAILURES for language in ('zh-cn', 'en')]
        for index, (name, problem, language) in enumerate(matrix, 1):
            stage = {'index': index, 'name': name, 'problem': problem, 'language': language, 'status': 'running'}
            stages.append(stage); progress('running')
            dag = definition(sources, name, invalid=problem); status = 'failed' if problem else 'success'
            parameter = ENTRY_PARAMETERS.get(problem)
            identifier = None
            if parameter is not None:
                raw = reject_workflow_parameter(
                    client, runtime, dag, 'analysis', parameter, language, min(180, max(1, int(remaining())))
                )
                check_workflow_execution_inventory(client, identity, known_executions)
                label = f'{index:02}-entry'
                receipts[label] = {**immutable(responses/(label+'.json'), raw), 'http_status': 400}
                failures.append({'problem': problem, 'language': language, 'rejection_stage': 'develop_entry',
                                 'no_execution_created': True, 'submission': receipts[label]})
            else:
                identifier = raster.submit(SubmittedLanguageClient(client, language), runtime, dag, execution_timeout=min(180, max(1, int(remaining()))))
                known_executions.append(identifier)
                raster.wait_execution(client, 'develop', identifier, remaining(), expected=status)
                response = client.request('GET', '/api/v1/develop/executions/'+identifier, (200,))
                execution = obj(response.payload, 'professional execution')
                current_execution(execution, identity, identifier, dag, runtime, language, status)
                receipts[f'{index:02}-develop'] = archive_response(responses, f'{index:02}-develop', response)
                monitor_response = client.request('GET', '/api/v1/monitor/executions/by-execution-id/'+identifier, (200,))
                monitor = obj(monitor_response.payload, 'Monitor')
                readonly.actor(monitor, identity, 'develop'); readonly.no_publication(monitor)
                if (monitor.get('execution_id') != identifier or 'tenant_id' in monitor
                    or monitor.get('status') != status): raise SuiteError('Monitor current identity/status differs')
                receipts[f'{index:02}-monitor'] = archive_response(responses, f'{index:02}-monitor', monitor_response)
                if problem:
                    diagnostic = diagnostic_runner(repository, env, identifier, problem, language, remaining())
                    expected_diagnostic = {'execution_id': identifier, 'task': 'analysis', 'problem': problem, 'language': language,
                                           'exact_cause': MESSAGES[problem][language == 'en'], 'source': 'develop_runtime_log'}
                    if diagnostic != expected_diagnostic: raise SuiteError('exact current execution diagnostic differs')
                    opposite = SubmittedLanguageClient(client, 'en' if language == 'zh-cn' else 'zh-cn')
                    reread = opposite.request('GET', '/api/v1/develop/executions/'+identifier, (200,)).payload
                    if any(reread.get(key) != execution.get(key) for key in ('error_msg', 'error_details', 'execution_config')):
                        raise SuiteError('query language rewrote stored failure')
                    failures.append({'problem': problem, 'language': language, 'execution_id': identifier, 'diagnostic': diagnostic,
                                     'rejection_stage': 'analysis_node'})
                else:
                    actual = raster.transient_result(execution); compare(actual, expectations[name])
                    if name in ('p0', 'p100') and actual['percentiles'][0]['value'] != actual['min' if name == 'p0' else 'max']:
                        raise SuiteError('percentile endpoint does not equal the corresponding statistic')
                    if name == 'p33-reversed' and actual['percentiles'][0]['value'] != cases[7]['json_result']['percentiles'][0]['value']:
                        raise SuiteError('source ordering changed the exact percentile')
                    if name in ('p0', 'p100', 'p25', 'p75', 'p33') and {k:v for k,v in actual.items() if not k.startswith('percentile')} != cases[0]['json_result']:
                        raise SuiteError('requested percentile changed original statistics')
                    cases.append({'name': name, 'execution_id': identifier, 'source_locator': sources[fixture.CASES[name]['source']],
                                  'json_result': actual, 'complete_object_verified': True})
            native = physical_runner(repository, producer_env, 'verify', remaining()); remaining(); physical_calls += 1; check_physical(native, baseline)
            if scan_ids(client): raise SuiteError('read-only statistics added a scan')
            source_name = 'complex.tif' if problem == 'complex' else fixture.CASES[name]['source']
            if readonly.graph(client, items[source_name]['id']) != graphs[source_name]: raise SuiteError('read-only statistics changed source lineage')
            for previous_id, previous_result in prior:
                previous = client.request('GET', '/api/v1/develop/executions/'+previous_id, (200,)).payload
                readonly.actor(previous, identity, 'develop')
                readonly.no_publication(previous)
                if (previous.get('execution_id') != previous_id or 'tenant_id' in previous
                    or previous.get('status') != 'success'
                    or raster.transient_result(previous) != previous_result): raise SuiteError('previous execution result changed')
                previous_checks += 1
            if not problem: prior.append((identifier, copy.deepcopy(actual)))
            immutable(directory/'statistics-expectations.json', encoded(expectations))
            stage['status'] = 'passed'
            if identifier is not None:
                stage['execution_id'] = identifier
            else:
                stage['rejection_stage'] = 'develop_entry'
            progress('running')
        check_workflow_execution_inventory(client, identity, known_executions)
        if sum(failure['rejection_stage'] == 'develop_entry' for failure in failures) != 14:
            raise SuiteError('exact Develop entry rejection count differs')
        if len(cases) != 16 or len(failures) != 24 or physical_calls != 41 or previous_checks != 504:
            raise SuiteError('all 40 calls, 41 physical checks and 504 previous-result checks are required')
        after = {name: metadata.snapshot(item['id']) for name, item in items.items()}
        immutable(directory/'source-meta-after.json', encoded(after))
        if after != before or any(readonly.graph(client, item['id']) != graphs[name] for name, item in items.items()):
            raise SuiteError('source metadata or lineage changed')
        view.check_scan_inventory(client, initializer, scan, [])
        for receipt in receipts.values():
            path = responses/receipt['path']
            if path.is_symlink() or not path.is_file() or path.stat().st_size != receipt['size_bytes'] or hashlib.sha256(path.read_bytes()).hexdigest() != receipt['sha256']:
                raise SuiteError('previous original response bytes changed')
        immutable(directory/'statistics-responses-manifest.json', encoded(receipts))
        remaining()
    except BaseException as primary:
        if stages and stages[-1]['status'] == 'running': stages[-1]['status'] = 'failed'
        operation_deadline = deadline-1
        try:
            if metadata is not None:
                metadata.cleanup()
        except BaseException as cleanup_error:
            progress('failed')
            detail = str(primary) if isinstance(primary, SuiteError) else type(primary).__name__
            raise SuiteError('statistics failed: '+detail+'; metadata Grant cleanup also failed: '
                             +type(cleanup_error).__name__) from primary
        progress('failed'); raise

    operation_deadline = deadline-1
    try:
        metadata.cleanup()
        remaining(); progress('passed'); remaining()
    except BaseException:
        progress('failed'); raise
    elapsed_ms = round((time.monotonic()-started)*1000)
    return {'schema_version': 'addp.raster-statistics-percentile-workflow/v1', 'suite': SUITE, 'result': 'passed',
            'run_id': env['ADDP_ONLINE_TEST_RUN_ID'], 'identity': identity, 'source_preparation_identity': source_identity,
            'metadata_evidence': metadata.path.name, 'cases': cases, 'failed_parameters': failures, 'sources': sources,
            'source_scan_execution_id': scan, 'source_scan_identity': scan_identity, 'physical': native, 'oracle_receipt': oracle_receipt,
            'raw_response_receipts': receipts, 'physical_verification_calls': physical_calls,
            'previous_result_rechecks': previous_checks, 'elapsed_ms': elapsed_ms, 'budget_ms': 600000,
            'no_resource_outputs_or_derive': True, 'only_source_scan_verified': True, 'source_unchanged': True}


def main():
    env = dict(os.environ)
    result = run_scenario(Path(__file__).resolve().parents[2], env,
        DiagnosticClient(env['GATEWAY_URL'], env['ADDP_ONLINE_TEST_USER_ACCESS_TOKEN'], 30, env['ADDP_ONLINE_ARTIFACT_DIR']))
    immutable(Path(env['ADDP_ONLINE_ARTIFACT_DIR'])/'statistics-percentile-workflow.json', encoded(result))
    print(json.dumps(result, ensure_ascii=False, allow_nan=False))


if __name__ == '__main__':
    try: main()
    except Exception as error:
        print(f'whole-raster statistics acceptance failed: {error if isinstance(error, SuiteError) else type(error).__name__}', file=sys.stderr)
        raise SystemExit(1)
