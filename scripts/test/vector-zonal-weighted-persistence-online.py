#!/usr/bin/env python3
"""Sixteen complete GeoPackages, 86 exact failures, 1512 real GeoPackage rereads, fixed 600s."""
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
fixture = importlib.import_module('business.scripts.online-vector-zonal-weighted-fixture')
lineage = importlib.import_module('scripts.utils.online_raster_lineage')
def source_edges(client, identifier):
    graph = obj(client.request('GET', f'/api/v1/meta/lineage/graph?subject_kind=data_item&item_id={identifier}&direction=downstream', (200,)).payload, 'source graph')
    if graph.get('truncated') is not False: raise SuiteError('source graph is incomplete')
    return sorted(json.dumps(edge, sort_keys=True) for edge in array(graph.get('edges'), 'edges')
                  if edge.get('status') == 'active' and edge.get('relation_kind') == 'derive')
raster, support, readonly = base.raster, base.support, base.readonly
obj, array, positive, SuiteError = base.obj, base.array, base.positive, base.SuiteError
SUITE, FAILURES = fixture.SUITE, fixture.FAILURES
encoded = base.encoded
MESSAGES={}
MESSAGES.update({name:('weights_raster和weights_band必须同时显式提供且不能为null','weights_raster and weights_band must be explicitly provided together and cannot be null')for name in FAILURES[:5]})
MESSAGES['percentile_conflict']=('矢量面分区统计的权重与percentiles参数不能同时提供','Vector zonal statistics weights and percentiles cannot be provided together')
MESSAGES['negative_weight']=('面覆盖且数值有效的位置的权重必须非负','Weights at valid values covered by a zone must be nonnegative')
MESSAGES.update({name:('面覆盖且数值有效的位置必须具有有效且有限的权重，不能补零','Every valid value covered by a zone must have a valid finite weight; missing weights cannot be filled with zero')for name in FAILURES[7:12]})
for role in('values','weights'):
    MESSAGES.update({role+'_band_'+suffix:(('矢量面分区权重必须显式选择有效的一基数据波段','Vector zonal weights require a valid explicit one-based data band')if role=='weights'else('band must be a valid one-based index',)*2)for suffix in('zero','high','boolean','string')})
    MESSAGES[role+'_alpha']=('矢量面分区权重必须选择数据波段，不能选择alpha','Vector zonal weights require a data band, not alpha')if role=='weights'else('Vector zonal statistics require a data band, not alpha',)*2
    MESSAGES[role+'_complex']=('矢量面分区权重不支持所选复数数据或复数alpha','Vector zonal weights do not support selected complex data or complex alpha')if role=='weights'else('Complex-valued bands are not supported by numeric analysis',)*2
MESSAGES.update({name:('权重栅格必须与数值栅格具有相同尺寸、完整网格及语义等价CRS','The weight raster must match the value raster in dimensions, complete grid and equivalent CRS')for name in FAILURES[24:31]})
MESSAGES.update({'different_crs':('Vector zones and raster must have the same explicit CRS',)*2,'missing_crs':('CRS must be explicit and non-empty',)*2,'missing_grid':('Raster requires a geotransform',)*2,'singular_grid':('Raster grid must have a finite invertible geotransform',)*2,
    'touched_numeric':('all_touched must be a boolean',)*2,'touched_null':('all_touched must be a boolean',)*2,'prefix_null':('field_prefix must be a string',)*2,'prefix_boolean':('field_prefix must be a string',)*2})
MESSAGES.update({name:('Statistics columns must not overwrite input columns',)*2 for name in FAILURES if name.startswith('collision_')})
vector_persistence=importlib.import_module('scripts.utils.online_vector_persistence')


ENTRY_PARAMETERS = {
    'band_null': 'weights_band',
    'both_null': 'weights_raster',
    'prefix_boolean': 'field_prefix',
    'prefix_null': 'field_prefix',
    'raster_null': 'weights_raster',
    'touched_null': 'all_touched',
    'touched_numeric': 'all_touched',
    'values_band_boolean': 'band',
    'values_band_string': 'band',
    'weights_band_boolean': 'weights_band',
    'weights_band_string': 'weights_band',
}

class DiagnosticClient(base.DiagnosticClient):
    diagnostic_name = 'vector-zonal-weighted-submission-error.json'
    diagnostic_schema = 'addp.vector-zonal-weighted-submission-diagnostic/v1'

def case_roles(name):
    values,faces,weights,*_=fixture.CASES[name]
    return [('faces',faces)]*bool(faces)+[('values',values)]+[('weights',weights)]*bool(weights)
def case_inputs(name):return [source for _,source in case_roles(name)]

