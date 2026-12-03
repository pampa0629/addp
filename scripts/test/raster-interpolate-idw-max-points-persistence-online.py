#!/usr/bin/env python3
"""Sixteen complete COGs, 78 exact failures, 1384 real COG rereads, fixed 600s."""
from __future__ import annotations
import importlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys

idw = importlib.import_module('scripts.test.raster-interpolate-idw-persistence-online')
base = idw.base
registration, online_api = idw.registration, idw.online_api
fixture = importlib.import_module('business.scripts.online-raster-interpolate-idw-max-points-fixture')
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
MESSAGE_GROUPS = {'max_points': ('IDW最多支撑点数必须为非布尔正整数，省略时不限','IDW maximum support count must be a positive integer, excluding booleans; omit it for unlimited support'), 'point_counts': ('IDW最多支撑点数不得小于最少支撑点数','IDW maximum support count must not be less than minimum support count'), 'min_points': ('IDW最少支撑点数必须为非布尔正整数','IDW minimum support count must be a positive integer, excluding booleans'), 'radius': ('IDW搜索半径必须为有限正米数且不能为布尔值', 'IDW search radius must be a finite positive number of metres, excluding booleans'), 'field': ('IDW必须显式选择一个现有非几何数值字段', 'IDW requires an explicit existing non-geometry numeric field'), 'value': ('IDW样本必须为有限非布尔实数，整数须能由Float64精确表示', 'IDW samples must be finite non-boolean real numbers with integers exactly representable as Float64'), 'duplicate': ('IDW不允许重复XY坐标，包括相同数值的重复点', 'IDW forbids duplicate XY coordinates, including duplicate points with equal values'), 'geometry': ('IDW仅接受非空、有效、有限XY的二维Point', 'IDW requires non-empty valid finite XY two-dimensional Points'), 'crs': ('IDW点和模板必须具有相同的明确二维投影CRS及相同已知水平线性单位', 'IDW points and template must share an explicit two-dimensional projected CRS with equal known horizontal linear units')}
CASES_BY_CAUSE = {
    'radius': ('radius_zero', 'radius_negative', 'radius_boolean', 'radius_string',),
    'field': ('field_missing', 'field_geometry',),
    'value': ('value_null', 'value_string', 'value_unsafe',),
    'duplicate': ('duplicate_equal', 'duplicate_different', 'duplicate_outside',),
    'geometry': ('null_geometry', 'line', 'multipoint', 'z_point',),
    'crs': ('different_crs', 'geographic',),
    'min_points': (
        'min_points_null', 'min_points_true', 'min_points_false', 'min_points_zero',
        'min_points_negative', 'min_points_fraction', 'min_points_string', 'min_points_array',
        'min_points_object',
    ),
    'max_points': (
        'max_points_null', 'max_points_true', 'max_points_false', 'max_points_zero',
        'max_points_negative', 'max_points_fraction', 'max_points_string', 'max_points_array',
        'max_points_object',
    ),
    'point_counts': ('point_counts', 'point_counts_empty', 'point_counts_coincident',),
}
CAUSES = {case: cause for cause, cases in CASES_BY_CAUSE.items() for case in cases}
MESSAGES = {case: MESSAGE_GROUPS[cause] for case, cause in CAUSES.items()}

ENTRY_PARAMETERS = {
    'max_points_array': 'max_points',
    'max_points_false': 'max_points',
    'max_points_fraction': 'max_points',
    'max_points_null': 'max_points',
    'max_points_object': 'max_points',
    'max_points_string': 'max_points',
    'max_points_true': 'max_points',
    'min_points_array': 'min_points',
    'min_points_false': 'min_points',
    'min_points_fraction': 'min_points',
    'min_points_null': 'min_points',
    'min_points_object': 'min_points',
    'min_points_string': 'min_points',
    'min_points_true': 'min_points',
    'radius_boolean': 'radius_metres',
    'radius_string': 'radius_metres',
}


class DiagnosticClient(base.DiagnosticClient):
    diagnostic_name = 'raster-interpolate-idw-max-points-submission-error.json'
    diagnostic_schema = 'addp.raster-interpolate-idw-max-points-submission-diagnostic/v1'

