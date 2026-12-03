#!/usr/bin/env python3
"""Sixteen complete GeoPackages, 100 exact failures, 1736 real GeoPackage rereads, fixed 600s."""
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
fixture = importlib.import_module('business.scripts.online-vector-zonal-area-weighted-stddev-fixture')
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
MESSAGES={name:('include_area_weighted必须是布尔值','include_area_weighted must be a boolean')for name in FAILURES[:8]}
MESSAGES.update({name:('矢量面分区面积加权与百分位、外部权重及加权标准差互斥','Vector zonal area weighting is mutually exclusive with percentiles, external weights and weighted standard deviation')for name in FAILURES[8:16]})
MESSAGES.update({name:('band must be a valid one-based index',)*2 for name in FAILURES[16:20]})
MESSAGES['values_alpha']=('Vector zonal statistics require a data band, not alpha',)*2
MESSAGES['values_complex']=('Complex-valued bands are not supported by numeric analysis',)*2
MESSAGES['different_crs']=('Vector zones and raster must have the same explicit CRS',)*2
MESSAGES.update({name:('矢量面分区面积加权要求已知线性单位的二维非复合投影CRS，请显式重投影','Vector zonal area weighting requires a two-dimensional non-compound projected CRS with known linear units; reproject explicitly')for name in('geographic','compound')})
MESSAGES.update({'missing_crs':('CRS must be explicit and non-empty',)*2,'missing_grid':('Raster requires a geotransform',)*2,'singular_grid':('Raster grid must have a finite invertible geotransform',)*2})
MESSAGES.update({name:('Statistics columns must not overwrite input columns',)*2 for name in FAILURES[28:32]})
MESSAGES.update({name:('Raster polygon analysis requires valid non-empty finite two-dimensional Polygon or MultiPolygon geometry',)*2 for name in('invalid_face','nonpolygon')})
MESSAGES.update({'touched_numeric':('all_touched must be a boolean',)*2,'touched_null':('all_touched must be a boolean',)*2,'prefix_null':('field_prefix must be a string',)*2,'prefix_boolean':('field_prefix must be a string',)*2})

MESSAGES.update({name:('include_area_weighted_stddev必须是布尔值','include_area_weighted_stddev must be a boolean')for name in FAILURES[38:46]})
MESSAGES.update({name:('面积加权总体标准差须显式启用include_area_weighted','Area-weighted population standard deviation requires include_area_weighted enabled')for name in FAILURES[46:48]})
MESSAGES.update({name:('Statistics columns must not overwrite input columns',)*2 for name in FAILURES[48:50]})

vector_persistence=importlib.import_module('scripts.utils.online_vector_persistence')


ENTRY_PARAMETERS = {
    'band_null': 'weights_band',
    'flag_fraction': 'include_area_weighted',
    'flag_list': 'include_area_weighted',
    'flag_null': 'include_area_weighted',
    'flag_object': 'include_area_weighted',
    'flag_one': 'include_area_weighted',
    'flag_string_false': 'include_area_weighted',
    'flag_string_true': 'include_area_weighted',
    'flag_zero': 'include_area_weighted',
    'percentile_null': 'percentiles',
    'prefix_boolean': 'field_prefix',
    'prefix_null': 'field_prefix',
    'raster_null': 'weights_raster',
    'sd_flag_fraction': 'include_area_weighted_stddev',
    'sd_flag_list': 'include_area_weighted_stddev',
    'sd_flag_null': 'include_area_weighted_stddev',
    'sd_flag_object': 'include_area_weighted_stddev',
    'sd_flag_one': 'include_area_weighted_stddev',
    'sd_flag_string_false': 'include_area_weighted_stddev',
    'sd_flag_string_true': 'include_area_weighted_stddev',
    'sd_flag_zero': 'include_area_weighted_stddev',
    'touched_null': 'all_touched',
    'touched_numeric': 'all_touched',
    'values_band_boolean': 'band',
    'values_band_string': 'band',
}

class DiagnosticClient(base.DiagnosticClient):
    diagnostic_name = 'vector-zonal-area-weighted-stddev-submission-error.json'
    diagnostic_schema = 'addp.vector-zonal-area-weighted-stddev-submission-diagnostic/v1'

def case_roles(name):
    values,faces,*_=fixture.CASES[name]
    return [('faces',faces)]*bool(faces)+[('values',values)]
def case_inputs(name):return[source for _,source in case_roles(name)]

