import copy
import hashlib
import importlib
import json
import tempfile
from pathlib import Path
from types import SimpleNamespace
import unittest
from unittest.mock import patch
m = importlib.import_module('scripts.test.vector-zonal-weighted-persistence-online')

def expectations():
    result={}
    for name,case in m.fixture.CASES.items():
        props={'class_value':7} if case[1] is None else m.fixture.properties()[0]
        stats=dict(zip(m.fixture.BASE_COLUMNS,[3,3,0,6.,0.,4.,2.,(8/3)**.5]))
        if case[2] is not None:stats.update(weight_sum=3.,weighted_sum=6.,weighted_mean=2.)
        result[name]=[] if name=='empty-zones.gpkg' else [{'properties':{**props,**{case[4]+k:v for k,v in stats.items()}},'geometry_wkb':''}]
    return result

def physical(repository,env,action,names,timeout):
    assert 0<timeout<=600
    if action=='cleanup-oracle':return {'oracle_cache_removed':True}
    sources={name:{'size_bytes':4096,'sha256':hashlib.sha256(name.encode()).hexdigest()} for name in m.fixture.SOURCES}
    targets={name:{'size_bytes':256,'sha256':hashlib.sha256(name.encode()).hexdigest(),'feature_count':len(expectations()[name]),'schema':[list(v) for v in m.fixture.schema(name)],
        'layer_name':'result','crs':'EPSG:3857','complete_geometry_attributes_statistics_verified':True} for name in names}
    result={'sources':sources,'targets':targets,'full_gpkg_checks':len(names),'runtime_workspaces_removed':True,'publication_staging_empty':True,'runtime_business_mounts':0,'full_source_pixels_verified':True,'full_source_vectors_verified':True,'oracle_sha256':'a'*64,
        'archived_sources':{n:{'path':'vector-zonal-weighted-sources/'+n,**v} for n,v in sources.items()},
        'archived_gpkgs':{n:{'path':'vector-zonal-weighted-gpkgs/'+n,**{k:v[k] for k in ('size_bytes','sha256')}} for n,v in targets.items()}}
    if action=='oracle':result['expectations']=expectations()
    return result

points = importlib.import_module('scripts.test.raster-sample-points-persistence-online_test')


class Client(points.Client):
    def request(self, method, path, expected, body=None, headers=None):
        if method == 'POST' and path == '/api/v1/develop/executions':
            dag = body['content']['workflow_definition']
            language = headers['Accept-Language']
            problem = dag['tasks'][-1]['params']['target_name'].removeprefix('failed-').removesuffix(f'-{language}.gpkg')
            if problem in m.ENTRY_PARAMETERS:
                assert expected == (400,)
                index = next(index for index, task in enumerate(dag['tasks']) if task['id'] == 'analysis')
                parameter = m.ENTRY_PARAMETERS[problem]
                field = f'workflow_definition.tasks[{index}].params.{parameter}'
                if language == 'zh-cn':
                    message = '工作流参数无效，请检查节点参数'
                    prefix = '参数类型与算子声明不符：'
                else:
                    message = 'Invalid workflow parameters. Review the node parameters'
                    prefix = 'Parameter type differs from the operator declaration: '
                issues = [{'code': 'parameter_type_invalid', 'path': field, 'message': prefix + field}]
                if parameter == 'weights_raster':
                    issues[0].update(code='raster_reference_required', message='算子 raster_vector_zonal_statistics 的栅格输入 weights_raster 必须引用当前工作流的栅格端口')
                if problem == 'both_null':
                    extra_path = f'workflow_definition.tasks[{index}].params.weights_band'
                    issues.append({'code': 'parameter_type_invalid', 'path': extra_path,
                                   'message': prefix + extra_path})
                    if language == 'en':
                        issues.reverse()
                data = {'error': message, 'error_code': 'invalid_workflow_parameters', 'errors': issues}
                return SimpleNamespace(status=400, payload=data, raw=json.dumps(data).encode())
        return super().request(method, path, expected, body, headers)


