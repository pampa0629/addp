import copy
from datetime import datetime, timedelta, timezone
import hashlib
import importlib
import json
import tempfile
from pathlib import Path
from threading import Event, Lock
from types import SimpleNamespace
import unittest
import uuid
from unittest.mock import patch
m = importlib.import_module('scripts.test.vector-zonal-area-weighted-stddev-persistence-online')

def expectations():
    result={}
    for name,case in m.fixture.CASES.items():
        props={'class_value':7} if case[1] is None else m.fixture.properties()[0]
        stats=dict(zip(m.fixture.BASE_COLUMNS,[3,3,0,6.,0.,4.,2.,(8/3)**.5]))
        if m.fixture.enabled(name):stats.update(covered_area_m2=3.,valid_area_m2=3.,area_weighted_mean=2.)
        if m.fixture.stddev_enabled(name):stats['area_weighted_stddev']=(8/3)**.5
        result[name]=[] if name=='empty-zones.gpkg' else [{'properties':{**props,**{case[3]+k:v for k,v in stats.items()}},'geometry_wkb':''}]
    return result

def physical(repository,env,action,names,timeout):
    assert 0<timeout<=600
    if action=='cleanup-oracle':return {'oracle_cache_removed':True}
    sources={name:{'size_bytes':4096,'sha256':hashlib.sha256(name.encode()).hexdigest()} for name in m.fixture.SOURCES}
    targets={name:{'size_bytes':256,'sha256':hashlib.sha256(name.encode()).hexdigest(),'feature_count':len(expectations()[name]),'schema':[list(v) for v in m.fixture.schema(name)],
        'layer_name':'result','crs':m.fixture.case_crs(name),'complete_geometry_attributes_statistics_verified':True} for name in names}
    result={'sources':sources,'targets':targets,'full_gpkg_checks':len(names),'runtime_workspaces_removed':True,'publication_staging_empty':True,'runtime_business_mounts':0,'full_source_pixels_verified':True,'full_source_vectors_verified':True,'oracle_sha256':'a'*64,
        'archived_sources':{n:{'path':'vector-zonal-area-weighted-stddev-sources/'+n,**v} for n,v in sources.items()},
        'archived_gpkgs':{n:{'path':'vector-zonal-area-weighted-stddev-gpkgs/'+n,**{k:v[k] for k in ('size_bytes','sha256')}} for n,v in targets.items()}}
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
                data = {'error': message, 'error_code': 'invalid_workflow_parameters', 'errors': issues}
                return SimpleNamespace(status=400, payload=data, raw=json.dumps(data).encode())
        return super().request(method, path, expected, body, headers)

    def preview(self,name):
        return {'type':'FeatureCollection','crs':{'type':'name','properties':{'name':'urn:ogc:def:crs:EPSG::'+m.fixture.case_crs(name).split(':')[1]}},'features':[{'type':'Feature','geometry':{'type':'Polygon','coordinates':[]},'properties':row['properties']} for row in expectations()[name]]}

