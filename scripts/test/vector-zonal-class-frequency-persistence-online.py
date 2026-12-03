#!/usr/bin/env python3
"""Sixteen complete GeoPackages, 64 exact failures, 1160 real GeoPackage rereads, fixed 600s."""
from __future__ import annotations
import hashlib
import importlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys

base = importlib.import_module('scripts.test.raster-statistics-percentile-workflow-online')
sampling = importlib.import_module('scripts.test.raster-sample-points-persistence-online')
online_api, registration = sampling.online_api, sampling.registration
fixture = importlib.import_module('business.scripts.online-vector-zonal-class-frequency-fixture')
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
MESSAGES = {'method_null': ('矢量分区统计方法必须为summary或class_frequency', 'Vector zonal statistics method must be summary or class_frequency'), 'method_unknown': ('矢量分区统计方法必须为summary或class_frequency', 'Vector zonal statistics method must be summary or class_frequency'), 'percentile_null': ('矢量分类频数不能提供百分位、外部权重或启用加权／面积模式', 'Vector class frequency cannot accept percentiles, external weights or enabled weighted/area modes'), 'weights_null': ('矢量分类频数不能提供百分位、外部权重或启用加权／面积模式', 'Vector class frequency cannot accept percentiles, external weights or enabled weighted/area modes'), 'weights_band': ('矢量分类频数不能提供百分位、外部权重或启用加权／面积模式', 'Vector class frequency cannot accept percentiles, external weights or enabled weighted/area modes'), 'stddev': ('矢量分类频数不能提供百分位、外部权重或启用加权／面积模式', 'Vector class frequency cannot accept percentiles, external weights or enabled weighted/area modes'), 'area': ('矢量分类频数不能提供百分位、外部权重或启用加权／面积模式', 'Vector class frequency cannot accept percentiles, external weights or enabled weighted/area modes'), 'area_stddev': ('矢量分类频数不能提供百分位、外部权重或启用加权／面积模式', 'Vector class frequency cannot accept percentiles, external weights or enabled weighted/area modes'), 'flag_string': ('include_weighted_stddev必须是布尔值', 'include_weighted_stddev must be a boolean'), 'id_missing': ('分类频数须显式选择现有非几何、非空唯一标量面编号列', 'Class frequency requires an explicit existing non-geometry unique non-null scalar zone identifier column'), 'id_null': ('分类频数须显式选择现有非几何、非空唯一标量面编号列', 'Class frequency requires an explicit existing non-geometry unique non-null scalar zone identifier column'), 'id_duplicate': ('分类频数须显式选择现有非几何、非空唯一标量面编号列', 'Class frequency requires an explicit existing non-geometry unique non-null scalar zone identifier column'), 'id_unknown': ('分类频数须显式选择现有非几何、非空唯一标量面编号列', 'Class frequency requires an explicit existing non-geometry unique non-null scalar zone identifier column'), 'band_zero': ('分类频数必须显式选择有效的一基分类波段', 'Class frequency requires an explicit valid one-based class band'), 'band_high': ('分类频数必须显式选择有效的一基分类波段', 'Class frequency requires an explicit valid one-based class band'), 'band_boolean': ('分类频数必须显式选择有效的一基分类波段', 'Class frequency requires an explicit valid one-based class band'), 'band_string': ('分类频数必须显式选择有效的一基分类波段', 'Class frequency requires an explicit valid one-based class band'), 'band_null': ('分类频数必须显式选择有效的一基分类波段', 'Class frequency requires an explicit valid one-based class band'), 'alpha': ('分类频数不能选择alpha作为数据波段', 'Class frequency cannot select alpha as data'), 'fractional': ('分类频数的有效类别必须为±(2^53−1)内的精确整数', 'Valid frequency classes must be exact integers within plus or minus (2^53-1)'), 'unsafe': ('分类频数的有效类别必须为±(2^53−1)内的精确整数', 'Valid frequency classes must be exact integers within plus or minus (2^53-1)'), 'different_crs': ('分类频数的面与栅格必须具有相同明确CRS', 'Class frequency polygons and raster require the same explicit CRS'), 'prefix_null': ('field_prefix必须是字符串', 'field_prefix must be a string'), 'collision': ('分类频数结果列不能覆盖原属性或活动几何', 'Class frequency result columns must not overwrite source attributes or active geometry'), 'touched_numeric': ('all_touched必须是布尔值', 'all_touched must be a boolean'), 'point': ('分类频数要求唯一几何列及有效非空有限二维面，允许空批', 'Class frequency requires one geometry column and valid non-empty finite XY polygons; empty batches are allowed'), 'invalid_polygon': ('分类频数要求唯一几何列及有效非空有限二维面，允许空批', 'Class frequency requires one geometry column and valid non-empty finite XY polygons; empty batches are allowed'), 'z_geometry': ('分类频数要求唯一几何列及有效非空有限二维面，允许空批', 'Class frequency requires one geometry column and valid non-empty finite XY polygons; empty batches are allowed'), 'summary_id': ('summary方法不能提供id_field', 'The summary method cannot accept id_field'), 'prefix_boolean': ('field_prefix必须是字符串', 'field_prefix must be a string'), 'touched_null': ('all_touched必须是布尔值', 'all_touched must be a boolean'), 'complex': ('分类频数不支持所选复数数据或复数alpha', 'Class frequency does not support selected complex data or complex alpha')}
vector_persistence=importlib.import_module('scripts.utils.online_vector_persistence')

