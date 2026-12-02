#!/usr/bin/env python3
"""Sixteen complete CSVs, 98 exact failures, 1704 real CSV rereads, fixed 600s."""
from __future__ import annotations
import copy
import hashlib
import importlib
import json
import math
import os
from pathlib import Path
from types import SimpleNamespace
import re
import subprocess
import sys
import time

base = importlib.import_module('scripts.test.raster-statistics-percentile-workflow-online')
legacy = importlib.import_module('scripts.test.raster-zonal-statistics-persistence-online')
fixture = importlib.import_module('business.scripts.online-raster-zonal-weighted-stddev-fixture')
lineage = importlib.import_module('scripts.utils.online_raster_lineage')
def source_edges(client, identifier):
    graph = obj(client.request('GET', f'/api/v1/meta/lineage/graph?subject_kind=data_item&item_id={identifier}&direction=downstream', (200,)).payload, 'source graph')
    if graph.get('truncated') is not False: raise SuiteError('source graph is incomplete')
    return sorted(json.dumps(edge, sort_keys=True) for edge in array(graph.get('edges'), 'edges')
                  if edge.get('status') == 'active' and edge.get('relation_kind') == 'derive')
raster, support, readonly = base.raster, base.support, base.readonly
obj, array, positive, SuiteError = base.obj, base.array, base.positive, base.SuiteError
SUITE, FAILURES = fixture.SUITE, fixture.FAILURES
view = importlib.import_module('scripts.test.raster-viewshed-persistence-online')
CLEANUP_RESERVE_SECONDS = 45


class PreparedMetadata(view.PreparedViewshedMetadata):
    prefix = 'zonal-weighted-stddev'
    suite = SUITE
    fixture = SimpleNamespace(SOURCES=fixture.SOURCES, TARGETS=tuple(fixture.CASES))

    def file_contract(self,name):
        if name.endswith('.csv'):
            return 'table','csv',('single',)
        return super().file_contract(name)


SubmittedLanguageClient, BudgetClient = base.SubmittedLanguageClient, base.BudgetClient
encoded, immutable, archive_response = base.encoded, base.immutable, base.archive_response
MESSAGES = {}
PAIR = ('weights_raster和weights_band必须同时显式提供且不能为null', 'weights_raster and weights_band must be explicitly provided together and cannot be null')
COVERAGE = ('分区有效且数值有效的位置必须具有有效且有限的权重，不能补零', 'Every valid value in a valid zone must have a valid finite weight; missing weights cannot be filled with zero')
WEIGHT_GRID = ('权重栅格必须与数值和分区栅格具有相同尺寸、完整网格及语义等价CRS', 'The weight raster must match the value and zone rasters in dimensions, complete grid and equivalent CRS')
MESSAGES.update({name: PAIR for name in FAILURES[:5]})
MESSAGES['percentile_conflict'] = ('栅格分区统计的权重与percentiles参数不能同时提供','Zonal statistics weights and percentiles cannot be provided together')
MESSAGES['negative_weight'] = ('分区有效且数值有效的位置的权重必须非负','Weights at valid values in valid zones must be nonnegative')
MESSAGES.update({name: COVERAGE for name in FAILURES[7:12]})
for role in ('values','zones','weights'):
    MESSAGES.update({role+'_band_'+suffix: (('栅格分区权重必须显式选择有效的一基数据波段','Zonal weights require a valid explicit one-based data band') if role == 'weights' else ('band must be a valid one-based index',)*2) for suffix in ('zero','high','boolean','string')})
    MESSAGES[role+'_alpha'] = ('栅格分区权重必须选择数据波段，不能选择alpha','Zonal weights require a data band, not alpha') if role == 'weights' else ('Zonal statistics require data bands, not alpha',)*2
    MESSAGES[role+'_complex'] = ('栅格分区权重不支持所选复数数据或复数alpha','Zonal weights do not support selected complex data or complex alpha') if role == 'weights' else ('Complex-valued bands are not supported by numeric analysis',)*2
