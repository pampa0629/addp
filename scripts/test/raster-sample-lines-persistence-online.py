#!/usr/bin/env python3
"""Sixteen GeoPackages, 56 exact failures, 1032 GeoPackage checks, fixed 600s."""
from __future__ import annotations
import copy
from datetime import datetime, timedelta, timezone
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

base = importlib.import_module('scripts.test.raster-statistics-percentile-workflow-online')
sampling = importlib.import_module('scripts.test.raster-sample-points-persistence-online')
fixture = importlib.import_module('business.scripts.online-raster-sample-lines-fixture')
lineage = importlib.import_module('scripts.utils.online_raster_lineage')
def source_edges(client, identifier):
    graph = obj(client.request('GET', f'/api/v1/meta/lineage/graph?subject_kind=data_item&item_id={identifier}&direction=downstream', (200,)).payload, 'source graph')
    if graph.get('truncated') is not False: raise SuiteError('source graph is incomplete')
    return sorted(json.dumps(edge, sort_keys=True) for edge in array(graph.get('edges'), 'edges')
                  if edge.get('status') == 'active' and edge.get('relation_kind') == 'derive')
raster, support, readonly = base.raster, base.support, base.readonly
obj, array, positive, SuiteError = base.obj, base.array, base.positive, base.SuiteError
SUITE, FAILURES = fixture.SUITE, fixture.FAILURES
SubmittedLanguageClient, BudgetClient = base.SubmittedLanguageClient, base.BudgetClient
encoded, immutable, archive_response = base.encoded, base.immutable, base.archive_response
MESSAGES = {'band_zero': ('点位栅格采样必须显式选择有效的一基数据波段', 'Raster point sampling requires an explicit valid one-based data band'), 'band_high': ('点位栅格采样必须显式选择有效的一基数据波段', 'Raster point sampling requires an explicit valid one-based data band'), 'band_boolean': ('点位栅格采样必须显式选择有效的一基数据波段', 'Raster point sampling requires an explicit valid one-based data band'), 'band_string': ('点位栅格采样必须显式选择有效的一基数据波段', 'Raster point sampling requires an explicit valid one-based data band'), 'band_null': ('点位栅格采样必须显式选择有效的一基数据波段', 'Raster point sampling requires an explicit valid one-based data band'), 'alpha': ('点位栅格采样不能选择alpha作为数据波段', 'Raster point sampling cannot select alpha as data'), 'method_null': ('沿线栅格采样方法必须为cell或bilinear', 'Raster line sampling method must be cell or bilinear'), 'method_unknown': ('沿线栅格采样方法必须为cell或bilinear', 'Raster line sampling method must be cell or bilinear'), 'spacing_zero': ('沿线采样间距须为可精确表示的有限正实数米值，不能为布尔值', 'Line sampling spacing must be a representable finite positive real number of metres, not a boolean'), 'spacing_negative': ('沿线采样间距须为可精确表示的有限正实数米值，不能为布尔值', 'Line sampling spacing must be a representable finite positive real number of metres, not a boolean'), 'spacing_boolean': ('沿线采样间距须为可精确表示的有限正实数米值，不能为布尔值', 'Line sampling spacing must be a representable finite positive real number of metres, not a boolean'), 'spacing_string': ('沿线采样间距须为可精确表示的有限正实数米值，不能为布尔值', 'Line sampling spacing must be a representable finite positive real number of metres, not a boolean'), 'spacing_null': ('沿线采样间距须为可精确表示的有限正实数米值，不能为布尔值', 'Line sampling spacing must be a representable finite positive real number of metres, not a boolean'), 'spacing_list': ('沿线采样间距须为可精确表示的有限正实数米值，不能为布尔值', 'Line sampling spacing must be a representable finite positive real number of metres, not a boolean'), 'id_geometry': ('沿线采样须显式指定现有非几何、非空且唯一的标量编号字段', 'Line sampling requires an explicit existing non-geometry, non-null unique scalar identifier field'), 'id_null': ('沿线采样须显式指定现有非几何、非空且唯一的标量编号字段', 'Line sampling requires an explicit existing non-geometry, non-null unique scalar identifier field'), 'id_unknown': ('沿线采样须显式指定现有非几何、非空且唯一的标量编号字段', 'Line sampling requires an explicit existing non-geometry, non-null unique scalar identifier field'), 'id_duplicate': ('沿线采样须显式指定现有非几何、非空且唯一的标量编号字段', 'Line sampling requires an explicit existing non-geometry, non-null unique scalar identifier field'), 'different_crs': ('线与栅格须具有相同明确的二维投影CRS及相同已知有限正水平线性单位', 'Lines and raster require the same explicit two-dimensional projected CRS with matching known finite positive horizontal linear units'), 'geographic': ('线与栅格须具有相同明确的二维投影CRS及相同已知有限正水平线性单位', 'Lines and raster require the same explicit two-dimensional projected CRS with matching known finite positive horizontal linear units'), 'point': ('沿线栅格采样仅接受非空、有效、有限XY的二维非零长度LineString', 'Raster line sampling requires non-empty valid finite XY nonzero-length two-dimensional LineStrings'), 'polygon': ('沿线栅格采样仅接受非空、有效、有限XY的二维非零长度LineString', 'Raster line sampling requires non-empty valid finite XY nonzero-length two-dimensional LineStrings'), 'multiline': ('沿线栅格采样仅接受非空、有效、有限XY的二维非零长度LineString', 'Raster line sampling requires non-empty valid finite XY nonzero-length two-dimensional LineStrings'), 'zero_line': ('沿线栅格采样仅接受非空、有效、有限XY的二维非零长度LineString', 'Raster line sampling requires non-empty valid finite XY nonzero-length two-dimensional LineStrings'), 'z_line': ('沿线栅格采样仅接受非空、有效、有限XY的二维非零长度LineString', 'Raster line sampling requires non-empty valid finite XY nonzero-length two-dimensional LineStrings'), 'collision_distance': ('沿线采样结果字段不能覆盖原字段或活动几何列', 'Line sampling result columns must not overwrite source fields or active geometry'), 'collision_value': ('沿线采样结果字段不能覆盖原字段或活动几何列', 'Line sampling result columns must not overwrite source fields or active geometry'), 'collision_status': ('沿线采样结果字段不能覆盖原字段或活动几何列', 'Line sampling result columns must not overwrite source fields or active geometry')}
vector_persistence=importlib.import_module('scripts.utils.online_vector_persistence')

