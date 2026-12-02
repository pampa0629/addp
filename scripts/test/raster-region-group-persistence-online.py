#!/usr/bin/env python3
"""Sixteen original COGs and two CSVs, 36 accurate failures, 819 full output rereads, fixed 600s."""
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

base = importlib.import_module('scripts.test.raster-statistics-percentile-workflow-online')
fixture = importlib.import_module('business.scripts.online-raster-region-group-fixture')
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
    prefix = 'region-group'
    suite = SUITE
    fixture = fixture

    def file_contract(self,name):
        if name.endswith('.csv'):
            return 'table','csv',('single',)
        return super().file_contract(name)


SubmittedLanguageClient, BudgetClient = base.SubmittedLanguageClient, base.BudgetClient
encoded, immutable, archive_response = base.encoded, base.immutable, base.archive_response
MESSAGES={'band_zero': ('连通斑块编号必须显式选择有效的一基数据波段', 'Raster region grouping requires an explicit valid one-based data band'), 'band_high': ('连通斑块编号必须显式选择有效的一基数据波段', 'Raster region grouping requires an explicit valid one-based data band'), 'band_bool': ('连通斑块编号必须显式选择有效的一基数据波段', 'Raster region grouping requires an explicit valid one-based data band'), 'band_string': ('连通斑块编号必须显式选择有效的一基数据波段', 'Raster region grouping requires an explicit valid one-based data band'), 'band_null': ('连通斑块编号必须显式选择有效的一基数据波段', 'Raster region grouping requires an explicit valid one-based data band'), 'band_list': ('连通斑块编号必须显式选择有效的一基数据波段', 'Raster region grouping requires an explicit valid one-based data band'), 'connectivity_zero': ('连通斑块编号必须显式选择整数4或8邻接', 'Raster region grouping requires explicit integer connectivity 4 or 8'), 'connectivity_three': ('连通斑块编号必须显式选择整数4或8邻接', 'Raster region grouping requires explicit integer connectivity 4 or 8'), 'connectivity_bool': ('连通斑块编号必须显式选择整数4或8邻接', 'Raster region grouping requires explicit integer connectivity 4 or 8'), 'connectivity_string': ('连通斑块编号必须显式选择整数4或8邻接', 'Raster region grouping requires explicit integer connectivity 4 or 8'), 'connectivity_null': ('连通斑块编号必须显式选择整数4或8邻接', 'Raster region grouping requires explicit integer connectivity 4 or 8'), 'connectivity_list': ('连通斑块编号必须显式选择整数4或8邻接', 'Raster region grouping requires explicit integer connectivity 4 or 8'), 'alpha': ('连通斑块编号不能选择alpha作为数据波段', 'Raster region grouping cannot use an alpha band as data'), 'fractional': ('连通斑块编号的有效分类必须为安全范围内的精确整数', 'Raster region grouping valid classes must be exact integers within the safe range'), 'unsafe_positive': ('连通斑块编号的有效分类必须为安全范围内的精确整数', 'Raster region grouping valid classes must be exact integers within the safe range'), 'unsafe_negative': ('连通斑块编号的有效分类必须为安全范围内的精确整数', 'Raster region grouping valid classes must be exact integers within the safe range'), 'int64': ('连通斑块编号的有效分类必须为安全范围内的精确整数', 'Raster region grouping valid classes must be exact integers within the safe range'), 'uint64': ('连通斑块编号的有效分类必须为安全范围内的精确整数', 'Raster region grouping valid classes must be exact integers within the safe range')}

ENTRY_PARAMETERS = {
    'band_bool': 'band',
    'band_list': 'band',
    'band_null': 'band',
    'band_string': 'band',
    'connectivity_bool': 'connectivity',
    'connectivity_list': 'connectivity',
    'connectivity_null': 'connectivity',
    'connectivity_string': 'connectivity',
}


class DiagnosticClient(base.DiagnosticClient):
    diagnostic_name='region-submission-error.json'
    diagnostic_schema='addp.raster-region-group-submission-diagnostic/v1'

def case_inputs(name):return [fixture.CASES[name][0]]

