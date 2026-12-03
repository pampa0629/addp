import copy
import hashlib
import importlib
import json
import tempfile
from pathlib import Path
from types import SimpleNamespace
import unittest
from unittest.mock import patch
m = importlib.import_module('scripts.test.raster-line-kernel-density-persistence-online')
cog_tests = importlib.import_module('scripts.test.raster-interpolate-idw-persistence-online_test')
from datetime import datetime, timedelta, timezone

def artifact(name):
    spec=m.fixture.artifact_expectation(name)
    return {**{k:spec[k] for k in ('width','height','band_count','source_crs','extent_srid','transform')},'artifact_type':'raster','format':'tiff','profile':'cog','size_bytes':256,'bands':[{'dtype':'Float64','nodata_is_nan':True,'nodata':None}]}

def target_item(name,identifier):
    spec=m.fixture.artifact_expectation(name)
    return {'id':identifier,'full_name':'outputs/'+name,'item_type':'file','size_bytes':256,'fingerprint':name,'scanned_at':'now','attributes':{
        'item':{'format':'tiff'},'type_info':{'media':{'width':spec['width'],'height':spec['height']}},
        'format_info':{'tiff':{'profile':'cog','is_cloud_optimized':True,'cog_check_level':'heuristic','is_tiled':True,'has_overviews':bool(m.fixture.overview_count(name))}},
        'capabilities':{'spatial':{'srid':spec['extent_srid'],'extent':spec['extent']}} if spec['extent_srid'] else {}}}
def expectations():return {n:[[0.]] for n in m.fixture.CASES}

def physical(repository,env,action,names,timeout):
 assert 0<timeout<=600
 if action=='cleanup-oracle':return {'oracle_cache_removed':True}
 sources={n:{'size_bytes':4096,'sha256':hashlib.sha256(n.encode()).hexdigest()}for n in m.fixture.SOURCES}
 flags=('cog_valid','full_pixel_and_mask_verification','independent_scalar_oracle_verified','template_mask_ignored_verified','nearest_overviews_verified','legal_zero_verified','line_length_and_full_circle_area_verified','line_density_units_verified','unnormalized_weights_verified','line_density_method_verified')
 targets={n:{'size_bytes':256,'sha256':hashlib.sha256(n.encode()).hexdigest(),'overview_count':m.fixture.overview_count(n),'has_overviews':bool(m.fixture.overview_count(n)),'weight_field':m.fixture.CASES[n][3],'weight_field_parameter_omitted':m.fixture.CASES[n][3] is None,'unit':m.fixture.output_unit(n),'method':m.fixture.CASES[n][4]or'uniform','method_parameter_omitted':m.fixture.CASES[n][4]is None,**{k:True for k in flags}}for n in names}
 result={'actual_method_controls_verified':[list(v)for v in m.fixture.METHOD_CONTROLS if all(n in names for n in v)],'actual_scale_controls_verified':[list(v)for v in m.fixture.SCALE_CONTROLS if all(n in names for n in v[:2])],'actual_control_pairs_verified':[list(pair)for pair in m.fixture.CONTROLS if all(n in names for n in pair)],'sources':sources,'targets':targets,'full_cog_checks':len(names),'runtime_workspaces_removed':True,'publication_staging_empty':True,'runtime_business_mounts':0,'full_source_pixels_verified':True,'full_source_vectors_verified':True,'oracle_sha256':'a'*64,
  'archived_oracle':{m.fixture.ORACLE:{'path':'raster-line-kernel-density-oracle/'+m.fixture.ORACLE,'size_bytes':2048,'sha256':'a'*64}},
  'archived_sources':{n:{'path':'raster-line-kernel-density-sources/'+n,**v}for n,v in sources.items()},
  'archived_cogs':{n:{'path':'raster-line-kernel-density-cogs/'+n,**{k:v[k]for k in('size_bytes','sha256')}}for n,v in targets.items()}}
 if action=='oracle':result['expectations']=expectations()
 return result