def definition(sources,parent,name,*,invalid=None,language='zh-cn'):
    if name not in fixture.CASES or invalid not in(None,*FAILURES)or language not in('zh-cn','en')or(invalid and name!='area-center.gpkg'):raise SuiteError('unknown exact vector area case')
    v,z,touched,prefix=fixture.CASES[name]
    if invalid:
        v,z='small.tif','small.gpkg';touched=False;prefix='zonal_'
        if invalid=='values_complex':v='complex.tif'
        if invalid in('geographic','compound','missing_crs','missing_grid','singular_grid'):v=invalid+'.tif'
        if invalid=='geographic':z='geographic.gpkg'
        if invalid=='compound':z='compound.gpkg'
        if invalid=='different_crs':z='different-crs.gpkg'
        if invalid=='invalid_face':z='invalid.gpkg'
        if invalid=='nonpolygon':z='line.gpkg'
        if invalid in('sd_collision_default','sd_collision_empty'):z='sd-collision.gpkg'if invalid=='sd_collision_default'else'sd-empty-collision.gpkg'
    tasks=[{'id':'values','operator':'raster_load','depends_on':[],'params':{'locator':sources[v]}}]
    if z is None:
        tasks.extend([{'id':'classes','operator':'raster_reclassify','depends_on':['values'],'params':{'input_raster':{'$ref':'values'},'band':2,'rules':fixture.class_rules()}},
                      {'id':'faces','operator':'raster_polygonize','depends_on':['classes'],'params':{'input_raster':{'$ref':'classes'},'band':1,'connectivity':4}}])
    else:tasks.append({'id':'faces','operator':'load','depends_on':[],'params':{'locator':sources[z]}})
    value_ref,band='values',2
    if name=='values-reclassified.gpkg'and not invalid:
        tasks.append({'id':'classes','operator':'raster_reclassify','depends_on':['values'],'params':{'input_raster':{'$ref':'values'},'band':2,'rules':fixture.class_rules()}});value_ref,band='classes',1
    params={'input_raster':{'$ref':value_ref},'input_gdf':{'$ref':'faces'},'band':band,'all_touched':touched,'field_prefix':prefix}
    if name!='control-default.gpkg'or invalid:params['include_area_weighted']=True if invalid else fixture.enabled(name)
    if not name.startswith('control-')or invalid:params['include_area_weighted_stddev']=True
    if name=='control-false.gpkg'and not invalid:params['include_area_weighted_stddev']=False
    if invalid in FAILURES[:8]:params['include_area_weighted']=dict(flag_null=None,flag_zero=0,flag_one=1,flag_fraction=.5,flag_string_true='true',flag_string_false='false',flag_list=[],flag_object={})[invalid]
    if invalid in('percentile_null','percentile_value'):params['percentiles']=None if invalid=='percentile_null'else [50]
    if invalid in('raster_null','raster_reference'):params['weights_raster']=None if invalid=='raster_null'else{'$ref':'values'}
    if invalid in('band_null','band_value'):params['weights_band']=None if invalid=='band_null'else 2
    if invalid=='weight_pair':params.update(weights_raster={'$ref':'values'},weights_band=2)
    if invalid=='stddev_enabled':params['include_weighted_stddev']=True
    if invalid in FAILURES[16:20]:params['band']=dict(values_band_zero=0,values_band_high=99,values_band_boolean=True,values_band_string='2')[invalid]
    if invalid=='values_alpha':params['band']=3
    if invalid in FAILURES[28:32]:params['field_prefix']=dict(collision_covered='c_',collision_valid='v_',collision_area_mean='a_',collision_stats='occupied_')[invalid]
    if invalid in('touched_numeric','touched_null'):params['all_touched']=1 if invalid=='touched_numeric'else None
    if invalid in('prefix_null','prefix_boolean'):params['field_prefix']=None if invalid=='prefix_null'else True
    if invalid in FAILURES[38:46]:params['include_area_weighted_stddev']=dict(sd_flag_null=None,sd_flag_zero=0,sd_flag_one=1,sd_flag_fraction=.5,sd_flag_string_true='true',sd_flag_string_false='false',sd_flag_list=[],sd_flag_object={})[invalid]
    if invalid=='sd_area_missing':params.pop('include_area_weighted')
    if invalid=='sd_area_false':params['include_area_weighted']=False
    if invalid=='sd_collision_empty':params['field_prefix']=''
    tasks.append({'id':'analysis','operator':'raster_vector_zonal_statistics','depends_on':list(dict.fromkeys([value_ref,'faces'])),'params':params})
    tasks.append({'id':'save','operator':'save','depends_on':['analysis'],'params':{'input_df':{'$ref':'analysis'},'target_parent_locator':parent,'target_name':f'failed-{invalid}-{language}.gpkg'if invalid else name,'mode':'fail'}})
    return {'tasks':tasks}

