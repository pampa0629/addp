#!/usr/bin/env python3
"""Twenty-four complete COGs, 60 exact failures, 1740 real COG rereads, fixed 600s."""
from __future__ import annotations
import importlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys

cog = importlib.import_module('scripts.test.raster-interpolate-idw-persistence-online')
base = cog.base
registration, online_api = cog.registration, cog.online_api
fixture = importlib.import_module('business.scripts.online-raster-line-kernel-density-fixture')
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
MESSAGE_GROUPS = {
 'method':('线密度方法必须为uniform或quartic','Line density method must be uniform or quartic'),
 'weight_field':('线密度权重字段必须显式选择现有非几何数值列名','Line density weight field must name an existing non-geometry numeric column'),
 'weight':('线密度权重必须为有限非布尔非负实数，缺失值不可跳过','Line density weights must be finite non-boolean nonnegative real numbers; missing values cannot be skipped'),
 'radius': ('线密度搜索半径必须为有限非布尔正米数','Line density search radius must be a finite positive number of metres, excluding booleans'),
 'geometry': ('线密度仅接受非空、有效、有限XY且每个分量具有正长度的二维LineString或MultiLineString','Line density requires non-empty valid finite XY two-dimensional LineStrings or MultiLineStrings with positive length in every component'),
 'crs': ('线密度线与模板必须具有相同的明确二维投影CRS及相同已知水平线性单位','Line density lines and template must share an explicit two-dimensional projected CRS with equal known horizontal linear units'),
}
FIELD_FAILURES={'field_null':None,'field_empty':'','field_blank':' ','field_bool':True,'field_number':1,'field_array':[],'field_object':{},'field_missing':'absent','field_geometry':'shape'}
METHOD_FAILURES={'method_null': None, 'method_true': True, 'method_false': False, 'method_number': 1, 'method_list': [], 'method_object': {}, 'method_empty': '', 'method_blank': ' ', 'method_case': 'Quartic', 'method_unknown': 'gaussian'}
CASES_BY_CAUSE = {
    'weight_field': (
        'field_null', 'field_empty', 'field_blank', 'field_bool', 'field_number', 'field_array',
        'field_object', 'field_missing', 'field_geometry',
    ),
    'weight': ('missing', 'negative', 'string', 'outside_missing', 'outside_negative',),
    'geometry': ('zero_point', 'zero_line', 'zero_component', 'zero_outside_z',),
    'crs': ('zero_crs',),
    'radius': ('zero_radius',),
    'method': (
        'method_null', 'method_true', 'method_false', 'method_number', 'method_list', 'method_object',
        'method_empty', 'method_blank', 'method_case', 'method_unknown',
    ),
}
CAUSES = {case: cause for cause, cases in CASES_BY_CAUSE.items() for case in cases}
MESSAGES = {case: MESSAGE_GROUPS[cause] for case, cause in CAUSES.items()}

ENTRY_PARAMETERS = {
    'field_array': 'weight_field',
    'field_bool': 'weight_field',
    'field_null': 'weight_field',
    'field_number': 'weight_field',
    'field_object': 'weight_field',
    'method_false': 'method',
    'method_list': 'method',
    'method_null': 'method',
    'method_number': 'method',
    'method_object': 'method',
    'method_true': 'method',
}


class DiagnosticClient(base.DiagnosticClient):
    diagnostic_name = 'raster-line-kernel-density-submission-error.json'
    diagnostic_schema = 'addp.raster-line-kernel-density-submission-diagnostic/v1'

