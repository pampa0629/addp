import copy
import hashlib
import importlib
import json
import tempfile
from pathlib import Path
import time
from types import SimpleNamespace
import unittest
import uuid
from unittest.mock import patch
m = importlib.import_module('scripts.test.raster-focal-percentiles-persistence-online')
preparation = importlib.import_module('scripts.test.raster-focal-circle-weighted-persistence-online_test')

def artifact(name):
    spec=m.fixture.artifact_expectation(name)
    return {**{k:spec[k] for k in ('width','height','band_count','source_crs','extent_srid','transform')},'artifact_type':'raster','format':'tiff','profile':'cog','size_bytes':256,'bands':[{'dtype':'Float64','nodata_is_nan':True,'nodata':None} for _ in range(spec['band_count'])]}

def target_item(name,identifier):
    spec=m.fixture.artifact_expectation(name)
    return {'id':identifier,'full_name':'outputs/'+name,'item_type':'file','size_bytes':256,'fingerprint':name,'scanned_at':'now','attributes':{
        'item':{'format':'tiff'},'type_info':{'media':{'width':spec['width'],'height':spec['height']}},
        'format_info':{'tiff':{'profile':'cog','is_cloud_optimized':True,'cog_check_level':'heuristic','is_tiled':True,'has_overviews':bool(m.fixture.overview_count(name))}},
        **({'capabilities':{'spatial':{'srid':spec['extent_srid'],'extent':spec['extent']}}} if spec['extent_srid'] else {})}}
def expectations():return {n:[[0.]] for n in m.fixture.CASES}

def physical(repository,env,action,names,timeout):
 assert 0<timeout<=600
 if action=='cleanup-oracle':return {'oracle_cache_removed':True}
 sources={n:{'size_bytes':4096,'sha256':hashlib.sha256(n.encode()).hexdigest()}for n in m.fixture.SOURCES}
 flags=('cog_valid','full_pixel_and_mask_verification','independent_scalar_oracle_verified','band_order_and_descriptions_verified','nearest_overviews_verified','legal_zero_verified')
 targets={n:{'size_bytes':256,'sha256':hashlib.sha256(n.encode()).hexdigest(),'band_count':m.fixture.band_count(n),'band_descriptions':m.fixture.descriptions(n),'overview_count':m.fixture.overview_count(n),'has_overviews':bool(m.fixture.overview_count(n)),**{k:True for k in flags}}for n in names}
 result={'sources':sources,'targets':targets,'full_cog_checks':len(names),'runtime_workspaces_removed':True,'full_source_pixels_verified':True,'oracle_sha256':'a'*64,
  'actual_control_pairs_verified':[list(pair)for pair in(*m.fixture.COMPARISONS,*m.fixture.MEDIANS)if all(n in names for n in pair)],
  'archived_oracle':{m.fixture.ORACLE:{'path':'raster-focal-percentiles-oracle/'+m.fixture.ORACLE,'size_bytes':2048,'sha256':'a'*64}},
  'archived_sources':{n:{'path':'raster-focal-percentiles-sources/'+n,**v}for n,v in sources.items()},
  'archived_cogs':{n:{'path':'raster-focal-percentiles-cogs/'+n,**{k:v[k]for k in('size_bytes','sha256')}}for n,v in targets.items()}}
 if action=='oracle':result['expectations']=expectations()
 return result

def diagnostic(repository, env, identifier, problem, language, timeout):
    return {'execution_id': identifier, 'task': 'focal', 'problem': problem, 'language': language,
            'exact_cause': m.MESSAGES[problem][language == 'en'], 'source': 'develop_runtime_log'}

