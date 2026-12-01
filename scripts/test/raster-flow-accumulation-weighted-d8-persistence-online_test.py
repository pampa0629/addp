import copy
import hashlib
import importlib
from pathlib import Path
import tempfile
import time
from unittest.mock import patch
from types import SimpleNamespace
import unittest

m=importlib.import_module('scripts.test.raster-flow-accumulation-weighted-d8-persistence-online')
source_preparation=importlib.import_module('scripts.test.raster-stream-shreve-d8-persistence-online_test').source_preparation
ENV={'ADDP_ONLINE_TEST_TENANT_ID':'2','ADDP_ONLINE_FLOW_ACCUMULATION_WEIGHTED_D8_NFS_ENGINE_ID':'3','ADDP_ONLINE_TEST_RUN_ID':'flow-accumulation-weighted-d8-123-1'}


def physical(repository,env,names,*,timeout=150):
    sources = {name: {'size_bytes': 1024, 'sha256': hashlib.sha256(name.encode()).hexdigest()} for name in m.fixture.SOURCES}
    targets = {name: {'size_bytes': 2048, 'sha256': hashlib.sha256(name.encode()).hexdigest(), 'cog_valid': True,
                      'has_overviews': True, 'full_pixel_and_mask_verification': True, 'weighted_sum_verified': True,
                      'self_exclusion_verified': True, 'mass_balance_verified': True, 'valid_zero_verified': True,
                      'weight_unit_verified': True, 'all_ones_equivalent_verified': True} for name in names}
    return {'runtime_workspaces_removed': True, 'sources': sources, 'targets': targets,
            'archived_sources': {name: {'path': m.fixture.SOURCE_ARCHIVE+'/'+name, **fact} for name, fact in sources.items()},
            'archived_cogs': {name: {'path': m.fixture.COG_ARCHIVE+'/'+name, 'size_bytes': fact['size_bytes'],
                                     'sha256': fact['sha256']} for name, fact in targets.items()}}


def diagnostic(repository,env,identifier,problem,language,timeout):
    return {'execution_id':identifier,'task':'weighted','cause':'invalid_'+problem,'source':'develop_runtime_log','language':language}


def target_item(name,identifier):
    expected=m.fixture.artifact_expectation(name)
    return {'id':identifier,'item_type':'file','full_name':'outputs/'+name,'fingerprint':name,'size_bytes':2048,'scanned_at':'2026-10-19T00:00:00Z',
        'attributes':{'item':{'format':'tiff'},'type_info':{'media':{'width':m.fixture.WIDTH,'height':m.fixture.HEIGHT}},
            'format_info':{'tiff':{'is_cloud_optimized': True, 'cog_check_level': 'heuristic', 'profile':'cog','is_tiled':True,'has_overviews':True}},
            'capabilities':{'spatial':{'srid':expected['extent_srid'],'extent':expected['extent']}}}}