def definition(sources,parent,name,*,invalid=None,language='zh-cn'):
    if name not in fixture.CASES or invalid not in(None,*FAILURES)or language not in('zh-cn','en')or(invalid and name!='weighted-center.gpkg'):raise SuiteError('unknown exact vector weighted case')
    v,z,w,touched,prefix=fixture.CASES[name]
    if invalid:
        v,z,w='even.tif','small.gpkg','small-weights.tif';touched=False;prefix='zonal_'
        if invalid in FAILURES[6:12]or invalid in FAILURES[24:31]:w=invalid+'.tif'
        if invalid=='values_complex':v='complex.tif'
        if invalid=='weights_complex':w='complex.tif'
        if invalid in('missing_crs','missing_grid','singular_grid'):v=invalid+'.tif'
        if invalid=='different_crs':z='different-crs.gpkg'
    tasks=[{'id':'values','operator':'raster_load','depends_on':[],'params':{'locator':sources[v]}}]
    if w:tasks.append({'id':'weights','operator':'raster_load','depends_on':[],'params':{'locator':sources[w]}})
    if z is None:
        tasks.extend([{'id':'classes','operator':'raster_reclassify','depends_on':['values'],'params':{'input_raster':{'$ref':'values'},'band':2,'rules':fixture.class_rules()}},
            {'id':'faces','operator':'raster_polygonize','depends_on':['classes'],'params':{'input_raster':{'$ref':'classes'},'band':1,'connectivity':4}}])
    else:tasks.append({'id':'faces','operator':'load','depends_on':[],'params':{'locator':sources[z]}})
    value_ref,weight_ref,band,weight_band='values','weights',2,2
    if name=='weights-reclassified.gpkg'and not invalid:
        tasks.append({'id':'masses','operator':'raster_reclassify','depends_on':['weights'],'params':{'input_raster':{'$ref':'weights'},'band':2,'rules':fixture.weight_rules()}});weight_ref,weight_band='masses',1
    if name=='values-reclassified.gpkg'and not invalid:
        tasks.append({'id':'classes','operator':'raster_reclassify','depends_on':['values'],'params':{'input_raster':{'$ref':'values'},'band':2,'rules':fixture.class_rules()}});value_ref,band='classes',1
    params={'input_raster':{'$ref':value_ref},'input_gdf':{'$ref':'faces'},'band':band,'all_touched':touched,'field_prefix':prefix}
    if w:params.update(weights_raster={'$ref':weight_ref},weights_band=weight_band)
    if invalid=='only_raster':params.pop('weights_band')
    if invalid=='only_band':params.pop('weights_raster')
    if invalid in('raster_null','both_null'):params['weights_raster']=None
    if invalid in('band_null','both_null'):params['weights_band']=None
    if invalid=='percentile_conflict':params['percentiles']=[50]
    if invalid and '_band_'in invalid:
        role,suffix=invalid.split('_band_');params['band'if role=='values'else'weights_band']={'zero':0,'high':99,'boolean':True,'string':'2'}[suffix]
    if invalid=='values_alpha':params['band']=3
    if invalid=='weights_alpha':params['weights_band']=3
    if invalid in('touched_numeric','touched_null'):params['all_touched']=1 if invalid=='touched_numeric'else None
    if invalid in('prefix_null','prefix_boolean'):params['field_prefix']=None if invalid=='prefix_null'else True
    if invalid and invalid.startswith('collision_'):params['field_prefix']={'collision_stats':'occupied_','collision_mass':'w_','collision_sum':'s_','collision_mean':'m_'}[invalid]
    tasks.append({'id':'analysis','operator':'raster_vector_zonal_statistics','depends_on':list(dict.fromkeys([value_ref,'faces']+([weight_ref]if w else[]))),'params':params})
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
    if (value.get('publication_staging_empty') is not True or type(value.get('runtime_business_mounts')) is not int
        or value['runtime_business_mounts'] != 0 or value.get('runtime_workspaces_removed') is not True or value.get('full_source_pixels_verified') is not True or value.get('full_source_vectors_verified') is not True
        or type(value.get('full_gpkg_checks')) is not int or value['full_gpkg_checks'] != len(names)
        or value.get('oracle_sha256') != anchor or value.get('sources') != sources
        or set(obj(value.get('targets'), 'physical targets')) != set(names)):
        raise SuiteError('complete source/GeoPackage/count/cache/cleanup evidence differs')
    archives = obj(value.get('archived_gpkgs'), 'original GeoPackages')
    if set(archives) != set(names) or set(obj(value.get('archived_sources'), 'original sources')) != set(fixture.SOURCES): raise SuiteError('archive inventory differs')
    for source, fact in sources.items():
        if (type(fact.get('size_bytes')) is not int or fact['size_bytes'] <= 0 or not isinstance(fact.get('sha256'), str)
            or not re.fullmatch('[0-9a-f]{64}', fact['sha256']) or value['archived_sources'][source] != {'path': 'vector-zonal-weighted-sources/'+source, **fact}): raise SuiteError('original source hash/size differs')
    for name, fact in value['targets'].items():
        if (fact.get('complete_geometry_attributes_statistics_verified') is not True or fact.get('schema')!=[list(v) for v in fixture.schema(name)]
            or fact.get('crs')!='EPSG:3857' or not isinstance(fact.get('layer_name'),str) or not fact['layer_name']
            or type(fact.get('feature_count')) is not int or fact['feature_count']<0
            or type(fact.get('size_bytes')) is not int or fact['size_bytes']<=0
            or not isinstance(fact.get('sha256'),str) or not re.fullmatch('[0-9a-f]{64}',fact['sha256'])
            or archives[name]!={'path':'vector-zonal-weighted-gpkgs/'+name,**{k:fact[k] for k in ('size_bytes','sha256')}}):raise SuiteError('full GeoPackage schema/size/hash/archive proof differs')
        if name in previous and fact!=previous[name]:raise SuiteError('previous complete GeoPackage changed')

