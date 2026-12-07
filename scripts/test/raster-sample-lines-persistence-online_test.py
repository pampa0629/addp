import copy
from functools import partial
from datetime import datetime, timedelta, timezone
import hashlib
import importlib
import json
import tempfile
from pathlib import Path
from types import SimpleNamespace
import unittest
import uuid
from unittest.mock import patch
m = importlib.import_module('scripts.test.raster-sample-lines-persistence-online')
point_tests = importlib.import_module('scripts.test.raster-sample-points-persistence-online_test')

def expectations(scope=m.fixture.LINE_SCOPE):
 if scope is m.fixture.PROFILE_SCOPE:
    return {name: ([] if name=='empty.gpkg' else [
        {'properties': {'source_row':1,'distance_m':float(index),'elevation_m':height,'sample_status':status},
         'geometry_wkb':'','geometry_coordinates':[101.+index,198.5]}
        for index,(height,status) in enumerate(((0.,'ok'),(None,'nodata'),(42.,'ok')))])
        for name in scope.CASES}
 return {name:([]if name=='empty.gpkg'else[{'properties':{'source_row':1,'label':'point-1','nullable_label':None,'business_value':-2.5,'sample_value':0.,'sample_status':'ok'},'geometry_wkb':'','geometry_coordinates':[101.,198.5]}])for name in m.fixture.CASES}

def physical(repository,env,action,names,timeout,*,scope=m.fixture.LINE_SCOPE):
    assert 0<timeout<=600
    if action=='cleanup-oracle':return {'oracle_cache_removed':True}
    sources={name:{'size_bytes':4096,'sha256':hashlib.sha256(name.encode()).hexdigest()} for name in scope.SOURCES}
    targets={name:{'size_bytes':256,'sha256':hashlib.sha256(name.encode()).hexdigest(),'feature_count':len(expectations(scope)[name]),'schema':[list(v) for v in m.fixture.schema(name,scope)],
        'storage_fids':list(range(len(expectations(scope)[name]))),'storage_fid_column':'_internal_fid','independent_storage_fid_verified':True,'layer_name':'result','crs':'EPSG:'+str(m.fixture.vector_crs(scope.CASES[name][1])),'complete_geometry_attributes_statistics_verified':True} for name in names}
    if scope is m.fixture.PROFILE_SCOPE:
        for name, fact in targets.items():
            fact['profile_segments'] = [] if name=='empty.gpkg' else [[[1,0.]],[[1,2.]]]
    result={'sources':sources,'targets':targets,'full_gpkg_checks':len(names),'runtime_workspaces_removed':True,'publication_staging_empty':True,'runtime_business_mounts':0,'full_source_pixels_verified':True,'full_source_vectors_verified':True,'oracle_sha256':'a'*64,
        'archived_oracle':{scope.ORACLE:{'path':scope.PREFIX+'-oracle/'+scope.ORACLE,'size_bytes':2048,'sha256':'a'*64}},
        'archived_sources':{n:{'path':scope.PREFIX+'-sources/'+n,**v} for n,v in sources.items()},
        'archived_gpkgs':{n:{'path':scope.PREFIX+'-gpkgs/'+n,**{k:v[k] for k in ('size_bytes','sha256')}} for n,v in targets.items()}}
    if action=='oracle':result['expectations']=expectations(scope)
    return result

class Client(point_tests.Client):
    def __init__(self):
        with patch.object(point_tests, 'm', m):
            super().__init__()

    def preview(self,name):
        return {'type':'FeatureCollection','features':[{'type':'Feature','geometry':{'type':'Point','coordinates':row['geometry_coordinates']},'properties':row['properties']} for row in expectations()[name]]}