class Client:
    actor=33
    corrupt_size=False
    failure_publishes=False
    failure_scans=False
    def __init__(self):
        self.sources={name:{'id':i+10,'item_type':'file','full_name':name,'size_bytes':1024,'fingerprint':name} for i,name in enumerate(m.fixture.SOURCES)}
        self.targets={};self.executions={};self.scans=[];self.preparation_scans=[];self.revoked=[];self.calls=[];self.headers=[]
    def request(self,method,path,expected,body=None,headers=None):
        self.calls.append((method,path,body));self.headers.append((method,path,headers))
        if path.endswith('/auth/context'):
            data={'principal':{'id':'33','type':'user'},'context':{'type':'tenant','tenant_id':'2'},
                'token':{'type':'first_party_access_token'},'authorization':{'role_assignments':[{'role_key':'raster-consumer','permissions':sorted(m.raster.EDITOR_PERMISSIONS)}]}}
        elif path.endswith('/scan/run/manual'):
            raise AssertionError('ordinary User must never scan the source')
        elif '/meta/executions/' in path:
            scan=path.rsplit('/',1)[-1];data={'execution_id':scan,'parent_execution_id':'exec-'+scan.removeprefix('scan-'),
                'module':'meta','task_type':'scan','status':'success','tenant_id':2,'triggered_by':self.actor,'scan_context':{'engine_id':3}}

        elif path.endswith('/workflow-engines'):data=[{'id':7,'engine_type':'geopython_workflow','connection_status':'online'}]
        elif path=='/api/v1/develop/executions' and method=='POST':
            tasks=body['content']['workflow_definition']['tasks'];name=tasks[-1]['params']['target_name'];identifier='exec-'+name
            if tasks[-1]['params'].get('write_mode')!='create' or 'mode' in tasks[-1]['params']:
                raise AssertionError('raster_save requires the formal write_mode parameter')
            if name.startswith('failed-'):
                self.executions[identifier]={'status':'failed','outputs':{'save':{}} if self.failure_publishes else {},'metadata':{'result':{}},'error_details':{'category':'execution_failed'}}
                if self.failure_scans:self.scans.append('invalid-scan')
            else:
                target='addp://engine/3/path/outputs/'+name+'?type=file';scan='scan-'+name;self.scans.append(scan)
                facts={'schema_version':'addp.lineage-facts/v1','inputs':[{'locator':t['params']['locator']} for t in tasks if 'locator' in t['params']],
                    'outputs':[{'locator':target,'write_mode':'create'}]}
                expectation=m.fixture.artifact_expectation(name)
                artifact={k:v for k,v in expectation.items() if k in {'width','height','band_count','source_crs','extent_srid','transform'}}
                artifact.update(artifact_type='raster',format='tiff',profile='cog',size_bytes=2048,
                    bands=[{'dtype':'Float64','nodata_is_nan':True,'nodata':None}])
                self.executions[identifier]={'status':'success','outputs':{'save':{'resource':{'locator':target,'type':'file','write_mode':'create'}}},
                    'metadata':{'lineage_facts':facts,'result':{'final_result':artifact,'meta_scan_runs':[{'status':'submitted','target_locator':target,'execution_id':scan}]}}}
                identifier_item=100+len(self.targets);self.targets[identifier_item]=target_item(name,identifier_item)
                if self.corrupt_size:self.targets[identifier_item]['size_bytes']=2049
            self.executions[identifier].update(execution_id=identifier,triggered_by=self.actor,module='develop',
                task_type='workflow',execution_config={'engine_id':7,'content':body['content'],
                'display_language':(headers or {}).get('Accept-Language','zh-cn')})
            data={'execution_id':identifier}
        elif '/develop/executions/' in path:data=self.executions[path.rsplit('/',1)[-1]]
        elif '/monitor/executions/' in path:data={'module':'develop',**self.executions[path.rsplit('/',1)[-1]]}
        elif path.endswith('/engines/3/items'):data=[*self.sources.values(),*self.targets.values()]
        elif '/meta/items/' in path:
            identifier=int(path.rsplit('/',1)[-1]);data=next((s for s in self.sources.values() if s['id']==identifier),self.targets.get(identifier))
        elif '/meta/lineage/graph?' in path:
            identifier=int(path.split('item_id=')[1].split('&')[0]);edges=[]
            for target_id,target in self.targets.items():
                name=target['full_name'].split('/')[-1]
                for source in self.sources.values():
                    inputs=[fact['locator'] for fact in self.executions['exec-'+name]['metadata']['lineage_facts']['inputs']]
                    if not any('/path/'+source['full_name']+'?' in locator for locator in inputs):continue
                    if identifier not in (source['id'],target_id):continue
                    edges.append({'source':{'item_id':source['id']},'target':{'item_id':target_id},'status':'active','relation_kind':'derive',
                                  'evidence':{'execution_id':'exec-'+name}})
            data={'edges':edges,'truncated':False}
        elif '/meta/scan/runs?' in path:data={'total':len(self.scans),'items':[{'execution_id':s} for s in self.scans]}
        else:raise AssertionError((method,path,body))
        return SimpleNamespace(payload=copy.deepcopy(data))


def run_prepared(client,physical_runner=physical,diagnostic_runner=diagnostic):
    initializer,metadata=source_preparation(m,client)
    with tempfile.TemporaryDirectory() as directory, patch.object(m.support,'GatewayClient',return_value=initializer), \
         patch.object(m,'PreparedMetadata',return_value=metadata):
        env=dict(ENV, ADDP_ONLINE_TEST_TIMEOUT_SECONDS='600', ADDP_ONLINE_ARTIFACT_DIR=directory,
                 ADDP_ONLINE_FLOW_ACCUMULATION_WEIGHTED_D8_DEADLINE=str(time.monotonic()+599),
                 GATEWAY_URL='http://fixture.invalid', ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN='preparation-only')
        return m.run_scenario(Path('.'),env,client,physical_runner,diagnostic_runner)