class Client:
    entry_fault = None
    timeout = 30
    mutation = None
    added_scan = False
    added_edge = False
    rewrite = False
    scan_fault = False
    def __init__(self):
        self.scans, self.executions, self.scan_parents = [], {}, {}
        self.items = {name: {'id': i+10, 'full_name': name, 'item_type': 'file', 'size_bytes': 4096, 'fingerprint': name, 'scanned_at': 'now'} for i,name in enumerate(m.fixture.SOURCES)}
    def locators(self): return {n: f'addp://engine/3/path/{n}?type=file&item_id={self.items[n]["id"]}' for n in m.fixture.SOURCES}
    def request(self, method, path, expected, body=None, headers=None):
        if path.endswith('/auth/context'):
            data = {'principal': {'id':33,'type':'user'}, 'context': {'type':'tenant','tenant_id':'2'}, 'token': {'type':'first_party_access_token'},
                    'authorization': {'role_assignments': [{'role_key':'raster-consumer','permissions':sorted(m.raster.EDITOR_PERMISSIONS)}]}}
        elif path.endswith('/scan/run/manual'):
            assert body['targets'] == [f'addp://engine/3/path/{n}?type=file' for n in m.fixture.SOURCES]
            self.scans.append('source-scan'); self.scan_parents['source-scan'] = None; data = {'execution_id':'source-scan'}
        elif '/meta/executions/' in path:
            identifier = path.rsplit('/',1)[-1]
            data = {'execution_id':identifier,'parent_execution_id':self.scan_parents[identifier],'module':'meta','task_type':'scan','status':'success','tenant_id':2,'triggered_by':33,'scan_context':{'engine_id':4 if self.scan_fault else 3}}
        elif path.endswith('/workflow-engines'): data = [{'id':7,'engine_type':'geopython_workflow','connection_status':'online'}]
        elif path.endswith('/engines/3/items'): data = list(self.items.values())
        elif '/meta/items/' in path: data = next(copy.deepcopy(v) for v in self.items.values() if v['id'] == int(path.rsplit('/',1)[-1]))
        elif '/meta/scan/runs?' in path: data = {'total':len(self.scans), 'items':[{'execution_id':n} for n in self.scans]}
        elif '/meta/lineage/graph?' in path:
            data = {'truncated':False,'nodes':[], 'edges':[{'status':'active','relation_kind':'derive','execution_id':'bad'}] if self.added_edge and len(self.executions)>16 else []}
        elif path == '/api/v1/develop/executions' and method == 'POST':
            dag = body['content']['workflow_definition']; target_name = dag['tasks'][-1]['params']['target_name']; success = target_name in m.fixture.CASES
            identifier = str(uuid.UUID(int=len(self.executions)+1)); language = headers['Accept-Language']
            problem = target_name.removeprefix('failed-').removesuffix(f'-{language}.cog.tif')
            if problem in m.ENTRY_PARAMETERS:
                assert expected == (400,)
                index = next(index for index, task in enumerate(dag['tasks']) if task['id'] == 'focal')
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
            assert expected == (200,)
            data = {'execution_id':identifier,'module':'develop','task_type':'workflow','status':'success' if success else 'failed','triggered_by':33,
                    'execution_config':{'engine_id':7,'display_language':language,'content':{'workflow_definition':copy.deepcopy(dag)}}, 'error_msg':None if success else 'frozen-'+language,
                    'error_details':{} if success else {'category':'execution_failed'}, 'outputs':{}, 'metadata':{'result':{}}}
            if success:
                target = 'addp://engine/3/path/outputs/'+target_name+'?type=file'; scan = 'scan-'+str(len(self.executions)+1)
                wanted = m.expected_lineage(self.locators(), target_name, target)
                data['outputs'] = {'save':{'resource':{'locator':target,'type':'file','write_mode':'create'}}}
                data['metadata'] = {'lineage_facts':{**wanted,'operations':None}, 'result':{'final_result':self.preview(target_name),
                    'meta_scan_runs':[{'status':'submitted','target_locator':target,'execution_id':scan}]}}
                self.scans.append(scan); self.scan_parents[scan] = identifier
                self.items['outputs/'+target_name]=target_item(target_name,1000+len(self.executions))
            elif self.added_scan: self.scans.append('bad')
            if self.mutation: self.mutation(data)
            self.executions[identifier] = copy.deepcopy(data); data = {'execution_id':identifier}
        elif '/develop/executions/' in path or '/monitor/executions/' in path:
            data = copy.deepcopy(self.executions[path.rsplit('/',1)[-1]])
            if self.rewrite and headers and data['status']=='failed': data['error_msg']='rewritten'
        else: raise AssertionError((method,path,body))
        return SimpleNamespace(payload=copy.deepcopy(data),raw=json.dumps(data).encode(),status=expected[0])
    def preview(self,name):return artifact(name)