def expected_lineage(sources,name,target):
    inputs=[{'port':'input.'+role,'locator':sources[source]}for role,source in case_roles(name)]
    return {'schema_version':'addp.lineage-facts/v1','inputs':inputs,'outputs':[{'port':'output.save','locator':target,'write_mode':'create'}],
        'operations':[{'kind':'derive','operator':'save','input_ports':[v['port']for v in inputs],'output_ports':['output.save']}]}

def validate_preview(preview,expected,name):
    # GeoDataFrame's public projection is a complete FeatureCollection. Physical
    # GeoPackage field types and byte fidelity are checked independently below.
    if not isinstance(preview,dict) or preview.get('type')!='FeatureCollection' or len(array(preview.get('features'),'features'))!=len(expected):raise SuiteError('complete vector projection differs')
    crs={'type':'name','properties':{'name':'urn:ogc:def:crs:EPSG::'+fixture.case_crs(name).split(':')[1]}}
    if preview.get('crs')!=crs:raise SuiteError('vector projection CRS differs')
    remaining=list(expected)
    for feature in preview['features']:
        if feature.get('type')!='Feature':raise SuiteError('Feature required')
        geometry=obj(feature.get('geometry'),'geometry');props=obj(feature.get('properties'),'properties')
        if geometry.get('type') not in ('Polygon','MultiPolygon') or not isinstance(geometry.get('coordinates'),list):raise SuiteError('polygon projection required')
        # Full topological geometry and byte fidelity are verified in the Runtime
        # worker on every reread. Host preparation needs no new geometry library.
        matches=[i for i,row in enumerate(remaining) if all(props.get(k)==v for k,v in row['properties'].items() if k in ('source_row','class_value')) and (name=='classified.gpkg' or i==0)]
        accepted=[]
        for index in matches:
            try:fixture.validate_properties(props,remaining[index]['properties'],name)
            except fixture.FixtureError:continue
            accepted.append(index)
        if len(accepted)!=1:raise SuiteError('complete vector properties/order differs')
        remaining.pop(accepted[0])


def check_physical(value, sources, previous, anchor, names):
    if (value.get('publication_staging_empty') is not True
        or type(value.get('runtime_business_mounts')) is not int or value['runtime_business_mounts'] != 0
        or value.get('runtime_workspaces_removed') is not True or value.get('full_source_pixels_verified') is not True or value.get('full_source_vectors_verified') is not True
        or type(value.get('full_gpkg_checks')) is not int or value['full_gpkg_checks'] != len(names)
        or value.get('oracle_sha256') != anchor or value.get('sources') != sources
        or set(obj(value.get('targets'), 'physical targets')) != set(names)):
        raise SuiteError('complete source/GeoPackage/count/cache/cleanup evidence differs')
    archives = obj(value.get('archived_gpkgs'), 'original GeoPackages')
    if set(archives) != set(names) or set(obj(value.get('archived_sources'), 'original sources')) != set(fixture.SOURCES): raise SuiteError('archive inventory differs')
    for source, fact in sources.items():
        if (type(fact.get('size_bytes')) is not int or fact['size_bytes'] <= 0 or not isinstance(fact.get('sha256'), str)
            or not re.fullmatch('[0-9a-f]{64}', fact['sha256']) or value['archived_sources'][source] != {'path': 'vector-zonal-area-weighted-stddev-sources/'+source, **fact}): raise SuiteError('original source hash/size differs')
    for name, fact in value['targets'].items():
        if (fact.get('complete_geometry_attributes_statistics_verified') is not True or fact.get('schema')!=[list(v) for v in fixture.schema(name)]
            or fact.get('crs')!=fixture.case_crs(name) or not isinstance(fact.get('layer_name'),str) or not fact['layer_name']
            or type(fact.get('feature_count')) is not int or fact['feature_count']<0
            or type(fact.get('size_bytes')) is not int or fact['size_bytes']<=0
            or not isinstance(fact.get('sha256'),str) or not re.fullmatch('[0-9a-f]{64}',fact['sha256'])
            or archives[name]!={'path':'vector-zonal-area-weighted-stddev-gpkgs/'+name,**{k:fact[k] for k in ('size_bytes','sha256')}}):raise SuiteError('full GeoPackage schema/size/hash/archive proof differs')
        if name in previous and fact!=previous[name]:raise SuiteError('previous complete GeoPackage changed')