MESSAGES.update({name: WEIGHT_GRID for name in FAILURES[31:37]})
MESSAGES['zones_shifted'] = ('Raster grids must match; use raster_align before combining rasters',)*2
MESSAGES.update({name: ('floating classification values must be exact safe integers',)*2 for name in ('fractional_zone','unsafe_zone')})
MESSAGES['overflow_zone'] = ('classification values must fit signed Int64',)*2

MESSAGES.update({name: ('include_weighted_stddev必须是布尔值','include_weighted_stddev must be a boolean') for name in FAILURES[40:48]})
MESSAGES['enabled_without_weights'] = ('启用加权总体标准差必须显式提供weights_raster和weights_band','Weighted population standard deviation requires explicit weights_raster and weights_band')


ENTRY_PARAMETERS = {
    'band_null': 'weights_band',
    'both_null': 'weights_raster',
    'flag_fraction': 'include_weighted_stddev',
    'flag_list': 'include_weighted_stddev',
    'flag_null': 'include_weighted_stddev',
    'flag_object': 'include_weighted_stddev',
    'flag_one': 'include_weighted_stddev',
    'flag_string_false': 'include_weighted_stddev',
    'flag_string_true': 'include_weighted_stddev',
    'flag_zero': 'include_weighted_stddev',
    'raster_null': 'weights_raster',
    'values_band_boolean': 'band',
    'values_band_string': 'band',
    'weights_band_boolean': 'weights_band',
    'weights_band_string': 'weights_band',
    'zones_band_boolean': 'zones_band',
    'zones_band_string': 'zones_band',
}

class DiagnosticClient(base.DiagnosticClient):
    diagnostic_name = 'zonal-weighted-stddev-submission-error.json'
    diagnostic_schema = 'addp.raster-zonal-weighted-stddev-submission-diagnostic/v1'

def case_inputs(name): return [n for n in fixture.CASES[name] if n is not None]

def definition(sources, parent, name, *, invalid=None, language='zh-cn'):
    if name not in fixture.CASES or invalid not in (None,*FAILURES) or language not in ('zh-cn','en') or (invalid and name != 'coverage.csv'):
        raise SuiteError('unknown exact zonal weighted stddev case')
    v,z,w = fixture.CASES[name]
    if invalid:
        v,z,w='even.tif','small-zones.tif','ones.tif'
        if invalid in FAILURES[6:12]: w=invalid+'.tif'
        if invalid in FAILURES[31:37]: w=invalid+'.tif'
        if invalid == 'zones_shifted': z='shifted-zones.tif'
        if invalid in ('fractional_zone','unsafe_zone','overflow_zone'): z=invalid.replace('_','-')+'.tif'
        if invalid == 'values_complex': v='complex.tif'
        if invalid == 'zones_complex': z='complex.tif'
        if invalid == 'weights_complex': w='complex.tif'
    inputs=[('values',v),('zones',z)]+([('weights',w)] if w else [])
    tasks=[{'id':role,'operator':'raster_load','depends_on':[],'params':{'locator':sources[source]}} for role,source in inputs]
    zone_ref,weight_ref,zb,wb='zones','weights',2,2
    if name == 'zones-reclassified.csv' and not invalid:
        tasks.append({'id':'classes','operator':'raster_reclassify','depends_on':['zones'],'params':{'input_raster':{'$ref':'zones'},'band':2,'rules':fixture.class_rules()}})
        zone_ref,zb='classes',1
    if name == 'weights-reclassified.csv' and not invalid:
        tasks.append({'id':'masses','operator':'raster_reclassify','depends_on':['weights'],'params':{'input_raster':{'$ref':'weights'},'band':2,'rules':fixture.weight_rules()}})
        weight_ref,wb='masses',1
    params={'input_raster':{'$ref':'values'},'zones_raster':{'$ref':zone_ref},'band':2,'zones_band':zb}
    if w: params.update(weights_raster={'$ref':weight_ref},weights_band=wb)
    if name != 'control-default.csv' or invalid: params['include_weighted_stddev'] = True if invalid else fixture.enabled(name)
    if invalid in FAILURES[40:48]:
        params['include_weighted_stddev'] = dict(flag_null=None,flag_zero=0,flag_one=1,flag_fraction=.5,flag_string_true='true',flag_string_false='false',flag_list=[],flag_object={})[invalid]
    if invalid == 'enabled_without_weights':
        params.pop('weights_raster'); params.pop('weights_band')
    if invalid in FAILURES[:6]:
        if invalid == 'only_raster': params.pop('weights_band')
        if invalid == 'only_band': params.pop('weights_raster')
        if invalid in ('raster_null','both_null'): params['weights_raster']=None
        if invalid in ('band_null','both_null'): params['weights_band']=None
        if invalid == 'percentile_conflict': params['percentiles']=[50]
    if invalid and '_band_' in invalid:
        role,suffix=invalid.split('_band_'); params[{'values':'band','zones':'zones_band','weights':'weights_band'}[role]]={'zero':0,'high':99,'boolean':True,'string':'2'}[suffix]
    if invalid in ('values_alpha','zones_alpha','weights_alpha'): params[{'values_alpha':'band','zones_alpha':'zones_band','weights_alpha':'weights_band'}[invalid]]=3
    tasks.append({'id':'analysis','operator':'raster_zonal_statistics','depends_on':list(dict.fromkeys(['values',zone_ref]+([weight_ref] if w else []))),'params':params})
    tasks.append({'id':'save','operator':'save','depends_on':['analysis'],'params':{'input_df':{'$ref':'analysis'},'target_parent_locator':parent,'target_name':f'failed-{invalid}-{language}.csv' if invalid else name,'mode':'fail'}})
    return {'tasks':tasks}