ENTRY_PARAMETERS = {
    **dict.fromkeys(('band_boolean', 'band_null', 'band_string'), 'band'),
    'id_null': 'id_field',
    'method_null': 'method',
    **dict.fromkeys(('spacing_boolean', 'spacing_list', 'spacing_null', 'spacing_string'), 'spacing_metres'),
}

class DiagnosticClient(base.DiagnosticClient):
    diagnostic_name = 'raster-sample-lines-submission-error.json'
    diagnostic_schema = 'addp.raster-sample-lines-submission-diagnostic/v1'

def case_inputs(name):return [fixture.CASES[name][1],fixture.CASES[name][0]]
def definition(sources,parent,name,*,invalid=None,language='zh-cn'):
 if name not in fixture.CASES or invalid not in(None,*FAILURES)or language not in('zh-cn','en')or(invalid and name!='cell.gpkg'):raise SuiteError('unknown exact line sampling case')
 raster,vector,mode,method,spacing=fixture.CASES[name]
 if invalid in('different_crs','geographic','point','polygon','multiline','zero_line','z_line','collision_distance','collision_value','collision_status'):vector=invalid.replace('_','-')+'.gpkg'
 if invalid=='geographic':raster='geographic.tif'
 if invalid=='id_duplicate':vector='duplicate.gpkg'
 tasks=[{'id':'values','operator':'raster_load','depends_on':[],'params':{'locator':sources[raster]}},{'id':'lines','operator':'load','depends_on':[],'params':{'locator':sources[vector]}}]
 params={'input_raster':{'$ref':'values'},'input_gdf':{'$ref':'lines'},'band':2,'id_field':'source_row','spacing_metres':spacing,'method':method}
 if invalid and invalid.startswith('band_'):params['band']={'zero':0,'high':99,'boolean':True,'string':'2','null':None}[invalid[5:]]
 if invalid=='alpha':params['band']=3
 if invalid=='method_null':params['method']=None
 if invalid=='method_unknown':params['method']='nearest'
 if invalid and invalid.startswith('spacing_'):params['spacing_metres']={'zero':0,'negative':-1,'boolean':True,'string':'1','null':None,'list':[1]}[invalid[8:]]
 if invalid=='id_geometry':params['id_field']='shape'
 if invalid in('id_null','id_unknown'):params['id_field']=None if invalid=='id_null'else'absent'
 tasks.append({'id':'sample','operator':'raster_sample_lines','depends_on':['values','lines'],'params':params})
 tasks.append({'id':'save','operator':'save','depends_on':['sample'],'params':{'input_df':{'$ref':'sample'},'target_parent_locator':parent,'target_name':f'failed-{invalid}-{language}.gpkg'if invalid else name,'mode':'fail'}})
 return {'tasks':tasks}