ENTRY_PARAMETERS = {
    **dict.fromkeys(('band_boolean', 'band_null', 'band_string'), 'band'),
    'flag_string': 'include_weighted_stddev',
    'id_null': 'id_field',
    'method_null': 'method',
    'percentile_null': 'percentiles',
    **dict.fromkeys(('prefix_boolean', 'prefix_null'), 'field_prefix'),
    **dict.fromkeys(('touched_null', 'touched_numeric'), 'all_touched'),
    'weights_null': 'weights_raster',
}

class DiagnosticClient(base.DiagnosticClient):
    diagnostic_name = 'vector-zonal-class-frequency-submission-error.json'
    diagnostic_schema = 'addp.vector-zonal-class-frequency-submission-diagnostic/v1'

def case_inputs(name):return [fixture.CASES[name][1],fixture.CASES[name][0]]
def definition(sources,parent,name,*,invalid=None,language='zh-cn'):
 if name not in fixture.CASES or invalid not in(None,*FAILURES)or language not in('zh-cn','en')or(invalid and name!='direct.gpkg'):raise SuiteError('unknown exact vector frequency case')
 raster,vector,mode,touched,prefix=fixture.CASES[name]
 if invalid in('fractional','unsafe','complex'):raster=invalid+'.tif'
 if invalid=='different_crs':vector='different-crs.gpkg'
 if invalid in('point','invalid_polygon','z_geometry'):vector=invalid.replace('_','-')+'.gpkg'
 if invalid=='id_duplicate':vector='duplicate.gpkg'
 if invalid=='collision':vector='collision.gpkg'
 tasks=[{'id':'values','operator':'raster_load','depends_on':[],'params':{'locator':sources[raster]}},
        {'id':'zones','operator':'load','depends_on':[],'params':{'locator':sources[vector]}}]
 params={'input_raster':{'$ref':'values'},'input_gdf':{'$ref':'zones'},'band':2,'method':'summary'if mode=='summary'else'class_frequency','all_touched':touched,'field_prefix':prefix}
 if mode!='summary':params['id_field']='zone_id'
 if invalid and invalid.startswith('band_'):params['band']={'zero':0,'high':99,'boolean':True,'string':'2','null':None}[invalid[5:]]
 if invalid=='alpha':params['band']=3
 if invalid=='method_null':params['method']=None
 if invalid=='method_unknown':params['method']='CLASS_FREQUENCY'
 if invalid in('percentile_null','weights_null','weights_band'):params[{'percentile_null':'percentiles','weights_null':'weights_raster','weights_band':'weights_band'}[invalid]]=None if invalid!='weights_band'else 2
 if invalid in('stddev','area','area_stddev'):params[{'stddev':'include_weighted_stddev','area':'include_area_weighted','area_stddev':'include_area_weighted_stddev'}[invalid]]=True
 if invalid=='flag_string':params['include_weighted_stddev']='false'
 if invalid=='id_missing':params.pop('id_field')
 if invalid in('id_null','id_unknown'):params['id_field']=None if invalid=='id_null'else'absent'
 if invalid=='prefix_null':params['field_prefix']=None
 if invalid=='prefix_boolean':params['field_prefix']=False
 if invalid=='touched_numeric':params['all_touched']=1
 if invalid=='touched_null':params['all_touched']=None
 if invalid=='summary_id':params['method']='summary'
 tasks.append({'id':'analysis','operator':'raster_vector_zonal_statistics','depends_on':['values','zones'],'params':params})
 tasks.append({'id':'save','operator':'save','depends_on':['analysis'],'params':{'input_df':{'$ref':'analysis'},'target_parent_locator':parent,'target_name':f'failed-{invalid}-{language}.gpkg'if invalid else name,'mode':'fail'}})
 return {'tasks':tasks}

