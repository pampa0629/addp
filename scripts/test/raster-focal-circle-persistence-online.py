#!/usr/bin/env python3
"""Eighteen original COGs, 100 accurate failures, 1971 full output rereads, fixed 600s."""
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
circle = importlib.import_module('scripts.test.raster-focal-circle-weighted-persistence-online')
fixture = importlib.import_module('business.scripts.online-raster-focal-circle-fixture')
lineage = importlib.import_module('scripts.utils.online_raster_lineage')
def source_edges(client, identifier):
    graph = obj(client.request('GET', f'/api/v1/meta/lineage/graph?subject_kind=data_item&item_id={identifier}&direction=downstream', (200,)).payload, 'source graph')
    if graph.get('truncated') is not False: raise SuiteError('source graph is incomplete')
    return sorted(json.dumps(edge, sort_keys=True) for edge in array(graph.get('edges'), 'edges')
                  if edge.get('status') == 'active' and edge.get('relation_kind') == 'derive')
raster, support, readonly = base.raster, base.support, base.readonly
obj, array, positive, SuiteError = base.obj, base.array, base.positive, base.SuiteError
SUITE, FAILURES = fixture.SUITE, fixture.FAILURES
ENTRY_PARAMETERS = {
    'band_boolean': 'band', 'band_fraction': 'band', 'band_string': 'band',
    'circle_window_null': 'window_size',
    'percentile_bool': 'percentiles', 'percentile_null': 'percentiles', 'percentile_string': 'percentiles',
    'radius_bool': 'radius_metres', 'radius_list': 'radius_metres', 'radius_null': 'radius_metres',
    'radius_object': 'radius_metres', 'radius_string': 'radius_metres', 'square_radius_null': 'radius_metres',
    'type_bool': 'window_type', 'type_null': 'window_type', 'type_object': 'window_type',
}
SubmittedLanguageClient, BudgetClient = base.SubmittedLanguageClient, base.BudgetClient
encoded, immutable, archive_response = base.encoded, base.immutable, base.archive_response
CIRCLE_WEIGHTS_ERROR = (
    '米制圆窗的weights必须为与派生最小正方形同尺寸的二维列表，元素为有限非负数且不能为布尔值，圆外必须为零，圆内至少一个为正',
    'Metre circle weights must be a square list matching the derived smallest square, with finite nonnegative non-boolean values, zeros outside the circle and at least one positive value inside',
)
MESSAGES={'type_null': ('window_type必须为square_pixels或circle_metres', 'window_type must be square_pixels or circle_metres'), 'type_bool': ('window_type必须为square_pixels或circle_metres', 'window_type must be square_pixels or circle_metres'), 'type_unknown': ('window_type必须为square_pixels或circle_metres', 'window_type must be square_pixels or circle_metres'), 'type_object': ('window_type必须为square_pixels或circle_metres', 'window_type must be square_pixels or circle_metres'), 'radius_missing': ('圆形邻域的radius_metres必须显式提供有限正数，不能为布尔值', 'Circular focal radius_metres must be an explicit finite positive number, excluding booleans'), 'radius_null': ('圆形邻域的radius_metres必须显式提供有限正数，不能为布尔值', 'Circular focal radius_metres must be an explicit finite positive number, excluding booleans'), 'radius_zero': ('圆形邻域的radius_metres必须显式提供有限正数，不能为布尔值', 'Circular focal radius_metres must be an explicit finite positive number, excluding booleans'), 'radius_negative': ('圆形邻域的radius_metres必须显式提供有限正数，不能为布尔值', 'Circular focal radius_metres must be an explicit finite positive number, excluding booleans'), 'radius_bool': ('圆形邻域的radius_metres必须显式提供有限正数，不能为布尔值', 'Circular focal radius_metres must be an explicit finite positive number, excluding booleans'), 'radius_string': ('圆形邻域的radius_metres必须显式提供有限正数，不能为布尔值', 'Circular focal radius_metres must be an explicit finite positive number, excluding booleans'), 'radius_list': ('圆形邻域的radius_metres必须显式提供有限正数，不能为布尔值', 'Circular focal radius_metres must be an explicit finite positive number, excluding booleans'), 'radius_object': ('圆形邻域的radius_metres必须显式提供有限正数，不能为布尔值', 'Circular focal radius_metres must be an explicit finite positive number, excluding booleans'), 'circle_window': ('米制圆窗不得提供window_size', 'Metre circle windows do not accept window_size'), 'circle_window_null': ('米制圆窗不得提供window_size', 'Metre circle windows do not accept window_size'), 'square_radius': ('像元方窗不得提供radius_metres', 'Pixel square windows do not accept radius_metres'), 'square_radius_null': ('像元方窗不得提供radius_metres', 'Pixel square windows do not accept radius_metres'), 'weighted_mean': CIRCLE_WEIGHTS_ERROR, 'weighted_stddev': CIRCLE_WEIGHTS_ERROR, 'weighted_sum': CIRCLE_WEIGHTS_ERROR, 'unused_weights': ('只有method=weighted_mean、weighted_stddev或weighted_sum时才能提供weights参数', 'weights is only accepted when method=weighted_mean, weighted_stddev or weighted_sum'), 'method': ('method必须为sum、mean、min、max、stddev、mode、median、percentile、variety、weighted_mean、weighted_stddev或weighted_sum', 'method must be sum, mean, min, max, stddev, mode, median, percentile, variety, weighted_mean, weighted_stddev or weighted_sum'), 'percentile_missing': ('percentiles必须为非空、严格递增且不重复的0至100有限非布尔数值列表', 'percentiles must be a nonempty strictly increasing list of distinct finite non-boolean numbers from 0 to 100'), 'percentile_null': ('percentiles必须为非空、严格递增且不重复的0至100有限非布尔数值列表', 'percentiles must be a nonempty strictly increasing list of distinct finite non-boolean numbers from 0 to 100'), 'percentile_bool': ('percentiles必须为非空、严格递增且不重复的0至100有限非布尔数值列表', 'percentiles must be a nonempty strictly increasing list of distinct finite non-boolean numbers from 0 to 100'), 'percentile_string': ('percentiles必须为非空、严格递增且不重复的0至100有限非布尔数值列表', 'percentiles must be a nonempty strictly increasing list of distinct finite non-boolean numbers from 0 to 100'), 'percentile_low': ('percentiles必须为非空、严格递增且不重复的0至100有限非布尔数值列表', 'percentiles must be a nonempty strictly increasing list of distinct finite non-boolean numbers from 0 to 100'), 'percentile_high': ('percentiles必须为非空、严格递增且不重复的0至100有限非布尔数值列表', 'percentiles must be a nonempty strictly increasing list of distinct finite non-boolean numbers from 0 to 100'), 'unused_percentile': ('只有method=percentile时才能提供percentiles参数', 'percentiles is only accepted when method=percentile'), 'geographic': ('米制圆窗要求已知线性单位的二维投影及保持北向轴手性的有限可逆正交网格，请显式重投影', 'Metre circle windows require a two-dimensional projection with known linear units and a finite invertible orthogonal grid with north-up handedness; reproject explicitly'), 'compound': ('米制圆窗要求已知线性单位的二维投影及保持北向轴手性的有限可逆正交网格，请显式重投影', 'Metre circle windows require a two-dimensional projection with known linear units and a finite invertible orthogonal grid with north-up handedness; reproject explicitly'), 'missing_crs': ('米制圆窗要求已知线性单位的二维投影及保持北向轴手性的有限可逆正交网格，请显式重投影', 'Metre circle windows require a two-dimensional projection with known linear units and a finite invertible orthogonal grid with north-up handedness; reproject explicitly'), 'missing_grid': ('米制圆窗要求已知线性单位的二维投影及保持北向轴手性的有限可逆正交网格，请显式重投影', 'Metre circle windows require a two-dimensional projection with known linear units and a finite invertible orthogonal grid with north-up handedness; reproject explicitly'), 'rotated': ('米制圆窗要求已知线性单位的二维投影及保持北向轴手性的有限可逆正交网格，请显式重投影', 'Metre circle windows require a two-dimensional projection with known linear units and a finite invertible orthogonal grid with north-up handedness; reproject explicitly'), 'west_up': ('米制圆窗要求已知线性单位的二维投影及保持北向轴手性的有限可逆正交网格，请显式重投影', 'Metre circle windows require a two-dimensional projection with known linear units and a finite invertible orthogonal grid with north-up handedness; reproject explicitly'), 'south_up': ('米制圆窗要求已知线性单位的二维投影及保持北向轴手性的有限可逆正交网格，请显式重投影', 'Metre circle windows require a two-dimensional projection with known linear units and a finite invertible orthogonal grid with north-up handedness; reproject explicitly'), 'singular': ('米制圆窗要求已知线性单位的二维投影及保持北向轴手性的有限可逆正交网格，请显式重投影', 'Metre circle windows require a two-dimensional projection with known linear units and a finite invertible orthogonal grid with north-up handedness; reproject explicitly'), 'unknown_unit': ('米制圆窗要求已知线性单位的二维投影及保持北向轴手性的有限可逆正交网格，请显式重投影', 'Metre circle windows require a two-dimensional projection with known linear units and a finite invertible orthogonal grid with north-up handedness; reproject explicitly'), 'x_oversize': ('米制圆窗的候选像元外接窗口不得超过7×7，不能截断半径', 'The candidate pixel bounding window of a metre circle must not exceed 7x7; the radius cannot be truncated'), 'y_oversize': ('米制圆窗的候选像元外接窗口不得超过7×7，不能截断半径', 'The candidate pixel bounding window of a metre circle must not exceed 7x7; the radius cannot be truncated'), 'small_oversize': ('米制圆窗的候选像元外接窗口不得超过7×7，不能截断半径', 'The candidate pixel bounding window of a metre circle must not exceed 7x7; the radius cannot be truncated'), 'band_zero': ('band must be a valid one-based index', 'band must be a valid one-based index'), 'band_high': ('band must be a valid one-based index', 'band must be a valid one-based index'), 'band_boolean': ('band must be a valid one-based index', 'band must be a valid one-based index'), 'band_string': ('band must be a valid one-based index', 'band must be a valid one-based index'), 'band_fraction': ('band must be a valid one-based index', 'band must be a valid one-based index'), 'alpha': ('Focal statistics require a data band, not alpha', 'Focal statistics require a data band, not alpha'), 'mode_fractional': ('floating classification values must be exact safe integers', 'floating classification values must be exact safe integers'), 'variety_fractional': ('floating classification values must be exact safe integers', 'floating classification values must be exact safe integers'), 'mode_unsafe': ('classification values must be exact safe integers', 'classification values must be exact safe integers'), 'variety_unsafe': ('classification values must be exact safe integers', 'classification values must be exact safe integers')}