def case_inputs(name):return [fixture.CASES[name][1],fixture.CASES[name][0]]
def definition(sources,parent,name,*,invalid=None,language='zh-cn'):
 if name not in fixture.CASES or invalid not in(None,*FAILURES)or language not in('zh-cn','en')or(invalid and name!='base.cog.tif'):raise SuiteError('unknown exact IDW case')
 template,points,radius,minimum,maximum=fixture.CASES[name]
 if invalid in FAILURES and invalid+'.gpkg'in fixture.VECTORS:points=invalid+'.gpkg'
 if invalid=='geographic':template='geographic.tif'
 if invalid=='point_counts_empty':points='empty.gpkg'
 if invalid=='point_counts_coincident':points='coincident.gpkg'
 tasks=[{'id':'reference','operator':'raster_load','depends_on':[],'params':{'locator':sources[template]}},
        {'id':'points','operator':'load','depends_on':[],'params':{'locator':sources[points]}}]
 params={'input_gdf':{'$ref':'points'},'reference_raster':{'$ref':'reference'},'field':'height_value','radius_metres':radius}
 params['min_points']=minimum
 if maximum is not None:params['max_points']=maximum
 if invalid:params['max_points']=1
 if invalid and invalid.startswith('max_points_'):params['max_points']={'max_points_null':None,'max_points_true':True,'max_points_false':False,'max_points_zero':0,'max_points_negative':-1,'max_points_fraction':1.5,'max_points_string':'2','max_points_array':[2],'max_points_object':{}}[invalid]
 if invalid and invalid.startswith('point_counts'):params.update(min_points=2,max_points=1)
 if invalid and invalid.startswith('min_points_'):params['min_points']={'min_points_null':None,'min_points_true':True,'min_points_false':False,'min_points_zero':0,'min_points_negative':-1,'min_points_fraction':1.5,'min_points_string':'2','min_points_array':[2],'min_points_object':{}}[invalid]
 if invalid and invalid.startswith('radius_'):params['radius_metres']={'radius_zero':0,'radius_negative':-1,'radius_boolean':True,'radius_string':'1'}[invalid]
 if invalid in('field_missing','field_geometry'):params['field']='absent'if invalid=='field_missing'else'shape'
 tasks.append({'id':'interpolate','operator':'raster_interpolate_idw','depends_on':['reference','points'],'params':params})
 tasks.append({'id':'save','operator':'raster_save','depends_on':['interpolate'],'params':{'input_raster':{'$ref':'interpolate'},'target_parent_locator':parent,'target_name':f'failed-{invalid}-{language}.cog.tif'if invalid else name,'write_mode':'create','profile':'cog','blocksize':128,'overview_resampling':'nearest'}})
 return {'tasks':tasks}

def expected_lineage(sources,name,target):
 inputs=[{'port':'input.'+role,'locator':sources[source]}for role,source in zip(('points','reference'),case_inputs(name))]
 return {'schema_version':'addp.lineage-facts/v1','inputs':inputs,'outputs':[{'port':'output.save','locator':target,'write_mode':'create'}],
 'operations':[{'kind':'derive','operator':'raster_save','input_ports':[v['port']for v in inputs],'output_ports':['output.save']}]}

validate_success = raster.validate_success
validate_target_item = raster.validate_target_item

artifact_expectation = fixture.artifact_expectation