def definition(sources,parent,name,*,invalid=None,language='zh-cn'):
    if name not in fixture.TARGETS or language not in('zh-cn','en')or invalid not in(None,*FAILURES)or invalid and name!='four.cog.tif':raise SuiteError('unknown exact region case')
    source,connectivity,stage=fixture.CASES[name];band=2
    if invalid:
        source={'fractional':'fractional.tif','unsafe_positive':'unsafe-positive.tif','unsafe_negative':'unsafe-negative.tif','int64':'int64.tif','uint64':'uint64.tif'}.get(invalid,source)
        if invalid.startswith('band_'):band={'band_zero':0,'band_high':99,'band_bool':True,'band_string':'2','band_null':None,'band_list':[]}[invalid]
        elif invalid.startswith('connectivity_'):connectivity={'connectivity_zero':0,'connectivity_three':3,'connectivity_bool':True,'connectivity_string':'4','connectivity_null':None,'connectivity_list':[]}[invalid]
        elif invalid=='alpha':band=4
    tasks=[{'id':'source','operator':'raster_load','depends_on':[],'params':{'locator':sources[source]}}];prior='source'
    if stage=='reclassify':
        tasks.append({'id':'classes','operator':'raster_reclassify','depends_on':['source'],'params':{'input_raster':{'$ref':'source'},'band':2,'rules':fixture.class_rules()}});prior='classes';band=1
    tasks.append({'id':'region','operator':'raster_region_group','depends_on':[prior],'params':{'input_raster':{'$ref':prior},'band':band,'connectivity':connectivity}})
    if name.endswith('.csv'):
        tasks.extend([{'id':'statistics','operator':'raster_zonal_statistics','depends_on':['source','region'],'params':{'input_raster':{'$ref':'source'},'zones_raster':{'$ref':'region'},'band':2,'zones_band':1}},
            {'id':'save','operator':'save','depends_on':['statistics'],'params':{'input_df':{'$ref':'statistics'},'target_parent_locator':parent,'target_name':name,'mode':'fail'}}])
    else:tasks.append({'id':'save','operator':'raster_save','depends_on':['region'],'params':{'input_raster':{'$ref':'region'},'target_parent_locator':parent,'target_name':f'failed-{invalid}-{language}.cog.tif'if invalid else name,'write_mode':'create','profile':'cog','blocksize':128,'overview_resampling':'nearest'}})
    return {'tasks':tasks}

def expected_lineage(sources,name,target):
    return {'schema_version':'addp.lineage-facts/v1','inputs':[{'port':'input.source','locator':sources[case_inputs(name)[0]]}],
        'outputs':[{'port':'output.save','locator':target,'write_mode':'create'}],
        'operations':[{'kind':'derive','operator':'save'if name.endswith('.csv')else'raster_save','input_ports':['input.source'],'output_ports':['output.save']}]}

def validate_success(execution,sources,target,mode,expectation,resource_type='file'):
    if not target.split('?')[0].endswith('.csv'):return validate_cog_success(execution,sources,target,mode,expectation,resource_type)
    if execution.get('outputs')!={'save':{'resource':{'locator':target,'type':'file','write_mode':'create'}}}:raise SuiteError('exact CSV output identity differs')
    metadata=obj(execution.get('metadata'),'metadata');facts=obj(metadata.get('lineage_facts'),'lineage');result=obj(metadata.get('result'),'result')
    scans=array(result.get('meta_scan_runs'),'scans')
    if len(scans)!=1 or scans[0].get('status')!='submitted'or scans[0].get('target_locator')!=target or not isinstance(scans[0].get('execution_id'),str)or not scans[0]['execution_id']:raise SuiteError('exact CSV automatic scan differs')
    return facts,scans[0]['execution_id']

def validate_table_preview(preview,name,physical):
    schema=[{'name':key,'type':'int64'if i<4 else'Float64'}for i,key in enumerate(fixture.COLUMNS)]
    for row in array(preview.get('preview_rows'),'CSV preview rows'):
        if set(row)!=set(fixture.COLUMNS)or any(type(row[k])is not int for k in fixture.COLUMNS[:4])or any(isinstance(row[k],bool)or not isinstance(row[k],(int,float))or not math.isfinite(row[k])for k in fixture.COLUMNS[4:]):raise SuiteError('CSV preview numeric types differ')
    if (not isinstance(preview,dict)or preview.get('type')!='pandas_dataframe'or preview.get('schema')!=schema
        or type(preview.get('row_count'))is not int or preview['row_count']!=physical['row_count']
        or type(preview.get('preview_limit'))is not int or preview['preview_limit']!=50
        or preview.get('truncated')is not(physical['row_count']>50)or preview.get('preview_rows')!=physical['preview_rows']):raise SuiteError('CSV preview differs from complete independent table')