class Client(cog_tests.Client):
    node_id = 'density'
    operator_id = 'raster_line_density'

    def __init__(self):
        with patch.object(cog_tests, 'm', m):
            super().__init__()

    def preview(self, name):
        return artifact(name)


class NewHostedWorkflowTest(unittest.TestCase):
    def setUp(self):
        self.work=tempfile.TemporaryDirectory();self.addCleanup(self.work.cleanup);self.root=Path(self.work.name)
        self.env={'ONLINE_SUITE':m.SUITE,'ADDP_ONLINE_TEST_TENANT_ID':'2','ADDP_ONLINE_RASTER_LINE_KERNEL_DENSITY_NFS_ENGINE_ID':'3',
                  'GATEWAY_URL':'mock','ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN':'test-issuer','ADDP_ONLINE_TEST_TIMEOUT_SECONDS':'600','ADDP_ONLINE_TEST_RUN_ID':'raster-line-kernel-density-123-1','ADDP_ONLINE_ARTIFACT_DIR':str(self.root/'evidence')}
        self.relations=[]
    def run_case(self, client=None, worker=physical):
        with patch.object(cog_tests, 'm', m), \
                patch.object(cog_tests, 'artifact', artifact), \
                patch.object(cog_tests, 'target_item', target_item):
            return cog_tests.IDWWorkflowTest.run_case(self, client or Client(), worker)

    def test_full_matrix_24_success_60_failures_1740_checks_and_cleanup(self):
        client=Client();calls=[]
        def worker(*args): calls.append((args[2],list(args[3]))); return physical(*args)
        report=self.run_case(client,worker)
        self.assertEqual((len(report['cases']),len(report['failed_parameters']),report['full_target_checks'],report['physical_verification_calls']),(24,60,1740,85))
        self.assertEqual(sum(len(names) for action,names in calls if action=='verify'),1740)
        self.assertEqual(len(self.relations),48);self.assertTrue(report['oracle_cache_removed'])
        self.assertEqual(report['source_scan_identity']['parent_execution_id'],None)
        publication=json.loads((self.root/'evidence/raster-line-kernel-density-publication.json').read_bytes())
        self.assertEqual(set(publication['source_grants']), set(m.fixture.SOURCES))
        self.assertEqual({grant['action'] for grant in publication['source_grants'].values()}, {'read'})
        self.assertEqual({grant['expiry_mode'] for grant in publication['source_grants'].values()}, {'at_time'})
        expiry, = {grant['expires_at'] for grant in publication['source_grants'].values()}
        self.assertLessEqual(datetime.fromisoformat(expiry), datetime.now(timezone.utc) + timedelta(seconds=600))
        self.assertEqual(len(publication['productions']), 24)
        for production in publication['productions'].values():
            self.assertEqual(production['grant']['expiry_mode'], 'at_time')
            self.assertEqual(production['grant']['expires_at'], expiry)
        self.assertEqual(len(publication['revocations']), 2 * (len(m.fixture.SOURCES) + 24))
        self.assertFalse(publication['pending'])
        self.assertTrue(all(c['scan_identity']['parent_execution_id']==c['execution_id'] for c in report['cases']))
        entry = [failure for failure in report['failed_parameters'] if failure['rejection_stage'] == 'develop_entry']
        node = [failure for failure in report['failed_parameters'] if failure['rejection_stage'] == 'analysis_node']
        self.assertEqual((len(entry), len(node), len(client.executions)), (22, 38, 62))
        for failure in entry:
            self.assertTrue(failure['no_execution_created'])
            self.assertNotIn('execution_id', failure)
            receipt = failure['submission']
            raw = (self.root/'evidence'/receipt['path']).read_bytes()
            self.assertEqual((receipt['http_status'], receipt['size_bytes'], receipt['sha256']),
                             (400, len(raw), hashlib.sha256(raw).hexdigest()))
        for failure in node:
            self.assertEqual(failure['internal_execution_identity']['execution_id'], failure['execution_id'])
            self.assertEqual(failure['internal_execution_identity']['tenant_id'], 2)
        self.assertEqual({(x['problem'],x['language']) for x in report['failed_parameters']},{(p,l) for p in m.FAILURES for l in ('zh-cn','en')})
        self.assertEqual(len(list((self.root/'evidence/raster-line-kernel-density-lineage').iterdir())),24)
        offset=0
        for case in report['cases']:
            count=len(m.case_inputs(case['name']));observed=self.relations[offset:offset+count];offset+=count
            self.assertEqual([r[0] for r in observed],[client.items[n]['id'] for n in m.case_inputs(case['name'])])
            self.assertTrue(all(r[1:]==(case['target_item_id'],case['execution_id']) for r in observed))
    def test_entry_rejection_requires_original_response_and_no_execution_or_scan(self):
        for fault, error in (
            ('raw', 'original JSON differs'),
            ('http500', 'entry rejection status'),
            ('wrong-path', 'parameter path differs'),
            ('execution', 'changed the current Develop execution inventory'),
            ('scan', 'failed execution added scan'),
        ):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as directory:
                self.env['ADDP_ONLINE_ARTIFACT_DIR'] = directory
                client = Client()
                client.entry_fault = fault
                with self.assertRaisesRegex(m.SuiteError, error):
                    self.run_case(client)

    def test_role_bound_lineage_rejects_wrong_roles_operations_and_public_projection(self):
        wanted=m.expected_lineage({n:n for n in m.fixture.SOURCES},'mixed.cog.tif','target')
        for public in (False,True):
            good={**wanted,'operations':None} if public else wanted
            m.lineage.validate(good,wanted,public=public)
            for fault in ('role','missing','duplicate','operator','projection'):
                bad=copy.deepcopy(good)
                if fault=='role': bad['inputs'][0]['locator']='foreign'
                elif fault=='missing': bad['inputs'].pop()
                elif fault=='duplicate': bad['inputs'].append(bad['inputs'][0])
                elif fault=='operator': bad['operations']=[]
                else: bad['operations']=wanted['operations'] if public else None
                with self.subTest(public=public,fault=fault),self.assertRaises(m.SuiteError):m.lineage.validate(bad,wanted,public=public)
    def test_strict_physical_counts_sizes_original_archives_and_cleanup_cannot_weaken(self):
        good=physical(None,None,'verify',['mixed.cog.tif'],600)
        m.check_physical(good,good['sources'],{},'a'*64,['mixed.cog.tif'])
        for fault in ('count','bool-count','source','cleanup','flag','size','bool-size','archive','previous','anchor'):
            bad=copy.deepcopy(good);previous={}
            if fault=='count':bad['full_cog_checks']=0
            elif fault=='bool-count':bad['full_cog_checks']=True
            elif fault=='source':bad['sources']={}
            elif fault=='cleanup':bad['runtime_workspaces_removed']=False
            elif fault=='flag':bad['targets']['mixed.cog.tif']['template_mask_ignored_verified']=1
            elif fault=='size':bad['targets']['mixed.cog.tif']['size_bytes']=0
            elif fault=='bool-size':bad['targets']['mixed.cog.tif']['size_bytes']=True
            elif fault=='archive':bad['archived_cogs']={}
            elif fault=='anchor':bad['oracle_sha256']='b'*64
            else:previous={'mixed.cog.tif':{**good['targets']['mixed.cog.tif'],'size_bytes':257}}
            with self.subTest(fault=fault),self.assertRaises(m.SuiteError):m.check_physical(bad,good['sources'],previous,'a'*64,['mixed.cog.tif'])
    def test_failures_preserve_primary_and_cleanup_error(self):
        actions=[]
        def broken(repo,env,action,names,timeout):
            actions.append(action)
            if action=='oracle':raise m.SuiteError('first oracle failed')
            raise m.SuiteError('cleanup also failed')
        with self.assertRaisesRegex(m.SuiteError,'first oracle failed; grant or oracle cleanup also failed'):self.run_case(worker=broken)
        self.assertEqual(actions,['oracle','cleanup-oracle'])
    def test_exact_failure_stage_language_scan_lineage_and_budget_are_enforced(self):
        for fault in ('diagnostic','query','scan','edge','identity','parent','budget','cleanup'):
            with self.subTest(fault=fault),tempfile.TemporaryDirectory() as directory:
                self.env['ADDP_ONLINE_ARTIFACT_DIR']=directory;client=Client();worker=physical;self.env['ADDP_ONLINE_TEST_TIMEOUT_SECONDS']='600'
                if fault=='diagnostic':
                    def change(value):
                        if value['status']=='failed':
                            value['error_details']['diagnostic']['operator']['node_index'] = 1
                    client.mutation = change
                elif fault=='query':client.rewrite=True
                elif fault=='scan':client.added_scan=True
                elif fault=='edge':client.added_edge=True
                elif fault=='identity':client.mutation=lambda value:value.update(triggered_by=34)
                elif fault=='parent':client.scan_fault=True
                elif fault=='budget':self.env['ADDP_ONLINE_TEST_TIMEOUT_SECONDS']='601'
                else:
                    def worker(*args):return {'oracle_cache_removed':False} if args[2]=='cleanup-oracle' else physical(*args)
                expected = {'diagnostic':'wrong exact failure', 'query':'query language rewrote', 'scan':'failed execution added scan', 'edge':'failed execution added derived', 'identity':'execution owner', 'parent':'scan identity', 'budget':'exactly 600', 'cleanup':'oracle cleanup proof'}[fault]
                with self.assertRaisesRegex(m.SuiteError,expected):self.run_case(client,worker)

    def test_all_source_and_target_meta_snapshots_and_two_inputs(self):
        self.run_case()
        evidence=self.root/'evidence'
        before=json.loads((evidence/'source-meta-before.json').read_bytes());after=json.loads((evidence/'source-meta-after.json').read_bytes())
        self.assertEqual(before,after);self.assertEqual(len(before),len(m.fixture.SOURCES))
        self.assertEqual(len(json.loads((evidence/'target-meta-after.json').read_bytes())),24)
        for name in m.fixture.CASES:self.assertTrue((evidence/('target-'+name+'-meta-before.json')).is_file())
        for kind in ('source','target'):
            with self.subTest(kind=kind),tempfile.TemporaryDirectory()as directory:
                self.env['ADDP_ONLINE_ARTIFACT_DIR']=directory;client=Client();original=client.request;changed=set()
                def request(method,path,expected,body=None,headers=None):
                    result=original(method,path,expected,body,headers)
                    if '/meta/items/'in path and len(client.executions)>24:
                        identifier=int(path.rsplit('/',1)[-1]);hit=identifier<1000 if kind=='source'else identifier>=1000
                        if hit:result.payload['scanned_at']='changed'
                    return result
                client.request=request
                with self.assertRaisesRegex(m.SuiteError,'Meta facts identity|metadata changed'):self.run_case(client)

    def test_fixed_case_dags_roles_and_complete_preview(self):
        sources={n:n for n in m.fixture.SOURCES}
        for name in m.fixture.CASES:
            dag=m.definition(sources,'parent',name);op=next(t for t in dag['tasks']if t['id']=='density')
            self.assertEqual(op['params']['radius_metres'],m.fixture.CASES[name][2])
            self.assertEqual(set(op['params']),{'input_gdf','reference_raster','radius_metres'}|({'weight_field'}if m.fixture.CASES[name][3]is not None else set())|({'method'}if m.fixture.CASES[name][4]is not None else set()))
            self.assertEqual(op['operator'],'raster_line_density');self.assertEqual(dag['tasks'][-1]['params']['write_mode'],'create')
            self.assertEqual([v['port']for v in m.expected_lineage(sources,name,'target')['inputs']],['input.lines','input.reference'])
            good=Client().preview(name);m.raster.validate_raster_artifact(good,m.fixture.artifact_expectation(name))
            for key,value in(('width',0),('source_crs','EPSG:4326'),('bands',[])):
                bad=copy.deepcopy(good);bad[key]=value
                with self.assertRaises(m.SuiteError):m.raster.validate_raster_artifact(bad,m.fixture.artifact_expectation(name))

    def test_incomplete_source_graph_is_not_silently_accepted(self):
        client=Client()
        with patch.object(client,'request',return_value=SimpleNamespace(payload={'edges':[],'truncated':None})):
            with self.assertRaisesRegex(m.SuiteError,'source graph is incomplete'):m.source_edges(client,10)

    def test_all_fixed_failure_dags_have_two_actual_sources(self):
        sources={n:n for n in m.fixture.SOURCES}
        self.assertEqual(len(m.FAILURES),30)
        for problem in m.FAILURES:
            dag=m.definition(sources,'parent','mixed.cog.tif',invalid=problem)
            self.assertEqual(dag['tasks'][-1]['params']['target_name'],'failed-'+problem+'-zh-cn.cog.tif')
            self.assertEqual(len([t for t in dag['tasks']if t['operator']in('load','raster_load')]),2)

    def test_overview_and_template_isolation_proof_cannot_weaken(self):
        for name in ('mixed.cog.tif','foot-block.cog.tif'):
            good=physical(None,None,'verify',[name],600)
            for key,value in(('overview_count',True),('has_overviews',not bool(m.fixture.overview_count(name))),('template_mask_ignored_verified',False),('nearest_overviews_verified',False)):
                bad=copy.deepcopy(good);bad['targets'][name][key]=value
                with self.subTest(name=name,key=key),self.assertRaises(m.SuiteError):m.check_physical(bad,good['sources'],{},'a'*64,[name])

    def test_raw_terminal_inventory_and_sizes_are_strict(self):
        self.run_case()
        self.assertEqual(len(list((self.root/'evidence').glob('entry-*.json'))),22)
        self.assertEqual(len(list((self.root/'evidence/line-kernel-density-terminal-responses').glob('*.json'))),124)
        for fault in ('artifact','physical','meta'):
            values=[{'size_bytes':256}for _ in range(3)];values[('artifact','physical','meta').index(fault)]['size_bytes']=True
            with self.subTest(fault=fault),self.assertRaises(m.SuiteError):m.raster.strict_sizes(*values)

    def test_actual_point_order_template_and_duplicate_controls_cannot_weaken(self):
        names=list(m.fixture.CASES);good=physical(None,None,'verify',names,600)
        for key in('actual_control_pairs_verified','actual_scale_controls_verified','line_length_and_full_circle_area_verified','line_density_units_verified','unnormalized_weights_verified','line_density_method_verified'):
            bad=copy.deepcopy(good)
            if key.startswith('actual_'):bad[key]=[]
            else:bad['targets']['mixed.cog.tif'][key]=False
            with self.subTest(key=key),self.assertRaises(m.SuiteError):m.check_physical(bad,good['sources'],{},'a'*64,names)


    def test_all_nine_weight_field_failure_values_are_json_exact_and_not_silently_dropped(self):
        values={'field_null':None,'field_empty':'','field_blank':' ','field_bool':True,'field_number':1,'field_array':[],'field_object':{},'field_missing':'absent','field_geometry':'shape'}
        self.assertEqual(m.FIELD_FAILURES,values)
        for problem,wanted in values.items():
            dag=m.definition({n:n for n in m.fixture.SOURCES},'parent','mixed.cog.tif',invalid=problem)
            actual=dag['tasks'][-2]['params']['weight_field'];self.assertEqual(type(actual),type(wanted));self.assertEqual(actual,wanted);json.dumps(dag,allow_nan=False)
        omitted=m.definition({n:n for n in m.fixture.SOURCES},'parent','omitted.cog.tif')['tasks'][-2]['params']
        self.assertNotIn('weight_field',omitted)


    def test_all_twenty_failure_sources_keep_accurate_weight_geometry_and_crs_roles(self):
        self.assertEqual(len(m.FAILURES),30)
        for problem in m.FAILURES:
            dag=m.definition({n:n for n in m.fixture.SOURCES},'parent','mixed.cog.tif',invalid=problem)
            self.assertEqual(dag['tasks'][1]['id'],'lines')
            wanted=problem+'.gpkg'if problem+'.gpkg'in m.fixture.VECTORS else'lines.gpkg'
            self.assertEqual(dag['tasks'][1]['params']['locator'],wanted)
            self.assertEqual(dag['tasks'][0]['params']['locator'],'template.tif')
            self.assertEqual(dag['tasks'][2]['operator'],'raster_line_density')
            if problem.startswith('zero_'):self.assertEqual(dag['tasks'][2]['params']['weight_field'],'zero'if problem=='zero_radius'else'mass')
            if problem=='zero_radius':self.assertEqual(dag['tasks'][2]['params']['radius_metres'],0)

    def test_both_doubled_and_retraced_actual_saved_controls_are_required(self):
        names=list(m.fixture.CASES);good=physical(None,None,'verify',names,600)
        self.assertEqual(good['actual_scale_controls_verified'],[list(v)for v in m.fixture.SCALE_CONTROLS])
        for value in ([],[list(m.fixture.SCALE_CONTROLS[0])],[[*m.fixture.SCALE_CONTROLS[0][:2],3],list(m.fixture.SCALE_CONTROLS[1])]):
            bad=copy.deepcopy(good);bad['actual_scale_controls_verified']=value
            with self.assertRaises(m.SuiteError):m.check_physical(bad,good['sources'],{},'a'*64,names)

    def test_weight_selector_units_omission_and_unnormalized_proof_cannot_weaken(self):
        for name in('omitted.cog.tif','mixed.cog.tif'):
            good=physical(None,None,'verify',[name],600);m.check_physical(good,good['sources'],{},'a'*64,[name])
            for key,value in(('weight_field','absent'),('weight_field_parameter_omitted',1 if name.startswith('omitted')else 0),('unit','wrong'),('unnormalized_weights_verified',False)):
                bad=copy.deepcopy(good);bad['targets'][name][key]=value
                with self.subTest(name=name,key=key),self.assertRaises(m.SuiteError):m.check_physical(bad,good['sources'],{},'a'*64,[name])

    def test_ten_method_failures_are_json_exact_and_not_defaulted(self):
        values={'method_null':None,'method_true':True,'method_false':False,'method_number':1,'method_list':[],'method_object':{},'method_empty':'','method_blank':' ','method_case':'Quartic','method_unknown':'gaussian'}
        self.assertEqual(m.METHOD_FAILURES,values)
        for problem,wanted in values.items():
            dag=m.definition({n:n for n in m.fixture.SOURCES},'parent','mixed.cog.tif',invalid=problem)
            actual=dag['tasks'][-2]['params']['method'];self.assertEqual(type(actual),type(wanted));self.assertEqual(actual,wanted);json.dumps(dag,allow_nan=False)
        for name in m.fixture.CASES:
            params=m.definition({n:n for n in m.fixture.SOURCES},'parent',name)['tasks'][-2]['params']
            if m.fixture.CASES[name][4]is None:self.assertNotIn('method',params)
            else:self.assertEqual(params['method'],m.fixture.CASES[name][4])

    def test_actual_method_witness_and_selector_omission_cannot_weaken(self):
        names=list(m.fixture.CASES);good=physical(None,None,'verify',names,600)
        for key,value in(('actual_method_controls_verified',[]),('method','uniform'),('method_parameter_omitted',1),('line_density_method_verified',False)):
            bad=copy.deepcopy(good)
            if key=='actual_method_controls_verified':bad[key]=value
            else:bad['targets']['mixed.cog.tif'][key]=value
            with self.subTest(key=key),self.assertRaises(m.SuiteError):m.check_physical(bad,good['sources'],{},'a'*64,names)

    def test_method_omission_boolean_proof_rejects_numeric_lookalikes(self):
        for name,value in(('uniform-default.cog.tif',1),('mixed.cog.tif',0)):
            good=physical(None,None,'verify',[name],600);m.check_physical(good,good['sources'],{},'a'*64,[name]);bad=copy.deepcopy(good);bad['targets'][name]['method_parameter_omitted']=value
            with self.subTest(name=name),self.assertRaises(m.SuiteError):m.check_physical(bad,good['sources'],{},'a'*64,[name])