def case_inputs(name):return [fixture.CASES[name][1],fixture.CASES[name][0]]
def definition(sources,parent,name,*,invalid=None,language='zh-cn'):
 if name not in fixture.CASES or invalid not in(None,*FAILURES)or language not in('zh-cn','en')or(invalid and name!='mixed.cog.tif'):raise SuiteError('unknown exact weighted line-density case')
 template,lines,radius,field,method=fixture.CASES[name]
 if invalid in FAILURES and invalid+'.gpkg'in fixture.VECTORS:lines=invalid+'.gpkg'
 if invalid=='zero_radius':radius,field=0,'zero'
 tasks=[{'id':'reference','operator':'raster_load','depends_on':[],'params':{'locator':sources[template]}},{'id':'lines','operator':'load','depends_on':[],'params':{'locator':sources[lines]}}]
 params={'input_gdf':{'$ref':'lines'},'reference_raster':{'$ref':'reference'},'radius_metres':radius}
 if method is not None:params['method']=method
 if invalid in METHOD_FAILURES:params['method']=METHOD_FAILURES[invalid]
 if field is not None:params['weight_field']=field
 if invalid in FIELD_FAILURES:params['weight_field']=FIELD_FAILURES[invalid]
 tasks.append({'id':'density','operator':'raster_line_density','depends_on':['reference','lines'],'params':params})
 tasks.append({'id':'save','operator':'raster_save','depends_on':['density'],'params':{'input_raster':{'$ref':'density'},'target_parent_locator':parent,'target_name':f'failed-{invalid}-{language}.cog.tif'if invalid else name,'write_mode':'create','profile':'cog','blocksize':128,'overview_resampling':'nearest'}})
 return {'tasks':tasks}

def expected_lineage(sources,name,target):
 inputs=[{'port':'input.'+role,'locator':sources[source]}for role,source in zip(('lines','reference'),case_inputs(name))]
 return {'schema_version':'addp.lineage-facts/v1','inputs':inputs,'outputs':[{'port':'output.save','locator':target,'write_mode':'create'}],
 'operations':[{'kind':'derive','operator':'raster_save','input_ports':[v['port']for v in inputs],'output_ports':['output.save']}]}

validate_success = raster.validate_success
validate_target_item = raster.validate_target_item

artifact_expectation = fixture.artifact_expectation

def check_physical(value,sources,previous,anchor,names):
 if (value.get('publication_staging_empty') is not True or type(value.get('runtime_business_mounts')) is not int or value['runtime_business_mounts'] != 0 or value.get('runtime_workspaces_removed')is not True or value.get('full_source_pixels_verified')is not True or value.get('full_source_vectors_verified')is not True or value.get('sources')!=sources or set(obj(value.get('targets'),'targets'))!=set(names) or type(value.get('full_cog_checks'))is not int or value['full_cog_checks']!=len(names) or value.get('oracle_sha256')!=anchor):raise SuiteError('complete source/COG/count/cleanup/oracle proof differs')
 if value.get('actual_control_pairs_verified')!=[list(pair)for pair in fixture.CONTROLS if all(n in names for n in pair)]:raise SuiteError('actual point-order or template-isolation comparisons missing')
 if value.get('actual_scale_controls_verified')!=[list(v)for v in fixture.SCALE_CONTROLS if all(n in names for n in v[:2])]:raise SuiteError('actual doubled and retraced density controls missing')
 if value.get('actual_method_controls_verified')!=[list(v)for v in fixture.METHOD_CONTROLS if all(n in names for n in v)]:raise SuiteError('actual uniform/quartic witness missing')
 oracle=obj(value.get('archived_oracle'),'original oracle')
 if set(oracle)!={fixture.ORACLE}or oracle[fixture.ORACLE].get('sha256')!=anchor or oracle[fixture.ORACLE].get('path')!='raster-line-kernel-density-oracle/'+fixture.ORACLE or type(oracle[fixture.ORACLE].get('size_bytes'))is not int or oracle[fixture.ORACLE]['size_bytes']<=0:raise SuiteError('frozen independent oracle archive differs')
 archives=obj(value.get('archived_cogs'),'original COGs')
 if set(archives)!=set(names)or set(obj(value.get('archived_sources'),'original sources'))!=set(fixture.SOURCES):raise SuiteError('archive inventory differs')
 for n,fact in sources.items():
  if type(fact.get('size_bytes'))is not int or fact['size_bytes']<=0 or not isinstance(fact.get('sha256'),str)or not re.fullmatch('[0-9a-f]{64}',fact['sha256'])or value['archived_sources'][n]!={'path':'raster-line-kernel-density-sources/'+n,**fact}:raise SuiteError('source original size/hash differs')
 flags=('cog_valid','full_pixel_and_mask_verification','independent_scalar_oracle_verified','template_mask_ignored_verified','nearest_overviews_verified','legal_zero_verified','line_length_and_full_circle_area_verified','line_density_units_verified','unnormalized_weights_verified','line_density_method_verified')
 for n,fact in value['targets'].items():
  if fact.get('method')!=(fixture.CASES[n][4]or'uniform')or fact.get('method_parameter_omitted')is not(fixture.CASES[n][4]is None):raise SuiteError('method selector/omission proof differs')
  if fact.get('weight_field')!=fixture.CASES[n][3]or fact.get('weight_field_parameter_omitted')is not(fixture.CASES[n][3]is None)or fact.get('unit')!=fixture.output_unit(n):raise SuiteError('weighted field/omission/unit proof differs')
  if any(fact.get(k)is not True for k in flags)or type(fact.get('size_bytes'))is not int or fact['size_bytes']<=0 or not isinstance(fact.get('sha256'),str)or not re.fullmatch('[0-9a-f]{64}',fact['sha256'])or type(fact.get('overview_count'))is not int or fact['overview_count']!=fixture.overview_count(n) or fact.get('has_overviews')is not bool(fixture.overview_count(n)) or archives[n]!={'path':'raster-line-kernel-density-cogs/'+n,**{k:fact[k]for k in('size_bytes','sha256')}}:raise SuiteError('complete original COG/overview/size/hash differs')
  if n in previous and fact!=previous[n]:raise SuiteError('previous complete COG changed')

