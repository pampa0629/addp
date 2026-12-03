import copy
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
m = importlib.import_module('scripts.test.vector-zonal-percentiles-persistence-online')

def expectations():
    result={}
    for name,case in m.fixture.CASES.items():
        props={'class_value':7} if case[1] is None else m.fixture.properties()[0]
        stats=dict(zip(m.fixture.BASE_COLUMNS,[3,3,0,6.,0.,4.,2.,(8/3)**.5]))
        for i,p in enumerate(case[2]or(),1):stats.update({f'percentile_{i}':p,f'percentile_value_{i}':4*p/100})
        if name=='invalid-values.gpkg':
            stats.update(valid_count=0,invalid_count=3,sum=None,min=None,max=None,mean=None,stddev=None);stats.update({f'percentile_value_{i}':None for i in range(1,7)})
        result[name]=[] if name=='empty-zones.gpkg' else [{'properties':{**props,**{case[4]+k:v for k,v in stats.items()}},'geometry_wkb':''}]
    return result

def physical(repository,env,action,names,timeout):
    assert 0<timeout<=600
    if action=='cleanup-oracle':return {'oracle_cache_removed':True}
    sources={name:{'size_bytes':4096,'sha256':hashlib.sha256(name.encode()).hexdigest()} for name in m.fixture.SOURCES}
    targets={name:{'size_bytes':256,'sha256':hashlib.sha256(name.encode()).hexdigest(),'feature_count':len(expectations()[name]),'schema':[list(v) for v in m.fixture.schema(name)],
        'layer_name':'result','crs':'EPSG:3857','complete_geometry_attributes_statistics_verified':True} for name in names}
    result={'sources':sources,'targets':targets,'full_gpkg_checks':len(names),'runtime_workspaces_removed':True,'publication_staging_empty':True,'runtime_business_mounts':0,'full_source_pixels_verified':True,'full_source_vectors_verified':True,'oracle_sha256':'a'*64,
        'actual_single_controls_verified':[n for n in m.fixture.CONTROLS if 'batch.gpkg'in names and n in names],
        'archived_oracle':{m.fixture.ORACLE:{'path':'vector-zonal-percentiles-oracle/'+m.fixture.ORACLE,'size_bytes':999,'sha256':'a'*64}},
        'archived_sources':{n:{'path':'vector-zonal-percentiles-sources/'+n,**v} for n,v in sources.items()},
        'archived_gpkgs':{n:{'path':'vector-zonal-percentiles-gpkgs/'+n,**{k:v[k] for k in ('size_bytes','sha256')}} for n,v in targets.items()}}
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
                field = f'workflow_definition.tasks[{index}].params.{m.ENTRY_PARAMETERS[problem]}'
                if language == 'zh-cn':
                    message = '工作流参数无效，请检查节点参数'
                    detail = '参数类型与算子声明不符：' + field
                else:
                    message = 'Invalid workflow parameters. Review the node parameters'
                    detail = 'Parameter type differs from the operator declaration: ' + field
                data = {'error': message, 'error_code': 'invalid_workflow_parameters',
                        'errors': [{'code': 'parameter_type_invalid', 'path': field, 'message': detail}]}
                if self.entry_fault == 'execution':
                    self.executions[identifier] = {}
                if self.entry_fault == 'scan':
                    self.scans.append('unexpected-entry-scan')
                if self.entry_fault == 'path':
                    data['errors'][0]['path'] += '.other'
                return SimpleNamespace(status=500 if self.entry_fault == 'http500' else 400, payload=data,
                                       raw=b'{}' if self.entry_fault == 'raw' else json.dumps(data).encode())
        return super().request(method, path, expected, body, headers)

    def preview(self,name):
        return {'type':'FeatureCollection','features':[{'type':'Feature','geometry':{'type':'Polygon','coordinates':[]},'properties':row['properties']} for row in expectations()[name]]}