class NewHostedWorkflowTest(unittest.TestCase):
    def setUp(self):
        self.work=tempfile.TemporaryDirectory();self.addCleanup(self.work.cleanup);self.root=Path(self.work.name)
        self.env={'ONLINE_SUITE':m.SUITE,'ADDP_ONLINE_TEST_TENANT_ID':'2','ADDP_ONLINE_RASTER_SAMPLE_LINES_NFS_ENGINE_ID':'3',
                  'ADDP_ONLINE_TEST_TIMEOUT_SECONDS':'600','ADDP_ONLINE_TEST_RUN_ID':'raster-sample-lines-123-1','ADDP_ONLINE_ARTIFACT_DIR':str(self.root/'evidence')}
        self.env.update(GATEWAY_URL='mock', ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN='test-issuer')
        self.relations=[]
    def run_case(self, client=None, worker=physical):
        with patch.object(point_tests, 'm', m), \
             patch.object(m, 'online_api', m.sampling.online_api, create=True), \
             patch.object(m, 'registration', m.sampling.registration, create=True):
            return point_tests.SamplePointsWorkflowTest.run_case(self, client or Client(), worker)

    def test_full_matrix_16_success_56_failures_1032_checks_and_cleanup(self):
        client=Client();calls=[]
        def worker(*args): calls.append((args[2],list(args[3]))); return physical(*args)
        began = datetime.now(timezone.utc)
        report=self.run_case(client,worker)
        self.assertEqual((len(report['cases']),len(report['failed_parameters']),report['full_target_checks'],report['physical_verification_calls']),(16,56,1032,73))
        self.assertEqual(sum(len(names) for action,names in calls if action=='verify'),1032)
        self.assertEqual(len(self.relations),32);self.assertTrue(report['oracle_cache_removed'])
        self.assertEqual(report['source_scan_identity']['parent_execution_id'],None)
        self.assertEqual(len(client.approval),54)
        publication=json.loads((self.root/'evidence/raster-sample-lines-publication.json').read_bytes())
        self.assertEqual(len(publication['productions']),16)
        self.assertEqual(set(publication['source_grants']), set(m.fixture.SOURCES))
        self.assertEqual({grant['action'] for grant in publication['source_grants'].values()}, {'read'})
        self.assertEqual({grant['expiry_mode'] for grant in publication['source_grants'].values()}, {'at_time'})
        expiry, = {grant['expires_at'] for grant in publication['source_grants'].values()}
        deadline = datetime.fromisoformat(expiry)
        for production in publication['productions'].values():
            self.assertEqual(production['grant']['expiry_mode'], 'at_time')
            self.assertEqual(datetime.fromisoformat(production['grant']['expires_at']), deadline)
        self.assertGreater(deadline, began)
        self.assertLessEqual(deadline, datetime.now(timezone.utc) + timedelta(seconds=600))
        self.assertEqual(len(publication['revocations']),92)
        self.assertFalse(publication['pending'])
        self.assertEqual(report['grant_cleanup'],'passed')
        self.assertEqual(len(report['terminal_evidence']),108)
        for label, receipt in report['terminal_evidence'].items():
            path=self.root/'evidence'/receipt['path']
            raw=path.read_bytes()
            self.assertEqual(path.name,label+'.json')
            self.assertEqual((receipt['size_bytes'],receipt['sha256'],receipt['http_status']),
                             (len(raw),hashlib.sha256(raw).hexdigest(),200))
        self.assertTrue(all(c['scan_identity']['parent_execution_id']==c['execution_id'] for c in report['cases']))
        entry = [failure for failure in report['failed_parameters'] if failure['rejection_stage'] == 'develop_entry']
        node = [failure for failure in report['failed_parameters'] if failure['rejection_stage'] == 'sample_node']
        self.assertEqual((len(entry), len(node), len(client.executions)), (18, 38, 54))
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
        self.assertEqual(len(list((self.root/'evidence/raster-sample-lines-lineage').iterdir())),16)
        offset=0
        for case in report['cases']:
            count=len(m.case_inputs(case['name']));observed=self.relations[offset:offset+count];offset+=count
            self.assertEqual([r[0] for r in observed],[client.items[n]['id'] for n in m.case_inputs(case['name'])])
            self.assertTrue(all(r[1:]==(case['target_item_id'],case['execution_id']) for r in observed))
    def test_role_bound_lineage_rejects_wrong_roles_operations_and_public_projection(self):
        wanted=m.expected_lineage({n:n for n in m.fixture.SOURCES},'cell.gpkg','target')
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
        good=physical(None,None,'verify',['cell.gpkg'],600)
        m.check_physical(good,good['sources'],{},'a'*64,['cell.gpkg'])
        for fault in ('count','bool-count','source','cleanup','staging','mount','bool-mount','flag','size','bool-size','archive','previous','anchor'):
            bad=copy.deepcopy(good);previous={}
            if fault=='count':bad['full_gpkg_checks']=0
            elif fault=='bool-count':bad['full_gpkg_checks']=True
            elif fault=='source':bad['sources']={}
            elif fault=='cleanup':bad['runtime_workspaces_removed']=False
            elif fault=='staging':bad['publication_staging_empty']=False
            elif fault=='mount':bad['runtime_business_mounts']=1
            elif fault=='bool-mount':bad['runtime_business_mounts']=False
            elif fault=='flag':bad['targets']['cell.gpkg']['complete_geometry_attributes_statistics_verified']=1
            elif fault=='size':bad['targets']['cell.gpkg']['size_bytes']=0
            elif fault=='bool-size':bad['targets']['cell.gpkg']['size_bytes']=True
            elif fault=='archive':bad['archived_gpkgs']={}
            elif fault=='anchor':bad['oracle_sha256']='b'*64
            else:previous={'cell.gpkg':{**good['targets']['cell.gpkg'],'size_bytes':257}}
            with self.subTest(fault=fault),self.assertRaises(m.SuiteError):m.check_physical(bad,good['sources'],previous,'a'*64,['cell.gpkg'])
    def test_failures_preserve_primary_and_cleanup_error(self):
        actions=[]
        def broken(repo,env,action,names,timeout):
            actions.append(action)
            if action=='oracle':raise m.SuiteError('first oracle failed')
            raise m.SuiteError('cleanup also failed')
        with self.assertRaisesRegex(m.SuiteError,'first oracle failed; grant or oracle cleanup also failed: SuiteError'):self.run_case(worker=broken)
        self.assertEqual(actions,['oracle','cleanup-oracle'])
    def test_exact_failure_stage_language_scan_lineage_and_budget_are_enforced(self):
        for fault in ('diagnostic','query','query-id','query-status','query-engine-type','scan','edge','identity','tenant-projection','parent','budget','cleanup'):
            with self.subTest(fault=fault),tempfile.TemporaryDirectory() as directory:
                self.env['ADDP_ONLINE_ARTIFACT_DIR']=directory;client=Client();worker=physical;self.env['ADDP_ONLINE_TEST_TIMEOUT_SECONDS']='600'
                if fault=='diagnostic':
                    def strip_diagnostic(receipt):
                        if receipt['status']=='failed':
                            receipt['error_details'].pop('diagnostic')
                    client.mutation=strip_diagnostic
                elif fault == 'query': client.rewrite = lambda data: data.update(error_msg='rewritten')
                elif fault == 'query-id': client.rewrite = lambda data: data.update(execution_id=str(uuid.UUID(int=0)))
                elif fault == 'query-status': client.rewrite = lambda data: data.update(status='success')
                elif fault == 'query-engine-type': client.rewrite = lambda data: data['execution_config'].update(engine_id=float(data['execution_config']['engine_id']))
                elif fault=='scan':client.added_scan=True
                elif fault=='edge':client.added_edge=True
                elif fault=='identity':client.mutation=lambda value:value.update(triggered_by=34)
                elif fault=='tenant-projection':client.mutation=lambda value:value.update(tenant_id=2)
                elif fault=='parent':client.scan_fault=True
                elif fault=='budget':self.env['ADDP_ONLINE_TEST_TIMEOUT_SECONDS']='601'
                else:
                    def worker(*args):return {'oracle_cache_removed':False} if args[2]=='cleanup-oracle' else physical(*args)
                expected = {'diagnostic':'wrong exact failure', 'query':'query language rewrote', 'scan':'failed execution added scan', 'edge':'failed execution added derived', 'identity':'execution owner', 'tenant-projection':'exposes tenant_id', 'parent':'scan identity', 'budget':'exactly 600', 'cleanup':'oracle cleanup proof'}['query' if fault.startswith('query-') else fault]
                with self.assertRaisesRegex(m.SuiteError,expected):self.run_case(client,worker)

    def test_rejects_original_terminal_body_mismatch_and_preserves_develop_response(self):
        client=Client()
        original=client.request
        def request(method,path,expected,body=None,headers=None):
            response=original(method,path,expected,body,headers)
            if '/monitor/executions/' in path:
                response.raw=b'{}'
            return response
        client.request=request
        with self.assertRaisesRegex(m.SuiteError,'original response bytes differ from the parsed response'):
            self.run_case(client)
        terminals=self.root/'evidence/raster-sample-lines-terminal-responses'
        self.assertEqual([p.name for p in terminals.iterdir()],['success-01-develop.json'])
        self.assertTrue(all(grant['revocation'] is not None for grant in client.grants.values()))

    def test_all_source_and_target_meta_snapshots_and_two_inputs(self):
        self.run_case()
        evidence=self.root/'evidence'
        before=json.loads((evidence/'source-meta-before.json').read_bytes());after=json.loads((evidence/'source-meta-after.json').read_bytes())
        self.assertEqual(before,after);self.assertEqual(len(before),len(m.fixture.SOURCES))
        self.assertEqual(len(json.loads((evidence/'target-meta-after.json').read_bytes())),16)
        for name in m.fixture.CASES:self.assertTrue((evidence/('target-'+name+'-meta-before.json')).is_file())
        for kind in ('source','target'):
            with self.subTest(kind=kind),tempfile.TemporaryDirectory()as directory:
                self.env['ADDP_ONLINE_ARTIFACT_DIR']=directory;client=Client();original=client.request;changed=set()
                def request(method,path,expected,body=None,headers=None):
                    result=original(method,path,expected,body,headers)
                    if '/meta/items/'in path and len(client.executions)>16:
                        identifier=int(path.rsplit('/',1)[-1]);hit=identifier<1000 if kind=='source'else identifier>=1000
                        if hit:
                            result.payload['scanned_at']='changed'
                            next(item for item in client.items.values() if item['id']==identifier)['scanned_at']='changed'
                    return result
                client.request=request
                with self.assertRaisesRegex(m.SuiteError,'metadata changed'):self.run_case(client)

    def test_fixed_case_dags_roles_and_complete_preview(self):
        sources={n:n for n in m.fixture.SOURCES}
        for name in m.fixture.CASES:
            dag=m.definition(sources,'parent',name);operation=next(t for t in dag['tasks']if t['id']=='sample')
            self.assertEqual(operation['operator'],'raster_sample_lines')
            self.assertEqual(dag['tasks'][-1]['params']['mode'],'fail')
            self.assertEqual(len(m.expected_lineage(sources,name,'target')['inputs']),2)
            expected=expectations()[name];preview=Client().preview(name);m.validate_preview(preview,expected,name)
            for problem in('missing','attribute','geometry'):
                bad=copy.deepcopy(preview)
                if problem=='missing':bad['features']=[]
                elif problem=='attribute':bad['features'][0]['properties']['label']='changed'
                else:bad['features'][0]['geometry']={'type':'Point','coordinates':[0,0]}
                with self.assertRaises(m.SuiteError):m.validate_preview(bad,expected,name)

    def test_incomplete_source_graph_is_not_silently_accepted(self):
        client=Client()
        with patch.object(client,'request',return_value=SimpleNamespace(payload={'edges':[],'truncated':None})):
            with self.assertRaisesRegex(m.SuiteError,'source graph is incomplete'):m.source_edges(client,10)

    def test_all_fixed_failure_dags_have_two_actual_sources(self):
        sources={n:n for n in m.fixture.SOURCES}
        self.assertEqual(len(m.FAILURES),28)
        for problem in m.FAILURES:
            dag=m.definition(sources,'parent','cell.gpkg',invalid=problem)
            self.assertEqual(dag['tasks'][-1]['params']['target_name'],'failed-'+problem+'-zh-cn.gpkg')
            self.assertEqual(len([t for t in dag['tasks']if t['operator']in('load','raster_load')]),2)

    def test_storage_fid_proof_cannot_be_missing_boolean_or_consume_business_field(self):
        name=next(iter(m.fixture.CASES));good=physical(None,None,'verify',[name],600)
        for problem in('missing','boolean','consumed','duplicate','flag'):
            value=copy.deepcopy(good);fact=value['targets'][name]
            if problem=='missing':fact.pop('storage_fids')
            elif problem=='boolean':fact['storage_fids']=[True]
            elif problem=='consumed':fact['storage_fid_column']=m.fixture.schema(name)[0][0]
            elif problem=='duplicate':fact['storage_fids']=[1,1]
            else:fact['independent_storage_fid_verified']=1
            with self.subTest(problem=problem),self.assertRaises(m.SuiteError):m.check_physical(value,good['sources'],{},'a'*64,[name])