class PreparedMetadata(circle.hillshade.ViewshedMetadata):
    prefix = 'focal-circle'
    suite = SUITE
    fixture = fixture


class DiagnosticClient(base.DiagnosticClient):
    diagnostic_name='circle-submission-error.json'
    diagnostic_schema='addp.raster-focal-circle-submission-diagnostic/v1'

def case_inputs(name):return [fixture.CASES[name][0]]

def definition(sources,parent,name,*,invalid=None,language='zh-cn'):
    if language not in ('zh-cn','en')or name not in fixture.TARGETS or invalid not in(None,*FAILURES)or(invalid and name!='circle-sum.cog.tif'):raise SuiteError('unknown exact circle case')
    source,window,method,p,stage,radius=fixture.CASES[name];band=2
    if invalid:radius=2.
    if invalid in ('geographic','compound','missing_crs','missing_grid','rotated','west_up','south_up','singular','unknown_unit','x_oversize','y_oversize','small_oversize'):source=invalid+'.tif'
    if invalid and invalid.startswith(('mode_','variety_')):source=('fractional'if invalid.endswith('fractional')else'unsafe')+'.tif';method=invalid.split('_')[0]
    if invalid and invalid.startswith('band_'):band={'band_zero':0,'band_high':99,'band_boolean':True,'band_string':'2','band_fraction':1.5}[invalid]
    if invalid=='alpha':band=4
    tasks=[{'id':'source','operator':'raster_load','depends_on':[],'params':{'locator':sources[source]}}];prior='source'
    if stage=='reclassify':
        tasks.append({'id':'classes','operator':'raster_reclassify','depends_on':['source'],'params':{'input_raster':{'$ref':'source'},'band':2,'rules':fixture.class_rules()}});prior='classes';band=1
    params={'input_raster':{'$ref':prior},'band':band,'method':method}
    if radius is None:params['window_size']=window
    else:params.update(window_type='circle_metres',radius_metres=radius)
    if p is not None:params['percentiles']=[p]
    if invalid:
        if invalid.startswith('type_'):params['window_type']={'type_null':None,'type_bool':True,'type_unknown':'circle','type_object':{}}[invalid]
        if invalid=='radius_missing':params.pop('radius_metres')
        elif invalid.startswith('radius_'):params['radius_metres']={'radius_null':None,'radius_zero':0,'radius_negative':-1,'radius_bool':True,'radius_string':'1','radius_list':[],'radius_object':{}}[invalid]
        if invalid in ('circle_window','circle_window_null'):params['window_size']=3 if invalid=='circle_window'else None
        if invalid in ('square_radius','square_radius_null'):params.update(window_type='square_pixels',window_size=3,radius_metres=1 if invalid=='square_radius'else None)
        if invalid in ('weighted_mean', 'weighted_stddev', 'weighted_sum'):
            params.update(method=invalid, radius_metres=3., weights={
                'weighted_mean': [[1]],
                'weighted_stddev': [[0, 0, 0], [0, 0, 0], [0, 0, 0]],
                'weighted_sum': [[1, 0, 0], [0, 1, 0], [0, 0, 0]],
            }[invalid])
        if invalid=='unused_weights':params['weights']=[[1]*3 for _ in range(3)]
        if invalid=='method':params['method']='invalid-method'
        if invalid.startswith('percentile_'):
            params['method']='percentile'
            if invalid!='percentile_missing':params['percentiles']=[{'percentile_null':None,'percentile_bool':True,'percentile_string':'25','percentile_low':-1,'percentile_high':101}[invalid]]
        if invalid=='unused_percentile':params['method']='mean';params['percentiles']=[25]
        if invalid in ('x_oversize','y_oversize','small_oversize'):params['radius_metres']=4.
    tasks.extend([{'id':'focal','operator':'raster_focal_statistics','depends_on':[prior],'params':params},
        {'id':'save','operator':'raster_save','depends_on':['focal'],'params':{'input_raster':{'$ref':'focal'},'target_parent_locator':parent,'target_name':f'failed-{invalid}-{language}.cog.tif'if invalid else name,'write_mode':'create','profile':'cog','blocksize':128,'overview_resampling':'nearest'}}])
    return {'tasks':tasks}