class ZonalPercentileWorkflowTest(unittest.TestCase):
    def setUp(self):
        self.work=tempfile.TemporaryDirectory();self.addCleanup(self.work.cleanup);self.root=Path(self.work.name)
        self.env={'ONLINE_SUITE':m.SUITE,'ADDP_ONLINE_TEST_TENANT_ID':'2','ADDP_ONLINE_VECTOR_ZONAL_PERCENTILES_NFS_ENGINE_ID':'3',
                  'ADDP_ONLINE_TEST_TIMEOUT_SECONDS':'600','ADDP_ONLINE_TEST_RUN_ID':'vector-zonal-percentiles-123-1','ADDP_ONLINE_ARTIFACT_DIR':str(self.root/'evidence'),
                  'GATEWAY_URL':'http://fixture.invalid','ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN':'fixture'}
        self.relations=[]

    def create_client(self):
        with patch.object(points, 'm', m):
            return Client()

    def run_case(self, client=None, worker=physical):
        with patch.object(points, 'm', m):
            return points.SamplePointsWorkflowTest.run_case(self, client or Client(), worker)

    def test_full_matrix_16_success_80_failures_1416_checks_and_cleanup(self):
        client=self.create_client();calls=[]
        def worker(*args): calls.append((args[2],list(args[3]))); return physical(*args)
        report=self.run_case(client,worker)
        self.assertEqual((len(report['cases']),len(report['failed_parameters']),report['full_target_checks'],report['physical_verification_calls']),(16,80,1416,97))
        self.assertEqual(sum(len(names) for action,names in calls if action=='verify'),1416)
        self.assertEqual(len(self.relations),31);self.assertTrue(report['oracle_cache_removed'])
        self.assertEqual(len(client.approval), 62)
        self.assertEqual(len(report['terminal_evidence']), 124)
        self.assertEqual(client.read_checks, {
            **{name: [403, 200, 403] for name in m.fixture.SOURCES},
            **{'outputs/'+name: [200, 403] for name in m.fixture.CASES},
        })
        self.assertEqual(report['source_scan_identity']['parent_execution_id'],None)
        publication=json.loads((self.root/'evidence/vector-zonal-percentiles-publication.json').read_bytes())
        grants = publication['source_grants']
        self.assertEqual(set(grants), set(m.fixture.SOURCES))
        self.assertEqual({grant['action'] for grant in grants.values()}, {'read'})
        self.assertEqual({grant['expiry_mode'] for grant in grants.values()}, {'at_time'})
        expiry, = {grant['expires_at'] for grant in grants.values()}
        self.assertLessEqual(datetime.fromisoformat(expiry), datetime.now(timezone.utc) + timedelta(seconds=600))
        self.assertEqual(len(publication['productions']), 16)
        for production in publication['productions'].values():
            self.assertEqual(production['grant']['expiry_mode'], 'at_time')
            self.assertEqual(production['grant']['expires_at'], expiry)
        self.assertEqual(len(publication['revocations']), 2 * (len(grants) + 16))
        self.assertFalse(publication['pending'])
        self.assertTrue(all(c['scan_identity']['parent_execution_id']==c['execution_id'] for c in report['cases']))
        entry = [failure for failure in report['failed_parameters'] if failure['rejection_stage'] == 'develop_entry']
        node = [failure for failure in report['failed_parameters'] if failure['rejection_stage'] == 'analysis_node']
        self.assertEqual((len(entry), len(node), len(client.executions)), (34, 46, 62))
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
        self.assertEqual(len(list((self.root/'evidence/vector-zonal-percentiles-lineage').iterdir())),16)
        offset=0
        for case in report['cases']:
            count=len(m.case_inputs(case['name']));observed=self.relations[offset:offset+count];offset+=count
            self.assertEqual([r[0] for r in observed],[client.items[n]['id'] for n in m.case_inputs(case['name'])])
            self.assertTrue(all(r[1:]==(case['target_item_id'],case['execution_id']) for r in observed))
    def test_entry_rejection_requires_original_response_and_no_execution_or_scan(self):
        for fault, error in (
            ('raw', 'original JSON differs'),
            ('http500', 'entry rejection status'),
            ('path', 'parameter path differs'),
            ('execution', 'changed the current Develop execution inventory'),
            ('scan', 'failed execution added scan'),
        ):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as directory:
                self.env['ADDP_ONLINE_ARTIFACT_DIR'] = directory
                client = self.create_client()
                client.entry_fault = fault
                with self.assertRaisesRegex(m.SuiteError, error):
                    self.run_case(client)

    def test_role_bound_lineage_rejects_wrong_roles_operations_and_public_projection(self):
        wanted=m.expected_lineage({n:n for n in m.fixture.SOURCES},'p25.gpkg','target')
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
        good=physical(None,None,'verify',['p25.gpkg'],600)
        m.check_physical(good,good['sources'],{},'a'*64,['p25.gpkg'])
        for fault in ('count','bool-count','source','cleanup','flag','size','bool-size','archive','previous','anchor'):
            bad=copy.deepcopy(good);previous={}
            if fault=='count':bad['full_gpkg_checks']=0
            elif fault=='bool-count':bad['full_gpkg_checks']=True
            elif fault=='source':bad['sources']={}
            elif fault=='cleanup':bad['runtime_workspaces_removed']=False
            elif fault=='flag':bad['targets']['p25.gpkg']['complete_geometry_attributes_statistics_verified']=1
            elif fault=='size':bad['targets']['p25.gpkg']['size_bytes']=0
            elif fault=='bool-size':bad['targets']['p25.gpkg']['size_bytes']=True
            elif fault=='archive':bad['archived_gpkgs']={}
            elif fault=='anchor':bad['oracle_sha256']='b'*64
            else:previous={'p25.gpkg':{**good['targets']['p25.gpkg'],'size_bytes':257}}
            with self.subTest(fault=fault),self.assertRaises(m.SuiteError):m.check_physical(bad,good['sources'],previous,'a'*64,['p25.gpkg'])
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
                elif fault=='query':client.rewrite=lambda data: data.update(error_msg='rewritten')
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

    def test_incomplete_source_graph_is_not_silently_accepted(self):
        client=self.create_client()
        with patch.object(client,'request',return_value=SimpleNamespace(payload={'edges':[],'truncated':None})):
            with self.assertRaisesRegex(m.SuiteError,'source graph is incomplete'):m.source_edges(client,10)

    def test_fixed_case_dags_all_conflicts_and_actual_controls(self):
        sources={n:n for n in m.fixture.SOURCES};self.assertEqual(len(m.FAILURES),40)
        for name,case in m.fixture.CASES.items():
            dag=m.definition(sources,'parent',name);analysis=next(t for t in dag['tasks']if t['id']=='analysis')
            self.assertEqual(analysis['params'].get('percentiles'),list(case[2])if case[2]is not None else None)
            if case[2]is None:self.assertNotIn('percentiles',analysis['params'])
            self.assertEqual(len(m.expected_lineage(sources,name,'target')['inputs']),1 if name=='classified.gpkg'else 2)
        for problem in m.FAILURES:
            dag=m.definition(sources,'parent','batch.gpkg',invalid=problem);self.assertEqual(dag['tasks'][-2]['id'],'analysis');json.dumps(dag,allow_nan=False)
            if problem in('weights_conflict','weighted_stddev_conflict'):self.assertIn('weights',dag['tasks'][-2]['depends_on'])
        for fault in('oracle','controls'):
            good=physical(None,None,'verify',list(m.fixture.CASES),600);bad=copy.deepcopy(good)
            if fault=='oracle':bad['archived_oracle']={}
            else:bad['actual_single_controls_verified']=[]
            with self.subTest(fault=fault),self.assertRaises(m.SuiteError):m.check_physical(bad,good['sources'],{},'a'*64,list(m.fixture.CASES))

    def test_exact_raw_entry_and_terminal_responses_and_metadata_snapshots(self):
        report = self.run_case()
        evidence = self.root/'evidence'
        directory = evidence/'vector-zonal-percentiles-terminal-responses'
        terminal = {
            f'{index:02}-{observer}.json'
            for index in range(1, 17) for observer in ('develop', 'monitor')
        }
        terminal.update(
            f"failed-{failure['problem']}-{failure['language']}-{observer}.json"
            for failure in report['failed_parameters'] if failure['rejection_stage'] == 'analysis_node'
            for observer in ('develop', 'monitor')
        )
        self.assertEqual({path.name for path in directory.iterdir()}, terminal)
        for path in directory.iterdir():
            self.assertIsInstance(json.loads(path.read_bytes()), dict)
        self.assertEqual(
            {path.name for path in evidence.glob('entry-*.json')},
            {f"entry-{failure['problem']}-{failure['language']}.json"
              for failure in report['failed_parameters'] if failure['rejection_stage'] == 'develop_entry'},
        )
        self.assertTrue((self.root/'evidence/source-meta-before.json').is_file())
        self.assertTrue((self.root/'evidence/target-meta-after.json').is_file())

    def test_failed_node_index_must_remain_an_integer_in_each_public_response(self):
        for surface, message in (
            ('develop', 'wrong exact failure'),
            ('monitor', 'Monitor failed identity/category differs'),
            ('query', 'query language rewrote'),
        ):
            with self.subTest(surface=surface), tempfile.TemporaryDirectory() as directory:
                self.env['ADDP_ONLINE_ARTIFACT_DIR'] = directory
                client = self.create_client()
                original_request = client.request

                def request(method, path, expected, body=None, headers=None):
                    response = original_request(method, path, expected, body, headers)
                    if method == 'GET' and '/executions/' in path and isinstance(response.payload, dict) and response.payload.get('status') == 'failed':
                        observed = 'monitor' if '/monitor/' in path else 'query' if headers else 'develop'
                        if observed == surface:
                            operator = response.payload['error_details']['diagnostic']['operator']
                            operator['node_index'] = float(operator['node_index'])
                            response.raw = json.dumps(response.payload).encode()
                    return response

                with patch.object(client, 'request', request), self.assertRaisesRegex(m.SuiteError, message):
                    self.run_case(client)
                if surface in ('develop', 'monitor'):
                    archive = Path(directory) / f'{m.fixture.PREFIX}-terminal-responses'
                    receipt, = archive.glob(f'failed-*-{surface}.json')
                    diagnostic = json.loads(receipt.read_bytes())['error_details']['diagnostic']
                    self.assertIs(type(diagnostic['operator']['node_index']), float)

    def test_source_and_prior_target_metadata_cannot_change(self):
        for source in(True,False):
            class Changed(Client):
                def request(self, method, path, expected, body=None, headers=None):
                    if len(self.executions) == 62 and '/meta/items/' in path:
                        identifier = int(path.rsplit('/', 1)[-1])
                        if (identifier < 1000) == source:
                            item, = (item for item in self.items.values() if item['id'] == identifier)
                            item['scanned_at'] = 'changed'
                    return super().request(method, path, expected, body, headers)
            with self.subTest(source=source),tempfile.TemporaryDirectory()as directory:
                self.env['ADDP_ONLINE_ARTIFACT_DIR']=directory
                with patch.object(points, 'm', m), self.assertRaisesRegex(m.SuiteError, 'metadata changed'):
                    self.run_case(Changed())