class WeightedAccumulationD8PersistenceTest(unittest.TestCase):
    def test_six_exact_dags_two_roles_and_weight_reclassification_use_canonical_save(self):
        sources={n:n for n in m.fixture.SOURCES};canonical=m.raster.workflow('source',3,'b1','create')['tasks'][-1]['params']
        for name in m.fixture.TARGETS:
            tasks=m.definition(sources,'parent',name)['tasks'];weighted=tasks[-2]
            self.assertEqual(set(tasks[-1]['params']),set(canonical)|{'overview_resampling'})
            self.assertEqual(tasks[-1]['params']['overview_resampling'],'nearest');self.assertEqual(tasks[-1]['params']['write_mode'],'create')
            self.assertEqual(weighted['operator'],'raster_flow_accumulation_weighted_d8')
            self.assertEqual(set(weighted['params']),{'input_raster','weights_raster','band','weights_band'})
            direction,weights,band,weights_band,stage=m.fixture.CASES[name]
            self.assertEqual(tasks[0]['params']['locator'],direction);self.assertEqual(tasks[1]['params']['locator'],weights)
            self.assertEqual(weighted['params']['band'],1 if stage in ('direction','fill') else band)
            self.assertEqual(weighted['params']['weights_band'],1 if stage=='reclass' else weights_band)
            self.assertEqual([t['params']['locator'] for t in tasks if t['operator']=='raster_load'],m.case_inputs(name))
            self.assertEqual(weighted['params']['weights_raster'],{'$ref':'classes' if stage=='reclass' else 'weights'})
            if stage=='reclass':
                task=next(t for t in tasks if t['id']=='classes')
                self.assertEqual(task['operator'],'raster_reclassify');self.assertEqual(task['params']['band'],2)
                self.assertEqual(task['params']['rules'],[{'min':None,'max':.5,'class':0},{'min':.5,'max':None,'class':2}])
        for problem in m.FAILURES:
            weighted=m.definition(sources,'parent','weighted.cog.tif',invalid=problem)['tasks'][-2]
            self.assertEqual(weighted['params']['band'],99 if problem=='band' else 2)
            self.assertEqual(weighted['params']['weights_band'],99 if problem=='weights_band' else 2)
        for name in ('../outside.tif','unknown.tif'):
            with self.assertRaises(m.SuiteError):m.definition(sources,'parent',name)

    def test_complete_scene_preserves_twelve_permissions_six_exact_scans_and_current_source_lineage(self):
        client=Client();report=run_prepared(client,physical)
        self.assertEqual(report['result'],'passed');self.assertEqual([len(c['lineage']) for c in report['cases']],[2]*6)
        self.assertEqual(len(client.scans),6);self.assertEqual(len(report['failed_parameters']),16)
        self.assertEqual(set(report['physical']['archived_cogs']), set(m.fixture.TARGETS))
        self.assertEqual(set(report['physical']['archived_sources']), set(m.fixture.SOURCES))
        self.assertFalse({item['id'] for item in client.sources.values()} & set(client.targets))
        self.assertEqual(len(report['identity']['permissions_verified']),12)
        self.assertFalse([c for c in client.calls if c[0]=='POST' and c[1].endswith('/scan/run/manual')])
        self.assertEqual(client.preparation_scans,['source-scan'])
        self.assertEqual(set(client.revoked),set(m.fixture.SOURCES)|{'outputs/'+n for n in m.fixture.TARGETS})
        self.assertEqual(len(client.revoked),len(m.fixture.SOURCES)+len(m.fixture.TARGETS))

    def test_archive_receipts_must_identify_the_exact_verified_bytes(self):
        names = ['weighted.cog.tif']
        for field, substitute in (('path', 'different.cog.tif'), ('size_bytes', 2049), ('sha256', 'a'*64)):
            report = physical(None, {}, names)
            report['archived_cogs'][names[0]][field] = substitute
            with self.subTest(field=field), self.assertRaises(m.SuiteError):
                m.check_physical(report, {}, names)
        report = physical(None, {}, names)
        del report['archived_sources'][m.fixture.SOURCES[0]]
        with self.assertRaises(m.SuiteError):
            m.check_physical(report, {}, names)

    def test_strict_sizes_safe_scan_identity_and_failure_publication_are_fail_closed(self):
        for attr,value in [('corrupt_size',True),('actor',True),('actor','33'),('actor',34),('failure_publishes',True),('failure_scans',True)]:
            client=Client();setattr(client,attr,value)
            with self.subTest(attr=attr,value=value),self.assertRaises(m.SuiteError):run_prepared(client,physical)

    def test_physical_prior_file_change_missing_workspace_and_incomplete_content_are_rejected(self):
        for kind in ['prior','workspace','full_pixel_and_mask_verification','cog_valid','has_overviews','weighted_sum_verified','self_exclusion_verified','mass_balance_verified','valid_zero_verified','weight_unit_verified','all_ones_equivalent_verified']:
            def verify(repository,env,names,*,timeout=150):
                result=physical(repository,env,names,timeout=timeout)
                if kind=='workspace':result.pop('runtime_workspaces_removed')
                elif kind=='prior':
                    if len(names)>1:result['targets'][names[0]]['sha256']='changed'
                elif kind=='all_ones_equivalent_verified':
                    if 'ones.cog.tif' in result['targets']:result['targets']['ones.cog.tif'][kind]=False
                else:result['targets'][names[0]][kind]=False
                return result
            with self.subTest(kind=kind),self.assertRaises(m.SuiteError):run_prepared(Client(),verify)

    def test_artifact_physical_and_meta_sizes_remain_strict_positive_equal_integers(self):
        for position in range(3):
            for size in (True,0,-1,'2048',2049):
                entries=[{'size_bytes':2048} for _ in range(3)];entries[position]['size_bytes']=size
                with self.subTest(position=position,size=size),self.assertRaises(m.SuiteError):m.raster.strict_sizes(*entries,'clean.tif')

    def test_original_object_output_contract_remains_strict(self):
        client=Client();run_prepared(client,physical)
        execution=client.executions['exec-weighted.cog.tif']
        target=execution['outputs']['save']['resource']['locator']
        sources=[i['locator'] for i in execution['metadata']['lineage_facts']['inputs']]
        with self.assertRaisesRegex(m.SuiteError,'wrong locator/type'):
            m.raster.validate_success(execution,sources,target,'create',m.fixture.artifact_expectation('weighted.cog.tif'))

    def test_diagnostic_reuses_sanitizer_with_suite_specific_filename(self):
        self.assertTrue(issubclass(m.DiagnosticClient,m.rasterize.DiagnosticClient))
        self.assertEqual(m.DiagnosticClient.diagnostic_name,'flow-accumulation-weighted-d8-submission-error.json')

    def test_exact_scan_parent_engine_tenant_and_principal_are_required(self):
        for field,value in [('execution_id','foreign'),('parent_execution_id','foreign'),('tenant_id',True),('tenant_id',3),
                            ('triggered_by',34),('engine_id',True),('engine_id',4),('module','develop'),('task_type','other')]:
            class Changed(Client):
                def request(self,method,path,expected,body=None,headers=None):
                    response=super().request(method,path,expected,body,headers)
                    if '/meta/executions/' in path and not path.endswith('/source-scan'):
                        if field=='engine_id':response.payload['scan_context']['engine_id']=value
                        else:response.payload[field]=value
                    return response
            with self.subTest(field=field,value=value),self.assertRaises(m.SuiteError):run_prepared(Changed(),physical)

    def test_failed_execution_cannot_add_active_derived_lineage(self):
        class Changed(Client):
            def request(self,method,path,expected,body=None,headers=None):
                response=super().request(method,path,expected,body,headers)
                if '/meta/lineage/graph?' in path and any(e['status']=='failed' for e in self.executions.values()):
                    response.payload['edges'].append({'status':'active','relation_kind':'derive','evidence':{'execution_id':'failed'}})
                return response
        with self.assertRaises(m.SuiteError):run_prepared(Changed(),physical)

    def test_exact_failure_diagnostic_rejects_wrong_execution_task_cause_and_owner(self):
        import json,tempfile
        from unittest.mock import patch
        with tempfile.TemporaryDirectory() as directory:
            root=Path(directory);path=root/'logs/runtime/develop/backend/test.jsonl';path.parent.mkdir(parents=True)
            for language in ('zh-cn','en'):
                message='[DevExecutor] 工作流引擎调用失败: execution_id=exec-123 err=任务 weighted 执行失败: '+m.MESSAGES['band'][language=='en']
                original={'module_name':'develop','role':'backend','message':message};path.write_text(json.dumps(original)+'\n')
                self.assertEqual(m.invalid_diagnostic(root,{},'exec-123','band',language,1)['task'],'weighted')
                for field,value in [('module_name','meta'),('role','worker'),('message',message.replace('exec-123','exec-1234')),
                                    ('message',message.replace('任务 weighted','任务 save')),('message',message.replace(m.MESSAGES['band'][language=='en'],m.MESSAGES['alignment'][language=='en']))]:
                    event={**original,field:value};path.write_text(json.dumps(event)+'\n')
                    with self.subTest(field=field,value=value),patch.object(m.time,'sleep'),self.assertRaises(m.SuiteError):
                        m.invalid_diagnostic(root,{},'exec-123','band',language,.002)

    def test_all_sixteen_failures_use_real_submission_language_headers_and_unique_targets(self):
        client=Client();report=run_prepared(client,physical)
        self.assertEqual({(f['problem'],f['language']) for f in report['failed_parameters']},{(p,l) for p in m.FAILURES for l in ('zh-cn','en')})
        submitted=[h['Accept-Language'] for method,path,h in client.headers if method=='POST' and path=='/api/v1/develop/executions' and h]
        self.assertEqual(submitted[:6],['zh-cn','en']*3)
        self.assertEqual(submitted[6:],['zh-cn','en']*8)
        self.assertEqual(len(client.executions),22)


    def test_safe_failure_category_is_required(self):
        class Wrong(Client):
            def request(self,method,path,expected,body=None,headers=None):
                response=super().request(method,path,expected,body,headers)
                if '/develop/executions/exec-failed-' in path:response.payload['error_details']={'category':'permission_denied'}
                return response
        with self.assertRaises(m.SuiteError):run_prepared(Wrong(),physical)

    def test_registered_but_unused_sources_cannot_enter_current_execution_inputs(self):
        class Wrong(Client):
            def request(self,method,path,expected,body=None,headers=None):
                response=super().request(method,path,expected,body,headers)
                if '/develop/executions/exec-weighted.cog.tif' in path:
                    response.payload['metadata']['lineage_facts']['inputs'].append({'locator':'addp://engine/3/path/code.tif?type=file&item_id=11'})
                return response
        with self.assertRaises(m.SuiteError):run_prepared(Wrong(),physical)

    def test_failed_monitor_cannot_hide_failure_or_publish_lineage(self):
        class Wrong(Client):
            def request(self,method,path,expected,body=None,headers=None):
                response=super().request(method,path,expected,body,headers)
                if '/monitor/executions/' in path and 'failed-' in path:response.payload['status']='success'
                return response
        with self.assertRaises(m.SuiteError):run_prepared(Wrong(),physical)

    def test_opposite_query_cannot_rewrite_the_failure(self):
        class Wrong(Client):
            def request(self,method,path,expected,body=None,headers=None):
                response=super().request(method,path,expected,body,headers)
                if '/develop/executions/' in path and 'failed-' in path and headers:
                    response.payload['error_msg']='query changed old error'
                return response
        with self.assertRaises(m.SuiteError):run_prepared(Wrong(),physical)


    def test_both_actual_registered_inputs_are_required_and_cannot_be_collapsed(self):
        for mutation in ('missing_weights','duplicate_direction','foreign_weights'):
            class Wrong(Client):
                def request(self,method,path,expected,body=None,headers=None):
                    response=super().request(method,path,expected,body,headers)
                    if '/develop/executions/exec-weighted.cog.tif' in path:
                        inputs=response.payload['metadata']['lineage_facts']['inputs']
                        if mutation=='missing_weights':inputs.pop()
                        elif mutation=='duplicate_direction':inputs[1]=inputs[0]
                        else:inputs[1]={'locator':'addp://engine/3/path/code.tif?type=file&item_id=19'}
                    return response
            with self.subTest(mutation=mutation),self.assertRaises(m.SuiteError):run_prepared(Wrong(),physical)