class ZonalWeightedWorkflowTest(unittest.TestCase):
    def setUp(self):
        self.work=tempfile.TemporaryDirectory();self.addCleanup(self.work.cleanup);self.root=Path(self.work.name)
        self.env={'ONLINE_SUITE':m.SUITE,'ADDP_ONLINE_TEST_TENANT_ID':'2','ADDP_ONLINE_VECTOR_ZONAL_WEIGHTED_NFS_ENGINE_ID':'3',
                  'ADDP_ONLINE_TEST_TIMEOUT_SECONDS':'600','ADDP_ONLINE_TEST_RUN_ID':'vector-zonal-weighted-123-1',
                  'ADDP_ONLINE_ARTIFACT_DIR':str(self.root/'evidence'),
                  'GATEWAY_URL':'http://fixture.invalid','ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN':'fixture'}
        self.relations=[]
    def create_client(self):
        with patch.object(points, 'm', m):
            return Client()

    def run_case(self, client=None, worker=physical):
        with patch.object(points, 'm', m):
            return points.SamplePointsWorkflowTest.run_case(self, client or Client(), worker)

    def test_full_matrix_16_success_86_failures_1512_checks_and_cleanup(self):
        client=self.create_client();calls=[]
        def worker(*args): calls.append((args[2],list(args[3]))); return physical(*args)
        report=self.run_case(client,worker)
        self.assertEqual((len(report['cases']),len(report['failed_parameters']),report['full_target_checks'],report['physical_verification_calls']),(16,86,1512,103))
        self.assertEqual(sum(len(names) for action,names in calls if action=='verify'),1512)
        self.assertEqual(len(self.relations),45);self.assertTrue(report['oracle_cache_removed'])
        self.assertEqual(len(client.approval), 80)
        self.assertEqual(len(report['terminal_evidence']), 160)
        self.assertEqual(client.read_checks, {
            **{name: [403, 200, 403] for name in m.fixture.SOURCES},
            **{'outputs/'+name: [200, 403] for name in m.fixture.CASES},
        })
        publication = json.loads((self.root/'evidence/vector-zonal-weighted-publication.json').read_bytes())
        self.assertEqual(set(publication['source_grants']), set(m.fixture.SOURCES))
        self.assertEqual(len(publication['productions']), 16)
        self.assertEqual(len(publication['revocations']), 2 * (len(m.fixture.SOURCES) + 16))
        self.assertFalse(publication['pending'])
        classified, = (case for case in report['cases'] if case['name'] == 'classified.gpkg')
        facts = m.expected_lineage(report['sources'], classified['name'], classified['target_locator'])
        self.assertEqual(facts['inputs'], [{'port': 'input.values', 'locator': report['sources']['values.tif']},
                                           {'port': 'input.weights', 'locator': report['sources']['weights.tif']}])
        produced = publication['productions'][classified['execution_id']]
        self.assertEqual(produced['grant']['expires_at'], min(publication['source_grants'][name]['expires_at']
                                                              for name in ('values.tif', 'weights.tif')))
        self.assertEqual(report['source_scan_identity']['parent_execution_id'],None)
        self.assertTrue(all(c['scan_identity']['parent_execution_id']==c['execution_id'] for c in report['cases']))
        entry = [failure for failure in report['failed_parameters'] if failure['rejection_stage'] == 'develop_entry']
        node = [failure for failure in report['failed_parameters'] if failure['rejection_stage'] == 'analysis_node']
        self.assertEqual((len(entry), len(node), len(client.executions)), (22, 64, 80))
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
        self.assertEqual(len(list((self.root/'evidence/vector-zonal-weighted-lineage').iterdir())),16)
        offset=0
        for case in report['cases']:
            count=len(m.case_inputs(case['name']));observed=self.relations[offset:offset+count];offset+=count
            self.assertEqual([r[0] for r in observed],[client.items[n]['id'] for n in m.case_inputs(case['name'])])
            self.assertTrue(all(r[1:]==(case['target_item_id'],case['execution_id']) for r in observed))
    def test_role_bound_lineage_rejects_wrong_roles_operations_and_public_projection(self):
        wanted=m.expected_lineage({n:n for n in m.fixture.SOURCES},'weighted-center.gpkg','target')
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
        good=physical(None,None,'verify',['weighted-center.gpkg'],600)
        m.check_physical(good,good['sources'],{},'a'*64,['weighted-center.gpkg'])
        for fault in ('count','bool-count','source','cleanup','flag','size','bool-size','archive','previous','anchor'):
            bad=copy.deepcopy(good);previous={}
            if fault=='count':bad['full_gpkg_checks']=0
            elif fault=='bool-count':bad['full_gpkg_checks']=True
            elif fault=='source':bad['sources']={}
            elif fault=='cleanup':bad['runtime_workspaces_removed']=False
            elif fault=='flag':bad['targets']['weighted-center.gpkg']['complete_geometry_attributes_statistics_verified']=1
            elif fault=='size':bad['targets']['weighted-center.gpkg']['size_bytes']=0
            elif fault=='bool-size':bad['targets']['weighted-center.gpkg']['size_bytes']=True
            elif fault=='archive':bad['archived_gpkgs']={}
            elif fault=='anchor':bad['oracle_sha256']='b'*64
            else:previous={'weighted-center.gpkg':{**good['targets']['weighted-center.gpkg'],'size_bytes':257}}
            with self.subTest(fault=fault),self.assertRaises(m.SuiteError):m.check_physical(bad,good['sources'],previous,'a'*64,['weighted-center.gpkg'])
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
                    def corrupt_failure(execution):
                        if execution['status'] == 'failed':
                            execution['error_details']['diagnostic']['operator']['node_index'] = 999
                    client.mutation = corrupt_failure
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