def expected_lineage(sources,name,target):
 inputs=[{'port':'input.'+role,'locator':sources[source]}for role,source in zip(('lines','values'),case_inputs(name))]
 return {'schema_version':'addp.lineage-facts/v1','inputs':inputs,'outputs':[{'port':'output.save','locator':target,'write_mode':'create'}],
 'operations':[{'kind':'derive','operator':'save','input_ports':[v['port']for v in inputs],'output_ports':['output.save']}]}

def validate_preview(preview,expected,name):
 if not isinstance(preview,dict)or preview.get('type')!='FeatureCollection'or len(array(preview.get('features'),'features'))!=len(expected):raise SuiteError('complete point projection differs')
 for feature,wanted in zip(preview['features'],expected):
  geometry=obj(feature.get('geometry'),'geometry')
  if feature.get('type')!='Feature'or geometry.get('type')!='Point'or geometry.get('coordinates')!=wanted['geometry_coordinates']:raise SuiteError('exact point projection/order differs')
  try:fixture.validate_properties(obj(feature.get('properties'),'properties'),wanted['properties'],name)
  except fixture.FixtureError as error:raise SuiteError(str(error))from error

def check_physical(value, sources, previous, anchor, names):
    if (value.get('runtime_workspaces_removed') is not True or value.get('publication_staging_empty') is not True
        or type(value.get('runtime_business_mounts')) is not int or value['runtime_business_mounts'] != 0
        or value.get('full_source_pixels_verified') is not True or value.get('full_source_vectors_verified') is not True
        or type(value.get('full_gpkg_checks')) is not int or value['full_gpkg_checks'] != len(names)
        or value.get('oracle_sha256') != anchor or value.get('sources') != sources
        or set(obj(value.get('targets'), 'physical targets')) != set(names)):
        raise SuiteError('complete source/GeoPackage/count/cache/cleanup evidence differs')
    cache=obj(value.get('archived_oracle'),'original frozen oracle')
    if set(cache)!={fixture.ORACLE}or cache[fixture.ORACLE].get('sha256')!=anchor or cache[fixture.ORACLE].get('path')!='raster-sample-lines-oracle/'+fixture.ORACLE or type(cache[fixture.ORACLE].get('size_bytes'))is not int or cache[fixture.ORACLE]['size_bytes']<=0:raise SuiteError('frozen oracle archive differs')
    archives = obj(value.get('archived_gpkgs'), 'original GeoPackages')
    if set(archives) != set(names) or set(obj(value.get('archived_sources'), 'original sources')) != set(fixture.SOURCES): raise SuiteError('archive inventory differs')
    for source, fact in sources.items():
        if (type(fact.get('size_bytes')) is not int or fact['size_bytes'] <= 0 or not isinstance(fact.get('sha256'), str)
            or not re.fullmatch('[0-9a-f]{64}', fact['sha256']) or value['archived_sources'][source] != {'path': 'raster-sample-lines-sources/'+source, **fact}): raise SuiteError('original source hash/size differs')
    for name, fact in value['targets'].items():
        storage_ids = fact.get('storage_fids')
        storage_column = fact.get('storage_fid_column')
        if (fact.get('independent_storage_fid_verified') is not True
            or not isinstance(storage_column,str) or not storage_column
            or storage_column.casefold() in {field.casefold() for field,_ in fixture.schema(name)}
            or not isinstance(storage_ids,list) or any(type(identifier) is not int for identifier in storage_ids)
            or len(set(storage_ids)) != fact.get('feature_count') or len(storage_ids) != fact.get('feature_count')):
            raise SuiteError('independent unique storage FID proof differs')
        if (fact.get('complete_geometry_attributes_statistics_verified') is not True or fact.get('schema')!=[list(v) for v in fixture.schema(name)]
            or fact.get('crs')!='EPSG:'+str(fixture.vector_crs(fixture.CASES[name][1])) or not isinstance(fact.get('layer_name'),str) or not fact['layer_name']
            or type(fact.get('feature_count')) is not int or fact['feature_count']<0
            or type(fact.get('size_bytes')) is not int or fact['size_bytes']<=0
            or not isinstance(fact.get('sha256'),str) or not re.fullmatch('[0-9a-f]{64}',fact['sha256'])
            or archives[name]!={'path':'raster-sample-lines-gpkgs/'+name,**{k:fact[k] for k in ('size_bytes','sha256')}}):raise SuiteError('full GeoPackage schema/size/hash/archive proof differs')
        if name in previous and fact!=previous[name]:raise SuiteError('previous complete GeoPackage changed')