def check_physical(value,sources,previous,anchor,names):
 if (value.get('publication_staging_empty') is not True or type(value.get('runtime_business_mounts')) is not int or value['runtime_business_mounts'] != 0 or value.get('runtime_workspaces_removed')is not True or value.get('full_source_pixels_verified')is not True or value.get('full_source_vectors_verified')is not True or value.get('sources')!=sources or set(obj(value.get('targets'),'targets'))!=set(names) or type(value.get('full_cog_checks'))is not int or value['full_cog_checks']!=len(names) or value.get('oracle_sha256')!=anchor):raise SuiteError('complete source/COG/count/cleanup/oracle proof differs')
 if value.get('actual_control_pairs_verified')!=[list(pair)for pair in fixture.CONTROLS if all(n in names for n in pair)]:raise SuiteError('actual unlimited or point-order comparisons missing')
 oracle=obj(value.get('archived_oracle'),'original oracle')
 if set(oracle)!={fixture.ORACLE}or oracle[fixture.ORACLE].get('sha256')!=anchor or oracle[fixture.ORACLE].get('path')!='raster-interpolate-idw-max-points-oracle/'+fixture.ORACLE or type(oracle[fixture.ORACLE].get('size_bytes'))is not int or oracle[fixture.ORACLE]['size_bytes']<=0:raise SuiteError('frozen independent oracle archive differs')
 archives=obj(value.get('archived_cogs'),'original COGs')
 if set(archives)!=set(names)or set(obj(value.get('archived_sources'),'original sources'))!=set(fixture.SOURCES):raise SuiteError('archive inventory differs')
 for n,fact in sources.items():
  if type(fact.get('size_bytes'))is not int or fact['size_bytes']<=0 or not isinstance(fact.get('sha256'),str)or not re.fullmatch('[0-9a-f]{64}',fact['sha256'])or value['archived_sources'][n]!={'path':'raster-interpolate-idw-max-points-sources/'+n,**fact}:raise SuiteError('source original size/hash differs')
 flags=('cog_valid','full_pixel_and_mask_verification','independent_scalar_oracle_verified','template_mask_ignored_verified','nearest_overviews_verified','legal_zero_verified','minimum_support_verified','nearest_support_verified')
 for n,fact in value['targets'].items():
  if any(fact.get(k)is not True for k in flags)or type(fact.get('size_bytes'))is not int or fact['size_bytes']<=0 or not isinstance(fact.get('sha256'),str)or not re.fullmatch('[0-9a-f]{64}',fact['sha256'])or type(fact.get('overview_count'))is not int or fact['overview_count']!=fixture.overview_count(n) or fact.get('has_overviews')is not bool(fixture.overview_count(n)) or archives[n]!={'path':'raster-interpolate-idw-max-points-cogs/'+n,**{k:fact[k]for k in('size_bytes','sha256')}}:raise SuiteError('complete original COG/overview/size/hash differs')
  if n in previous and fact!=previous[n]:raise SuiteError('previous complete COG changed')

def fixture_call(repository, env, action, names, timeout):
    if action not in ('oracle', 'verify', 'cleanup-oracle'): raise SuiteError('unknown oracle action')
    result = subprocess.run([sys.executable, 'business/scripts/online-raster-interpolate-idw-max-points-fixture.py', action, *names],
                            cwd=repository, env=dict(env), capture_output=True, text=True, timeout=min(150, timeout))
    if result.returncode: raise SuiteError('independent IDW COG verification failed: '+result.stderr[-1000:])
    return obj(json.loads(result.stdout), 'IDW physical evidence')


MATRIX = idw.COGPublicationMatrix('base.cog.tif', successes=16, rejections=78, entry_rejections=32, full_checks=1384, physical_calls=95, terminal_responses=124)


def run_scenario(repository, env, client, physical_runner=fixture_call, lineage_reader=lineage.read_current,
                 *, failed_reader=lineage.read_failed_execution,
                 inventory_reader=lineage.check_execution_inventory):
    return idw.run_protected_cog_scenario(
        repository, env, client, fixture=fixture, matrix=MATRIX, definition=definition,
        node_id='interpolate', operator_id='raster_interpolate_idw',
        expected_lineage=expected_lineage, case_inputs=case_inputs, check_physical=check_physical,
        entry_parameters=ENTRY_PARAMETERS, causes=CAUSES, messages=MESSAGES,
        physical_runner=physical_runner, lineage_reader=lineage_reader, failed_reader=failed_reader,
        inventory_reader=inventory_reader,
    )


def main():
    env = dict(os.environ)
    report = run_scenario(Path(__file__).resolve().parents[2], env, DiagnosticClient(env['GATEWAY_URL'], env['ADDP_ONLINE_TEST_USER_ACCESS_TOKEN'], 30, env['ADDP_ONLINE_ARTIFACT_DIR']))
    (Path(env['ADDP_ONLINE_ARTIFACT_DIR'])/'raster-interpolate-idw-max-points-persistence.json').write_bytes(encoded(report)); print(json.dumps(report, ensure_ascii=False, sort_keys=True))

if __name__ == '__main__':
    try: main()
    except Exception as error:
        print(f'IDW persistence acceptance failed: {error if isinstance(error, SuiteError) else type(error).__name__}', file=sys.stderr); raise SystemExit(1)
