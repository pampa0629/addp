import copy
import hashlib
import importlib
import json
import tempfile
from pathlib import Path
from types import SimpleNamespace
import unittest
import uuid
from urllib.parse import parse_qs, urlsplit
from datetime import datetime, timezone, timedelta
from unittest.mock import patch
m = importlib.import_module('scripts.test.raster-interpolate-idw-persistence-online')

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
 flags=('cog_valid','full_pixel_and_mask_verification','independent_scalar_oracle_verified','template_mask_ignored_verified','nearest_overviews_verified','legal_zero_verified')
 targets={n:{'size_bytes':256,'sha256':hashlib.sha256(n.encode()).hexdigest(),'overview_count':m.fixture.overview_count(n),'has_overviews':bool(m.fixture.overview_count(n)),**{k:True for k in flags}}for n in names}
 result={'sources':sources,'targets':targets,'full_cog_checks':len(names),'publication_staging_empty':True,'runtime_business_mounts':0,'runtime_workspaces_removed':True,'full_source_pixels_verified':True,'full_source_vectors_verified':True,'oracle_sha256':'a'*64,
  'archived_oracle':{m.fixture.ORACLE:{'path':'raster-interpolate-idw-oracle/'+m.fixture.ORACLE,'size_bytes':2048,'sha256':'a'*64}},
  'archived_sources':{n:{'path':'raster-interpolate-idw-sources/'+n,**v}for n,v in sources.items()},
  'archived_cogs':{n:{'path':'raster-interpolate-idw-cogs/'+n,**{k:v[k]for k in('size_bytes','sha256')}}for n,v in targets.items()}}
 if action=='oracle':result['expectations']=expectations()
 return result