def validate_item(item,fact,name,expected_rows):
    sizes=vector_persistence.validate_item(item,fact,name)
    if fact['feature_count']!=len(expected_rows):raise SuiteError('GeoPackage feature count differs')
    return sizes

# These exact diagnostic bindings cover the fixed operator-node failures.
NODE_REJECTIONS = (
    ('operator_vector_zonal_area_conflict', None, ('percentile_value', 'raster_reference', 'band_value', 'weight_pair', 'stddev_enabled')),
    ('operator_vector_zonal_summary_band', 'band', ('values_band_zero', 'values_band_high')),
    ('operator_vector_zonal_summary_alpha', 'band', ('values_alpha',)),
    ('operator_vector_zonal_summary_complex', 'band', ('values_complex',)),
    ('operator_vector_zonal_summary_crs', None, ('different_crs',)),
    ('operator_vector_zonal_area_units', 'input_raster', ('geographic', 'compound')),
    ('operator_vector_zonal_summary_crs_missing', 'input_raster', ('missing_crs',)),
    ('operator_vector_zonal_summary_grid_missing', 'input_raster', ('missing_grid',)),
    ('operator_vector_zonal_summary_grid', 'input_raster', ('singular_grid',)),
    ('operator_vector_zonal_summary_columns', 'input_gdf', ('collision_covered', 'collision_valid', 'collision_area_mean', 'collision_stats', 'sd_collision_default', 'sd_collision_empty')),
    ('operator_vector_zonal_summary_geometry', 'input_gdf', ('invalid_face', 'nonpolygon')),
    ('operator_vector_zonal_area_stddev_area', 'include_area_weighted_stddev', ('sd_area_missing', 'sd_area_false')),
)


def node_diagnostic(problem, dag):
    (reason, parameter), = (
        (reason, parameter) for reason, parameter, problems in NODE_REJECTIONS if problem in problems
    )
    node_index, = (index for index, task in enumerate(dag['tasks'], 1) if task['id'] == 'analysis')
    operator = {'operator_id': 'raster_vector_zonal_statistics', 'node_index': node_index}
    if parameter is not None:
        operator['parameter'] = parameter
    return {'schema_version': 'addp.execution-failure/v3', 'stage': 'execution',
            'reason': reason, 'operator': operator}


def fixture_call(repository, env, action, names, timeout):
    if action not in ('oracle', 'verify', 'cleanup-oracle'): raise SuiteError('unknown oracle action')
    result = subprocess.run([sys.executable, 'business/scripts/online-vector-zonal-area-weighted-stddev-fixture.py', action, *names],
                            cwd=repository, env=dict(env), capture_output=True, text=True, timeout=min(150, timeout))
    if result.returncode: raise SuiteError('independent vector zonal GeoPackage verification failed: '+result.stderr[-1000:])
    return obj(json.loads(result.stdout), 'zonal physical evidence')

def current(execution, identity, identifier, dag, runtime, language, status):
    readonly.actor(execution, identity, 'develop'); readonly.execution_snapshot(execution, dag, runtime)
    if 'tenant_id' in execution:
        raise SuiteError('public Develop receipt exposes tenant_id')
    if (execution.get('execution_id') != identifier or execution.get('task_type') != 'workflow'
        or execution.get('status') != status or execution['execution_config'].get('display_language') != language):
        raise SuiteError('current execution identity/status/language differs')

MATRIX = vector_persistence.ZonalPublicationMatrix('area-center.gpkg', rejections=100, entry_rejections=50, full_checks=1736, physical_calls=117, terminal_responses=132)
ENTRY_ISSUES = {
    problem: {
        'issue_code': 'raster_reference_required',
        'issue_message': '算子 raster_vector_zonal_statistics 的栅格输入 weights_raster 必须引用当前工作流的栅格端口',
    }
    for problem, parameter in ENTRY_PARAMETERS.items() if parameter == 'weights_raster'
}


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
    (Path(env['ADDP_ONLINE_ARTIFACT_DIR'])/'vector-zonal-area-weighted-stddev-persistence.json').write_bytes(encoded(report)); print(json.dumps(report, ensure_ascii=False, sort_keys=True))

if __name__ == '__main__':
    try: main()
    except Exception as error:
        print(f'Zonal weighted stddev persistence acceptance failed: {error if isinstance(error, SuiteError) else type(error).__name__}', file=sys.stderr); raise SystemExit(1)