def validate_cog_success(execution,sources,target,mode,expectation,resource_type='file'):
    if expectation['extent_srid']:
        return raster.validate_success(execution,sources,target,mode,expectation,resource_type=resource_type)
    # The common located-raster checker requires six transform entries. Preserve
    # this suite's explicit missing-location facts rather than fabricate a grid.
    metadata=obj(execution.get('metadata'),'Develop metadata');result=obj(metadata.get('result'),'result')
    resource=obj(obj(obj(execution.get('outputs'),'outputs').get('save'),'save').get('resource'),'resource')
    if resource!={'locator':target,'type':resource_type,'write_mode':mode}:raise SuiteError('unlocated output identity differs')
    facts=obj(metadata.get('lineage_facts'),'lineage facts')
    if (facts.get('schema_version')!='addp.lineage-facts/v1' or [v.get('locator')for v in array(facts.get('inputs'),'inputs')]!=sources
        or array(facts.get('outputs'),'outputs')!=[{'port':'output.save','locator':target,'write_mode':mode}]):raise SuiteError('unlocated exact lineage differs')
    artifact=obj(result.get('final_result'),'artifact')
    expected={'artifact_type':'raster','format':'tiff','profile':'cog','width':expectation['width'],'height':expectation['height'],'band_count':1,'source_crs':'','extent_srid':0,'transform':[]}
    if any(artifact.get(k)!=v for k,v in expected.items()):raise SuiteError('missing artifact location facts were fabricated')
    bands=array(artifact.get('bands'),'bands')
    if len(bands)!=1 or bands[0].get('dtype')!='Float64' or bands[0].get('nodata_is_nan')is not True or bands[0].get('nodata')is not None:raise SuiteError('unlocated band encoding differs')
    def public(value):
        if isinstance(value,dict):
            if {'access_plan','connection_info','access_key','secret_key','password','path','workspace'}&value.keys():raise SuiteError('private fields in unlocated artifact')
            for item in value.values():public(item)
        elif isinstance(value,list):
            for item in value:public(item)
    public(artifact)
    scans=array(result.get('meta_scan_runs'),'automatic scans')
    if len(scans)!=1 or scans[0].get('status')!='submitted' or scans[0].get('target_locator')!=target or not isinstance(scans[0].get('execution_id'),str)or not scans[0]['execution_id']:raise SuiteError('unlocated exact automatic scan differs')
    return facts,scans[0]['execution_id']


def validate_target_item(item,expectation,physical):
    if expectation['extent_srid']:return raster.validate_target_item(item,expectation,physical)
    if physical.get('cog_valid')is not True or physical.get('has_overviews')is not True:raise SuiteError('unlocated physical COG evidence missing')
    attrs=obj(item.get('attributes'),'attributes');media=obj(obj(attrs.get('type_info'),'type info').get('media'),'media');tiff=obj(obj(attrs.get('format_info'),'format info').get('tiff'),'TIFF')
    if (obj(attrs.get('item'),'item').get('format')!='tiff' or (media.get('width'),media.get('height'))!=(expectation['width'],expectation['height'])
        or tiff.get('profile')!='cog' or tiff.get('is_cloud_optimized')is not True or tiff.get('cog_check_level')!='heuristic'
        or tiff.get('is_tiled')is not True or tiff.get('has_overviews')is not True):raise SuiteError('unlocated TIFF structure differs')
    capabilities=obj(attrs.get('capabilities', {}), 'capabilities')
    if capabilities.get('spatial')is not None:raise SuiteError('Meta fabricated missing spatial facts')



