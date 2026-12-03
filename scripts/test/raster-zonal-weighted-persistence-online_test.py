import copy
import hashlib
import importlib
import json
import tempfile
import time
from pathlib import Path
from threading import Barrier, Event, Lock
from types import SimpleNamespace
import unittest
import uuid
from unittest.mock import patch
m = importlib.import_module('scripts.test.raster-zonal-weighted-persistence-online')
source_preparation = importlib.import_module('scripts.test.raster-stream-shreve-d8-persistence-online_test').source_preparation

def expectations():
    result={}
    for name,case in m.fixture.CASES.items():
        rows=[]
        for code in range(79 if name == 'weighted.csv' else 2):
            row=dict(zip(m.fixture.BASE_COLUMNS,[code,3,3,0,6.,0.,4.,2.,(8/3)**.5]))
            if case[2] is not None: row.update(weight_sum=3.,weighted_sum=6.,weighted_mean=2.)
            if name == 'invalid-values.csv': row.update(valid_count=0,invalid_count=3,sum=None,min=None,max=None,mean=None,stddev=None,weight_sum=None,weighted_sum=None,weighted_mean=None)
            rows.append(row)
        result[name]=[] if name == 'empty-zones.csv' else rows
    return result

def physical(repository, env, action, names, timeout):
    assert 0 < timeout <= 600
    if action == 'cleanup-oracle': return {'oracle_cache_removed': True}
    sources = {name: {'size_bytes': 4096, 'sha256': hashlib.sha256(name.encode()).hexdigest()} for name in m.fixture.SOURCES}
    targets = {name: {'size_bytes': 256, 'sha256': hashlib.sha256(name.encode()).hexdigest(), 'row_count': len(expectations()[name]),
                     'schema': m.fixture.columns(name), 'complete_table_verified': True} for name in names}
    result = {'sources': sources, 'targets': targets, 'full_csv_checks': len(names), 'runtime_workspaces_removed': True,
              'full_source_pixels_verified': True, 'oracle_sha256': 'a'*64,
              'archived_sources': {n: {'path': 'zonal-weighted-sources/'+n, **v} for n,v in sources.items()},
              'archived_csvs': {n: {'path': 'zonal-weighted-csvs/'+n, **{k:v[k] for k in ('size_bytes','sha256')}} for n,v in targets.items()}}
    if action == 'oracle': result['expectations'] = expectations()
    return result

def diagnostic(repository, env, identifier, problem, language, timeout):
    return {'execution_id': identifier, 'task': 'analysis', 'problem': problem, 'language': language,
            'exact_cause': m.MESSAGES[problem][language == 'en'], 'source': 'develop_runtime_log'}

