import copy
import hashlib
import importlib
import json
import tempfile
from pathlib import Path
from types import SimpleNamespace
import unittest
import uuid
from unittest.mock import patch
m = importlib.import_module('scripts.test.vector-zonal-class-frequency-persistence-online')

def expectations():
 return {name:[{'properties':{'zone_id':1,'label':'zone','zonal_count':1},'geometry_wkb':'','geometry_geojson':{'type':'Polygon','coordinates':[[[0,0],[1,0],[0,1],[0,0]]]}}]for name in m.fixture.CASES}

def physical(repository,env,action,names,timeout):
    assert 0<timeout<=600
    if action=='cleanup-oracle':return {'oracle_cache_removed':True}
    sources={name:{'size_bytes':4096,'sha256':hashlib.sha256(name.encode()).hexdigest()} for name in m.fixture.SOURCES}
    targets={name:{'size_bytes':256,'sha256':hashlib.sha256(name.encode()).hexdigest(),'feature_count':len(expectations()[name]),'schema':[list(v) for v in m.fixture.schema(name)],
        'storage_fids':list(range(len(expectations()[name]))),'storage_fid_column':'_internal_fid','independent_storage_fid_verified':True,'layer_name':'result','crs':'EPSG:'+str(m.fixture.vector_crs(m.fixture.CASES[name][1])),'complete_geometry_attributes_statistics_verified':True} for name in names}
    result={'sources':sources,'targets':targets,'full_gpkg_checks':len(names),'runtime_workspaces_removed':True,'publication_staging_empty':True,'runtime_business_mounts':0,'full_source_pixels_verified':True,'full_source_vectors_verified':True,'oracle_sha256':'a'*64,
        'archived_oracle':{m.fixture.ORACLE:{'path':'vector-zonal-class-frequency-oracle/'+m.fixture.ORACLE,'size_bytes':2048,'sha256':'a'*64}},
        'archived_sources':{n:{'path':'vector-zonal-class-frequency-sources/'+n,**v} for n,v in sources.items()},
        'archived_gpkgs':{n:{'path':'vector-zonal-class-frequency-gpkgs/'+n,**{k:v[k] for k in ('size_bytes','sha256')}} for n,v in targets.items()}}
    if action=='oracle':result['expectations']=expectations()
    return result

points = importlib.import_module('scripts.test.raster-sample-points-persistence-online_test')


class Client(points.Client):
    def request(self, method, path, expected, body=None, headers=None):
        if method == 'POST' and path == '/api/v1/develop/executions':
            dag = body['content']['workflow_definition']
            language = headers['Accept-Language']
            problem = dag['tasks'][-1]['params']['target_name'].removeprefix('failed-').removesuffix(f'-{language}.gpkg')
            identifier = str(uuid.UUID(int=len(self.executions)+1))
            if problem in m.ENTRY_PARAMETERS:
                assert expected == (400,)
                index = next(index for index, task in enumerate(dag['tasks']) if task['id'] == 'analysis')
                parameter = m.ENTRY_PARAMETERS[problem]
                path = f'workflow_definition.tasks[{index}].params.{parameter}'
                if language == 'zh-cn':
                    message = '工作流参数无效，请检查节点参数'
                    detail = '参数类型与算子声明不符：' + path
                else:
                    message = 'Invalid workflow parameters. Review the node parameters'
                    detail = 'Parameter type differs from the operator declaration: ' + path
                issue_code = 'parameter_type_invalid'
                if problem == 'weights_null':
                    issue_code = 'raster_reference_required'
                    detail = '算子 raster_vector_zonal_statistics 的栅格输入 weights_raster 必须引用当前工作流的栅格端口'
                entry = {'error': message, 'error_code': 'invalid_workflow_parameters',
                         'errors': [{'code': issue_code, 'path': path, 'message': detail}]}
                if self.entry_fault == 'execution':
                    self.executions[identifier] = {}
                if self.entry_fault == 'scan':
                    self.scans.append('unexpected-entry-scan')
                if self.entry_fault == 'wrong-path':
                    entry['errors'][0]['path'] += '.changed'
                return SimpleNamespace(status=500 if self.entry_fault == 'http500' else 400, payload=entry,
                                       raw=b'{}' if self.entry_fault == 'raw' else json.dumps(entry).encode())
        return super().request(method, path, expected, body, headers)

    def preview(self, name):
        return {'type': 'FeatureCollection', 'features': [
            {'type': 'Feature', 'geometry': row['geometry_geojson'], 'properties': row['properties']}
            for row in expectations()[name]
        ]}