def expected_lineage(sources,name,target):
 inputs=[{'port':'input.'+role,'locator':sources[source]}for role,source in zip(('zones','values'),case_inputs(name))]
 return {'schema_version':'addp.lineage-facts/v1','inputs':inputs,'outputs':[{'port':'output.save','locator':target,'write_mode':'create'}],
 'operations':[{'kind':'derive','operator':'save','input_ports':sorted(v['port']for v in inputs),'output_ports':['output.save']}]}

def validate_preview(preview,expected,name):
 if not isinstance(preview,dict)or preview.get('type')!='FeatureCollection'or len(array(preview.get('features'),'features'))!=len(expected):raise SuiteError('complete polygon projection differs')
 for feature,wanted in zip(preview['features'],expected):
  if feature.get('type')!='Feature'or feature.get('geometry')!=json.loads(json.dumps(wanted['geometry_geojson'])):raise SuiteError('exact polygon projection/order differs')
  try:fixture.validate_properties(obj(feature.get('properties'),'properties'),wanted['properties'],name)
  except fixture.FixtureError as error:raise SuiteError(str(error))from error

def check_physical(value, sources, previous, anchor, names):
    if (value.get('publication_staging_empty') is not True
        or type(value.get('runtime_business_mounts')) is not int or value['runtime_business_mounts'] != 0
        or value.get('runtime_workspaces_removed') is not True or value.get('full_source_pixels_verified') is not True or value.get('full_source_vectors_verified') is not True
        or type(value.get('full_gpkg_checks')) is not int or value['full_gpkg_checks'] != len(names)
        or value.get('oracle_sha256') != anchor or value.get('sources') != sources
        or set(obj(value.get('targets'), 'physical targets')) != set(names)):
        raise SuiteError('complete source/GeoPackage/count/cache/cleanup evidence differs')
    cache=obj(value.get('archived_oracle'),'original frozen oracle')
    if set(cache)!={fixture.ORACLE}or cache[fixture.ORACLE].get('sha256')!=anchor or cache[fixture.ORACLE].get('path')!='vector-zonal-class-frequency-oracle/'+fixture.ORACLE or type(cache[fixture.ORACLE].get('size_bytes'))is not int or cache[fixture.ORACLE]['size_bytes']<=0:raise SuiteError('frozen oracle archive differs')
    archives = obj(value.get('archived_gpkgs'), 'original GeoPackages')
    if set(archives) != set(names) or set(obj(value.get('archived_sources'), 'original sources')) != set(fixture.SOURCES): raise SuiteError('archive inventory differs')
    for source, fact in sources.items():
        if (type(fact.get('size_bytes')) is not int or fact['size_bytes'] <= 0 or not isinstance(fact.get('sha256'), str)
            or not re.fullmatch('[0-9a-f]{64}', fact['sha256']) or value['archived_sources'][source] != {'path': 'vector-zonal-class-frequency-sources/'+source, **fact}): raise SuiteError('original source hash/size differs')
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
            or archives[name]!={'path':'vector-zonal-class-frequency-gpkgs/'+name,**{k:fact[k] for k in ('size_bytes','sha256')}}):raise SuiteError('full GeoPackage schema/size/hash/archive proof differs')
        if name in previous and fact!=previous[name]:raise SuiteError('previous complete GeoPackage changed')

def validate_item(item,fact,name,expected_rows):
    sizes=vector_persistence.validate_item(item,fact,name)
    if fact['feature_count']!=len(expected_rows):raise SuiteError('GeoPackage feature count differs')
    return sizes