class Client:
    node_id = "interpolate"
    operator_id = "raster_interpolate_idw"
    timeout = 30
    mutation = None
    added_scan = False
    added_edge = False
    rewrite = False
    scan_fault = False
    entry_fault = None
    publication_fault = None
    def __init__(self):
        self.scans, self.executions, self.scan_parents, self.scan_depth = [], {}, {}, {}
        self.preparation_scans = []
        self.grants, self.approval, self.proofs = {}, {}, {}
        self.read_checks = {}
        self.meta_reads = []
        self.fact_mutation = None
        self.issuer = SimpleNamespace(request=self.prepare, timeout=30)
        self.observer = SimpleNamespace(request=self.observe_production, timeout=30)
        self.meta = SimpleNamespace(request=self.read_facts, timeout=30)
        self.items = {}
        for index, name in enumerate(m.fixture.SOURCES, 10):
            is_raster = name in m.fixture.RASTERS
            self.items[name] = {
                'id': index, 'full_name': name, 'item_type': 'file', 'size_bytes': 4096,
                'tenant_id': 2, 'engine_id': 3, 'scanned_at': 'now', 'scanned_depth': 'basic',
                'fingerprint': hashlib.sha256(f'3:{name}'.encode()).hexdigest(),
                'attributes': {'item': {'layout': 'single', 'format': 'tiff' if is_raster else 'geopackage',
                                        'data_type': 'media' if is_raster else 'container'}},
            }
    def locators(self): return {n: f'addp://engine/3/path/{n}?type=file&item_id={self.items[n]["id"]}' for n in m.fixture.SOURCES}
    @staticmethod
    def reply(payload, status=200):
        return SimpleNamespace(payload=copy.deepcopy(payload), raw=json.dumps(payload).encode(), status=status)

    def detail(self, path):
        return copy.deepcopy(next(item for item in self.items.values() if item['id'] == int(path.rsplit('/',1)[-1])))

    def read_facts(self, method, path, expected):
        assert method == 'GET' and path.startswith('/api/v1/meta/items/') and expected == (200,)
        facts = self.detail(path)
        self.meta_reads.append((facts['full_name'], facts['scanned_depth']))
        if self.fact_mutation:
            self.fact_mutation(facts)
        return self.reply(facts)

    def prepare(self, method, path, expected, body=None):
        if path.endswith('/auth/context'):
            permissions = m.registration.SOURCE_INITIALIZER_PERMISSIONS | {
                'meta.scan_task.execute', 'meta.scan_task.read', 'system.develop_file_create_approval.create'}
            return self.reply({'principal': {'id': '8', 'type': 'user'}, 'context': {'type': 'tenant', 'tenant_id': '2'},
                'authorization': {'role_assignments': [{'role_key': m.registration.SOURCE_INITIALIZER_ROLE, 'permissions': sorted(permissions)}]}})
        if path.endswith('/scan/run/manual'):
            scan = 'source-scan' if body['scan_depth'] == 'basic' else 'enrichment-scan'
            names = m.fixture.SOURCES if scan == 'source-scan' else tuple('outputs/'+name for name in m.fixture.CASES)
            assert body['targets'] == [f'addp://engine/3/path/{n}?type=file' for n in names]
            if scan == 'enrichment-scan':
                for name in names:
                    self.items[name].update(scanned_at='enriched', scanned_depth='deep')
            self.scans.append(scan); self.scan_parents[scan] = None; self.scan_depth[scan] = body['scan_depth']
            self.preparation_scans.append(scan)
            return self.reply({'execution_id': scan}, 201)
        if '/meta/scan/runs?' in path:
            return self.reply({'total':len(self.preparation_scans),
                               'items':[{'execution_id':name} for name in self.preparation_scans]})
        if path.endswith('/authorization-facts'):
            fingerprint = path.split('/')[-2]
            name, = (n for n,i in self.items.items() if i['fingerprint'] == fingerprint)
            target = m.registration.ExactFileReadGrants.target(3, name, 'nfs')
            composition = m.registration.ExactFileReadGrants._composition('nfs', 'tiff' if name.endswith('.tif') else 'geopackage', target)
            return self.reply({'schema_version':'meta.data_item_authorization_facts/v1','engine_id':'3',
                'item_fingerprint':fingerprint, 'item_type':'file','full_name':name,'basis_state':'complete',
                'boundary': {'layout':'single','file_composition': composition}, 'boundary_hash':'a'*64,'observed_at':'now'})
        if path.endswith('/access_grants'):
            name = '/'.join(segment['name'] for segment in body['catalog_path']['segments'][1:])
            receipt = dict(body, file_composition=m.registration.ExactFileReadGrants._composition(
                'nfs', 'tiff' if name.endswith('.tif') else 'geopackage', body['catalog_path']),
                engine_id='3', boundary_hash='a'*64, approval_mode='independent',
                operator_principal_id='8', revocation=None, expires_at=body.get('expires_at'))
            self.grants[body['request_id']] = receipt
            return self.reply(receipt, 201)
        if path.endswith('/revoke'):
            if self.publication_fault == 'revoke':
                raise m.SuiteError('revocation rejected')
            self.grants[path.split('/')[-2]]['revocation'] = {'revoked_at': 'now'}
            return self.reply({'revoked_at': 'now'})
        if '/access_grants/history?' in path:
            target = json.loads(parse_qs(urlsplit(path).query)['catalog_path'][0])
            rows = [g for g in self.grants.values() if g['catalog_path'] == target]
            return self.reply({'data': rows, 'total': len(rows)})
        if '/create-approval-context?' in path:
            identifier = urlsplit(path).path.split('/')[-2]
            execution = self.executions[identifier]
            full_name = 'outputs/'+execution['execution_config']['content']['workflow_definition']['tasks'][-1]['params']['target_name']
            target = m.registration.ExactFileReadGrants.target(3, full_name, 'nfs')
            now = datetime.now(timezone.utc)
            expiry = (now+timedelta(minutes=2)).isoformat()
            if self.publication_fault == 'approval':
                target = m.registration.ExactFileReadGrants.target(3, 'outputs/foreign.gpkg', 'nfs')
            value = dict(execution_id=identifier, tenant_id='2', actor_principal_id='33', expected_attempt=1,
                authorization_id=str(uuid.UUID(identifier).int), scope_digest='b'*64, target_index=0,
                observed_at=now.isoformat(), authorization_expires_at=expiry,
                target={'target': target,'mode':'fail','engine_version':'4'}, state='awaiting_approval', approval=None)
            return self.reply(value)
        if path.endswith('/develop-geopackage-create-approvals'):
            identifier = str(uuid.UUID(int=int(path.split('/')[-2])))
            self.approval[identifier] = body
            return self.reply({'approval_id':str(uuid.uuid4()),'expires_at':body['expires_at'],
                               'approved_at':datetime.now(timezone.utc).isoformat()}, 201)
        return self.request(method, path, expected, body)

    def observe_production(self, method, path, expected):
        identifier, result_id = path.split('/')[-3:-1]
        assert identifier in self.approval
        value = copy.deepcopy(self.proofs[identifier])
        assert value['reference']['result_id'] == result_id
        if self.publication_fault == 'execution':
            value['reference']['execution_id'] = str(uuid.UUID(int=0))
        if self.publication_fault == 'format':
            value['binding']['file_composition'] = {'file_format':'geopackage'}
        if self.publication_fault == 'proof':
            value['engine_version'] = '99'
        return self.reply(value)

    def request(self, method, path, expected, body=None, headers=None):
        if path.endswith('/auth/context'):
            data = {'principal': {'id':'33','type':'user'}, 'context': {'type':'tenant','tenant_id':'2'}, 'token': {'type':'first_party_access_token'},
                    'authorization': {'role_assignments': [{'role_key':'raster-consumer','permissions':sorted(m.raster.EDITOR_PERMISSIONS)}]}}
        elif path == '/api/v1/system/engine-access/read-checks/develop-workflow-result':
            target, = body['targets']
            allowed = any(row['catalog_path'] == target and row['revocation'] is None for row in self.grants.values())
            assert expected == ((200,) if allowed else (403,))
            name = '/'.join(segment['name'] for segment in target['segments'][1:])
            self.read_checks.setdefault(name, []).append(expected[0])
            return self.reply({'observed_at': 'now'} if allowed else {'error_code': 'forbidden'}, expected[0])
        elif '/meta/executions/' in path:
            identifier = path.rsplit('/',1)[-1]
            data = {'execution_id':identifier,'parent_execution_id':self.scan_parents[identifier],'module':'meta','task_type':'scan','status':'success','tenant_id':2,'triggered_by':33 if self.scan_parents[identifier] else 8, 'source':'develop' if self.scan_parents[identifier] else 'meta',
                    'scan_context':{'engine_id':4 if self.scan_fault else 3, 'scan_depth':self.scan_depth[identifier]}}
        elif path.endswith('/workflow-engines'): data = [{'id':7,'engine_type':'geopython_workflow','connection_status':'online'}]
        elif path.endswith('/engines/3/items'): data = list(self.items.values())
        elif '/meta/items/' in path:
            data = self.detail(path)
            data.pop('size_bytes')
            attrs = data['attributes']
            attrs.pop('storage', None)
            for child in attrs.get('type_info', {}).get('container', {}).get('children', []):
                child.pop('native', None)
        elif '/meta/scan/runs?' in path:
            visible = [name for name in self.scans if name not in self.preparation_scans]
            data = {'total':len(visible), 'items':[{'execution_id':name} for name in visible]}
        elif '/meta/lineage/graph?' in path:
            data = {'truncated':False,'nodes':[], 'edges':[{'status':'active','relation_kind':'derive','execution_id':'bad'}] if self.added_edge and len(self.executions)>len(m.fixture.CASES) else []}
        elif path == '/api/v1/develop/executions' and method == 'POST':
            dag = body['content']['workflow_definition']; target_name = dag['tasks'][-1]['params']['target_name']; success = target_name in m.fixture.CASES
            identifier = str(uuid.UUID(int=len(self.executions)+1)); language = headers['Accept-Language']
            problem = target_name.removeprefix('failed-').removesuffix(f'-{language}.cog.tif')
            if problem in m.ENTRY_PARAMETERS:
                assert expected == (400,)
                index = next(index for index, task in enumerate(dag['tasks']) if task['id'] == self.node_id)
                parameter = m.ENTRY_PARAMETERS[problem]
                path = f'workflow_definition.tasks[{index}].params.{parameter}'
                if language == 'zh-cn':
                    message = '工作流参数无效，请检查节点参数'
                    detail = '参数类型与算子声明不符：' + path
                else:
                    message = 'Invalid workflow parameters. Review the node parameters'
                    detail = 'Parameter type differs from the operator declaration: ' + path
                issue_code = 'parameter_type_invalid'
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
            assert expected == (200,)
            data = {'execution_id':identifier,'module':'develop','task_type':'workflow','status':'success' if success else 'failed','triggered_by':33,
                    'execution_config':{'engine_id':7,'display_language':language,'content':{'workflow_definition':copy.deepcopy(dag)}}, 'error_msg':None if success else 'frozen-'+language,
                    'error_details':{} if success else {'category':'execution_failed','code':'develop.workflow.invalid_params',
                        'diagnostic':m.raster.surface_node_diagnostic(dag, self.node_id, self.operator_id, m.CAUSES[problem])}, 'outputs':{}, 'metadata':{'result':{}}}
            if success:
                target = 'addp://engine/3/path/outputs/'+target_name+'?type=file'; scan = 'scan-'+str(len(self.executions)+1)
                wanted = m.expected_lineage(self.locators(), target_name, target)
                data['outputs'] = {'save':{'resource':{'locator':target,'type':'file','write_mode':'create'}}}
                full_name = 'outputs/'+target_name
                data['metadata'] = {'lineage_facts':{**wanted,'operations':None}, 'result':{'produced_targets':[
                    {'task_id':'save','engine_id':3,'path':['outputs',target_name],'type':'file','locator':target,'write_mode':'create'}]}}
                self.scans.append(scan); self.scan_parents[scan] = identifier; self.scan_depth[scan] = 'basic'
                fingerprint = hashlib.sha256(f'3:{full_name}'.encode()).hexdigest()
                self.items[full_name] = {'id':1000+len(self.executions),'full_name':full_name,'item_type':'file','size_bytes':256,'fingerprint':fingerprint,'scanned_at':'now','scanned_depth':'basic','tenant_id':2,'engine_id':3,'attributes':{}}
                data['metadata']['result']['final_result'] = artifact(target_name)
                attrs = target_item(target_name, self.items[full_name]['id'])['attributes']
                attrs['item'] = {'layout':'single','format':'tiff','data_type':'media'}
                self.items[full_name]['attributes'] = attrs
                scope = m.registration.ExactFileReadGrants.target(3, full_name, 'nfs')
                result_id, request_id = str(uuid.uuid4()), str(uuid.uuid4())
                binding = dict(item_fingerprint=fingerprint, boundary_hash='a'*64,
                    file_composition=m.registration.ExactFileReadGrants._composition('nfs','tiff',scope))
                source_expiries = [grant['expires_at'] for grant in self.grants.values()
                                   if grant['approval_mode'] == 'independent' and grant['catalog_path'] != scope]
                expiry = min((value for value in source_expiries if value is not None), default=None)
                self.grants[request_id] = dict(binding, request_id=request_id, production_result_id=result_id,
                    production_execution_id=identifier, producer_owner='develop', approval_mode='task_production',
                    engine_id='3', recipient_type='user', recipient_id='33', action='read', catalog_path=scope,
                    operator_principal_id='33', revocation=None, expiry_mode='at_time' if expiry is not None else 'until_revoked', expires_at=expiry)
                self.proofs[identifier] = dict(reference=dict(owner='develop',execution_id=identifier,result_id=result_id),
                    tenant_id='2', engine_version='4', status='success', logical_item_state='new',
                    scan_execution_id=scan, binding=binding)
            elif self.added_scan: self.scans.append('bad')
            if self.mutation: self.mutation(data)
            self.executions[identifier] = copy.deepcopy(data); data = {'execution_id':identifier}
        elif '/develop/executions/' in path or '/monitor/executions/' in path:
            data = copy.deepcopy(self.executions[path.rsplit('/',1)[-1]])
            assert data['execution_id'] in self.approval
            if self.rewrite and headers and data['status']=='failed': data['error_msg']='rewritten'
        else: raise AssertionError((method,path,body))
        return SimpleNamespace(payload=copy.deepcopy(data),raw=json.dumps(data).encode(),status=expected[0])
    def preview(self,name):return artifact(name)