class Client:
    timeout = 30
    mutation = None
    added_scan = False
    added_edge = False
    rewrite = False
    scan_fault = False
    entry_fault = None
    def __init__(self):
        self.scans, self.executions, self.scan_parents = [], {}, {}
        self.preparation_scans, self.revoked = [], []
        self.items = {name: {'id': i+10, 'full_name': name, 'item_type': 'file', 'size_bytes': 4096, 'fingerprint': name, 'scanned_at': 'now'} for i,name in enumerate(m.fixture.SOURCES)}
    @property
    def sources(self):
        return {name:self.items[name] for name in m.fixture.SOURCES}

    @property
    def targets(self):
        return {name:item for name,item in self.items.items() if name.startswith('outputs/')}

    def locators(self): return {n: f'addp://engine/3/path/{n}?type=file&item_id={self.items[n]["id"]}' for n in m.fixture.SOURCES}
    def request(self, method, path, expected, body=None, headers=None):
        if path.endswith('/auth/context'):
            data = {'principal': {'id':'33','type':'user'}, 'context': {'type':'tenant','tenant_id':'2'}, 'token': {'type':'first_party_access_token'},
                    'authorization': {'role_assignments': [{'role_key':'raster-consumer','permissions':sorted(m.raster.EDITOR_PERMISSIONS)}]}}
        elif path.endswith('/scan/run/manual'):
            raise AssertionError('ordinary User must not scan the source')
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
            problem = target_name.removeprefix('failed-').removesuffix(f'-{language}.csv')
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
                    issues[0].update(code='raster_reference_required', message='算子 raster_zonal_statistics 的栅格输入 weights_raster 必须引用当前工作流的栅格端口')
                if problem == 'both_null':
                    extra_path = f'workflow_definition.tasks[{index}].params.weights_band'
                    issues.append({'code': 'parameter_type_invalid', 'path': extra_path,
                                   'message': prefix + extra_path})
                    if language == 'en':
                        issues.reverse()
                    if self.entry_fault == 'missing_issue':
                        issues.pop()
                    if self.entry_fault == 'duplicate_issue':
                        issues[-1] = issues[0]
                data = {'error': message, 'error_code': 'invalid_workflow_parameters', 'errors': issues}
                raw = json.dumps(data).encode()
                if problem == 'both_null' and self.entry_fault == 'raw_order':
                    raw = json.dumps({**data, 'errors': list(reversed(issues))}).encode()
                return SimpleNamespace(status=400, payload=data, raw=raw)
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
                self.items['outputs/'+target_name] = {'id':1000+len(self.executions),'full_name':'outputs/'+target_name,'item_type':'file','size_bytes':256,'fingerprint':target_name,'scanned_at':'now','attributes':{'item':{'format':'csv'}}}
            elif self.added_scan: self.scans.append('bad')
            if self.mutation: self.mutation(data)
            self.executions[identifier] = copy.deepcopy(data); data = {'execution_id':identifier}
        elif '/develop/executions/' in path or '/monitor/executions/' in path:
            data = copy.deepcopy(self.executions[path.rsplit('/',1)[-1]])
            if self.rewrite and headers and data['status']=='failed': data['error_msg']='rewritten'
        else: raise AssertionError((method,path,body))
        return SimpleNamespace(payload=copy.deepcopy(data),raw=json.dumps(data).encode(),status=expected[0])
    def preview(self, name):
        rows = expectations()[name]
        preview_rows = [{key: str(value) if type(value) is int and abs(value) >= 2**53 else value
                         for key, value in row.items()} for row in rows[:50]]
        return {'type':'pandas_dataframe','schema':[{'name':n,'type':'int64' if i<4 else 'Float64'} for i,n in enumerate(m.fixture.columns(name))],
                'row_count':len(rows),'preview_rows':preview_rows,'preview_limit':50,'truncated':len(rows)>50}