class ZonalAreaWeightedStddevWorkflowTest(unittest.TestCase):
    def setUp(self):
        self.work=tempfile.TemporaryDirectory();self.addCleanup(self.work.cleanup);self.root=Path(self.work.name)
        self.env={'ONLINE_SUITE':m.SUITE,'ADDP_ONLINE_TEST_TENANT_ID':'2','ADDP_ONLINE_VECTOR_ZONAL_AREA_WEIGHTED_STDDEV_NFS_ENGINE_ID':'3',
                  'ADDP_ONLINE_TEST_TIMEOUT_SECONDS':'600','ADDP_ONLINE_TEST_RUN_ID':'vector-zonal-area-weighted-stddev-123-1','ADDP_ONLINE_ARTIFACT_DIR':str(self.root/'evidence'),
                  'GATEWAY_URL':'http://fixture.invalid','ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN':'fixture'}
        self.relations=[]

    def create_client(self):
        with patch.object(points, 'm', m):
            return Client()

    def run_case(self, client=None, worker=physical):
        with patch.object(points, 'm', m):
            return points.SamplePointsWorkflowTest.run_case(self, client or Client(), worker)

    def test_full_matrix_16_success_100_failures_1736_checks_and_cleanup(self):
        client = self.create_client()
        calls, graph_reads = [], []
        first_rejection_physical, first_rejection_graph = Event(), Event()
        graph_read_lock = Lock()
        original_source_edges = m.source_edges

        def worker(*args):
            calls.append((args[2], list(args[3])))
            if len(calls) == 18:  # One baseline, sixteen saves, then the first rejection.
                first_rejection_physical.set()
                self.assertTrue(first_rejection_graph.wait(5))
            return physical(*args)

        def read_source(transport, identifier):
            with graph_read_lock:
                graph_reads.append(identifier)
                first_rejection = len(graph_reads) == len(m.fixture.SOURCES) + 1
            if first_rejection:
                self.assertTrue(first_rejection_physical.wait(5))
                first_rejection_graph.set()
            return original_source_edges(transport, identifier)

        with patch.object(m, 'source_edges', side_effect=read_source):
            report = self.run_case(client, worker)
        for name in m.fixture.SOURCES:
            self.assertEqual(graph_reads.count(client.items[name]['id']), 101)
        self.assertEqual(len(graph_reads), 101 * len(m.fixture.SOURCES))
        self.assertEqual((len(report['cases']),len(report['failed_parameters']),report['full_target_checks'],report['physical_verification_calls']),(16,100,1736,117))
        self.assertEqual(sum(len(names) for action,names in calls if action=='verify'),1736)
        self.assertEqual(len(self.relations),31);self.assertTrue(report['oracle_cache_removed'])
        self.assertEqual(len(client.approval), 66)
        self.assertEqual(len(report['terminal_evidence']), 132)
        self.assertEqual(client.read_checks, {
            **{name: [403, 200, 403] for name in m.fixture.SOURCES},
            **{'outputs/'+name: [200, 403] for name in m.fixture.CASES},
        })
        self.assertEqual(report['source_scan_identity']['parent_execution_id'],None)
        publication=json.loads((self.root/'evidence/vector-zonal-area-weighted-stddev-publication.json').read_bytes())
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
        self.assertEqual((len(entry), len(node), len(client.executions)), (50, 50, 66))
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
        self.assertEqual(len(list((self.root/'evidence/vector-zonal-area-weighted-stddev-lineage').iterdir())),16)
        offset=0
        for case in report['cases']:
            count=len(m.case_inputs(case['name']));observed=self.relations[offset:offset+count];offset+=count
            self.assertEqual([r[0] for r in observed],[client.items[n]['id'] for n in m.case_inputs(case['name'])])
            self.assertTrue(all(r[1:]==(case['target_item_id'],case['execution_id']) for r in observed))
    def test_role_bound_lineage_rejects_wrong_roles_operations_and_public_projection(self):
        wanted=m.expected_lineage({n:n for n in m.fixture.SOURCES},'area-center.gpkg','target')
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
        good=physical(None,None,'verify',['area-center.gpkg'],600)
        m.check_physical(good,good['sources'],{},'a'*64,['area-center.gpkg'])
        for fault in ('count','bool-count','source','cleanup','flag','size','bool-size','archive','previous','anchor','crs'):
            bad=copy.deepcopy(good);previous={}
            if fault=='count':bad['full_gpkg_checks']=0
            elif fault=='bool-count':bad['full_gpkg_checks']=True
            elif fault=='source':bad['sources']={}
            elif fault=='cleanup':bad['runtime_workspaces_removed']=False
            elif fault=='flag':bad['targets']['area-center.gpkg']['complete_geometry_attributes_statistics_verified']=1
            elif fault=='size':bad['targets']['area-center.gpkg']['size_bytes']=0
            elif fault=='bool-size':bad['targets']['area-center.gpkg']['size_bytes']=True
            elif fault=='archive':bad['archived_gpkgs']={}
            elif fault=='anchor':bad['oracle_sha256']='b'*64
            elif fault=='crs':bad['targets']['area-center.gpkg']['crs']='EPSG:4326'
            else:previous={'area-center.gpkg':{**good['targets']['area-center.gpkg'],'size_bytes':257}}
            with self.subTest(fault=fault),self.assertRaises(m.SuiteError):m.check_physical(bad,good['sources'],previous,'a'*64,['area-center.gpkg'])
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

    def test_area_stddev_three_schemas_and_exact_conflicts(self):
        sources={n:n for n in m.fixture.SOURCES}
        for name in m.fixture.CASES:
            params=m.definition(sources,'parent',name)['tasks'][-2]['params']
            if name=='control-default.gpkg':self.assertNotIn('include_area_weighted',params)
            else:self.assertIs(params['include_area_weighted'],m.fixture.enabled(name))
            self.assertEqual(len(m.fixture.stat_columns(name)),12 if m.fixture.stddev_enabled(name)else 11 if m.fixture.enabled(name)else 8)
            if name=='control-default.gpkg':self.assertNotIn('include_area_weighted_stddev',params)
            else:self.assertIs(params['include_area_weighted_stddev'],m.fixture.stddev_enabled(name))
        for problem in m.FAILURES[:8]:
            value=m.definition(sources,'parent','area-center.gpkg',invalid=problem)['tasks'][-2]['params']['include_area_weighted']
            self.assertIsNot(type(value),bool)
        for problem in m.FAILURES[8:16]:
            params=m.definition(sources,'parent','area-center.gpkg',invalid=problem)['tasks'][-2]['params']
            self.assertIs(params['include_area_weighted'],True)
            self.assertTrue(any(k in params for k in('percentiles','weights_raster','weights_band','include_weighted_stddev')))

    def test_preview_crs_cannot_be_missing_or_foreign(self):
        name='area-center.gpkg';good=self.create_client().preview(name);m.validate_preview(good,expectations()[name],name)
        for fault in ('missing','foreign'):
            bad=copy.deepcopy(good)
            if fault=='missing':bad.pop('crs')
            else:bad['crs']['properties']['name']='urn:ogc:def:crs:EPSG::4326'
            with self.subTest(fault=fault),self.assertRaisesRegex(m.SuiteError,'projection CRS'):m.validate_preview(bad,expectations()[name],name)

    def test_all_source_and_target_meta_snapshots_are_archived_and_changed_old_meta_fails(self):
        report=self.run_case()
        self.assertEqual(set(report['source_metadata_before']),set(m.fixture.SOURCES))
        self.assertEqual(set(report['target_metadata_before']),set(m.fixture.CASES))
        self.assertEqual(report['source_metadata_before'],report['source_metadata_after'])
        self.assertEqual(report['target_metadata_before'],report['target_metadata_after'])
        client=self.create_client()
        def alter(value):
            if value['status']=='failed':client.items['outputs/area-center.gpkg']['attributes']['changed_metadata']=True
        client.mutation=alter
        with tempfile.TemporaryDirectory()as directory:
            self.env['ADDP_ONLINE_ARTIFACT_DIR']=directory
            with self.assertRaisesRegex(m.SuiteError,'previous target metadata changed'):self.run_case(client)

class AreaStddevParameterTest(unittest.TestCase):
    def test_fifty_failure_classes_include_strict_new_flag_pair_and_field_collisions(self):
        self.assertEqual(len(m.FAILURES),50);sources={n:n for n in m.fixture.SOURCES}
        for problem in m.FAILURES[38:46]:
            params=m.definition(sources,'parent','area-center.gpkg',invalid=problem)['tasks'][-2]['params']
            self.assertIsNot(type(params['include_area_weighted_stddev']),bool)
        for problem in m.FAILURES[46:48]:
            params=m.definition(sources,'parent','area-center.gpkg',invalid=problem)['tasks'][-2]['params']
            self.assertIs(params['include_area_weighted_stddev'],True)
            self.assertFalse(params.get('include_area_weighted',False))
        for problem in m.FAILURES[48:]:
            tasks=m.definition(sources,'parent','area-center.gpkg',invalid=problem)['tasks'];self.assertTrue(any('collision'in str(task['params'])for task in tasks))