class NewHostedWorkflowTest(unittest.TestCase):
    def setUp(self):
        self.work=tempfile.TemporaryDirectory();self.addCleanup(self.work.cleanup);self.root=Path(self.work.name)
        self.env={'ONLINE_SUITE':m.SUITE,'ADDP_ONLINE_TEST_TENANT_ID':'2','ADDP_ONLINE_RASTER_FOCAL_PERCENTILES_NFS_ENGINE_ID':'3',
                  'ADDP_ONLINE_TEST_TIMEOUT_SECONDS':'600','ADDP_ONLINE_TEST_RUN_ID':'raster-focal-percentiles-123-1','ADDP_ONLINE_ARTIFACT_DIR':str(self.root/'evidence'),
                  'ADDP_ONLINE_FOCAL_PERCENTILES_STARTED':str(time.monotonic())}
        self.relations=[]

    def test_source_preparation_requires_a_separate_user(self):
        with self.assertRaisesRegex(m.SuiteError, 'requires its separate source preparation User'):
            m.hillshade.source_scan_client(self.env, Client(), {'principal_id': '33'}, lambda: 500)

    def test_unlocated_target_accepts_omitted_capabilities_and_rejects_spatial_facts(self):
        name = 'int64-unlocated.cog.tif'
        item = target_item(name, 17)
        expectation = m.artifact_expectation(name)
        physical = {'cog_valid': True, 'has_overviews': True}
        self.assertNotIn('capabilities', item['attributes'])
        m.validate_target_item(item, expectation, physical)

        for capabilities in (None, [], {'spatial': {'srid': 3857}}):
            with self.subTest(capabilities=capabilities):
                item['attributes']['capabilities'] = capabilities
                with self.assertRaisesRegex(m.SuiteError, 'capabilities must be an object|fabricated missing spatial facts'):
                    m.validate_target_item(item, expectation, physical)

    def test_real_prepared_metadata_rejects_unowned_or_unconfirmed_targets(self):
        metadata = object.__new__(m.PreparedMetadata)
        metadata.engine = 3
        metadata.bindings, metadata.issued, metadata.items = {}, {}, {}
        name = 'outputs/int64-unlocated.cog.tif'
        binding = {'execution': str(uuid.UUID(int=1)), 'scan': str(uuid.UUID(int=2)),
                   'locator': f'addp://engine/3/path/{name}?type=file'}
        target = {'engine_id': 3, 'path': name}
        facts = {'boundary': {'layout': 'multi'}, 'boundary_hash': 'b'*64, 'item_fingerprint': 'a'*64}
        item = {'id': 17, 'full_name': name, 'fingerprint': 'a'*64,
                'attributes': {'item': {'format': 'tiff'}}}
        metadata.grants = SimpleNamespace(metadata_facts=lambda *args, **kwargs: facts,
                                         target=lambda *args, **kwargs: target)
        metadata.observer = SimpleNamespace(inspect=lambda: {})
        metadata.client = SimpleNamespace(request=lambda *args, **kwargs: SimpleNamespace(
            payload={'observed_at': '2026-11-28T00:00:00Z',
                     'targets': [{'target': target, 'visible': True}]}))
        with (patch.object(metadata, 'boundary'), patch.object(metadata, 'container_user'),
              patch.object(m.support, 'find_fixture_item', return_value=item)):
            self.assertEqual(metadata.find(name, binding=binding), item)
            with self.assertRaisesRegex(m.SuiteError, 'wrong current viewshed execution or automatic scan binding'):
                metadata.find('outputs/unowned.cog.tif', binding=binding)
            with self.assertRaisesRegex(m.SuiteError, 'wrong current viewshed execution or automatic scan binding'):
                metadata.find(name, binding={**binding, 'scan': 'foreign'})
            with self.assertRaisesRegex(m.SuiteError, 'unconfirmed viewshed target'):
                metadata.find('outputs/square3.cog.tif')

    def run_case(self, client=None, worker=physical, diagnostic_runner=diagnostic, *, cleanup_failure=False):
        client=client or Client()
        def reader(env, identifier, tenant, principal, dag):
            assert tenant==2 and principal==33 and identifier in client.executions
            name=dag['tasks'][-1]['params']['target_name']; target='addp://engine/3/path/outputs/'+name+'?type=file'
            return m.expected_lineage(client.locators(), name, target)
        def failed_reader(env, identifier, tenant, principal, dag):
            saved = client.executions[identifier]
            assert tenant == 2 and principal == 33 and saved['status'] == 'failed'
            assert dag == saved['execution_config']['content']['workflow_definition']
            return {'execution_id': identifier, 'tenant_id': tenant, 'principal_id': principal,
                    'triggered_by': principal, 'module': 'develop', 'task_type': 'workflow',
                    'status': 'failed', 'workflow_matches': True}
        def inventory_reader(env, tenant, execution_ids):
            if tenant != 2 or sorted(execution_ids) != sorted(client.executions):
                raise m.SuiteError('entry rejection changed the current Develop execution inventory')
        def relation(client, source, target, execution, timeout):
            self.relations.append((source,target,execution));return {'source':source,'target':target,'execution_id':execution}
        initializer = preparation.SourceInitializer(m.fixture.SOURCES)
        self.preparation_events = []
        metadata = preparation.prepared_metadata_factory(m, client, self.preparation_events,
                                                         cleanup_failure=cleanup_failure)
        env = {**self.env, 'ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN': 'preparer-only'}

        def isolated_worker(repository, worker_env, action, names, timeout):
            self.assertNotIn('ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN', worker_env)
            return worker(repository, worker_env, action, names, timeout)

        with (patch.object(m.raster, 'wait_lineage', side_effect=relation),
              patch.object(m.hillshade, 'source_scan_client', return_value=(initializer, {'principal_id': '44'})),
              patch.object(m, 'PreparedMetadata', metadata)):
            return m.run_scenario(self.root, env, client, isolated_worker, diagnostic_runner, reader,
                                  failed_reader=failed_reader,inventory_reader=inventory_reader)
    def test_full_matrix_16_success_56_failures_1032_checks_and_cleanup(self):
        client=Client();calls=[]
        def worker(*args): calls.append((args[2],list(args[3]))); return physical(*args)
        report=self.run_case(client,worker)
        self.assertEqual((len(report['cases']),len(report['failed_parameters']),report['full_target_checks'],report['physical_verification_calls']),(16,56,1032,73))
        self.assertEqual(sum(len(names) for action,names in calls if action=='verify'),1032)
        self.assertEqual(len(self.relations),16);self.assertTrue(report['oracle_cache_removed'])
        self.assertEqual(report['source_scan_identity']['parent_execution_id'],None)
        self.assertEqual(report['source_scan_identity']['triggered_by'], 44)
        self.assertEqual(report['source_preparation_identity']['principal_id'], '44')
        self.assertNotIn('source-scan', client.scans)
        self.assertEqual(self.preparation_events[-1], ('cleanup', None))
        self.assertTrue(all(c['scan_identity']['parent_execution_id']==c['execution_id'] for c in report['cases']))
        entry = [failure for failure in report['failed_parameters'] if failure['rejection_stage'] == 'develop_entry']
        node = [failure for failure in report['failed_parameters'] if failure['rejection_stage'] == 'analysis_node']
        self.assertEqual((len(entry), len(node), len(client.executions)), (24, 32, 48))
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
        self.assertEqual(len(list((self.root/'evidence/raster-focal-percentiles-lineage').iterdir())),16)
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
                client = Client()
                client.entry_fault = fault
                with self.assertRaisesRegex(m.SuiteError, error):
                    self.run_case(client)

    def test_role_bound_lineage_rejects_wrong_roles_operations_and_public_projection(self):
        wanted=m.expected_lineage({n:n for n in m.fixture.SOURCES},'square3.cog.tif','target')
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
        good=physical(None,None,'verify',['square3.cog.tif'],600)
        m.check_physical(good,good['sources'],{},'a'*64,['square3.cog.tif'])
        for fault in ('count','bool-count','source','cleanup','flag','size','bool-size','archive','previous','anchor'):
            bad=copy.deepcopy(good);previous={}
            if fault=='count':bad['full_cog_checks']=0
            elif fault=='bool-count':bad['full_cog_checks']=True
            elif fault=='source':bad['sources']={}
            elif fault=='cleanup':bad['runtime_workspaces_removed']=False
            elif fault=='flag':bad['targets']['square3.cog.tif']['band_order_and_descriptions_verified']=1
            elif fault=='size':bad['targets']['square3.cog.tif']['size_bytes']=0
            elif fault=='bool-size':bad['targets']['square3.cog.tif']['size_bytes']=True
            elif fault=='archive':bad['archived_cogs']={}
            elif fault=='anchor':bad['oracle_sha256']='b'*64
            else:previous={'square3.cog.tif':{**good['targets']['square3.cog.tif'],'size_bytes':257}}
            with self.subTest(fault=fault),self.assertRaises(m.SuiteError):m.check_physical(bad,good['sources'],previous,'a'*64,['square3.cog.tif'])
    def test_failures_preserve_primary_and_cleanup_error(self):
        actions=[]
        def broken(repo,env,action,names,timeout):
            actions.append(action)
            if action=='oracle':raise m.SuiteError('first oracle failed')
            raise m.SuiteError('cleanup also failed')
        with self.assertRaisesRegex(m.SuiteError,'first oracle failed; oracle cleanup also failed'):self.run_case(worker=broken)
        self.assertEqual(actions,['oracle','cleanup-oracle'])
    def test_source_preparation_consumes_the_same_business_budget(self):
        self.env['ADDP_ONLINE_FOCAL_PERCENTILES_STARTED'] = '1000'
        remaining = []

        def worker(repository, env, action, names, timeout):
            remaining.append(timeout)
            return physical(repository, env, action, names, timeout)

        with patch.object(m.time, 'monotonic', return_value=1075.0):
            report = self.run_case(worker=worker)
        self.assertEqual(remaining[0], 525 - m.CLEANUP_RESERVE_SECONDS)
        self.assertEqual(remaining[-1], 524)
        self.assertEqual(report['elapsed_ms'], 75000)

    def test_expired_preparation_never_submits_a_workflow(self):
        self.env['ADDP_ONLINE_FOCAL_PERCENTILES_STARTED'] = '1000'
        client = Client()
        with patch.object(m.time, 'monotonic', return_value=1601.0):
            with self.assertRaisesRegex(m.SuiteError, 'business budget exhausted'):
                self.run_case(client)
        self.assertFalse(client.executions)
        self.assertFalse(client.scans)
        self.assertFalse((self.root / 'evidence').exists())

    def test_revocation_failure_still_cleans_oracle_and_invalidates_success(self):
        actions = []

        def worker(repository, env, action, names, timeout):
            actions.append(action)
            return physical(repository, env, action, names, timeout)

        with self.assertRaisesRegex(m.SuiteError, 'metadata Grant cleanup also failed'):
            self.run_case(worker=worker, cleanup_failure=True)
        self.assertEqual(self.preparation_events[-1], ('cleanup', None))
        self.assertEqual(actions[-1], 'cleanup-oracle')

    def test_exact_failure_stage_language_scan_lineage_and_budget_are_enforced(self):
        for fault in ('diagnostic','query','scan','edge','identity','parent','budget','cleanup'):
            with self.subTest(fault=fault),tempfile.TemporaryDirectory() as directory:
                self.env['ADDP_ONLINE_ARTIFACT_DIR']=directory;client=Client();diag=diagnostic;worker=physical;self.env['ADDP_ONLINE_TEST_TIMEOUT_SECONDS']='600'
                if fault=='diagnostic':
                    def diag(*args):return {**diagnostic(*args),'task':'wrong'}
                elif fault=='query':client.rewrite=True
                elif fault=='scan':client.added_scan=True
                elif fault=='edge':client.added_edge=True
                elif fault=='identity':client.mutation=lambda value:value.update(triggered_by=34)
                elif fault=='parent':client.scan_fault=True
                elif fault=='budget':self.env['ADDP_ONLINE_TEST_TIMEOUT_SECONDS']='601'
                else:
                    def worker(*args):return {'oracle_cache_removed':False} if args[2]=='cleanup-oracle' else physical(*args)
                expected = {'diagnostic':'wrong exact failure', 'query':'query language rewrote', 'scan':'failed execution added scan', 'edge':'failed execution added derived', 'identity':'execution owner', 'parent':'scan identity', 'budget':'exactly 600', 'cleanup':'oracle cleanup proof'}[fault]
                with self.assertRaisesRegex(m.SuiteError,expected):self.run_case(client,worker,diag)

    def test_all_source_and_target_meta_snapshots_and_one_actual_input(self):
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
                        if hit:result.payload['scanned_at']='changed'
                    return result
                client.request=request
                with self.assertRaisesRegex(m.SuiteError,'metadata changed'):self.run_case(client)

    def test_fixed_case_dags_roles_and_complete_preview(self):
        sources={n:n for n in m.fixture.SOURCES}
        for name in m.fixture.CASES:
            dag=m.definition(sources,'parent',name)
            self.assertEqual(dag['tasks'][0]['params']['locator'],m.case_inputs(name)[0])
            self.assertEqual(dag['tasks'][-1]['params']['target_name'],name)
            self.assertEqual(len(m.expected_lineage(sources,name,'target')['inputs']),1)
            if m.fixture.CASES[name][3]=='singles':
                self.assertEqual([t['params']['percentiles']for t in dag['tasks']if t['operator']=='raster_focal_statistics'],[[p]for p in m.fixture.PERCENTILES])
                stacks=[t for t in dag['tasks']if t['operator']=='raster_stack'];self.assertEqual(len(stacks),5)
                self.assertEqual([t['params']['other_raster']for t in stacks],[{'$ref':'p'+str(i)}for i in range(2,7)])
            else:self.assertEqual(dag['tasks'][-2]['id'],'focal')
        self.assertEqual(len(m.FAILURES),28)
        for problem in m.FAILURES:
            for language in('zh-cn','en'):
                dag=m.definition(sources,'parent','square3.cog.tif',invalid=problem,language=language)
                self.assertEqual(dag['tasks'][-2]['id'],'focal');json.dumps(dag,allow_nan=False)
        for fault in('band_count','band_descriptions','actual_control_pairs_verified'):
            value=physical(None,None,'verify',list(m.fixture.CASES),600)
            if fault=='actual_control_pairs_verified':value[fault]=[]
            else:value['targets']['square3.cog.tif'][fault]=0
            with self.subTest(fault=fault),self.assertRaises(m.SuiteError):m.check_physical(value,value['sources'],{},'a'*64,list(m.fixture.CASES))

    def test_all_96_terminal_and_24_entry_responses_are_archived(self):
        self.run_case();files=list((self.root/'evidence/focal-percentiles-terminal-responses').iterdir())
        self.assertEqual(len(files),96)
        entries=list((self.root/'evidence').glob('entry-*.json'))
        self.assertEqual(len(entries),24)
        for path in entries:
            self.assertEqual(json.loads(path.read_bytes())['error_code'],'invalid_workflow_parameters')
        for path in files:self.assertIsInstance(json.loads(path.read_bytes()),dict)

if __name__=='__main__':unittest.main()