def expected_lineage(sources, name, target):
    inputs=[{'port':'input.'+role,'locator':sources[source]} for role,source in zip(('values','zones','weights'),case_inputs(name))]
    inputs.sort(key=lambda value:value['port'])
    return {'schema_version':'addp.lineage-facts/v1','inputs':inputs,'outputs':[{'port':'output.save','locator':target,'write_mode':'create'}],
        'operations':[{'kind':'derive','operator':'save','input_ports':sorted(v['port'] for v in inputs),'output_ports':['output.save']}]}

def validate_preview(preview, expected, name):
    schema = [{'name': key, 'type': 'int64' if i < 4 else 'Float64'} for i, key in enumerate(fixture.columns(name))]
    if (not isinstance(preview, dict) or preview.get('type') != 'pandas_dataframe' or preview.get('schema') != schema
        or type(preview.get('row_count')) is not int or preview['row_count'] != len(expected)
        or type(preview.get('preview_limit')) is not int or preview['preview_limit'] != 50
        or type(preview.get('truncated')) is not bool or preview['truncated'] != (len(expected) > 50)):
        raise SuiteError('bounded table preview differs')
    # The existing DataFrame JSON projection uses double_precision=15.
    # Complete CSV values remain checked against the unrounded independent oracle.
    displayed = copy.deepcopy(expected[:50])
    for row in displayed:
        for key in ('min', 'max'):
            if row[key] is not None and abs(row[key]) >= 1e16: row[key] = float(format(row[key], '.15g'))
    actual = legacy.checked_preview_rows(array(preview.get('preview_rows'), 'preview rows'), displayed, schema)
    if fixture.all_one(name):
        for row,wanted in zip(actual,displayed):
            for new,old in (('weighted_sum','sum'),('weighted_mean','mean'),('weighted_stddev','stddev')):
                if row.get(new) != row.get(old): raise SuiteError('all-one JSON projection differs from original')
                wanted[new] = row[old]
    for row,wanted in zip(actual,displayed):
        for key in fixture.WEIGHT_COLUMNS:
            if key in wanted and wanted[key] is not None:
                if type(row.get(key)) not in (int,float) or not math.isfinite(row[key]) or not math.isclose(row[key],wanted[key],rel_tol=1e-14,abs_tol=5e-15): raise SuiteError('bounded JSON weighted preview differs')
                row[key] = wanted[key]
    try: fixture.validate_records(actual, displayed, name)
    except fixture.FixtureError as error: raise SuiteError(str(error)) from error