def check_physical(value,sources,previous,scope,names,expected_archive=None):
    if (value.get('runtime_workspaces_removed') is not True or value.get('full_source_pixels_verified') is not True
        or value.get('sources')!=sources or set(obj(value.get('targets'),'physical targets'))!=set(names)):raise SuiteError('complete source/target/cleanup proof differs')
    cache=obj(value.get('oracle_cache'),'oracle cache')
    if cache!={'scope_sha256':scope,'read_only_expected':True,'expected_arrays_loaded':len(names),'full_target_checks':len(names)}:raise SuiteError('frozen oracle/count proof differs')
    if type(cache['expected_arrays_loaded']) is not int or type(cache['full_target_checks']) is not int:raise SuiteError('exact integer full-check counts required')
    expected=obj(value.get('archived_expectations'),'frozen independent arrays')
    if set(expected)!={n+'.npy' for n in fixture.TARGETS} or (expected_archive is not None and expected!=expected_archive):raise SuiteError('frozen independent array archive changed')
    for name in fixture.TARGETS:
        fact=expected[name+'.npy'];size=fixture.case_shape(name)[0]*fixture.case_shape(name)[1]*8
        if set(fact)!={'path','size_bytes','sha256'} or fact['path']!='region-expectations/'+name+'.npy' or type(fact['size_bytes']) is not int or not size<fact['size_bytes']<size+1024 or not isinstance(fact['sha256'],str) or not re.fullmatch('[0-9a-f]{64}',fact['sha256']):raise SuiteError('independent array size/hash differs')
    archives=obj(value.get('archived_outputs'),'original COGs')
    if set(archives)!=set(names) or set(obj(value.get('archived_sources'),'source originals'))!=set(fixture.SOURCES):raise SuiteError('archive inventory differs')
    for source,fact in sources.items():
        if type(fact.get('size_bytes')) is not int or fact['size_bytes']<=0 or not isinstance(fact.get('sha256'),str) or not re.fullmatch('[0-9a-f]{64}',fact['sha256']) or value['archived_sources'][source]!={'path':'region-sources/'+source,**fact}:raise SuiteError('source original size/hash differs')
    flags=('cog_valid','has_overviews','full_pixel_and_mask_verification','independent_bfs_oracle_verified','original_coverage_verified','stable_anchor_order_verified','same_class_components_verified','nearest_overviews_verified','explicit_selected_band_verified','legal_zero_verified')
    for name,fact in value['targets'].items():
        if name.endswith('.csv'):
            if (any(fact.get(k)is not True for k in('complete_table_verified','independent_bfs_oracle_verified','pixel_conservation_verified'))
                or fact.get('schema')!=list(fixture.COLUMNS)or type(fact.get('row_count'))is not int or fact['row_count']<=0
                or not isinstance(fact.get('preview_rows'),list)or len(fact['preview_rows'])!=min(50,fact['row_count'])
                or type(fact.get('size_bytes'))is not int or fact['size_bytes']<=0
                or not isinstance(fact.get('sha256'),str)or not re.fullmatch('[0-9a-f]{64}',fact['sha256'])
                or archives[name]!={'path':'region-outputs/'+name,**{k:fact[k]for k in('size_bytes','sha256')}}):raise SuiteError('complete CSV/size/hash/archive proof differs')
            if name in previous and fact!=previous[name]:raise SuiteError('previous original CSV changed')
            continue
        if (any(fact.get(k) is not True for k in flags) or type(fact.get('size_bytes')) is not int or fact['size_bytes']<=0
            or not isinstance(fact.get('sha256'),str) or not re.fullmatch('[0-9a-f]{64}',fact['sha256'])
            or type(fact.get('overview_count')) is not int or fact['overview_count']!=fixture.expected_overview_count(name)
            or archives[name]!={'path':'region-outputs/'+name,**{k:fact[k] for k in ('size_bytes','sha256')}}):raise SuiteError('complete COG/size/hash/archive proof differs')
        if name in previous and fact!=previous[name]:raise SuiteError('previous original COG changed')
    wanted=[list(pair) for pair in fixture.COMPARISONS if all(n in names for n in pair)]
    if value.get('comparisons')!=wanted:raise SuiteError('actual repeated numbering comparison differs')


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
                    and message.endswith('任务 region 执行失败: '+cause)):
                    return {'execution_id': identifier, 'task': 'region', 'problem': problem, 'language': language, 'exact_cause': cause, 'source': 'develop_runtime_log'}
        time.sleep(min(1, max(0, deadline-time.monotonic())))
    raise SuiteError('missing exact region task and cause')

