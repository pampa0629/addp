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
m = importlib.import_module('scripts.test.vector-zonal-percentile-persistence-online')

def expectations():
    result={}
    for name,case in m.fixture.CASES.items():
        props={'class_value':7} if case[1] is None else m.fixture.properties()[0]
        stats=dict(zip(m.fixture.BASE_COLUMNS,[3,3,0,6.,0.,4.,2.,(8/3)**.5]))
        if case[2] is not None:stats.update(percentile_1=float(case[2]),percentile_value_1=4*float(case[2])/100)
        result[name]=[] if name=='empty-zones.gpkg' else [{'properties':{**props,**{case[4]+k:v for k,v in stats.items()}},'geometry_wkb':''}]
    return result

def physical(repository,env,action,names,timeout):
    assert 0<timeout<=600
    if action=='cleanup-oracle':return {'oracle_cache_removed':True}
    sources={name:{'size_bytes':4096,'sha256':hashlib.sha256(name.encode()).hexdigest()} for name in m.fixture.SOURCES}
    targets={name:{'size_bytes':256,'sha256':hashlib.sha256(name.encode()).hexdigest(),'feature_count':len(expectations()[name]),'schema':[list(v) for v in m.fixture.schema(name)],
        'layer_name':'result','crs':'EPSG:3857','complete_geometry_attributes_statistics_verified':True} for name in names}
    result={'sources':sources,'targets':targets,'full_gpkg_checks':len(names),'runtime_workspaces_removed':True,'publication_staging_empty':True,'runtime_business_mounts':0,'full_source_pixels_verified':True,'full_source_vectors_verified':True,'oracle_sha256':'a'*64,
        'archived_sources':{n:{'path':'vector-zonal-percentile-sources/'+n,**v} for n,v in sources.items()},
        'archived_gpkgs':{n:{'path':'vector-zonal-percentile-gpkgs/'+n,**{k:v[k] for k in ('size_bytes','sha256')}} for n,v in targets.items()}}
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

    def preview(self, name):
        return {'type':'FeatureCollection', 'features':[
            {'type':'Feature','geometry':{'type':'Polygon','coordinates':[]},'properties':row['properties']}
            for row in expectations()[name]
        ]}


class ZonalPercentileWorkflowTest(unittest.TestCase):
    def setUp(self):
        self.work=tempfile.TemporaryDirectory();self.addCleanup(self.work.cleanup);self.root=Path(self.work.name)
        self.env={'ONLINE_SUITE':m.SUITE,'ADDP_ONLINE_TEST_TENANT_ID':'2','ADDP_ONLINE_VECTOR_ZONAL_PERCENTILE_NFS_ENGINE_ID':'3',
                  'ADDP_ONLINE_TEST_TIMEOUT_SECONDS':'600','ADDP_ONLINE_TEST_RUN_ID':'vector-zonal-percentile-123-1','ADDP_ONLINE_ARTIFACT_DIR':str(self.root/'evidence'),
                  'GATEWAY_URL':'http://fixture.invalid','ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN':'fixture'}
        self.relations=[]

    def create_client(self):
        with patch.object(points, 'm', m):
            return Client()

    def run_case(self, client=None, worker=physical):
        with patch.object(points, 'm', m):
            return points.SamplePointsWorkflowTest.run_case(self, client or Client(), worker)

    def test_full_matrix_16_success_48_failures_904_checks_and_cleanup(self):
        client=self.create_client();calls=[]
        def worker(*args): calls.append((args[2],list(args[3]))); return physical(*args)
        report=self.run_case(client,worker)
        self.assertEqual((len(report['cases']),len(report['failed_parameters']),report['full_target_checks'],report['physical_verification_calls']),(16,48,904,65))
        self.assertEqual(sum(len(names) for action,names in calls if action=='verify'),904)
        self.assertEqual(len(self.relations),31);self.assertTrue(report['oracle_cache_removed'])
        self.assertEqual(len(client.approval), 42)
        self.assertEqual(client.read_checks, {
            **{name: [403, 200, 403] for name in m.fixture.SOURCES},
            **{'outputs/'+name: [200, 403] for name in m.fixture.CASES},
        })
        self.assertEqual(len(report['terminal_evidence']), 84)
        for receipt in report['terminal_evidence'].values():
            raw = (self.root/'evidence'/receipt['path']).read_bytes()
            self.assertEqual((receipt['size_bytes'], receipt['sha256']), (len(raw), hashlib.sha256(raw).hexdigest()))
        classified = next(case for case in report['cases'] if case['name'] == 'classified.gpkg')
        self.assertEqual(classified['lineage'], [{'source': client.items['values.tif']['id'],
            'target': classified['target_item_id'], 'execution_id': classified['execution_id']}])

        self.assertEqual(report['source_scan_identity']['parent_execution_id'],None)
        publication=json.loads((self.root/'evidence/vector-zonal-percentile-publication.json').read_bytes())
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
        self.assertEqual((len(entry), len(node), len(client.executions)), (22, 26, 42))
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
        self.assertEqual(len(list((self.root/'evidence/vector-zonal-percentile-lineage').iterdir())),16)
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