def validate_item(item,fact,name,expected_rows):
    sizes=vector_persistence.validate_item(item,fact,name)
    if fact['feature_count']!=len(expected_rows):raise SuiteError('GeoPackage feature count differs')
    return sizes

def fixture_call(repository, env, action, names, timeout):
    if action not in ('oracle', 'verify', 'cleanup-oracle'): raise SuiteError('unknown oracle action')
    result = subprocess.run([sys.executable, 'business/scripts/online-raster-sample-lines-fixture.py', action, *names],
                            cwd=repository, env=dict(env), capture_output=True, text=True, timeout=min(150, timeout))
    if result.returncode: raise SuiteError('independent point sampling GeoPackage verification failed: '+result.stderr[-1000:])
    return obj(json.loads(result.stdout), 'point sampling physical evidence')

def current(execution, identity, identifier, dag, runtime, language, status):
    readonly.actor(execution, identity, 'develop'); readonly.execution_snapshot(execution, dag, runtime)
    if 'tenant_id' in execution:
        raise SuiteError('public Develop receipt exposes tenant_id')
    if (execution.get('execution_id') != identifier or execution.get('task_type') != 'workflow'
        or execution.get('status') != status or execution['execution_config'].get('display_language') != language):
        raise SuiteError('current execution identity/status/language differs')


# Exact v3 diagnostic bindings for the fixed node rejection matrix.
LINE_NODE_GROUPS = {
    'operator_raster_sample_band': ('band', {'band_zero', 'band_high'}),
    'operator_raster_sample_alpha': ('band', {'alpha'}),
    'operator_raster_line_sample_method': ('method', {'method_unknown'}),
    'operator_raster_line_sample_spacing': ('spacing_metres', {'spacing_zero', 'spacing_negative'}),
    'operator_raster_line_sample_id': ('id_field', {'id_geometry', 'id_unknown', 'id_duplicate'}),
    'operator_raster_line_sample_geometry': ('input_gdf', {'point', 'polygon', 'multiline', 'zero_line', 'z_line'}),
    'operator_raster_line_sample_crs': ('', {'different_crs', 'geographic'}),
    'operator_raster_line_sample_columns': ('input_gdf', {'collision_distance', 'collision_value', 'collision_status'}),
}


def node_diagnostic(problem, dag):
    node_index, = (index for index, task in enumerate(dag['tasks'], 1) if task['id'] == 'sample')
    (reason, parameter), = ((code, key) for code, (key, problems) in LINE_NODE_GROUPS.items() if problem in problems)
    operator = {'operator_id': 'raster_sample_lines', 'node_index': node_index}
    if parameter:
        operator['parameter'] = parameter
    return {'schema_version': 'addp.execution-failure/v3', 'stage': 'execution',
            'reason': reason, 'operator': operator}