class ProfileClient(point_tests.Client):
    def preview(self, name):
        return {'type':'FeatureCollection','features':[
            {'type':'Feature','geometry':{'type':'Point','coordinates':row['geometry_coordinates']},
             'properties':row['properties']} for row in expectations(m.fixture.PROFILE_SCOPE)[name]
        ]}

    def request(self, method, path, expected, body=None, headers=None):
        response = super().request(method, path, expected, body, headers)
        if method=='POST' and path=='/api/v1/develop/executions' and expected==(400,):
            tasks = body['content']['workflow_definition']['tasks']
            if tasks[-1]['params']['target_name'].startswith('failed-unit_missing-'):
                issue, = response.payload['errors']
                issue.update(code='required_parameter_missing',
                             message='算子 raster_elevation_profile 缺少必填公开参数: elevation_unit')
                response.raw=json.dumps(response.payload).encode()
        return response


class ElevationProfileHostedWorkflowTest(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.root = Path(work.name)
        self.relations = []
        self.env = {
            'ONLINE_SUITE': m.fixture.PROFILE_SUITE, 'ADDP_ONLINE_TEST_TENANT_ID':'2',
            'ADDP_ONLINE_RASTER_ELEVATION_PROFILE_NFS_ENGINE_ID':'3', 'ADDP_ONLINE_TEST_TIMEOUT_SECONDS':'600',
            'ADDP_ONLINE_TEST_RUN_ID':'raster-elevation-profile-123-1', 'ADDP_ONLINE_TEST_USER_ACCESS_TOKEN':'user',
            'ADDP_ONLINE_ARTIFACT_DIR':str(self.root/'evidence'), 'GATEWAY_URL':'mock',
            'ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN':'test-issuer',
        }

    def test_elevation_profile_full_matrix_and_exact_original_evidence(self):
        scope = m.fixture.PROFILE_SCOPE
        contract = SimpleNamespace(**{**vars(m), 'fixture':scope,
            'expected_lineage':partial(m.expected_lineage,scope=scope),
            'run_scenario':partial(m.run_scenario,scope=scope), 'MESSAGES':m.PROFILE_MESSAGES,
            'ENTRY_PARAMETERS':m.PROFILE_ENTRY_PARAMETERS, 'online_api':m.sampling.online_api,
            'registration':m.sampling.registration,
        })
        calls = []

        def worker(*args):
            calls.append((args[2], list(args[3])))
            return physical(*args, scope=scope)

        with patch.object(point_tests,'m',contract):
            client = ProfileClient()
            report = point_tests.SamplePointsWorkflowTest.run_case(self,client,worker)
        self.assertEqual((len(report['cases']),len(report['failed_parameters']),report['full_target_checks'],
                          report['physical_verification_calls'],len(report['terminal_evidence'])),
                         (16,52,968,69,104))
        self.assertEqual(sum(len(names) for action,names in calls if action=='verify'),968)
        self.assertEqual(set(report['archived_gpkgs']),set(scope.CASES))
        self.assertEqual(len(client.executions),52)
        self.assertEqual(len(client.approval),52)
        self.assertEqual(len(self.relations),32)
        for case in report['cases']:
            observed = [(source,target) for source,target,execution in self.relations if execution==case['execution_id']]
            self.assertEqual(observed, [(client.items[name]['id'],case['target_item_id']) for name in m.case_inputs(case['name'],scope)])
            self.assertEqual(case['scan_identity']['parent_execution_id'],case['execution_id'])
        for language in ('zh-cn','en'):
            stages = [failure['rejection_stage'] for failure in report['failed_parameters'] if failure['language']==language]
            self.assertEqual((stages.count('develop_entry'), stages.count('sample_node')), (8,18))
        proof = json.loads((self.root/'evidence'/f'{scope.PREFIX}-publication.json').read_bytes())
        self.assertEqual(len(proof['revocations']),2*(len(scope.SOURCES)+16))
        self.assertFalse(proof['pending'])
        self.assertEqual(report['grant_cleanup'],'passed')
        self.assertTrue(report['oracle_cache_removed'])