class ZonalWeightedWorkflowTest(unittest.TestCase):
    def setUp(self):
        self.work=tempfile.TemporaryDirectory();self.addCleanup(self.work.cleanup);self.root=Path(self.work.name)
        self.env={'ONLINE_SUITE':m.SUITE,'ADDP_ONLINE_TEST_TENANT_ID':'2','ADDP_ONLINE_ZONAL_WEIGHTED_NFS_ENGINE_ID':'3',
                  'ADDP_ONLINE_TEST_TIMEOUT_SECONDS':'600','ADDP_ONLINE_TEST_RUN_ID':'zonal-weighted-123-1','ADDP_ONLINE_ARTIFACT_DIR':str(self.root/'evidence')}
        self.relations=[]
    def run_case(self, client=None, worker=physical, diagnostic_runner=diagnostic):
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
        def collect_relations(client,relations,remaining):
            self.assertGreater(remaining(), 0)
            self.relations.extend((relation['source_item_id'],relation['target_item_id'],relation['execution_id'])
                                  for relation in relations)
        initializer,metadata = source_preparation(m,client)
        env = dict(self.env, ADDP_ONLINE_ZONAL_WEIGHTED_DEADLINE=str(time.monotonic()+599),
                   GATEWAY_URL='http://fixture.invalid', ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN='preparation-only')
        with (patch.object(m.view, 'collect_public_lineage', side_effect=collect_relations),
              patch.object(m.support, 'GatewayClient', return_value=initializer),
              patch.object(m, 'PreparedMetadata', return_value=metadata)):
            return m.run_scenario(self.root,env,client,worker,diagnostic_runner,reader,
                                  failed_reader=failed_reader,inventory_reader=inventory_reader)

    def test_failed_case_joins_physical_and_lineage_checks_before_next_submission(self):
        client = Client()
        evidence = self.root/'evidence/zonal-weighted-progress.json'
        physical_started, graph_started = Event(), Event()
        overlapping_graph_reads = Barrier(2)
        graph_lock = Lock()
        rejected_reads = []
        lookup = m.source_edges
        cleanup = []

        def in_rejection():
            stages = json.loads(evidence.read_bytes())['stages']
            return bool(stages and 'problem' in stages[-1])

        def worker(repository, env, action, names, timeout):
            if action == 'cleanup-oracle':
                cleanup.append(action)
            elif action == 'verify' and in_rejection():
                physical_started.set()
                self.assertTrue(graph_started.wait(5), 'lineage did not overlap the physical audit')
                raise m.SuiteError('physical CSV changed during rejection')
            return physical(repository, env, action, names, timeout)

        def graph(actor, identifier):
            if in_rejection():
                self.assertTrue(physical_started.wait(5), 'physical audit had not started')
                with graph_lock:
                    rejected_reads.append(identifier)
                    first_pair = len(rejected_reads) <= 2
                if first_pair:
                    overlapping_graph_reads.wait(4)
                    graph_started.set()
            return lookup(actor, identifier)

        with patch.object(m, 'source_edges', side_effect=graph):
            with self.assertRaisesRegex(m.SuiteError, 'physical CSV changed during rejection'):
                self.run_case(client, worker)
        stages = json.loads(evidence.read_bytes())['stages']
        self.assertEqual([(s['problem'], s['language']) for s in stages if 'problem' in s],
                         [(m.FAILURES[0], 'zh-cn')])
        self.assertEqual(cleanup, ['cleanup-oracle'])
        self.assertCountEqual(rejected_reads, [client.items[name]['id'] for name in m.fixture.SOURCES])
        self.assertEqual(set(client.revoked), set(m.fixture.SOURCES) | {'outputs/'+n for n in m.fixture.CASES})

    def test_full_matrix_16_success_80_failures_1416_checks_and_cleanup(self):
        client=Client();calls=[]
        graph_reads, graph_lock = [], Lock()
        lookup = m.source_edges

        def worker(*args): calls.append((args[2],list(args[3]))); return physical(*args)

        def graph(actor, identifier):
            with graph_lock:
                graph_reads.append(identifier)
            return lookup(actor, identifier)

        with patch.object(m, 'source_edges', side_effect=graph):
            report=self.run_case(client,worker)
        self.assertCountEqual(graph_reads, [client.items[name]['id'] for name in m.fixture.SOURCES] * 81)
        raw_dir = self.root/'evidence/zonal-weighted-terminal-responses'
        labels = {f'{index:02}-{module}.json' for index in range(1, 17) for module in ('develop','monitor')}
        labels.update(f"failed-{case['problem']}-{case['language']}-{module}.json"
                      for case in report['failed_parameters'] if case['rejection_stage']=='analysis_node'
                      for module in ('develop','monitor'))
        self.assertEqual({path.name for path in raw_dir.iterdir()}, labels)
        for index, case in enumerate(report['cases'], 1):
            actual = (raw_dir/f'{index:02}-develop.json').read_bytes()
            self.assertEqual(actual, json.dumps(client.executions[case['execution_id']]).encode())
        self.assertEqual((len(report['cases']),len(report['failed_parameters']),report['full_target_checks'],report['physical_verification_calls']),(16,80,1416,97))
        self.assertEqual(sum(len(names) for action,names in calls if action=='verify'),1416)
        self.assertEqual(len(self.relations),46);self.assertTrue(report['oracle_cache_removed'])
        self.assertEqual(report['source_scan_identity']['parent_execution_id'],None)
        self.assertEqual(client.preparation_scans,['source-scan'])
        self.assertEqual(set(client.revoked),set(m.fixture.SOURCES)|{'outputs/'+name for name in m.fixture.CASES})
        self.assertEqual(len(client.revoked),len(m.fixture.SOURCES)+len(m.fixture.CASES))
        self.assertTrue(all(c['scan_identity']['parent_execution_id']==c['execution_id'] for c in report['cases']))
        entry = [failure for failure in report['failed_parameters'] if failure['rejection_stage'] == 'develop_entry']
        node = [failure for failure in report['failed_parameters'] if failure['rejection_stage'] == 'analysis_node']
        self.assertEqual((len(entry), len(node), len(client.executions)), (18, 62, 78))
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
        self.assertEqual(len(list((self.root/'evidence/zonal-weighted-lineage').iterdir())),16)
        offset=0
        for case in report['cases']:
            count=len(m.case_inputs(case['name'])); observed=self.relations[offset:offset+count];offset+=count
            self.assertEqual([r[0] for r in observed],[client.items[n]['id'] for n in m.case_inputs(case['name'])])
            self.assertTrue(all(r[1:]==(case['target_item_id'],case['execution_id']) for r in observed))
    def test_both_null_preserves_each_issue_and_original_response(self):
        for fault, error in (
            ('missing_issue', 'issue or parameter path differs'),
            ('duplicate_issue', 'issue or parameter path differs'),
            ('raw_order', 'original JSON differs'),
        ):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as directory:
                self.env['ADDP_ONLINE_ARTIFACT_DIR'] = directory
                client = Client()
                client.entry_fault = fault
                with self.assertRaisesRegex(m.SuiteError, error):
                    self.run_case(client)

    def test_role_bound_lineage_rejects_wrong_roles_operations_and_public_projection(self):
        wanted=m.expected_lineage({n:n for n in m.fixture.SOURCES},'weighted.csv','target')
        self.assertEqual([v['port'] for v in wanted['inputs']],['input.values','input.weights','input.zones'])
        control=m.expected_lineage({n:n for n in m.fixture.SOURCES},'control-main.csv','target')
        self.assertEqual(len(control['inputs']),2)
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
        good=physical(None,None,'verify',['weighted.csv'],600)
        m.check_physical(good,good['sources'],{},'a'*64,['weighted.csv'])
        for fault in ('count','bool-count','source','cleanup','flag','size','bool-size','archive','previous','anchor'):
            bad=copy.deepcopy(good);previous={}
            if fault=='count':bad['full_csv_checks']=0
            elif fault=='bool-count':bad['full_csv_checks']=True
            elif fault=='source':bad['sources']={}
            elif fault=='cleanup':bad['runtime_workspaces_removed']=False
            elif fault=='flag':bad['targets']['weighted.csv']['complete_table_verified']=1
            elif fault=='size':bad['targets']['weighted.csv']['size_bytes']=0
            elif fault=='bool-size':bad['targets']['weighted.csv']['size_bytes']=True
            elif fault=='archive':bad['archived_csvs']={}
            elif fault=='anchor':bad['oracle_sha256']='b'*64
            else:previous={'weighted.csv':{**good['targets']['weighted.csv'],'size_bytes':257}}
            with self.subTest(fault=fault),self.assertRaises(m.SuiteError):m.check_physical(bad,good['sources'],previous,'a'*64,['weighted.csv'])
    def test_failures_preserve_primary_and_cleanup_error(self):
        actions=[]
        def broken(repo,env,action,names,timeout):
            actions.append(action)
            if action=='oracle':raise m.SuiteError('first oracle failed')
            raise m.SuiteError('cleanup also failed')
        with self.assertRaisesRegex(m.SuiteError,'first oracle failed; oracle cleanup also failed'):self.run_case(worker=broken)
        self.assertEqual(actions,['oracle','cleanup-oracle'])
    def test_exact_failure_stage_language_scan_lineage_and_budget_are_enforced(self):
        for fault in ('diagnostic','query','scan','edge','identity','tenant-projection','parent','budget','cleanup'):
            with self.subTest(fault=fault),tempfile.TemporaryDirectory() as directory:
                self.env['ADDP_ONLINE_ARTIFACT_DIR']=directory;client=Client();diag=diagnostic;worker=physical;self.env['ADDP_ONLINE_TEST_TIMEOUT_SECONDS']='600'
                if fault=='diagnostic':
                    def diag(*args):return {**diagnostic(*args),'task':'wrong'}
                elif fault=='query':client.rewrite=True
                elif fault=='scan':client.added_scan=True
                elif fault=='edge':client.added_edge=True
                elif fault=='identity':client.mutation=lambda value:value.update(triggered_by=34)
                elif fault=='tenant-projection':client.mutation=lambda value:value.update(tenant_id=2)
                elif fault=='parent':client.scan_fault=True
                elif fault=='budget':self.env['ADDP_ONLINE_TEST_TIMEOUT_SECONDS']='601'
                else:
                    def worker(*args):return {'oracle_cache_removed':False} if args[2]=='cleanup-oracle' else physical(*args)
                expected = {'diagnostic':'wrong exact failure', 'query':'query language rewrote', 'scan':'failed execution added scan', 'edge':'failed execution added derived', 'identity':'execution owner', 'tenant-projection':'exposes tenant_id', 'parent':'scan identity', 'budget':'exactly 600', 'cleanup':'oracle cleanup proof'}[fault]
                with self.assertRaisesRegex(m.SuiteError,expected):self.run_case(client,worker,diag)

    def test_incomplete_source_graph_and_preview_precision_boundary_are_not_silently_accepted(self):
        client=Client()
        with patch.object(client, 'request', return_value=SimpleNamespace(payload={'edges':[],'truncated':None})):
            with self.assertRaisesRegex(m.SuiteError,'source graph is incomplete'): m.source_edges(client,10)
        expected=expectations()['int64.csv'];expected[0]['max']=float(2**63)
        preview=client.preview('int64.csv')
        preview['preview_rows'][0]['max']=float(format(expected[0]['max'],'.15g'))
        m.validate_preview(preview,expected,'int64.csv')
        preview['preview_rows'][0]['max']+=1e10
        with self.assertRaises(m.SuiteError):m.validate_preview(preview,expected,'int64.csv')