def expected_lineage(sources,name,target):
    return {'schema_version':'addp.lineage-facts/v1','inputs':[{'port':'input.source','locator':sources[case_inputs(name)[0]]}],
        'outputs':[{'port':'output.save','locator':target,'write_mode':'create'}],
        'operations':[{'kind':'derive','operator':'raster_save','input_ports':['input.source'],'output_ports':['output.save']}]}

def validate_success(execution,sources,target,mode,expectation,resource_type='file'):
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
        if set(fact)!={'path','size_bytes','sha256'} or fact['path']!='circle-expectations/'+name+'.npy' or type(fact['size_bytes']) is not int or not size<fact['size_bytes']<size+1024 or not isinstance(fact['sha256'],str) or not re.fullmatch('[0-9a-f]{64}',fact['sha256']):raise SuiteError('independent array size/hash differs')
    archives=obj(value.get('archived_cogs'),'original COGs')
    if set(archives)!=set(names) or set(obj(value.get('archived_sources'),'source originals'))!=set(fixture.SOURCES):raise SuiteError('archive inventory differs')
    for source,fact in sources.items():
        if type(fact.get('size_bytes')) is not int or fact['size_bytes']<=0 or not isinstance(fact.get('sha256'),str) or not re.fullmatch('[0-9a-f]{64}',fact['sha256']) or value['archived_sources'][source]!={'path':'circle-sources/'+source,**fact}:raise SuiteError('source original size/hash differs')
    flags=('cog_valid','has_overviews','full_pixel_and_mask_verification','independent_scalar_oracle_verified','original_coverage_verified','circle_membership_verified','circle_statistics_verified','nearest_overviews_verified','explicit_selected_band_verified','legal_zero_verified')
    for name,fact in value['targets'].items():
        if (any(fact.get(k) is not True for k in flags) or type(fact.get('size_bytes')) is not int or fact['size_bytes']<=0
            or not isinstance(fact.get('sha256'),str) or not re.fullmatch('[0-9a-f]{64}',fact['sha256'])
            or type(fact.get('overview_count')) is not int or fact['overview_count']!=fixture.expected_overview_count(name)
            or archives[name]!={'path':'circle-cogs/'+name,**{k:fact[k] for k in ('size_bytes','sha256')}}):raise SuiteError('complete COG/size/hash/archive proof differs')
        if name in previous and fact!=previous[name]:raise SuiteError('previous original COG changed')
    wanted=[list(pair) for pair in fixture.COMPARISONS if all(n in names for n in pair)]
    if value.get('comparisons')!=wanted:raise SuiteError('actual median/percentile control comparison differs')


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
                    and message.endswith('任务 focal 执行失败: '+cause)):
                    return {'execution_id': identifier, 'task': 'focal', 'problem': problem, 'language': language, 'exact_cause': cause, 'source': 'develop_runtime_log'}
        time.sleep(min(1, max(0, deadline-time.monotonic())))
    raise SuiteError('missing exact focal circle task and cause')