# The expected rejection site is bound to each fixed failure case.
NODE_REJECTIONS = {
    'method': ('method', ('method_unknown',)),
    'conflict': (None, ('weights_band', 'stddev', 'area', 'area_stddev')),
    'id': ('id_field', ('id_missing', 'id_duplicate', 'id_unknown')),
    'band': ('band', ('band_zero', 'band_high')),
    'alpha': ('band', ('alpha',)),
    'classes': ('input_raster', ('fractional', 'unsafe')),
    'crs': (None, ('different_crs',)),
    'columns': ('input_gdf', ('collision',)),
    'geometry': ('input_gdf', ('point', 'invalid_polygon', 'z_geometry')),
    'summary_id': ('id_field', ('summary_id',)),
    'complex': ('band', ('complex',)),
}


def node_diagnostic(problem, dag):
    (reason, parameter), = (
        (reason, parameter) for reason, (parameter, problems) in NODE_REJECTIONS.items()
        if problem in problems
    )
    node_index, = (index for index, task in enumerate(dag['tasks'], 1) if task['id'] == 'analysis')
    operator = {'operator_id': 'raster_vector_zonal_statistics', 'node_index': node_index}
    if parameter is not None:
        operator['parameter'] = parameter
    return {'schema_version': 'addp.execution-failure/v3', 'stage': 'execution',
            'reason': 'operator_vector_zonal_frequency_' + reason, 'operator': operator}


def fixture_call(repository, env, action, names, timeout):
    if action not in ('oracle', 'verify', 'cleanup-oracle'): raise SuiteError('unknown oracle action')
    result = subprocess.run([sys.executable, 'business/scripts/online-vector-zonal-class-frequency-fixture.py', action, *names],
                            cwd=repository, env=dict(env), capture_output=True, text=True, timeout=min(150, timeout))
    if result.returncode: raise SuiteError('independent vector class frequency GeoPackage verification failed: '+result.stderr[-1000:])
    return obj(json.loads(result.stdout), 'vector class frequency physical evidence')

def current(execution, identity, identifier, dag, runtime, language, status):
    readonly.actor(execution, identity, 'develop'); readonly.execution_snapshot(execution, dag, runtime)
    if 'tenant_id' in execution:
        raise SuiteError('public Develop receipt exposes tenant_id')
    if (execution.get('execution_id') != identifier or execution.get('task_type') != 'workflow'
        or execution.get('status') != status or execution['execution_config'].get('display_language') != language):
        raise SuiteError('current execution identity/status/language differs')

MATRIX = vector_persistence.ZonalPublicationMatrix('direct.gpkg', rejections=64, entry_rejections=24, full_checks=1160, physical_calls=81, terminal_responses=112)
ENTRY_ISSUES = {'weights_null': {
    'issue_code': 'raster_reference_required',
    'issue_message': '算子 raster_vector_zonal_statistics 的栅格输入 weights_raster 必须引用当前工作流的栅格端口',
}}


def run_scenario(repository, env, client, physical_runner=fixture_call, lineage_reader=lineage.read_current,
                 *, failed_reader=lineage.read_failed_execution,
                 inventory_reader=lineage.check_execution_inventory):
    return vector_persistence.run_protected_zonal_scenario(
        repository, env, client, fixture=fixture, matrix=MATRIX, definition=definition, case_inputs=case_inputs,
        expected_lineage=expected_lineage, check_physical=check_physical, validate_item=validate_item,
        source_edges=source_edges, current=current, entry_parameters=ENTRY_PARAMETERS, entry_issues=ENTRY_ISSUES,
        node_diagnostic=node_diagnostic, messages=MESSAGES, physical_runner=physical_runner,
        lineage_reader=lineage_reader, failed_reader=failed_reader, inventory_reader=inventory_reader,
    )


def main():
    env = dict(os.environ)
    report = run_scenario(Path(__file__).resolve().parents[2], env, DiagnosticClient(env['GATEWAY_URL'], env['ADDP_ONLINE_TEST_USER_ACCESS_TOKEN'], 30, env['ADDP_ONLINE_ARTIFACT_DIR']))
    (Path(env['ADDP_ONLINE_ARTIFACT_DIR'])/'vector-zonal-class-frequency-persistence.json').write_bytes(encoded(report)); print(json.dumps(report, ensure_ascii=False, sort_keys=True))

if __name__ == '__main__':
    try: main()
    except Exception as error:
        print(f'Point sampling persistence acceptance failed: {error if isinstance(error, SuiteError) else type(error).__name__}', file=sys.stderr); raise SystemExit(1)