def run_scenario(repository, env, client, physical_runner=fixture_call, lineage_reader=lineage.read_current,
                 *, failed_reader=lineage.read_failed_execution,
                 inventory_reader=lineage.check_execution_inventory):
    env = dict(env); started = time.monotonic(); budget = float(env.get('ADDP_ONLINE_TEST_TIMEOUT_SECONDS', '600'))
    if not math.isfinite(budget) or budget != 600: raise SuiteError('line sampling business budget must be exactly 600 seconds')
    source_expiry = (datetime.now(timezone.utc) + timedelta(seconds=budget)).replace(microsecond=0)
    def cleanup_remaining():
        left = budget-(time.monotonic()-started)
        if left <= 0: raise SuiteError('line sampling business budget exhausted')
        return left
    def remaining():
        left = cleanup_remaining()-50
        if left <= 0: raise SuiteError('line sampling business budget exhausted')
        return left
    client = BudgetClient(client, remaining); directory = Path(env['ADDP_ONLINE_ARTIFACT_DIR']); directory.mkdir(parents=True, exist_ok=True)
    stages = []; primary = cleanup_error = report = publication = None
    terminal_dir = directory/'raster-sample-lines-terminal-responses'
    terminal_dir.mkdir()
    terminal_evidence = {}

    def capture(label, response):
        receipt = archive_response(terminal_dir, label, response)
        terminal_evidence[label] = {**receipt, 'path': str(terminal_dir.relative_to(directory) / receipt['path'])}

    def wait_with_evidence(identifier, label, expected):
        return raster.wait_execution(client, 'develop', identifier, remaining(), expected=expected,
                                     on_terminal_response=lambda response: capture(label+'-develop', response))

    def monitor_with_evidence(identifier, label):
        response = client.request('GET', '/api/v1/monitor/executions/by-execution-id/'+identifier, (200,))
        capture(label+'-monitor', response)
        return response.payload

    def progress(status):
        (directory/'raster-sample-lines-progress.json').write_bytes(encoded({'suite': SUITE, 'result': status,
            'budget_ms': 600000, 'elapsed_ms': round((time.monotonic()-started)*1000), 'stages': stages}))
    try:
        tenant = positive(env['ADDP_ONLINE_TEST_TENANT_ID'], 'tenant')
        if tenant <= 1: raise SuiteError('line sampling acceptance forbids default tenant')
        identity = raster.validate_identity(client, tenant, required_permissions=raster.EDITOR_PERMISSIONS)
        engine = positive(env['ADDP_ONLINE_RASTER_SAMPLE_LINES_NFS_ENGINE_ID'], 'NFS engine')
        scopes = {name: f'addp://engine/{engine}/path/{name}?type=file' for name in fixture.SOURCES}
        principal = int(identity['principal_id'])
        publication = sampling.SamplingFilePublication(env, client, tenant, principal, engine, directory, remaining, cleanup_remaining, fixture)
        scan = publication.prepare(scopes, expires_at=source_expiry)
        items = {name: support.find_fixture_item(client, engine, name, 'line sampling source') for name in fixture.SOURCES}
        sources = {name: scopes[name]+f'&item_id={items[name]["id"]}' for name in fixture.SOURCES}
        source_scan_identity = base.validate_scan(raster.wait_execution(publication.issuer, 'meta', scan, remaining()), scan, None, tenant, int(publication.grants.operator), engine)
        source_snapshots = {name: publication.meta_snapshot(item['id'], name, 'basic') for name, item in items.items()}
        before = {name: visible for name, (visible, _) in source_snapshots.items()}
        source_facts_before = {name: facts for name, (_, facts) in source_snapshots.items()}
        immutable(directory/'source-meta-before.json', encoded(before))
        immutable(directory/'source-meta-facts-before.json', encoded(source_facts_before))
        selected = [v for v in array(client.request('GET', '/api/v1/develop/workflow-engines', (200,)).payload, 'runtimes')
                    if v.get('engine_type') == 'geopython_workflow' and v.get('connection_status') == 'online']
        if len(selected) != 1: raise SuiteError('exactly one same-source product Runtime is required')
        runtime = positive(selected[0].get('id'), 'Runtime'); parent = f'addp://engine/{engine}/path/outputs?type=directory'
        baseline = physical_runner(repository, env, 'oracle', [], remaining()); remaining()
        anchor = baseline.get('oracle_sha256'); expected = obj(baseline.get('expectations'), 'independent expectations')
        if set(expected) != set(fixture.CASES) or not isinstance(anchor, str) or not re.fullmatch('[0-9a-f]{64}', anchor): raise SuiteError('sixteen frozen independent expectations required')
        expected = copy.deepcopy(expected); env['ADDP_ONLINE_RASTER_SAMPLE_LINES_ORACLE_SHA256'] = anchor
        immutable(directory/'raster-sample-lines-expectations.json', encoded(expected))
        check_physical(baseline, baseline.get('sources'), {}, anchor, [])
        for name in fixture.SOURCES:
            if source_facts_before[name]['size_bytes'] != baseline['sources'][name]['size_bytes']:
                raise SuiteError(f'physical/Meta source size differs for {name}')
        publication.check_scan_inventory([scan], [], 'unexpected source initialization scan')
        physical_calls, full_checks = 1, 0; cases, failures, names, scans, previous = [], [], [], [], {}
        for index, name in enumerate(fixture.CASES, 1):
            stages.append({'case': name, 'status': 'running'}); progress('running')
            language = 'zh-cn' if index % 2 else 'en'; dag = definition(sources, parent, name); target = parent.replace('/outputs?type=directory', '/outputs/'+name+'?type=file')
            identifier = raster.submit(SubmittedLanguageClient(client, language), runtime, dag, execution_timeout=min(180, max(1, int(remaining()))))
            publication.approve(identifier, 'outputs/'+name)
            label = f'success-{index:02d}'
            execution = wait_with_evidence(identifier, label, 'success')
            current(execution, identity, identifier, dag, runtime, language, 'success')
            wanted = expected_lineage(sources, name, target)
            evidence = lineage.collect(env, SUITE, identifier, name, wanted, execution, tenant, int(identity['principal_id']), dag, lineage_reader); remaining()
            facts = sampling.validate_publication(execution, engine, name, target)
            lineage.validate(facts, wanted, public=True)
            proof = publication.produced(identifier, 'outputs/'+name)
            output_scan = proof['scan_execution_id']
            if output_scan in scans: raise SuiteError('duplicate automatic GeoPackage scan')
            scans.append(output_scan)
            scanned = raster.wait_execution(client, 'meta', output_scan, remaining())
            scan_identity = base.validate_scan(scanned, output_scan, identifier, tenant, principal, engine)
            if scanned.get('source') != 'develop' or scanned['scan_context'].get('scan_depth') != 'basic':
                raise SuiteError('output identification did not use the formal production basic scan')
            monitor = monitor_with_evidence(identifier, label)
            readonly.actor(monitor, identity, 'develop')
            if monitor.get('execution_id') != identifier or 'tenant_id' in monitor or monitor.get('status') != 'success' or obj(monitor.get('metadata'), 'metadata').get('lineage_facts') != facts: raise SuiteError('Monitor current output lineage differs')
            names.append(name); native = physical_runner(repository, env, 'verify', names, remaining()); remaining()
            check_physical(native, baseline['sources'], previous, anchor, names); previous = copy.deepcopy(native['targets'])
            physical_calls += 1; full_checks += len(names)
            item0 = support.find_fixture_item(client, engine, 'outputs/'+name, 'GeoPackage')
            item, item_facts = publication.meta_snapshot(item0['id'], 'outputs/'+name, 'basic')
            if item_facts['size_bytes'] != native['targets'][name]['size_bytes']:
                raise SuiteError('formal production item or physical registered size differs')
            immutable(directory/('target-'+name+'-basic-public.json'), encoded(item))
            immutable(directory/('target-'+name+'-basic-meta.json'), encoded(item_facts))
            cases.append({'name': name, 'execution_id': identifier, 'target_item_id': item['id'], 'target_locator': target,
                          'automatic_scan_execution_id': output_scan, 'scan_identity': scan_identity, 'lineage_evidence': evidence, 'physical': native['targets'][name]})
            stages[-1]['status'] = 'passed'; progress('running')
        # The production scan binds the exact DataItem. One separate scoped
        # enrichment checks the original layer/native field metadata for all 16.
        enriched = support.wait_for_meta_scan(publication.issuer, engine, time.monotonic()+remaining(),
            depth='deep', scope={'targets': [case['target_locator'] for case in cases]})
        enriched_identity = base.validate_scan(
            raster.wait_execution(publication.issuer, 'meta', enriched, remaining()), enriched, None,
            tenant, int(publication.grants.operator), engine)
        target_snapshots = {}
        for case in cases:
            name = case['name']
            item, item_facts = publication.meta_snapshot(case['target_item_id'], 'outputs/'+name, 'deep')
            target_snapshots[case['target_item_id']] = (item, item_facts)
            case['size_evidence'] = validate_item(item_facts, case['physical'], name, expected[name])
            immutable(directory/('target-'+name+'-public-before.json'), encoded(item))
            immutable(directory/('target-'+name+'-meta-before.json'), encoded(item_facts))
            case['lineage'] = [raster.wait_lineage(client, items[name]['id'], case['target_item_id'], case['execution_id'], remaining()) for name in case_inputs(case['name'])]
        preparation_scans = [scan, enriched]
        publication.check_scan_inventory(preparation_scans, scans, 'unexpected automatic scan inventory')
        edges = {name: source_edges(client, item['id']) for name, item in items.items()}
        known_executions = [case['execution_id'] for case in cases]
        for problem in FAILURES:
            for language in ('zh-cn', 'en'):
                stages.append({'problem': problem, 'language': language, 'status': 'running'}); progress('running')
                dag = definition(sources, parent, 'cell.gpkg', invalid=problem, language=language)
                failure = {'problem': problem, 'language': language, 'no_publication_or_scan_or_lineage': True}
                parameter = ENTRY_PARAMETERS.get(problem)
                if parameter is not None:
                    raw = base.reject_workflow_parameter(
                        client, runtime, dag, 'sample', parameter, language, min(180, max(1, int(remaining())))
                    )
                    inventory_reader(env, tenant, known_executions)
                    remaining()
                    receipt = immutable(directory/f'entry-{problem}-{language}.json', raw)
                    failure.update(rejection_stage='develop_entry', no_execution_created=True,
                                   submission={**receipt, 'http_status': 400})
                else:
                    identifier = raster.submit(SubmittedLanguageClient(client, language), runtime, dag, execution_timeout=min(180, max(1, int(remaining()))))
                    known_executions.append(identifier)
                    publication.approve(identifier, 'outputs/'+dag['tasks'][-1]['params']['target_name'])
                    label = f'node-{problem}-{language}'
                    execution = wait_with_evidence(identifier, label, 'failed')
                    current(execution, identity, identifier, dag, runtime, language, 'failed')
                    details = obj(execution.get('error_details'), 'Develop error details')
                    diagnostic = node_diagnostic(problem, dag)
                    if (details.get('category') != 'execution_failed' or details.get('code') != 'develop.workflow.invalid_params'
                        or details.get('diagnostic') != diagnostic):
                        raise SuiteError('wrong exact failure task/cause')
                    cause = MESSAGES[problem][language == 'en']
                    failed_identity = failed_reader(env, identifier, tenant, principal, dag, expected_message=cause)
                    if failed_identity.get('localized_message_matches') is not True:
                        raise SuiteError('stored sample node message differs from its submitted language')
                    remaining()
                    readonly.no_publication(execution)
                    monitor = monitor_with_evidence(identifier, label)
                    readonly.actor(monitor, identity, 'develop'); readonly.no_publication(monitor)
                    if monitor.get('execution_id') != identifier or 'tenant_id' in monitor or monitor.get('status') != 'failed' or obj(monitor.get('error_details'), 'Monitor error') != details: raise SuiteError('Monitor failed identity/category differs')
                    queried = SubmittedLanguageClient(client, 'en' if language == 'zh-cn' else 'zh-cn').request('GET', '/api/v1/develop/executions/'+identifier, (200,)).payload
                    if base.stored_failure_snapshot(queried) != base.stored_failure_snapshot(execution):
                        raise SuiteError('query language rewrote stored failure')
                    failure.update(rejection_stage='sample_node', execution_id=identifier,
                                   diagnostic=diagnostic, exact_cause=cause, internal_execution_identity=failed_identity)
                publication.check_scan_inventory(preparation_scans, scans, 'failed execution added scan')
                if any(source_edges(client, item['id']) != edges[name] for name, item in items.items()): raise SuiteError('failed execution added derived lineage')
                native = physical_runner(repository, env, 'verify', names, remaining()); remaining(); check_physical(native, baseline['sources'], previous, anchor, names)
                physical_calls += 1; full_checks += len(names)
                if parameter is None:
                    full_name = publication.unresolved[identifier]
                    if publication.grants.production_grant(engine, full_name, identifier, expires_at=source_expiry) is not None:
                        raise SuiteError('failed execution produced an initial read Grant')
                    publication.unresolved.pop(identifier)
                failures.append(failure)
                stages[-1]['status'] = 'passed'; progress('running')
        inventory_reader(env, tenant, known_executions)
        remaining()
        if sum(failure['rejection_stage'] == 'develop_entry' for failure in failures) != 18:
            raise SuiteError('exact Develop entry rejection count differs')
        if len(cases) != 16 or len(failures) != 56 or full_checks != 1032 or physical_calls != 73: raise SuiteError('all 16 successes, 56 failures, 1032 GeoPackage checks and 73 physical calls required')
        if len(terminal_evidence) != 108:
            raise SuiteError('108 original Develop and Monitor terminal responses required')
        targets_after = {case['target_item_id']: publication.meta_snapshot(case['target_item_id'], 'outputs/'+case['name'], 'deep')
                         for case in cases}
        immutable(directory/'target-public-after.json', encoded({key: visible for key, (visible, _) in targets_after.items()}))
        immutable(directory/'target-meta-after.json', encoded({key: facts for key, (_, facts) in targets_after.items()}))
        if targets_after != target_snapshots:
            raise SuiteError('target metadata changed')
        sources_after = {name: publication.meta_snapshot(item['id'], name, 'basic') for name, item in items.items()}
        immutable(directory/'source-meta-after.json', encoded({name: visible for name, (visible, _) in sources_after.items()}))
        immutable(directory/'source-meta-facts-after.json', encoded({name: facts for name, (_, facts) in sources_after.items()}))
        if sources_after != source_snapshots:
            raise SuiteError('source metadata changed')
        lineage.verify_archive(env, SUITE, cases); remaining()
        immutable(directory/'raster-sample-lines-expectations.json', encoded(expected))
        report = {'schema_version': 'addp.'+SUITE+'/v1', 'suite': SUITE, 'result': 'passed', 'identity': identity,
                  'run_id': env['ADDP_ONLINE_TEST_RUN_ID'], 'sources': sources, 'runtime_engine_id': runtime,
                  'source_scan_execution_id': scan, 'source_scan_identity': source_scan_identity, 'target_enrichment_scan': enriched_identity,
                  'cases': cases, 'failed_parameters': failures, 'full_target_checks': full_checks, 'physical_verification_calls': physical_calls,
                  'terminal_evidence': terminal_evidence,
                  'physical': native, 'archived_gpkgs': native['archived_gpkgs'], 'source_unchanged': True,'source_meta_unchanged':True,'target_meta_unchanged':True,'oracle_sha256': anchor}
    except BaseException as error: primary = error
    finally:
        try:
            if publication is not None:
                publication.close()
        except BaseException as error: cleanup_error = error
        try:
            removed = physical_runner(repository, env, 'cleanup-oracle', [], cleanup_remaining()); cleanup_remaining()
            if removed.get('oracle_cache_removed') is not True: raise SuiteError('oracle cleanup proof missing')
        except BaseException as error:
            if cleanup_error is None: cleanup_error = error
    if primary is not None:
        progress('failed')
        if cleanup_error is not None: raise SuiteError(str(primary)+'; grant or oracle cleanup also failed: '+type(cleanup_error).__name__) from primary
        raise primary
    if cleanup_error is not None: progress('failed'); raise cleanup_error
    if datetime.now(timezone.utc) >= source_expiry:
        progress('failed')
        raise SuiteError('source Grant cleanup was not confirmed before its expiry')
    report['oracle_cache_removed'] = True; report['grant_cleanup'] = publication.evidence['cleanup']
    cleanup_remaining(); progress('passed'); cleanup_remaining()
    report.update(elapsed_ms=round((time.monotonic()-started)*1000), business_budget_ms=600000)
    if report['elapsed_ms'] > 600000: raise SuiteError('business budget exceeded')
    return report

def main():
    env = dict(os.environ)
    report = run_scenario(Path(__file__).resolve().parents[2], env, DiagnosticClient(env['GATEWAY_URL'], env['ADDP_ONLINE_TEST_USER_ACCESS_TOKEN'], 30, env['ADDP_ONLINE_ARTIFACT_DIR']))
    (Path(env['ADDP_ONLINE_ARTIFACT_DIR'])/'raster-sample-lines-persistence.json').write_bytes(encoded(report)); print(json.dumps(report, ensure_ascii=False, sort_keys=True))

if __name__ == '__main__':
    try: main()
    except Exception as error:
        detail = str(error) if isinstance(error, (SuiteError, sampling.registration.MetadataGrantError)) else type(error).__name__
        print(f'Line sampling persistence acceptance failed: {detail}', file=sys.stderr); raise SystemExit(1)