def fixture_call(repository, env, action, names, timeout):
    if action not in ('prepare-oracle', 'verify', 'cleanup-oracle'): raise SuiteError('unknown oracle action')
    result = subprocess.run([sys.executable, 'business/scripts/online-raster-focal-circle-fixture.py', action, *names],
                            cwd=repository, env=dict(env), capture_output=True, text=True, timeout=min(150, timeout))
    if result.returncode: raise SuiteError('independent circle COG verification failed: '+result.stderr[-1000:])
    return obj(json.loads(result.stdout), 'circle physical evidence')

def run_scenario(repository, env, client, physical_runner=fixture_call, diagnostic_runner=invalid_diagnostic, lineage_reader=lineage.read_current, *,
                 failed_reader=lineage.read_failed_execution,
                 inventory_reader=lineage.check_execution_inventory, hard_deadline):
    env = dict(env); started = time.monotonic(); budget = float(env.get('ADDP_ONLINE_TEST_TIMEOUT_SECONDS', '600'))
    if not math.isfinite(budget) or budget != 600: raise SuiteError('focal circle business budget must be exactly 600 seconds')
    if not 0 < hard_deadline - started <= budget:
        raise SuiteError('focal circle requires the current Online gate deadline')
    operation_deadline = hard_deadline - circle.CLEANUP_RESERVE_SECONDS

    def remaining():
        left = operation_deadline - time.monotonic()
        if left <= 0: raise SuiteError('focal circle business budget exhausted')
        return left

    client = BudgetClient(client, remaining); directory = Path(env['ADDP_ONLINE_ARTIFACT_DIR']); directory.mkdir(parents=True, exist_ok=True)
    stages = []; primary = report = metadata = None
    cleanup_errors = []
    producer_env = {key: value for key, value in env.items() if key != 'ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN'}
    def progress(status):
        (directory/'circle-progress.json').write_bytes(encoded({'suite': SUITE, 'result': status,
            'budget_ms': 600000, 'elapsed_ms': round((time.monotonic()-started)*1000), 'stages': stages}))
    try:
        tenant = positive(env['ADDP_ONLINE_TEST_TENANT_ID'], 'tenant')
        if tenant <= 1: raise SuiteError('circle acceptance forbids default tenant')
        identity = raster.validate_identity(client, tenant, required_permissions=raster.EDITOR_PERMISSIONS)
        engine = positive(env['ADDP_ONLINE_FOCAL_CIRCLE_NFS_ENGINE_ID'], 'NFS engine')
        scopes = {name: f'addp://engine/{engine}/path/{name}?type=file' for name in fixture.SOURCES}
        initializer, source_identity = circle.hillshade.source_scan_client(env, client, identity, remaining)
        scan = support.wait_for_meta_scan(
            initializer, engine, time.monotonic() + remaining(), scope={'targets': list(scopes.values())}
        )
        scanned = raster.wait_execution(initializer, 'meta', scan, remaining())
        source_scan_identity = base.validate_scan(scanned, scan, None, tenant, int(source_identity['principal_id']), engine)
        immutable(directory / 'meta-source-scan.json', encoded(scanned))
        circle.hillshade.check_scan_inventory(client, initializer, scan, [])
        metadata = PreparedMetadata(env, client, engine, identity, scan, remaining,
                                    grant_remaining=lambda: hard_deadline - time.monotonic())
        items = {name: metadata.find(name) for name in fixture.SOURCES}
        sources = {name: scopes[name] + f'&item_id={items[name]["id"]}' for name in fixture.SOURCES}
        before = {name: metadata.snapshot(item['id']) for name, item in items.items()}
        selected = [v for v in array(client.request('GET', '/api/v1/develop/workflow-engines', (200,)).payload, 'runtimes')
                    if v.get('engine_type') == 'geopython_workflow' and v.get('connection_status') == 'online']
        if len(selected) != 1: raise SuiteError('exactly one same-source product Runtime is required')
        runtime = positive(selected[0].get('id'), 'Runtime'); parent = f'addp://engine/{engine}/path/outputs?type=directory'
        baseline=physical_runner(repository,producer_env,'prepare-oracle',[],remaining());remaining()
        anchor=baseline.get('anchor_sha256');scope=baseline.get('scope_sha256')
        if any(not isinstance(v,str) or not re.fullmatch('[0-9a-f]{64}',v) for v in (anchor,scope)):raise SuiteError('frozen oracle identity missing')
        if type(baseline.get('expected_array_count')) is not int or baseline['expected_array_count']!=18:raise SuiteError('eighteen frozen independent arrays required')
        if type(baseline.get('cache_bytes')) is not int or not fixture.expected_cache_bytes()<baseline['cache_bytes']<fixture.expected_cache_bytes()+18*1024:raise SuiteError('per-case cache byte bound differs')
        producer_env['ADDP_ONLINE_FOCAL_CIRCLE_ORACLE_ANCHOR_SHA256']=anchor
        immutable(directory/'circle-oracle-preparation.json',encoded(baseline))
        check_physical(baseline,baseline.get('sources'),{},scope,[])
        for name in fixture.SOURCES:
            if type(before[name].get('size_bytes')) is not int or before[name]['size_bytes'] != baseline['sources'][name]['size_bytes']: raise SuiteError('physical/Meta source size differs')
        circle.hillshade.check_scan_inventory(client, initializer, scan, [])
        physical_calls, full_checks = 1, 0; cases, failures, names, scans, previous = [], [], [], [], {}; target_metadata_before = {}
        for index, name in enumerate(fixture.CASES, 1):
            stages.append({'case': name, 'status': 'running'}); progress('running')
            language = 'zh-cn' if index % 2 else 'en'; dag = definition(sources, parent, name); target = parent.replace('/outputs?type=directory', '/outputs/'+name+'?type=file')
            identifier = raster.submit(SubmittedLanguageClient(client, language), runtime, dag, execution_timeout=min(180, max(1, int(remaining()))))
            execution = raster.wait_execution(client, 'develop', identifier, remaining()); circle.current(execution, identity, identifier, dag, runtime, language, 'success')
            wanted = expected_lineage(sources, name, target)
            evidence = lineage.collect(producer_env, SUITE, identifier, name, wanted, execution, tenant, int(identity['principal_id']), dag, lineage_reader); remaining()
            expectation=fixture.artifact_expectation(name)
            facts,output_scan=validate_success(execution,[sources[n] for n in case_inputs(name)],target,'create',expectation)
            lineage.validate(facts,wanted,public=True)
            if output_scan in scans: raise SuiteError('duplicate automatic COG scan')
            scans.append(output_scan)
            scan_identity = base.validate_scan(raster.wait_execution(client, 'meta', output_scan, remaining()), output_scan, identifier, tenant, int(identity['principal_id']), engine)
            monitor = circle.monitor_observation(client, identity, identifier, 'success')
            if obj(monitor.get('metadata'), 'metadata').get('lineage_facts') != facts: raise SuiteError('Monitor current output lineage differs')
            names.append(name); native = physical_runner(repository, producer_env, 'verify', names, remaining()); remaining()
            check_physical(native,baseline['sources'],previous,scope,names,baseline['archived_expectations']); previous = copy.deepcopy(native['targets'])
            physical_calls += 1; full_checks += len(names)
            item0 = metadata.find('outputs/'+name, binding={'execution': identifier, 'scan': output_scan, 'locator': target})
            item = metadata.snapshot(item0['id'])
            validate_target_item(item,expectation,native['targets'][name])
            artifact=obj(obj(execution['metadata'].get('result'),'result').get('final_result'),'artifact')
            size=raster.strict_sizes(artifact,native['targets'][name],item,name)
            target_metadata_before[name] = copy.deepcopy(item)
            cases.append({'name': name, 'execution_id': identifier, 'target_item_id': item['id'], 'target_locator': target,
                          'automatic_scan_execution_id': output_scan, 'scan_identity': scan_identity, 'size_evidence': size, 'lineage_evidence': evidence, 'physical': native['targets'][name]})
            stages[-1]['status'] = 'passed'; progress('running')
        for case in cases:
            case['lineage'] = [raster.wait_lineage(client, items[name]['id'], case['target_item_id'], case['execution_id'], remaining()) for name in case_inputs(case['name'])]
        circle.hillshade.check_scan_inventory(client, initializer, scan, scans)
        edges = {name: source_edges(client, item['id']) for name, item in items.items()}
        known_executions = [case['execution_id'] for case in cases]
        entry_count = 0
        for problem in FAILURES:
            for language in ('zh-cn', 'en'):
                stages.append({'problem': problem, 'language': language, 'status': 'running'}); progress('running')
                dag = definition(sources, parent, 'circle-sum.cog.tif', invalid=problem, language=language)
                timeout = min(180, max(1, int(remaining())))
                parameter = ENTRY_PARAMETERS.get(problem)
                failure = {'problem': problem, 'language': language, 'no_publication_or_scan_or_lineage': True}
                if parameter is not None:
                    raw = base.reject_workflow_parameter(client, runtime, dag, 'focal', parameter, language, timeout)
                    inventory_reader(env, tenant, known_executions)
                    remaining()
                    receipt = immutable(directory / f'entry-{problem}-{language}.json', raw)
                    failure.update(rejection_stage='develop_entry', no_execution_created=True,
                                   submission={**receipt, 'http_status': 400})
                    entry_count += 1
                else:
                    identifier = raster.submit(SubmittedLanguageClient(client, language), runtime, dag, execution_timeout=timeout)
                    execution = raster.wait_execution(client, 'develop', identifier, remaining(), expected='failed'); circle.current(execution, identity, identifier, dag, runtime, language, 'failed')
                    known_executions.append(identifier)
                    failed_observation = failed_reader(env, identifier, tenant, int(identity['principal_id']), dag)
                    remaining()
                    if obj(execution.get('error_details'), 'error details').get('category') != 'execution_failed': raise SuiteError('wrong failure category')
                    diagnostic = diagnostic_runner(repository, producer_env, identifier, problem, language, remaining()); remaining()
                    if diagnostic != {'execution_id': identifier, 'task': 'focal', 'problem': problem, 'language': language, 'exact_cause': MESSAGES[problem][language == 'en'], 'source': 'develop_runtime_log'}: raise SuiteError('wrong exact failure task/cause')
                    readonly.no_publication(execution)
                    monitor = circle.monitor_observation(client, identity, identifier, 'failed')
                    readonly.no_publication(monitor)
                    if obj(monitor.get('error_details'), 'Monitor error').get('category') != 'execution_failed': raise SuiteError('Monitor failed category differs')
                    queried = SubmittedLanguageClient(client, 'en' if language == 'zh-cn' else 'zh-cn').request('GET', '/api/v1/develop/executions/'+identifier, (200,)).payload
                    if any(queried.get(key) != execution.get(key) for key in ('error_msg', 'error_details', 'execution_config')): raise SuiteError('query language rewrote stored failure')
                    failure.update(rejection_stage='focal_node', execution_id=identifier,
                                   diagnostic=diagnostic, private_execution=failed_observation)
                if base.scan_ids(client) != sorted(scans): raise SuiteError('failed execution added scan')
                if any(source_edges(client, item['id']) != edges[name] for name, item in items.items()): raise SuiteError('failed execution added derived lineage')
                native = physical_runner(repository, producer_env, 'verify', names, remaining()); remaining(); check_physical(native,baseline['sources'],previous,scope,names,baseline['archived_expectations'])
                physical_calls += 1; full_checks += len(names)
                failures.append(failure)
                stages[-1]['status'] = 'passed'; progress('running')
        if entry_count != 32:
            raise SuiteError('exact Develop entry rejection count differs')
        inventory_reader(env, tenant, known_executions)
        circle.hillshade.check_scan_inventory(client, initializer, scan, scans)
        remaining()
        if len(cases) != 18 or len(failures) != 100 or full_checks != 1971 or physical_calls != 119: raise SuiteError('all 18 successes, 100 failures, 1971 COG checks and 119 physical calls required')
        source_metadata_after = {name: metadata.snapshot(item['id']) for name,item in items.items()}
        if source_metadata_after != before: raise SuiteError('source metadata changed')
        target_metadata_after = {name: metadata.snapshot(case['target_item_id']) for name,case in zip(names,cases)}
        if target_metadata_after != target_metadata_before: raise SuiteError('target metadata changed')
        lineage.verify_archive(producer_env, SUITE, cases); remaining()
        report = {'schema_version': 'addp.'+SUITE+'/v1', 'suite': SUITE, 'result': 'passed', 'identity': identity,
                  'run_id': env['ADDP_ONLINE_TEST_RUN_ID'], 'sources': sources, 'runtime_engine_id': runtime,
                  'source_scan_execution_id': scan, 'source_scan_identity': source_scan_identity,
                  'source_preparation_identity': source_identity, 'metadata_evidence': metadata.path.name,
                  'cases': cases, 'failed_parameters': failures, 'full_target_checks': full_checks, 'physical_verification_calls': physical_calls,
                  'physical': native, 'archived_cogs': native['archived_cogs'], 'source_unchanged': True, 'oracle_scope_sha256':scope,'oracle_anchor_sha256':anchor,'source_metadata_before':before,'source_metadata_after':source_metadata_after,'target_metadata_before':target_metadata_before,'target_metadata_after':target_metadata_after}
    except BaseException as error: primary = error
    finally:
        operation_deadline = hard_deadline - 1
        if metadata is not None:
            try:
                metadata.cleanup()
            except BaseException as error:
                cleanup_errors.append('metadata Grant cleanup also failed: ' + type(error).__name__)
        try:
            removed = physical_runner(repository, producer_env, 'cleanup-oracle', [], remaining()); remaining()
            if removed.get('oracle_cache_removed') is not True: raise SuiteError('oracle cleanup proof missing')
        except BaseException as error:
            cleanup_errors.append('oracle cleanup also failed: ' + (str(error) if isinstance(error, SuiteError) else type(error).__name__))
    if primary is not None:
        progress('failed')
        if cleanup_errors:
            raise SuiteError(str(primary) + '; ' + '; '.join(cleanup_errors)) from primary
        raise primary
    if cleanup_errors:
        progress('failed')
        raise SuiteError('; '.join(cleanup_errors))
    report['oracle_cache_removed'] = True; remaining(); progress('passed'); remaining()
    report.update(elapsed_ms=round((time.monotonic()-started)*1000), business_budget_ms=600000)
    if report['elapsed_ms'] > 600000: raise SuiteError('business budget exceeded')
    return report

def main():
    env = dict(os.environ)
    report = run_scenario(Path(__file__).resolve().parents[2], env, DiagnosticClient(env['GATEWAY_URL'], env['ADDP_ONLINE_TEST_USER_ACCESS_TOKEN'], 30, env['ADDP_ONLINE_ARTIFACT_DIR']),
                          hard_deadline=float(env['ADDP_ONLINE_FOCAL_PREPARATION_DEADLINE']))
    (Path(env['ADDP_ONLINE_ARTIFACT_DIR'])/'circle-persistence.json').write_bytes(encoded(report)); print(json.dumps(report, ensure_ascii=False, sort_keys=True))

if __name__ == '__main__':
    try: main()
    except Exception as error:
        print(f'Focal circle persistence acceptance failed: {error if isinstance(error, SuiteError) else type(error).__name__}', file=sys.stderr); raise SystemExit(1)