def check_physical(value, sources, previous, anchor, names):
    if (value.get('runtime_workspaces_removed') is not True or value.get('full_source_pixels_verified') is not True
        or type(value.get('full_csv_checks')) is not int or value['full_csv_checks'] != len(names)
        or value.get('oracle_sha256') != anchor or value.get('sources') != sources
        or set(obj(value.get('targets'), 'physical targets')) != set(names)):
        raise SuiteError('complete source/CSV/count/cache/cleanup evidence differs')
    archives = obj(value.get('archived_csvs'), 'original CSVs')
    if set(archives) != set(names) or set(obj(value.get('archived_sources'), 'original sources')) != set(fixture.SOURCES): raise SuiteError('archive inventory differs')
    for source, fact in sources.items():
        if (type(fact.get('size_bytes')) is not int or fact['size_bytes'] <= 0 or not isinstance(fact.get('sha256'), str)
            or not re.fullmatch('[0-9a-f]{64}', fact['sha256']) or value['archived_sources'][source] != {'path': 'zonal-weighted-stddev-sources/'+source, **fact}): raise SuiteError('original source hash/size differs')
    for name, fact in value['targets'].items():
        if (fact.get('complete_table_verified') is not True or fact.get('schema') != fixture.columns(name)
            or type(fact.get('row_count')) is not int or fact['row_count'] < 0
            or type(fact.get('size_bytes')) is not int or fact['size_bytes'] <= 0
            or not isinstance(fact.get('sha256'), str) or not re.fullmatch('[0-9a-f]{64}', fact['sha256'])
            or archives[name] != {'path': 'zonal-weighted-stddev-csvs/'+name, **{k: fact[k] for k in ('size_bytes', 'sha256')}}): raise SuiteError('full CSV schema/size/hash/archive proof differs')
        if name in previous and fact != previous[name]: raise SuiteError('previous complete CSV changed')

def validate_item(item, fact, name, expected_rows):
    if (type(item.get('size_bytes')) is not int or item['size_bytes'] <= 0 or item['size_bytes'] != fact['size_bytes']
        or not item.get('scanned_at') or item.get('item_type') != 'file' or item.get('full_name') != 'outputs/'+name
        or obj(obj(item.get('attributes'), 'attributes').get('item'), 'item').get('format') != 'csv'
        or fact['row_count'] != len(expected_rows)):
        raise SuiteError('CSV physical/Meta positive size or identity differs')
    return {'physical_size_bytes': fact['size_bytes'], 'meta_size_bytes': item['size_bytes']}

def invalid_diagnostic(repository, env, identifier, problem, language, timeout):
    cause = MESSAGES[problem][language == 'en']; root = Path(env.get('ADDP_RUNTIME_LOG_ROOT', repository/'logs/runtime'))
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
                    return {'execution_id': identifier, 'task': 'analysis', 'problem': problem, 'language': language, 'exact_cause': cause, 'source': 'develop_runtime_log'}
        time.sleep(min(1, max(0, deadline-time.monotonic())))
    raise SuiteError('missing exact zonal weighted stddev task and cause')

def fixture_call(repository, env, action, names, timeout):
    if action not in ('oracle', 'verify', 'cleanup-oracle'): raise SuiteError('unknown oracle action')
    result = subprocess.run([sys.executable, 'business/scripts/online-raster-zonal-weighted-stddev-fixture.py', action, *names],
                            cwd=repository, env=dict(env), capture_output=True, text=True, timeout=min(150, timeout))
    if result.returncode: raise SuiteError('independent zonal CSV verification failed: '+result.stderr[-1000:])
    return obj(json.loads(result.stdout), 'zonal physical evidence')

def current(execution, identity, identifier, dag, runtime, language, status):
    readonly.actor(execution, identity, 'develop'); readonly.execution_snapshot(execution, dag, runtime)
    if 'tenant_id' in execution:
        raise SuiteError('public Develop receipt exposes tenant_id')
    if (execution.get('execution_id') != identifier or execution.get('task_type') != 'workflow'
        or execution.get('status') != status or execution['execution_config'].get('display_language') != language):
        raise SuiteError('current execution identity/status/language differs')