class IDWWorkflowTest(unittest.TestCase):
    def setUp(self):
        self.work=tempfile.TemporaryDirectory();self.addCleanup(self.work.cleanup);self.root=Path(self.work.name)
        self.env={'ONLINE_SUITE':m.SUITE,'ADDP_ONLINE_TEST_TENANT_ID':'2','ADDP_ONLINE_RASTER_INTERPOLATE_IDW_NFS_ENGINE_ID':'3',
                  'GATEWAY_URL':'mock','ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN':'test-issuer',
                  'ADDP_ONLINE_TEST_TIMEOUT_SECONDS':'600','ADDP_ONLINE_TEST_RUN_ID':'raster-interpolate-idw-123-1','ADDP_ONLINE_ARTIFACT_DIR':str(self.root/'evidence')}
        self.relations=[]
    def run_case(self, client=None, worker=physical, observer_factory=None):
        client=client or Client()
        def reader(env, identifier, tenant, principal, dag):
            assert tenant==2 and principal==33 and identifier in client.executions
            name=dag['tasks'][-1]['params']['target_name']; target='addp://engine/3/path/outputs/'+name+'?type=file'
            return m.expected_lineage(client.locators(), name, target)
        def failed_reader(env, identifier, tenant, principal, dag, *, expected_message):
            execution = client.executions[identifier]
            assert tenant == 2 and principal == 33 and execution['status'] == 'failed'
            assert dag == execution['execution_config']['content']['workflow_definition']
            language = execution['execution_config']['display_language']
            problem = dag['tasks'][-1]['params']['target_name'].removeprefix('failed-').removesuffix(f'-{language}.cog.tif')
            assert expected_message == m.MESSAGES[problem][language == 'en']
            return {'execution_id': identifier, 'tenant_id': tenant, 'principal_id': principal,
                    'triggered_by': principal, 'module': 'develop', 'task_type': 'workflow',
                    'status': 'failed', 'workflow_matches': True, 'localized_message_matches': True}
        def inventory_reader(env, tenant, execution_ids):
            if tenant != 2 or sorted(execution_ids) != sorted(client.executions):
                raise m.SuiteError('entry rejection changed the current Develop execution inventory')
        def relation(client, source, target, execution, timeout):
            self.relations.append((source,target,execution));return {'source':source,'target':target,'execution_id':execution}
        meta_identity = {'principal': {'id':'44','type':'service_principal'}, 'client':{'client_id':'addp-manager'},
            'context':{'type':'tenant','tenant_id':'2'},
            'token':{'expires_at':(datetime.now(timezone.utc)+timedelta(minutes=5)).isoformat()},
            'authorization':{'role_assignments':[{'role_key':'tenant.manager_runtime','permissions':['meta.catalog.read']}]}}
        if observer_factory is None:
            observer_factory = lambda env, tenant: (client.observer, {
                **meta_identity, 'client': {'client_id': 'addp-system'},
                'authorization': {'role_assignments': [
                    {'role_key': 'tenant.system_runtime', 'permissions': ['meta.task_provider.read']}]},
            })
        with patch.object(m.raster,'wait_lineage',side_effect=relation), \
             patch.object(m.raster,'GatewayClient',return_value=client.issuer), \
             patch.object(m.online_api,'manager_service_client',return_value=(client.meta, meta_identity)), \
             patch.object(m.online_api,'system_production_observer',side_effect=observer_factory):
            return m.run_scenario(self.root,self.env,client,worker,reader,failed_reader=failed_reader,inventory_reader=inventory_reader)
    def test_full_matrix_16_success_36_failures_712_checks_and_cleanup(self):
        client=Client();calls=[]
        def worker(*args): calls.append((args[2],list(args[3]))); return physical(*args)
        report=self.run_case(client,worker)
        self.assertEqual((len(report['cases']),len(report['failed_parameters']),report['full_target_checks'],report['physical_verification_calls']),(16,36,712,53))
        self.assertEqual(sum(len(names) for action,names in calls if action=='verify'),712)
        self.assertCountEqual(client.meta_reads, [(name, 'basic') for name in m.fixture.SOURCES]*2 +
                              [('outputs/'+name, depth) for name in m.fixture.CASES for depth in ('basic', 'deep', 'deep')])
        self.assertEqual(client.read_checks, {
            **{name: [403, 200, 403] for name in m.fixture.SOURCES},
            **{'outputs/'+name: [200, 403] for name in m.fixture.CASES},
        })
        self.assertEqual(len(self.relations),32);self.assertTrue(report['oracle_cache_removed'])
        self.assertEqual(report['source_scan_identity']['parent_execution_id'],None)
        self.assertTrue(all(c['scan_identity']['parent_execution_id']==c['execution_id'] for c in report['cases']))
        publication = json.loads((self.root/'evidence/raster-interpolate-idw-publication.json').read_bytes())
        self.assertEqual(set(publication['source_grants']), set(m.fixture.SOURCES))
        self.assertEqual({grant['action'] for grant in publication['source_grants'].values()}, {'read'})
        self.assertEqual({grant['expiry_mode'] for grant in publication['source_grants'].values()}, {'at_time'})
        expiry, = {grant['expires_at'] for grant in publication['source_grants'].values()}
        self.assertLessEqual(datetime.fromisoformat(expiry), datetime.now(timezone.utc) + timedelta(seconds=600))
        self.assertEqual(len(publication['productions']), 16)
        for production in publication['productions'].values():
            self.assertEqual(production['grant']['expiry_mode'], 'at_time')
            self.assertEqual(production['grant']['expires_at'], expiry)
        self.assertEqual(len(publication['revocations']), 2 * (len(m.fixture.SOURCES) + 16))
        self.assertFalse(publication['pending'])
        self.assertEqual(publication['scan_inventory'], {
            'preparation': sorted(['source-scan', 'enrichment-scan']),
            'production': sorted(case['automatic_scan_execution_id'] for case in report['cases']),
        })
        entry = [failure for failure in report['failed_parameters'] if failure['rejection_stage'] == 'develop_entry']
        node = [failure for failure in report['failed_parameters'] if failure['rejection_stage'] == 'analysis_node']
        self.assertEqual((len(entry), len(node), len(client.executions)), (4, 32, 48))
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
        self.assertEqual(len(list((self.root/'evidence/raster-interpolate-idw-lineage').iterdir())),16)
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
        wanted=m.expected_lineage({n:n for n in m.fixture.SOURCES},'base.cog.tif','target')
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
        good=physical(None,None,'verify',['base.cog.tif'],600)
        m.check_physical(good,good['sources'],{},'a'*64,['base.cog.tif'])
        for fault in ('count','bool-count','source','cleanup','flag','size','bool-size','archive','previous','anchor'):
            bad=copy.deepcopy(good);previous={}
            if fault=='count':bad['full_cog_checks']=0
            elif fault=='bool-count':bad['full_cog_checks']=True
            elif fault=='source':bad['sources']={}
            elif fault=='cleanup':bad['runtime_workspaces_removed']=False
            elif fault=='flag':bad['targets']['base.cog.tif']['template_mask_ignored_verified']=1
            elif fault=='size':bad['targets']['base.cog.tif']['size_bytes']=0
            elif fault=='bool-size':bad['targets']['base.cog.tif']['size_bytes']=True
            elif fault=='archive':bad['archived_cogs']={}
            elif fault=='anchor':bad['oracle_sha256']='b'*64
            else:previous={'base.cog.tif':{**good['targets']['base.cog.tif'],'size_bytes':257}}
            with self.subTest(fault=fault),self.assertRaises(m.SuiteError):m.check_physical(bad,good['sources'],previous,'a'*64,['base.cog.tif'])
    def test_failures_preserve_primary_and_cleanup_error(self):
        actions=[]
        def broken(repo,env,action,names,timeout):
            actions.append(action)
            if action=='oracle':raise m.SuiteError('first oracle failed')
            raise m.SuiteError('cleanup also failed')
        with self.assertRaisesRegex(m.SuiteError,'first oracle failed; grant or oracle cleanup also failed'):self.run_case(worker=broken)
        self.assertEqual(actions,['oracle','cleanup-oracle'])

    def test_grant_history_failure_keeps_scoped_diagnostic_and_cleanup(self):
        client = Client()
        history_reads = []

        def prepare(method, path, expected, body=None):
            response = client.prepare(method, path, expected, body)
            if '/access_grants/history?' in path:
                history_reads.append(response.payload['total'])
                if len(history_reads) == 1:
                    self.assertEqual(len(response.payload['data']), 1)
                    return client.reply({'data': response.payload['data'], 'total': 0})
            return response

        client.issuer.request = prepare
        with self.assertRaisesRegex(m.registration.MetadataGrantError, 'initial_grant_history.history_incomplete'):
            self.run_case(client)
        self.assertEqual(history_reads, [1, 1])
        self.assertEqual(len(client.executions), 1)
        directory = Path(self.env['ADDP_ONLINE_ARTIFACT_DIR'])
        progress = json.loads((directory / f'{m.fixture.PREFIX}-progress.json').read_bytes())
        self.assertEqual(progress['result'], 'failed')
        self.assertEqual(progress['stages'], [{'case': 'base.cog.tif', 'status': 'running'}])
        self.assertEqual(progress['failure'], {
            'error_type': 'MetadataGrantError', 'stage': 'initial_grant_history', 'code': 'history_incomplete',
            'message_sha256': hashlib.sha256(b'metadata_grant.initial_grant_history.history_incomplete').hexdigest(),
        })
        publication = json.loads((directory / f'{m.fixture.PREFIX}-publication.json').read_bytes())
        self.assertEqual(publication['productions'], {})
        self.assertEqual(publication['unresolved_executions'], list(client.executions))
        self.assertEqual(publication['cleanup'], 'passed')

    def test_exact_failure_stage_language_scan_lineage_and_budget_are_enforced(self):
        for fault in ('diagnostic','query','scan','edge','identity','tenant-projection','parent','budget','cleanup'):
            with self.subTest(fault=fault),tempfile.TemporaryDirectory() as directory:
                self.env['ADDP_ONLINE_ARTIFACT_DIR']=directory;client=Client();worker=physical;self.env['ADDP_ONLINE_TEST_TIMEOUT_SECONDS']='600'
                if fault=='diagnostic':
                    def mutate(value):
                        if value['status']=='failed': value['error_details']['diagnostic']['operator']['node_index'] = 2
                    client.mutation = mutate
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
                with self.assertRaisesRegex(m.SuiteError,expected):self.run_case(client,worker)

    def test_opposite_language_preserves_failed_execution_and_typed_node_index(self):
        for changed_field in ('node_index', 'execution_id', 'status'):
            with self.subTest(changed_field=changed_field), tempfile.TemporaryDirectory() as directory:
                self.env['ADDP_ONLINE_ARTIFACT_DIR'] = directory
                client = Client()
                original_request = client.request

                def request(method, path, expected, body=None, headers=None):
                    response = original_request(method, path, expected, body, headers)
                    if method == 'GET' and headers and '/develop/executions/' in path and response.payload['status'] == 'failed':
                        if changed_field == 'node_index':
                            operator = response.payload['error_details']['diagnostic']['operator']
                            operator['node_index'] = float(operator['node_index'])
                        elif changed_field == 'execution_id':
                            response.payload['execution_id'] = str(uuid.UUID(int=0))
                        else:
                            response.payload['status'] = 'success'
                        response.raw = json.dumps(response.payload).encode()
                    return response

                with patch.object(client, 'request', request), self.assertRaisesRegex(m.SuiteError, 'query language rewrote'):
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

    def test_meta_facts_require_the_public_binding_and_exact_physical_size(self):
        for field, value, error in (
            ('tenant_id', 99, 'Meta facts identity'),
            ('fingerprint', 'different', 'Meta facts identity'),
            ('scanned_depth', 'deep', 'Meta facts identity'),
            ('size_bytes', True, 'Meta facts identity'),
            ('size_bytes', 4095, 'physical/Meta source size differs'),
        ):
            with self.subTest(field=field, value=value), tempfile.TemporaryDirectory() as directory:
                self.env['ADDP_ONLINE_ARTIFACT_DIR'] = directory
                client = Client()
                client.fact_mutation = lambda facts: facts.update({field: value})
                with self.assertRaisesRegex(m.SuiteError, error):
                    self.run_case(client)
                self.assertFalse(client.executions)
                self.assertTrue(all(grant['revocation'] is not None for grant in client.grants.values()))

    def test_initial_scan_inventory_rejects_extra_scans_for_either_actor(self):
        for inventory in ('preparation_scans', 'scans'):
            with self.subTest(inventory=inventory), tempfile.TemporaryDirectory() as directory:
                self.env['ADDP_ONLINE_ARTIFACT_DIR'] = directory
                client = Client()
                getattr(client, inventory).append('unexpected-scan')
                with self.assertRaisesRegex(m.SuiteError, 'unexpected source initialization scan'):
                    self.run_case(client)
                self.assertFalse(client.executions)
                evidence = json.loads((Path(directory) / 'raster-interpolate-idw-publication.json').read_bytes())
                owner = 'preparation' if inventory == 'preparation_scans' else 'production'
                self.assertIn('unexpected-scan', evidence['scan_inventory'][owner])
                self.assertEqual(evidence['cleanup'], 'passed')

    def test_fixed_case_dags_roles_and_complete_preview(self):
        sources={n:n for n in m.fixture.SOURCES}
        for name in m.fixture.CASES:
            dag=m.definition(sources,'parent',name);op=next(t for t in dag['tasks']if t['id']=='interpolate')
            self.assertEqual(op['operator'],'raster_interpolate_idw');self.assertEqual(dag['tasks'][-1]['params']['write_mode'],'create')
            self.assertEqual([v['port']for v in m.expected_lineage(sources,name,'target')['inputs']],['input.points','input.reference'])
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
        self.assertEqual(len(m.FAILURES),18)
        for problem in m.FAILURES:
            dag=m.definition(sources,'parent','base.cog.tif',invalid=problem)
            self.assertEqual(dag['tasks'][-1]['params']['target_name'],'failed-'+problem+'-zh-cn.cog.tif')
            self.assertEqual(len([t for t in dag['tasks']if t['operator']in('load','raster_load')]),2)

    def test_overview_and_template_isolation_proof_cannot_weaken(self):
        for name in ('base.cog.tif','rectangular-block.cog.tif'):
            good=physical(None,None,'verify',[name],600)
            for key,value in(('overview_count',True),('has_overviews',not bool(m.fixture.overview_count(name))),('template_mask_ignored_verified',False),('nearest_overviews_verified',False)):
                bad=copy.deepcopy(good);bad['targets'][name][key]=value
                with self.subTest(name=name,key=key),self.assertRaises(m.SuiteError):m.check_physical(bad,good['sources'],{},'a'*64,[name])

    def test_raw_terminal_inventory_and_sizes_are_strict(self):
        self.run_case()
        self.assertEqual(len(list((self.root/'evidence').glob('entry-*.json'))),4)
        self.assertEqual(len(list((self.root/'evidence/idw-terminal-responses').glob('*.json'))),96)
        for fault in ('artifact','physical','meta'):
            values=[{'size_bytes':256}for _ in range(3)];values[('artifact','physical','meta').index(fault)]['size_bytes']=True
            with self.subTest(fault=fault),self.assertRaises(m.SuiteError):m.raster.strict_sizes(*values)
    def test_exact_approval_scan_and_successful_revoke_evidence_are_required(self):
        for fault, message in (('approval','original_binding_mismatch'), ('proof','Scan / initial Grant'), ('execution','Scan / initial Grant'), ('format','Scan / initial Grant'), ('revoke','revoke_or_visibility_failed')):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as directory:
                self.env['ADDP_ONLINE_ARTIFACT_DIR'] = directory
                client = Client()
                client.publication_fault = fault
                with self.assertRaisesRegex(Exception, message):
                    self.run_case(client)
        with tempfile.TemporaryDirectory() as directory:
            self.env['ADDP_ONLINE_ARTIFACT_DIR'] = directory
            client = Client()
            report = self.run_case(client)
            receipt = json.loads((Path(directory)/'raster-interpolate-idw-publication.json').read_bytes())
            self.assertEqual((len(receipt['approvals']), len(receipt['productions']), len(receipt['pending'])), (48, 16, 0))
            self.assertEqual(len([r for r in receipt['revocations'] if r['stage'] == 'read_denied']), len(m.fixture.SOURCES) + 16)
            self.assertTrue(all(r['revocation'] for r in client.grants.values()))
            self.assertEqual(report['grant_cleanup'], 'passed')

    def test_protected_cog_requires_matching_approval_target_and_artifact(self):
        name = 'base.cog.tif'
        target = 'addp://engine/3/path/outputs/' + name + '?type=file'
        resource = {'locator': target, 'type': 'file', 'write_mode': 'create'}
        produced = {**resource, 'path': ['outputs', name], 'engine_id': 3, 'task_id': 'save'}
        record = {'outputs': {'save': {'resource': resource}}, 'metadata': {
            'lineage_facts': {}, 'result': {'produced_targets': [produced], 'final_result': artifact(name)}}}
        _, declared = m.validate_publication(record, 3, name, target)
        self.assertEqual(declared, artifact(name))
        for field in ('task_id', 'engine_id', 'path', 'locator', 'write_mode', 'type'):
            wrong = copy.deepcopy(record)
            wrong['metadata']['result']['produced_targets'][0][field] = None
            with self.subTest(field=field), self.assertRaises(m.SuiteError):
                m.validate_publication(wrong, 3, name, target)
        for field in ('profile', 'format', 'source_crs', 'band_count'):
            wrong = copy.deepcopy(record)
            wrong['metadata']['result']['final_result'][field] = None
            with self.subTest(field=field), self.assertRaises(m.SuiteError):
                m.validate_publication(wrong, 3, name, target)
        for facts in ('artifact', 'physical', 'item'):
            sizes = {key: {'size_bytes': 256} for key in ('artifact', 'physical', 'item')}
            sizes[facts]['size_bytes'] = 255
            with self.subTest(facts=facts), self.assertRaises(m.SuiteError):
                m.raster.strict_sizes(**sizes)