def fixture_call(repository, env, action, names, timeout):
    if action not in ('oracle', 'verify', 'cleanup-oracle'): raise SuiteError('unknown oracle action')
    result = subprocess.run([sys.executable, 'business/scripts/online-raster-line-kernel-density-fixture.py', action, *names],
                            cwd=repository, env=dict(env), capture_output=True, text=True, timeout=min(150, timeout))
    if result.returncode: raise SuiteError('independent line density COG verification failed: '+result.stderr[-1000:])
    return obj(json.loads(result.stdout), 'line density physical evidence')

MATRIX = cog.COGPublicationMatrix('mixed.cog.tif', successes=24, rejections=60, entry_rejections=22, full_checks=1740, physical_calls=85, terminal_responses=124)


def run_scenario(repository, env, client, physical_runner=fixture_call, lineage_reader=lineage.read_current,
                 *, failed_reader=lineage.read_failed_execution,
                 inventory_reader=lineage.check_execution_inventory):
    return cog.run_protected_cog_scenario(
        repository, env, client, fixture=fixture, matrix=MATRIX, definition=definition,
        node_id='density', operator_id='raster_line_density',
        expected_lineage=expected_lineage, case_inputs=case_inputs, check_physical=check_physical,
        entry_parameters=ENTRY_PARAMETERS, causes=CAUSES, messages=MESSAGES,
        physical_runner=physical_runner, lineage_reader=lineage_reader, failed_reader=failed_reader,
        inventory_reader=inventory_reader,
    )


def main():
    env = dict(os.environ)
    report = run_scenario(Path(__file__).resolve().parents[2], env, DiagnosticClient(env['GATEWAY_URL'], env['ADDP_ONLINE_TEST_USER_ACCESS_TOKEN'], 30, env['ADDP_ONLINE_ARTIFACT_DIR']))
    (Path(env['ADDP_ONLINE_ARTIFACT_DIR'])/'raster-line-kernel-density-persistence.json').write_bytes(encoded(report)); print(json.dumps(report, ensure_ascii=False, sort_keys=True))

if __name__ == '__main__':
    try: main()
    except Exception as error:
        print(f'line density persistence acceptance failed: {error if isinstance(error, SuiteError) else type(error).__name__}', file=sys.stderr); raise SystemExit(1)