def run_scenario(repository, env, client, physical_runner=fixture_call, diagnostic_runner=invalid_diagnostic, lineage_reader=lineage.read_current,
                 *, failed_reader=lineage.read_failed_execution,
                 inventory_reader=lineage.check_execution_inventory):
    env = dict(env); budget = float(env.get('ADDP_ONLINE_TEST_TIMEOUT_SECONDS', '600'))
    deadline = float(env.get('ADDP_ONLINE_ZONAL_WEIGHTED_STDDEV_DEADLINE', 'nan'))
    if not math.isfinite(budget) or budget != 600:
        raise SuiteError('zonal weighted stddev business budget must be exactly 600 seconds')
    if not 0 < deadline-time.monotonic() <= budget:
        raise SuiteError('zonal statistics requires the fixed Online business deadline')
    started = deadline-budget
    operation_deadline = deadline-CLEANUP_RESERVE_SECONDS
    producer_env = {key:value for key,value in env.items() if key!='ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN'}

    def remaining():
        left = operation_deadline-time.monotonic()
        if left <= 0: raise SuiteError('zonal weighted stddev business budget exhausted')
        return left
    client = BudgetClient(client, remaining); directory = Path(env['ADDP_ONLINE_ARTIFACT_DIR']); directory.mkdir(parents=True, exist_ok=True)
    responses = directory/'zonal-weighted-stddev-terminal-responses'
    responses.mkdir()
    stages = []; primary = cleanup_error = report = metadata = None
    metadata_cleanup_error = None
    def progress(status):
        (directory/'zonal-weighted-stddev-progress.json').write_bytes(encoded({'suite': SUITE, 'result': status,
            'budget_ms': 600000, 'elapsed_ms': round((time.monotonic()-started)*1000), 'stages': stages}))
    try:
        tenant = positive(env['ADDP_ONLINE_TEST_TENANT_ID'], 'tenant')
        if tenant <= 1: raise SuiteError('zonal acceptance forbids default tenant')
        identity = raster.validate_identity(client, tenant, required_permissions=raster.EDITOR_PERMISSIONS)
        engine = positive(env['ADDP_ONLINE_ZONAL_WEIGHTED_STDDEV_NFS_ENGINE_ID'], 'NFS engine')
        scopes = {name: f'addp://engine/{engine}/path/{name}?type=file' for name in fixture.SOURCES}
        initializer, source_identity = view.source_scan_client(env, client, identity, remaining)
        scan = support.wait_for_meta_scan(initializer, engine, operation_deadline, scope={'targets': list(scopes.values())})
        scanned = raster.wait_execution(initializer, 'meta', scan, remaining())
        source_scan_identity = base.validate_scan(scanned, scan, None, tenant, int(source_identity['principal_id']), engine)
        immutable(directory/'meta-source-scan.json', encoded(scanned))
        view.check_scan_inventory(client, initializer, scan, [])
        metadata = PreparedMetadata(env, client, engine, identity, scan, remaining,
                                    grant_remaining=lambda:deadline-time.monotonic())
        items = {name: metadata.find(name) for name in fixture.SOURCES}
        sources = {name: scopes[name]+f'&item_id={items[name]["id"]}' for name in fixture.SOURCES}
        before = {name: metadata.snapshot(item['id']) for name,item in items.items()}
        immutable(directory/'source-meta-before.json',encoded(before))
        selected = [v for v in array(client.request('GET', '/api/v1/develop/workflow-engines', (200,)).payload, 'runtimes')
                    if v.get('engine_type') == 'geopython_workflow' and v.get('connection_status') == 'online']
        if len(selected) != 1: raise SuiteError('exactly one same-source product Runtime is required')
        runtime = positive(selected[0].get('id'), 'Runtime'); parent = f'addp://engine/{engine}/path/outputs?type=directory'
        baseline = physical_runner(repository, producer_env, 'oracle', [], remaining()); remaining()
        anchor = baseline.get('oracle_sha256'); expected = obj(baseline.get('expectations'), 'independent expectations')
        if set(expected) != set(fixture.CASES) or not isinstance(anchor, str) or not re.fullmatch('[0-9a-f]{64}', anchor): raise SuiteError('sixteen frozen independent expectations required')
        expected = copy.deepcopy(expected); producer_env['ADDP_ONLINE_ZONAL_WEIGHTED_STDDEV_ORACLE_SHA256'] = anchor
        immutable(directory/'zonal-weighted-stddev-expectations.json', encoded(expected))
        check_physical(baseline, baseline.get('sources'), {}, anchor, [])
        for name in fixture.SOURCES:
            if type(before[name].get('size_bytes')) is not int or before[name]['size_bytes'] != baseline['sources'][name]['size_bytes']: raise SuiteError('physical/Meta source size differs')
        physical_calls, full_checks = 1, 0; cases, failures, names, scans, previous = [], [], [], [], {}
        target_metadata_before = {}
        for index, name in enumerate(fixture.CASES, 1):
            stages.append({'case': name, 'status': 'running'}); progress('running')
            language = 'zh-cn' if index % 2 else 'en'; dag = definition(sources, parent, name); target = parent.replace('/outputs?type=directory', '/outputs/'+name+'?type=file')
            identifier = raster.submit(SubmittedLanguageClient(client, language), runtime, dag, execution_timeout=min(180, max(1, int(remaining()))))
            label = f'{index:02}'
            execution = base.archive_develop_terminal(client, identifier, remaining(), responses, label+'-develop')
            current(execution, identity, identifier, dag, runtime, language, 'success')
            wanted = expected_lineage(sources, name, target)
            evidence = lineage.collect(env, SUITE, identifier, name, wanted, execution, tenant, int(identity['principal_id']), dag, lineage_reader); remaining()
            facts, output_scan, result = legacy.validate_success(execution, [value['locator'] for value in wanted['inputs']], target)
            lineage.validate(facts, wanted, public=True); validate_preview(result.get('final_result'), expected[name], name)
            if output_scan == scan or output_scan in scans: raise SuiteError('duplicate automatic CSV scan')
            scans.append(output_scan)
            scan_identity = base.validate_scan(raster.wait_execution(client, 'meta', output_scan, remaining()), output_scan, identifier, tenant, int(identity['principal_id']), engine)
            monitor_response = client.request('GET', '/api/v1/monitor/executions/by-execution-id/'+identifier, (200,))
            archive_response(responses, label+'-monitor', monitor_response)
            monitor = monitor_response.payload
            readonly.actor(monitor, identity, 'develop')
            if monitor.get('execution_id') != identifier or 'tenant_id' in monitor or monitor.get('status') != 'success' or obj(monitor.get('metadata'), 'metadata').get('lineage_facts') != facts: raise SuiteError('Monitor current output lineage differs')
            names.append(name); native = physical_runner(repository, producer_env, 'verify', names, remaining()); remaining()
            check_physical(native, baseline['sources'], previous, anchor, names); previous = copy.deepcopy(native['targets'])
            physical_calls += 1; full_checks += len(names)
            item0 = metadata.find('outputs/'+name, binding={'execution':identifier,'scan':output_scan,'locator':target})
            item = metadata.snapshot(item0['id'])
            size = validate_item(item, native['targets'][name], name, expected[name])
            target_metadata_before[name] = copy.deepcopy(item)
            cases.append({'name': name, 'execution_id': identifier, 'target_item_id': item['id'], 'target_locator': target,
                          'automatic_scan_execution_id': output_scan, 'scan_identity': scan_identity, 'size_evidence': size, 'lineage_evidence': evidence, 'physical': native['targets'][name]})
            stages[-1]['status'] = 'passed'; progress('running')
        for case in cases:
            case['lineage'] = [{'source_item_id':items[name]['id'],'target_item_id':case['target_item_id'],
                                'execution_id':case['execution_id']} for name in case_inputs(case['name'])]
        view.collect_public_lineage(client, [relation for case in cases for relation in case['lineage']], remaining)
        view.check_scan_inventory(client, initializer, scan, scans)
        edges = {name: source_edges(client, item['id']) for name, item in items.items()}
        known_executions = [case['execution_id'] for case in cases]
        for problem in FAILURES:
            for language in ('zh-cn', 'en'):
                stages.append({'problem': problem, 'language': language, 'status': 'running'}); progress('running')
                dag = definition(sources, parent, 'coverage.csv', invalid=problem, language=language)
                failure = {'problem': problem, 'language': language, 'no_publication_or_scan_or_lineage': True}
                parameter = ENTRY_PARAMETERS.get(problem)
                if parameter is not None:
                    issue = {}
                    if parameter == 'weights_raster':
                        issue = {'issue_code': 'raster_reference_required',
                                 'issue_message': '算子 raster_zonal_statistics 的栅格输入 weights_raster 必须引用当前工作流的栅格端口'}
                    if problem == 'both_null':
                        issue['additional_issues'] = (('weights_band', 'parameter_type_invalid', None),)
                    raw = base.reject_workflow_parameter(
                        client, runtime, dag, 'analysis', parameter, language, min(180, max(1, int(remaining()))), **issue
                    )
                    inventory_reader(env, tenant, known_executions)
                    remaining()
                    receipt = immutable(directory / f'entry-{problem}-{language}.json', raw)
                    failure.update(rejection_stage='develop_entry', no_execution_created=True,
                                   submission={**receipt, 'http_status': 400})
                else:
                    identifier = raster.submit(SubmittedLanguageClient(client, language), runtime, dag, execution_timeout=min(180, max(1, int(remaining()))))
                    known_executions.append(identifier)
                    label = f'failed-{problem}-{language}'
                    execution = base.archive_develop_terminal(client, identifier, remaining(), responses, label+'-develop', expected='failed')
                    current(execution, identity, identifier, dag, runtime, language, 'failed')
                    if obj(execution.get('error_details'), 'error details').get('category') != 'execution_failed': raise SuiteError('wrong failure category')
                    failed_identity = failed_reader(env, identifier, tenant, int(identity['principal_id']), dag)
                    remaining()
                    diagnostic = diagnostic_runner(repository, producer_env, identifier, problem, language, remaining()); remaining()
                    if diagnostic != {'execution_id': identifier, 'task': 'analysis', 'problem': problem, 'language': language, 'exact_cause': MESSAGES[problem][language == 'en'], 'source': 'develop_runtime_log'}: raise SuiteError('wrong exact failure task/cause')
                    readonly.no_publication(execution)
                    monitor_response = client.request('GET', '/api/v1/monitor/executions/by-execution-id/'+identifier, (200,))
                    archive_response(responses, label+'-monitor', monitor_response)
                    monitor = monitor_response.payload
                    readonly.actor(monitor, identity, 'develop'); readonly.no_publication(monitor)
                    if monitor.get('execution_id') != identifier or 'tenant_id' in monitor or monitor.get('status') != 'failed' or obj(monitor.get('error_details'), 'Monitor error').get('category') != 'execution_failed': raise SuiteError('Monitor failed identity/category differs')
                    queried = SubmittedLanguageClient(client, 'en' if language == 'zh-cn' else 'zh-cn').request('GET', '/api/v1/develop/executions/'+identifier, (200,)).payload
                    if any(queried.get(key) != execution.get(key) for key in ('error_msg', 'error_details', 'execution_config')): raise SuiteError('query language rewrote stored failure')
                    failure.update(rejection_stage='analysis_node', execution_id=identifier,
                                   diagnostic=diagnostic, internal_execution_identity=failed_identity)
                if base.scan_ids(client) != sorted(scans): raise SuiteError('failed execution added scan')
                if any(source_edges(client, item['id']) != edges[name] for name, item in items.items()): raise SuiteError('failed execution added derived lineage')
                native = physical_runner(repository, producer_env, 'verify', names, remaining()); remaining(); check_physical(native, baseline['sources'], previous, anchor, names)
                physical_calls += 1; full_checks += len(names)
                failures.append(failure)
                stages[-1]['status'] = 'passed'; progress('running')
        inventory_reader(env, tenant, known_executions)
        remaining()
        if sum(failure['rejection_stage'] == 'develop_entry' for failure in failures) != 34:
            raise SuiteError('exact Develop entry rejection count differs')
        if len(cases) != 16 or len(failures) != 98 or full_checks != 1704 or physical_calls != 115: raise SuiteError('all 16 successes, 98 failures, 1704 CSV checks and 115 physical calls required')
        source_metadata_after = {name: metadata.snapshot(item['id']) for name,item in items.items()}
        target_metadata_after = {name: metadata.snapshot(item['id']) for name,item in target_metadata_before.items()}
        immutable(directory/'source-meta-after.json',encoded(source_metadata_after))
        immutable(directory/'target-meta-after.json',encoded(target_metadata_after))
        if source_metadata_after != before: raise SuiteError('source metadata changed')
        if target_metadata_after != target_metadata_before: raise SuiteError('target metadata changed')
        view.check_scan_inventory(client, initializer, scan, scans)
        lineage.verify_archive(env, SUITE, cases); remaining()
        immutable(directory/'zonal-weighted-stddev-expectations.json', encoded(expected))
        report = {'schema_version': 'addp.'+SUITE+'/v1', 'suite': SUITE, 'result': 'passed', 'identity': identity,
                  'run_id': env['ADDP_ONLINE_TEST_RUN_ID'], 'sources': sources, 'runtime_engine_id': runtime,
                  'source_scan_execution_id': scan, 'source_scan_identity': source_scan_identity, 'metadata_evidence': metadata.path.name,
                  'cases': cases, 'failed_parameters': failures, 'full_target_checks': full_checks, 'physical_verification_calls': physical_calls,
                  'physical': native, 'archived_csvs': native['archived_csvs'], 'source_unchanged': True, 'oracle_sha256': anchor}
    except BaseException as error: primary = error
    finally:
        operation_deadline = deadline-1
        if metadata is not None:
            try: metadata.cleanup()
            except BaseException as error: metadata_cleanup_error = error
        try:
            removed = physical_runner(repository, producer_env, 'cleanup-oracle', [], remaining()); remaining()
            if removed.get('oracle_cache_removed') is not True: raise SuiteError('oracle cleanup proof missing')
        except BaseException as error: cleanup_error = error
    if metadata_cleanup_error is not None:
        if cleanup_error is None:
            cleanup_error = metadata_cleanup_error
        else:
            cleanup_error = SuiteError(f'metadata and oracle cleanup failed: {type(metadata_cleanup_error).__name__}/{type(cleanup_error).__name__}')
    if primary is not None:
        progress('failed')
        if cleanup_error is not None: raise SuiteError(str(primary)+'; oracle cleanup also failed: '+type(cleanup_error).__name__) from primary
        raise primary
    if cleanup_error is not None: progress('failed'); raise cleanup_error
    report['oracle_cache_removed'] = True; remaining(); progress('passed'); remaining()
    report.update(elapsed_ms=round((time.monotonic()-started)*1000), business_budget_ms=600000)
    if report['elapsed_ms'] > 600000: raise SuiteError('business budget exceeded')
    return report

def main():
    env = dict(os.environ)
    report = run_scenario(Path(__file__).resolve().parents[2], env, DiagnosticClient(env['GATEWAY_URL'], env['ADDP_ONLINE_TEST_USER_ACCESS_TOKEN'], 30, env['ADDP_ONLINE_ARTIFACT_DIR']))
    (Path(env['ADDP_ONLINE_ARTIFACT_DIR'])/'zonal-weighted-stddev-persistence.json').write_bytes(encoded(report)); print(json.dumps(report, ensure_ascii=False, sort_keys=True))

if __name__ == '__main__':
    try: main()
    except Exception as error:
        print(f'Zonal weighted stddev persistence acceptance failed: {error if isinstance(error, SuiteError) else type(error).__name__}', file=sys.stderr); raise SystemExit(1)