def validate_item(item,fact,name,expected_rows):
    sizes=vector_persistence.validate_item(item,fact,name)
    if fact['feature_count']!=len(expected_rows):raise SuiteError('GeoPackage feature count differs')
    return sizes


# Entry rejections are checked as HTTP parameter issues. The remaining cases
# must identify the analysis node and its exact persisted input diagnostic.
NODE_REJECTIONS = (
    ('weight_pair', None, ('only_raster', 'only_band')),
    ('weight_percentile', None, ('percentile_conflict',)),
    ('weight_negative', 'weights_raster', ('negative_weight',)),
    ('weight_coverage', 'weights_raster', ('nodata_weight', 'mask_weight', 'alpha_weight', 'nan_weight', 'infinite_weight')),
    ('summary_band', 'band', ('values_band_zero', 'values_band_high')),
    ('summary_alpha', 'band', ('values_alpha',)),
    ('summary_complex', 'band', ('values_complex',)),
    ('weight_band', 'weights_band', ('weights_band_zero', 'weights_band_high')),
    ('weight_alpha', 'weights_band', ('weights_alpha',)),
    ('weight_complex', 'weights_band', ('weights_complex',)),
    ('weight_grid', 'weights_raster', ('weights_size', 'weights_crs', 'weights_shifted', 'weights_rotated',
                                     'weights_missing_crs', 'weights_missing_grid', 'weights_singular')),
    ('summary_crs', None, ('different_crs',)),
    ('summary_crs_missing', 'input_raster', ('missing_crs',)),
    ('summary_grid_missing', 'input_raster', ('missing_grid',)),
    ('summary_grid', 'input_raster', ('singular_grid',)),
    ('summary_columns', 'input_gdf', ('collision_stats', 'collision_mass', 'collision_sum', 'collision_mean', 'collision_stddev')),
    ('weight_stddev_weights', 'include_weighted_stddev', ('enabled_without_weights',)),
)


def node_diagnostic(problem, dag):
    (reason, parameter), = ((reason, parameter) for reason, parameter, cases in NODE_REJECTIONS if problem in cases)
    node_index, = (i for i, task in enumerate(dag['tasks'], 1) if task['id'] == 'analysis')
    operator = {'operator_id': 'raster_vector_zonal_statistics', 'node_index': node_index}
    if parameter is not None:
        operator['parameter'] = parameter
    return {'schema_version': 'addp.execution-failure/v3', 'stage': 'execution',
            'reason': 'operator_vector_zonal_'+reason, 'operator': operator}


ENTRY_ISSUES = {
    problem: {
        'issue_code': 'raster_reference_required',
        'issue_message': '算子 raster_vector_zonal_statistics 的栅格输入 weights_raster 必须引用当前工作流的栅格端口',
    }
    for problem in ('both_null', 'raster_null')
}
ENTRY_ISSUES['both_null']['additional_issues'] = (('weights_band', 'parameter_type_invalid', None),)

def fixture_call(repository, env, action, names, timeout):
    if action not in ('oracle', 'verify', 'cleanup-oracle'): raise SuiteError('unknown oracle action')
    result = subprocess.run([sys.executable, 'business/scripts/online-vector-zonal-weighted-fixture.py', action, *names],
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

MATRIX = vector_persistence.ZonalPublicationMatrix(
    'weighted-center.gpkg', rejections=86, entry_rejections=22, full_checks=1512,
    physical_calls=103, terminal_responses=160,
)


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
    (Path(env['ADDP_ONLINE_ARTIFACT_DIR'])/'vector-zonal-weighted-persistence.json').write_bytes(encoded(report)); print(json.dumps(report, ensure_ascii=False, sort_keys=True))

if __name__ == '__main__':
    try: main()
    except Exception as error:
        print(f'Zonal weighted persistence acceptance failed: {error if isinstance(error, SuiteError) else type(error).__name__}', file=sys.stderr); raise SystemExit(1)