class NewHostedWorkflowTest(unittest.TestCase):
    def setUp(self):
        self.work=tempfile.TemporaryDirectory();self.addCleanup(self.work.cleanup);self.root=Path(self.work.name)
        self.env={'ONLINE_SUITE':m.SUITE,'ADDP_ONLINE_TEST_TENANT_ID':'2','ADDP_ONLINE_VECTOR_ZONAL_CLASS_FREQUENCY_NFS_ENGINE_ID':'3',
                  'ADDP_ONLINE_TEST_TIMEOUT_SECONDS':'600','ADDP_ONLINE_TEST_RUN_ID':'vector-zonal-class-frequency-123-1','ADDP_ONLINE_ARTIFACT_DIR':str(self.root/'evidence'),
                  'GATEWAY_URL':'http://fixture.invalid','ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN':'fixture'}
        self.relations=[]

    def create_client(self):
        with patch.object(points, 'm', m):
            return Client()

    def run_case(self, client=None, worker=physical):
        with patch.object(points, 'm', m):
            return points.SamplePointsWorkflowTest.run_case(self, client or Client(), worker)

    def test_full_matrix_16_success_64_failures_1160_checks_and_cleanup(self):
        client=self.create_client();calls=[]
        def worker(*args): calls.append((args[2],list(args[3]))); return physical(*args)
        report=self.run_case(client,worker)
        self.assertEqual((len(report['cases']),len(report['failed_parameters']),report['full_target_checks'],report['physical_verification_calls']),(16,64,1160,81))
        self.assertEqual(sum(len(names) for action,names in calls if action=='verify'),1160)
        self.assertEqual(len(self.relations),32);self.assertTrue(report['oracle_cache_removed'])
        self.assertEqual(len(client.approval), 56)
        self.assertEqual(client.read_checks, {
            **{name: [403, 200, 403] for name in m.fixture.SOURCES},
            **{'outputs/'+name: [200, 403] for name in m.fixture.CASES},
        })
        self.assertCountEqual(client.meta_reads, [(name, 'basic') for name in m.fixture.SOURCES]*2 +
                              [('outputs/'+name, depth) for name in m.fixture.CASES for depth in ('basic', 'deep', 'deep')])
        publication = json.loads((self.root/'evidence/vector-zonal-class-frequency-publication.json').read_bytes())
        self.assertEqual(publication['scan_inventory'], {
            'preparation': ['enrichment-scan', 'source-scan'],
            'production': sorted(case['automatic_scan_execution_id'] for case in report['cases']),
        })
        self.assertEqual(set(publication['productions']), {case['execution_id'] for case in report['cases']})
        self.assertEqual(set(publication['source_grants']), set(m.fixture.SOURCES))
        source_expiry, = {grant['expires_at'] for grant in publication['source_grants'].values()}
        self.assertTrue(source_expiry)
        self.assertEqual({(grant['action'], grant['expiry_mode']) for grant in publication['source_grants'].values()},
                         {('read', 'at_time')})
        for record in publication['productions'].values():
            grant = record['grant']
            self.assertEqual((grant['action'], grant['expiry_mode'], grant['expires_at']),
                             ('read', 'at_time', source_expiry))
        self.assertEqual(publication['pending'], [])
        self.assertEqual(len([row for row in publication['revocations'] if row['stage'] == 'read_denied']), 43)
        self.assertEqual(len(report['terminal_evidence']), 112)
        for receipt in report['terminal_evidence'].values():
            raw = (self.root/'evidence'/receipt['path']).read_bytes()
            self.assertEqual((receipt['size_bytes'], receipt['sha256']), (len(raw), hashlib.sha256(raw).hexdigest()))
        self.assertEqual(report['source_scan_identity']['parent_execution_id'],None)
        self.assertTrue(all(c['scan_identity']['parent_execution_id']==c['execution_id'] for c in report['cases']))
        entry = [failure for failure in report['failed_parameters'] if failure['rejection_stage'] == 'develop_entry']
        node = [failure for failure in report['failed_parameters'] if failure['rejection_stage'] == 'analysis_node']
        self.assertEqual((len(entry), len(node), len(client.executions)), (24, 40, 56))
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
            self.assertIs(failure['internal_execution_identity']['localized_message_matches'], True)
            self.assertEqual(failure['diagnostic']['operator']['node_index'], 3)
        self.assertEqual({(x['problem'],x['language']) for x in report['failed_parameters']},{(p,l) for p in m.FAILURES for l in ('zh-cn','en')})
        self.assertEqual(len(list((self.root/'evidence/vector-zonal-class-frequency-lineage').iterdir())),16)
        offset=0
        for case in report['cases']:
            count=len(m.case_inputs(case['name']));observed=self.relations[offset:offset+count];offset+=count
            self.assertEqual([r[0] for r in observed],[client.items[n]['id'] for n in m.case_inputs(case['name'])])
            self.assertTrue(all(r[1:]==(case['target_item_id'],case['execution_id']) for r in observed))
    def test_role_bound_lineage_rejects_wrong_roles_operations_and_public_projection(self):
        wanted=m.expected_lineage({n:n for n in m.fixture.SOURCES},'direct.gpkg','target')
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
        good=physical(None,None,'verify',['direct.gpkg'],600)
        m.check_physical(good,good['sources'],{},'a'*64,['direct.gpkg'])
        for fault in ('count','bool-count','source','cleanup','flag','size','bool-size','archive','previous','anchor','private-staging','mount-count'):
            bad=copy.deepcopy(good);previous={}
            if fault=='count':bad['full_gpkg_checks']=0
            elif fault=='bool-count':bad['full_gpkg_checks']=True
            elif fault=='source':bad['sources']={}
            elif fault=='cleanup':bad['runtime_workspaces_removed']=False
            elif fault=='flag':bad['targets']['direct.gpkg']['complete_geometry_attributes_statistics_verified']=1
            elif fault=='size':bad['targets']['direct.gpkg']['size_bytes']=0
            elif fault=='bool-size':bad['targets']['direct.gpkg']['size_bytes']=True
            elif fault=='archive':bad['archived_gpkgs']={}
            elif fault=='anchor':bad['oracle_sha256']='b'*64
            elif fault=='private-staging':bad['publication_staging_empty']=False
            elif fault=='mount-count':bad['runtime_business_mounts']=1
            else:previous={'direct.gpkg':{**good['targets']['direct.gpkg'],'size_bytes':257}}
            with self.subTest(fault=fault),self.assertRaises(m.SuiteError):m.check_physical(bad,good['sources'],previous,'a'*64,['direct.gpkg'])
    def test_failures_preserve_primary_and_cleanup_error(self):
        actions=[]
        def broken(repo,env,action,names,timeout):
            actions.append(action)
            if action=='oracle':raise m.SuiteError('first oracle failed')
            raise m.SuiteError('cleanup also failed')
        with self.assertRaisesRegex(m.SuiteError,'first oracle failed; grant or oracle cleanup also failed'):self.run_case(worker=broken)
        self.assertEqual(actions,['oracle','cleanup-oracle'])
    def test_exact_failure_stage_language_scan_lineage_and_budget_are_enforced(self):
        for fault in ('diagnostic','query','scan','edge','identity','tenant-projection','parent','budget','cleanup'):
            with self.subTest(fault=fault),tempfile.TemporaryDirectory() as directory:
                self.env['ADDP_ONLINE_ARTIFACT_DIR']=directory;client=self.create_client();worker=physical;self.env['ADDP_ONLINE_TEST_TIMEOUT_SECONDS']='600'
                if fault=='diagnostic':
                    def mutate_failed(execution):
                        if execution['status'] == 'failed':
                            execution['error_details']['diagnostic']['operator']['node_index'] = 999
                    client.mutation = mutate_failed
                elif fault=='query':client.rewrite = lambda data: data.update(error_msg='rewritten')
                elif fault=='scan':client.added_scan=True
                elif fault=='edge':client.added_edge=True
                elif fault=='identity':client.mutation=lambda value:value.update(triggered_by=34)
                elif fault=='tenant-projection':client.mutation=lambda value:value.update(tenant_id=2)
                elif fault=='parent':client.scan_fault=True
                elif fault=='budget':self.env['ADDP_ONLINE_TEST_TIMEOUT_SECONDS']='601'
                else:
                    def worker(*args):return {'oracle_cache_removed':False} if args[2]=='cleanup-oracle' else physical(*args)
                expected = {'diagnostic':'wrong exact failure', 'query':'query language rewrote', 'scan':'failed execution added scan', 'edge':'failed execution added derived', 'identity':'execution owner', 'tenant-projection':'exposes tenant_id', 'parent':'scan identity', 'budget':'exactly 600', 'cleanup':'oracle cleanup proof'}[fault]
                with self.assertRaisesRegex(m.SuiteError,expected):self.run_case(client,worker)

    def test_protected_publication_needs_approval_and_exact_formal_scan(self):
        for fault, exception, message in [
            ('approval', m.registration.MetadataGrantError, 'approval_context.original_binding_mismatch'),
            ('proof', m.SuiteError, 'production'),
            ('revoke', m.registration.MetadataGrantError, 'cleanup.revoke_or_visibility_failed'),
        ]:
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as directory:
                self.env['ADDP_ONLINE_ARTIFACT_DIR'] = directory
                client = self.create_client()
                client.publication_fault = fault
                with self.assertRaisesRegex(exception, message):
                    self.run_case(client)

    def test_public_result_cannot_expose_preview_or_unscoped_scan(self):
        for field in ('final_result', 'meta_scan_runs'):
            with self.subTest(field=field), tempfile.TemporaryDirectory() as directory:
                self.env['ADDP_ONLINE_ARTIFACT_DIR'] = directory
                client = self.create_client()
                client.mutation = lambda execution: execution['metadata']['result'].update({field: {}})
                with self.assertRaisesRegex(m.SuiteError, 'no-preview projection'):
                    self.run_case(client)

    def test_all_source_and_target_meta_snapshots_and_two_inputs(self):
        self.run_case()
        evidence=self.root/'evidence'
        before=json.loads((evidence/'source-meta-before.json').read_bytes());after=json.loads((evidence/'source-meta-after.json').read_bytes())
        self.assertEqual(before,after);self.assertEqual(len(before),len(m.fixture.SOURCES))
        self.assertEqual(len(json.loads((evidence/'target-meta-after.json').read_bytes())),16)
        for name in m.fixture.CASES:self.assertTrue((evidence/('target-'+name+'-meta-before.json')).is_file())
        for kind in ('source','target'):
            with self.subTest(kind=kind),tempfile.TemporaryDirectory()as directory:
                self.env['ADDP_ONLINE_ARTIFACT_DIR']=directory;client=self.create_client();original=client.request;changed=set()
                def request(method,path,expected,body=None,headers=None):
                    if '/meta/items/' in path and len(client.executions) == 56:
                        identifier = int(path.rsplit('/', 1)[-1])
                        matches_role = identifier < 1000 if kind == 'source' else identifier >= 1000
                        if matches_role:
                            item, = (item for item in client.items.values() if item['id'] == identifier)
                            item['scanned_at'] = 'changed'
                    return original(method,path,expected,body,headers)
                client.request=request
                with self.assertRaisesRegex(m.SuiteError,'metadata changed'):self.run_case(client)

    def test_fixed_case_dags_roles_and_complete_preview(self):
        sources={n:n for n in m.fixture.SOURCES}
        for name in m.fixture.CASES:
            dag=m.definition(sources,'parent',name);operation=next(t for t in dag['tasks']if t['id']=='analysis')
            self.assertEqual(operation['operator'],'raster_vector_zonal_statistics')
            self.assertEqual(dag['tasks'][-1]['params']['mode'],'fail')
            self.assertEqual(len(m.expected_lineage(sources,name,'target')['inputs']),2)
            expected=expectations()[name];preview=self.create_client().preview(name);m.validate_preview(preview,expected,name)
            for problem in('missing','attribute','geometry'):
                bad=copy.deepcopy(preview)
                if problem=='missing':bad['features']=[]
                elif problem=='attribute':bad['features'][0]['properties']['label']='changed'
                else:bad['features'][0]['geometry']={'type':'Point','coordinates':[0,0]}
                with self.assertRaises(m.SuiteError):m.validate_preview(bad,expected,name)

    def test_incomplete_source_graph_is_not_silently_accepted(self):
        client=self.create_client()
        with patch.object(client,'request',return_value=SimpleNamespace(payload={'edges':[],'truncated':None})):
            with self.assertRaisesRegex(m.SuiteError,'source graph is incomplete'):m.source_edges(client,10)

    def test_all_fixed_failure_dags_have_two_actual_sources(self):
        sources={n:n for n in m.fixture.SOURCES}
        self.assertEqual(len(m.FAILURES),32)
        for problem in m.FAILURES:
            dag=m.definition(sources,'parent','direct.gpkg',invalid=problem)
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