def fixture_call(repository, env, action, names, timeout):
    if action not in ('prepare-oracle', 'verify', 'cleanup-oracle'): raise SuiteError('unknown oracle action')
    result = subprocess.run([sys.executable, 'business/scripts/online-raster-region-group-fixture.py', action, *names],
                            cwd=repository, env=dict(env), capture_output=True, text=True, timeout=min(150, timeout))
    if result.returncode: raise SuiteError('independent region COG verification failed: '+result.stderr[-1000:])
    return obj(json.loads(result.stdout), 'region physical evidence')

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
    deadline = float(env.get('ADDP_ONLINE_REGION_GROUP_DEADLINE', 'nan'))
    if not math.isfinite(budget) or budget != 600:
        raise SuiteError('region grouping business budget must be exactly 600 seconds')
    if not 0 < deadline-time.monotonic() <= budget:
        raise SuiteError('classification requires the fixed Online business deadline')
    started = deadline-budget
    operation_deadline = deadline-CLEANUP_RESERVE_SECONDS
    producer_env = {key:value for key,value in env.items() if key!='ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN'}

    def remaining():
        left = operation_deadline-time.monotonic()
        if left <= 0: raise SuiteError('region grouping business budget exhausted')
        return left
    client = BudgetClient(client, remaining); directory = Path(env['ADDP_ONLINE_ARTIFACT_DIR']); directory.mkdir(parents=True, exist_ok=True)
    stages = []; primary = cleanup_error = report = metadata = None
    metadata_cleanup_error = None
    def progress(status):
        (directory/'region-progress.json').write_bytes(encoded({'suite': SUITE, 'result': status,
            'budget_ms': 600000, 'elapsed_ms': round((time.monotonic()-started)*1000), 'stages': stages}))
    try:
        tenant = positive(env['ADDP_ONLINE_TEST_TENANT_ID'], 'tenant')
        if tenant <= 1: raise SuiteError('region acceptance forbids default tenant')
        identity = raster.validate_identity(client, tenant, required_permissions=raster.EDITOR_PERMISSIONS)
        engine = positive(env['ADDP_ONLINE_REGION_GROUP_NFS_ENGINE_ID'], 'NFS engine')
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
        immutable(directory/'source-meta-before.json', encoded(before))
        selected = [v for v in array(client.request('GET', '/api/v1/develop/workflow-engines', (200,)).payload, 'runtimes')
                    if v.get('engine_type') == 'geopython_workflow' and v.get('connection_status') == 'online']
        if len(selected) != 1: raise SuiteError('exactly one same-source product Runtime is required')
        runtime = positive(selected[0].get('id'), 'Runtime'); parent = f'addp://engine/{engine}/path/outputs?type=directory'
        baseline=physical_runner(repository,producer_env,'prepare-oracle',[],remaining());remaining()
        anchor=baseline.get('anchor_sha256');scope=baseline.get('scope_sha256')
        if any(not isinstance(v,str) or not re.fullmatch('[0-9a-f]{64}',v) for v in (anchor,scope)):raise SuiteError('frozen oracle identity missing')
        if type(baseline.get('expected_array_count')) is not int or baseline['expected_array_count']!=18:raise SuiteError('eighteen frozen independent arrays required')
        if type(baseline.get('cache_bytes')) is not int or not fixture.expected_cache_bytes()<baseline['cache_bytes']<fixture.expected_cache_bytes()+18*1024:raise SuiteError('per-case cache byte bound differs')
        producer_env['ADDP_ONLINE_REGION_GROUP_ORACLE_ANCHOR_SHA256']=anchor
        immutable(directory/'region-oracle-preparation.json',encoded(baseline))
        check_physical(baseline,baseline.get('sources'),{},scope,[])
        for name in fixture.SOURCES:
            if type(before[name].get('size_bytes')) is not int or before[name]['size_bytes'] != baseline['sources'][name]['size_bytes']: raise SuiteError('physical/Meta source size differs')
        physical_calls, full_checks = 1, 0; cases, failures, names, scans, previous = [], [], [], [], {}; target_metadata_before = {}
        for index, name in enumerate(fixture.CASES, 1):
            stages.append({'case': name, 'status': 'running'}); progress('running')
            language = 'zh-cn' if index % 2 else 'en'; dag = definition(sources, parent, name); target = parent.replace('/outputs?type=directory', '/outputs/'+name+'?type=file')
            identifier = raster.submit(SubmittedLanguageClient(client, language), runtime, dag, execution_timeout=min(180, max(1, int(remaining()))))
            execution = raster.wait_execution(client, 'develop', identifier, remaining()); current(execution, identity, identifier, dag, runtime, language, 'success')
            wanted = expected_lineage(sources, name, target)
            evidence = lineage.collect(env, SUITE, identifier, name, wanted, execution, tenant, int(identity['principal_id']), dag, lineage_reader); remaining()
            expectation=fixture.artifact_expectation(name)
            facts,output_scan=validate_success(execution,[sources[n] for n in case_inputs(name)],target,'create',expectation)
            lineage.validate(facts,wanted,public=True)
            if output_scan == scan or output_scan in scans: raise SuiteError('duplicate automatic COG scan')
            scans.append(output_scan)
            scan_identity = base.validate_scan(raster.wait_execution(client, 'meta', output_scan, remaining()), output_scan, identifier, tenant, int(identity['principal_id']), engine)
            monitor = client.request('GET', '/api/v1/monitor/executions/by-execution-id/'+identifier, (200,)).payload
            readonly.actor(monitor, identity, 'develop')
            if monitor.get('execution_id') != identifier or 'tenant_id' in monitor or monitor.get('status') != 'success' or obj(monitor.get('metadata'), 'metadata').get('lineage_facts') != facts: raise SuiteError('Monitor current output lineage differs')
            names.append(name); native = physical_runner(repository, producer_env, 'verify', names, remaining()); remaining()
            check_physical(native,baseline['sources'],previous,scope,names,baseline['archived_expectations']); previous = copy.deepcopy(native['targets'])
            physical_calls += 1; full_checks += len(names)
            item0 = metadata.find('outputs/'+name, binding={'execution':identifier,'scan':output_scan,'locator':target})
            item = metadata.snapshot(item0['id'])
            artifact=obj(obj(execution['metadata'].get('result'),'result').get('final_result'),'artifact')
            if name.endswith('.csv'):
                validate_table_preview(artifact,name,native['targets'][name])
                size=importlib.import_module('scripts.test.raster-cut-fill-persistence-online').validate_item(item,native['targets'][name],name)
            else:
                validate_target_item(item,expectation,native['targets'][name])
                size=raster.strict_sizes(artifact,native['targets'][name],item,name)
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
                dag = definition(sources, parent, 'four.cog.tif', invalid=problem, language=language)
                failure = {'problem': problem, 'language': language, 'no_publication_or_scan_or_lineage': True}
                parameter = ENTRY_PARAMETERS.get(problem)
                if parameter is not None:
                    raw = base.reject_workflow_parameter(
                        client, runtime, dag, 'region', parameter, language, min(180, max(1, int(remaining())))
                    )
                    inventory_reader(env, tenant, known_executions)
                    remaining()
                    receipt = immutable(directory / f'entry-{problem}-{language}.json', raw)
                    failure.update(rejection_stage='develop_entry', no_execution_created=True,
                                   submission={**receipt, 'http_status': 400})
                else:
                    identifier = raster.submit(SubmittedLanguageClient(client, language), runtime, dag, execution_timeout=min(180, max(1, int(remaining()))))
                    known_executions.append(identifier)
                    execution = raster.wait_execution(client, 'develop', identifier, remaining(), expected='failed'); current(execution, identity, identifier, dag, runtime, language, 'failed')
                    if obj(execution.get('error_details'), 'error details').get('category') != 'execution_failed': raise SuiteError('wrong failure category')
                    failed_identity = failed_reader(env, identifier, tenant, int(identity['principal_id']), dag)
                    remaining()
                    diagnostic = diagnostic_runner(repository, producer_env, identifier, problem, language, remaining()); remaining()
                    if diagnostic != {'execution_id': identifier, 'task': 'region', 'problem': problem, 'language': language, 'exact_cause': MESSAGES[problem][language == 'en'], 'source': 'develop_runtime_log'}: raise SuiteError('wrong exact failure task/cause')
                    readonly.no_publication(execution)
                    monitor = client.request('GET', '/api/v1/monitor/executions/by-execution-id/'+identifier, (200,)).payload
                    readonly.actor(monitor, identity, 'develop'); readonly.no_publication(monitor)
                    if monitor.get('execution_id') != identifier or 'tenant_id' in monitor or monitor.get('status') != 'failed' or obj(monitor.get('error_details'), 'Monitor error').get('category') != 'execution_failed': raise SuiteError('Monitor failed identity/category differs')
                    queried = SubmittedLanguageClient(client, 'en' if language == 'zh-cn' else 'zh-cn').request('GET', '/api/v1/develop/executions/'+identifier, (200,)).payload
                    if any(queried.get(key) != execution.get(key) for key in ('error_msg', 'error_details', 'execution_config')): raise SuiteError('query language rewrote stored failure')
                    failure.update(rejection_stage='analysis_node', execution_id=identifier,
                                   diagnostic=diagnostic, internal_execution_identity=failed_identity)
                if base.scan_ids(client) != sorted(scans): raise SuiteError('failed execution added scan')
                if any(source_edges(client, item['id']) != edges[name] for name, item in items.items()): raise SuiteError('failed execution added derived lineage')
                native = physical_runner(repository, producer_env, 'verify', names, remaining()); remaining(); check_physical(native,baseline['sources'],previous,scope,names,baseline['archived_expectations'])
                physical_calls += 1; full_checks += len(names)
                failures.append(failure)
                stages[-1]['status'] = 'passed'; progress('running')
        inventory_reader(env, tenant, known_executions)
        remaining()
        if sum(failure['rejection_stage'] == 'develop_entry' for failure in failures) != 16:
            raise SuiteError('exact Develop entry rejection count differs')
        if len(cases) != 18 or len(failures) != 36 or full_checks != 819 or physical_calls != 55: raise SuiteError('all 18 successes, 36 failures, 819 output checks and 55 physical calls required')
        source_metadata_after = {name: metadata.snapshot(item['id']) for name,item in items.items()}
        target_metadata_after = {name: metadata.snapshot(item['id']) for name,item in target_metadata_before.items()}
        immutable(directory/'source-meta-after.json', encoded(source_metadata_after))
        immutable(directory/'target-meta-after.json', encoded(target_metadata_after))
        if source_metadata_after != before: raise SuiteError('source metadata changed')
        if target_metadata_after != target_metadata_before: raise SuiteError('target metadata changed')
        view.check_scan_inventory(client, initializer, scan, scans)
        lineage.verify_archive(env, SUITE, cases); remaining()
        report = {'schema_version': 'addp.'+SUITE+'/v1', 'suite': SUITE, 'result': 'passed', 'identity': identity,
                  'run_id': env['ADDP_ONLINE_TEST_RUN_ID'], 'sources': sources, 'runtime_engine_id': runtime,
                  'source_scan_execution_id': scan, 'source_scan_identity': source_scan_identity, 'metadata_evidence': metadata.path.name,
                  'cases': cases, 'failed_parameters': failures, 'full_target_checks': full_checks, 'physical_verification_calls': physical_calls,
                  'physical': native, 'archived_outputs': native['archived_outputs'], 'source_unchanged': True, 'oracle_scope_sha256':scope,'oracle_anchor_sha256':anchor,'source_metadata_before':before,'source_metadata_after':source_metadata_after,'target_metadata_before':target_metadata_before,'target_metadata_after':target_metadata_after}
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
    (Path(env['ADDP_ONLINE_ARTIFACT_DIR'])/'region-persistence.json').write_bytes(encoded(report)); print(json.dumps(report, ensure_ascii=False, sort_keys=True))

if __name__ == '__main__':
    try: main()
    except Exception as error:
        print(f'Region grouping persistence acceptance failed: {error if isinstance(error, SuiteError) else type(error).__name__}', file=sys.stderr); raise SystemExit(1)
