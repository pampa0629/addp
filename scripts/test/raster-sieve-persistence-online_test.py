import copy,hashlib,importlib,json,tempfile,unittest
from pathlib import Path
from unittest.mock import patch
import time
from types import SimpleNamespace
m=importlib.import_module('scripts.test.raster-sieve-persistence-online')
ENV={'ONLINE_SUITE':'raster-sieve-persistence','ADDP_ONLINE_TEST_TENANT_ID':'2','ADDP_ONLINE_SIEVE_NFS_ENGINE_ID':'3','ADDP_ONLINE_TEST_RUN_ID':'sieve-123-1','ADDP_ONLINE_TEST_TIMEOUT_SECONDS':'600','ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN':'prepare-only', 'GATEWAY_URL':'http://fixture.invalid'}

def physical(repository,env,names):
    targets={};archive={}
    for name in names:
        empty=name=='invalid.cog.tif'
        targets[name]={'size_bytes':2048,'sha256':hashlib.sha256(name.encode()).hexdigest(),'has_overviews':True,'overview_count':3,'valid_pixels':0 if empty else m.fixture.WIDTH*m.fixture.HEIGHT-20,'zero_pixels':0 if empty else 3,'negative_pixels':0 if empty else 5,
            **{k:True for k in('full_pixel_and_mask_verification','cog_valid','independent_bfs_oracle_verified','original_coverage_verified','frozen_components_verified','classification_encoding_verified','nearest_overviews_verified','explicit_connectivity_verified','legal_zero_verified')}}
        archive[name]={'path':'sieve-cogs/'+name,'size_bytes':2048,'sha256':targets[name]['sha256']}
    return {'runtime_workspaces_removed':True,'targets':targets,'archived_cogs':archive,
        'oracle_cache':{'scope_sha256':'a'*64,'read_only_expected':True,'expected_arrays_loaded':len(names),'full_target_checks':len(names)},
        'verification_timing_ms':{k:0 for k in('source_hash_ms','cache_load_ms','target_hash_ms','pixels_mask_metadata_ms','cog_layout_ms','overviews_ms')},
        'host_timing_ms':{k:0 for k in('worker_transport_ms','source_receipt_ms','archive_ms')},'worker_total_ms':1}


def oracle(repository,env,action,names=()):
    if action=='prepare-oracle':return {'scope_sha256':'a'*64,'anchor_sha256':'b'*64,'expected_array_count':6,'cache_bytes':6*(m.fixture.WIDTH*m.fixture.HEIGHT*8+128),'timing_ms':{'expected_build_ms':1,'cache_write_ms':1}}
    if action=='cleanup-oracle':return {'oracle_cache_removed':True}
    raise AssertionError(action)


def diagnostic(repository,env,identifier,problem,language,timeout):
    return {'execution_id':identifier,'task':'sieve','cause':'invalid_'+problem,'source':'develop_runtime_log','language':language,'exact_cause':m.MESSAGES[problem][language=='en']}

def target_item(name,identifier):
    expected=m.fixture.artifact_expectation(name)
    return {'id':identifier,'item_type':'file','full_name':'outputs/'+name,'fingerprint':name,'size_bytes':2048,'scanned_at':'2026-10-19T00:00:00Z',
        'attributes':{'item':{'format':'tiff'},'type_info':{'media':{'width':expected['width'],'height':expected['height']}},
            'format_info':{'tiff':{'profile':'cog','is_cloud_optimized':True,'cog_check_level':'heuristic','is_tiled':True,'has_overviews':name not in ('small.cog.tif','stationary.cog.tif')}},
            **({'capabilities': {'spatial': {'srid': expected['extent_srid'], 'extent': expected['extent']}}} if expected['extent_srid'] else {})}}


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
            raise AssertionError('ordinary consumer cannot perform the source scan')
        elif '/meta/executions/' in path:
            scan=path.rsplit('/',1)[-1];data={'execution_id':scan,'parent_execution_id':'exec-'+scan.removeprefix('scan-'),
                'module':'meta','task_type':'scan','status':'success','tenant_id':2,'triggered_by':self.actor,'scan_context':{'engine_id':3}}

        elif path.endswith('/workflow-engines'):data=[{'id':7,'engine_type':'geopython_workflow','connection_status':'online'}]
        elif path=='/api/v1/develop/executions' and method=='POST':
            tasks=body['content']['workflow_definition']['tasks'];name=tasks[-1]['params']['target_name'];identifier='exec-'+name
            language = (headers or {}).get('Accept-Language')
            if name.startswith('failed-'):
                problem = name.removeprefix('failed-').removesuffix(f'-{language}.cog.tif')
                parameter = m.ENTRY_PARAMETERS.get(problem)
                if parameter:
                    assert expected == (400,)
                    path = f'workflow_definition.tasks[1].params.{parameter}'
                    message, prefix = ('工作流参数无效，请检查节点参数','参数类型与算子声明不符：') if language=='zh-cn' else (
                        'Invalid workflow parameters. Review the node parameters','Parameter type differs from the operator declaration: ')
                    payload = {'error':message,'error_code':'invalid_workflow_parameters',
                               'errors':[{'code':'parameter_type_invalid','path':path,'message':prefix+path}]}
                    return SimpleNamespace(payload=payload,raw=json.dumps(payload).encode(),status=400)
            if tasks[-1]['params'].get('write_mode')!='create' or 'mode' in tasks[-1]['params']:
                raise AssertionError('raster_save requires the formal write_mode parameter')
            if name.startswith('failed-'):
                self.executions[identifier]={'status':'failed','outputs':{'save':{}} if self.failure_publishes else {},'metadata':{'result':{}},'error_details':{'category':'execution_failed'}}
                if self.failure_scans:self.scans.append('invalid-scan')
            else:
                target='addp://engine/3/path/outputs/'+name+'?type=file';scan='scan-'+name;self.scans.append(scan)
                bindings={'input.'+t['id']:t['params']['locator']for t in tasks if t['operator']=='raster_load'}
                facts=m.expected_lineage(bindings,target)
                expectation=m.fixture.artifact_expectation(name)
                artifact={k:v for k,v in expectation.items() if k in {'width','height','band_count','source_crs','extent_srid','transform'}}
                artifact.update(artifact_type='raster',format='tiff',profile='cog',size_bytes=2048,
                    bands=[{'dtype':'Float64','nodata_is_nan':True,'nodata':None}])
                self.executions[identifier]={'status':'success','outputs':{'save':{'resource':{'locator':target,'type':'file','write_mode':'create'}}},
                    'metadata':{'lineage_facts':facts,'result':{'final_result':artifact,'meta_scan_runs':[{'status':'submitted','target_locator':target,'execution_id':scan}]}}}
                identifier_item=100+len(self.targets);self.targets[identifier_item]=target_item(name,identifier_item)
                if self.corrupt_size:self.targets[identifier_item]['size_bytes']=2049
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
            data={'edges':edges}
        elif '/meta/scan/runs?' in path:data={'total':len(self.scans),'items':[{'execution_id':s} for s in self.scans]}
        else:raise AssertionError((method,path,body))
        result=copy.deepcopy(data)
        if method=='GET' and ('/develop/executions/' in path or '/monitor/executions/' in path):
            facts=result.get('metadata',{}).get('lineage_facts')
            if isinstance(facts,dict):facts['operations']=None
        return SimpleNamespace(payload=result)


def run_prepared(env, client, worker, reader, oracle_runner=oracle):
    initializer,metadata=importlib.import_module('scripts.test.raster-stream-shreve-d8-persistence-online_test').source_preparation(m,client)
    cleanup = metadata.cleanup
    def withdrawn():
        cleanup()
        items = [*client.sources.values(),*client.targets.values()]
        metadata.items = {item['id']:item for item in items}
        metadata.report = {
            'pending':[], 'issued':[{'request_id':item['full_name'],'item_fingerprint':item['fingerprint']} for item in items],
            'revocations':dict.fromkeys(client.revoked),
        }
    metadata.cleanup = withdrawn
    def inventory(env,tenant,known):
        if tenant != 2 or sorted(client.executions)!=sorted(known): raise m.SuiteError('unexpected execution inventory')
    def checked_worker(repo,env,names):
        assert 'ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN' not in env
        return worker(repo,env,names)
    with patch.object(m.support,'GatewayClient',return_value=initializer),patch.object(m,'PreparedMetadata',return_value=metadata):
        return m.run_scenario(Path('.'),dict(env,ADDP_ONLINE_SIEVE_DEADLINE=str(time.monotonic()+599)),client,
                              checked_worker,diagnostic,reader,oracle_runner,inventory_reader=inventory)


class SievePersistenceTest(unittest.TestCase):
    def run_scene(self,client=None,physical_runner=physical):
        with tempfile.TemporaryDirectory() as root:
            client=client or Client();env={**ENV,'ADDP_ONLINE_ARTIFACT_DIR':root}
            return run_prepared(env,client,physical_runner,
                                 lambda e,i,t,p,w: copy.deepcopy(client.executions[i]['metadata']['lineage_facts']),oracle)

    def test_identity_scan_sizes_and_failure_publication_remain_fail_closed(self):
        for attr,value in [('corrupt_size',True),('actor',True),('actor','33'),('actor',34),('failure_publishes',True),('failure_scans',True)]:
            client=Client();setattr(client,attr,value)
            with self.subTest(attr=attr,value=value),self.assertRaises(m.SuiteError):self.run_scene(client)

    def test_strict_positive_equal_sizes_have_no_boolean_or_string_coercion(self):
        for position in range(3):
            for size in (True,0,-1,'2048',2048.0,2049):
                entries=[{'size_bytes':2048} for _ in range(3)];entries[position]['size_bytes']=size
                with self.subTest(position=position,size=size),self.assertRaises(m.SuiteError):m.raster.strict_sizes(*entries,'four.cog.tif')

    def test_previous_cogs_and_source_metadata_cannot_change(self):
        def corrupt(repo,env,names):
            native=physical(repo,env,names)
            if len(names)>1:native['targets'][names[0]]['sha256']='changed'
            return native
        with self.assertRaises(m.SuiteError):self.run_scene(physical_runner=corrupt)
        class Bad(Client):
            def request(self,method,path,expected,body=None,headers=None):
                result=super().request(method,path,expected,body,headers)
                if any(e['status']=='failed' for e in self.executions.values()) and '/meta/items/' in path:
                    result.payload['size_bytes']+=1
                return result
        with self.assertRaises(m.SuiteError):self.run_scene(Bad())

    def test_sieve_rejection_freezes_public_and_internal_difference_before_failure(self):
        client=Client()
        def reader(env,identifier,tenant,principal,workflow):
            facts=copy.deepcopy(client.executions[identifier]['metadata']['lineage_facts']);facts['operations']=None;return facts
        with tempfile.TemporaryDirectory() as root:
            env={**ENV,'ADDP_ONLINE_ARTIFACT_DIR':root}
            with self.assertRaises(m.SuiteError):run_prepared(env,client,physical,reader,oracle)
            path=Path(root)/'sieve-lineage/four.cog.tif.json';value=json.loads(path.read_text())
            self.assertEqual(value['actual_internal']['operations'],{'invalid_type':'NoneType'})
            self.assertEqual(value['actual_public']['operations'],{'invalid_type':'NoneType'})
            self.assertTrue(value['expected_internal']['operations']);self.assertEqual(len(client.executions),1)

    def test_failed_execution_cannot_add_active_derive_or_rewrite_language(self):
        for fault in ('lineage','language'):
            class Bad(Client):
                def request(self,method,path,expected,body=None,headers=None):
                    result=super().request(method,path,expected,body,headers)
                    if any(e['status']=='failed' for e in self.executions.values()):
                        if fault=='lineage' and '/meta/lineage/graph?' in path:result.payload['edges'].append({'status':'active','relation_kind':'derive','evidence':{'execution_id':'failed'}})
                        if fault=='language' and '/develop/executions/exec-failed-' in path and headers and headers.get('Accept-Language')=='en':result.payload['error_msg']='rewritten'
                    return result
            with self.subTest(fault=fault),self.assertRaises(m.SuiteError):self.run_scene(Bad())

    def test_each_failure_requires_owned_sieve_node_and_exact_submitted_cause(self):
        with tempfile.TemporaryDirectory() as directory:
            root=Path(directory);logs=root/'develop'/'backend';logs.mkdir(parents=True);path=logs/'current.jsonl'
            for problem in m.FAILURES:
                for language in ('zh-cn','en'):
                    cause=m.MESSAGES[problem][language=='en'];event={'module_name':'develop','role':'backend','message':'[DevExecutor] 工作流引擎调用失败: execution_id=owned err=任务 sieve 执行失败: '+cause};path.write_text(json.dumps(event)+'\n')
                    result=m.invalid_diagnostic(Path('.'),{'ADDP_RUNTIME_LOG_ROOT':directory},'owned',problem,language,.1);self.assertEqual(result['exact_cause'],cause)
            event['message']=event['message'].replace('任务 sieve','任务 save');path.write_text(json.dumps(event)+'\n')
            with self.assertRaises(m.SuiteError):m.invalid_diagnostic(Path('.'),{'ADDP_RUNTIME_LOG_ROOT':directory},'owned',problem,language,.01)

    def test_exact_scan_parent_engine_tenant_user_and_module_are_checked(self):
        for field,value in [('execution_id','foreign'),('parent_execution_id','foreign'),('tenant_id',True),('tenant_id',3),('triggered_by',34),('engine_id',True),('engine_id',4),('module','develop'),('task_type','other')]:
            class Bad(Client):
                def request(self,method,path,expected,body=None,headers=None):
                    result=super().request(method,path,expected,body,headers)
                    if '/meta/executions/' in path and not path.endswith('/source-scan'):
                        if field=='engine_id':result.payload['scan_context']['engine_id']=value
                        else:result.payload[field]=value
                    return result
            with self.subTest(field=field,value=value),self.assertRaises(m.SuiteError):self.run_scene(Bad())

    def test_oracle_failures_cleanup_and_preserve_first_failure(self):
        for fault in ('prepare','business','cleanup','both'):
            calls=[];client=Client()
            def run_oracle(repo,env,action):
                calls.append(action)
                if action=='prepare-oracle'and fault in ('prepare','both'):raise m.SuiteError('first preparation failure')
                if action=='cleanup-oracle'and fault in ('cleanup','both'):raise m.SuiteError('cleanup failure')
                return oracle(repo,env,action)
            def run_physical(*args):
                if fault=='business':raise m.SuiteError('first business failure')
                return physical(*args)
            with tempfile.TemporaryDirectory()as directory:
                with self.assertRaises(m.SuiteError)as caught:run_prepared({**ENV,'ADDP_ONLINE_ARTIFACT_DIR':directory},client,run_physical,lambda e,i,t,p,w:client.executions[i]['metadata']['lineage_facts'],run_oracle)
                self.assertEqual(calls,['prepare-oracle','cleanup-oracle'])
                if fault in ('prepare','both'):self.assertIn('first preparation failure',str(caught.exception));self.assertFalse(client.executions)
                if fault=='both':self.assertIn('cleanup also failed',str(caught.exception))
                if fault=='business':self.assertIn('first business failure',str(caught.exception))
                progress=json.loads((Path(directory)/'sieve-progress.json').read_text());self.assertEqual(progress['result'],'failed')

    def test_cache_and_timing_proofs_cannot_be_omitted_or_rebound(self):
        for field,value in [('scope_sha256','c'*64),('read_only_expected',False),('read_only_expected',1),('expected_arrays_loaded',True),('full_target_checks',0)]:
            native=physical(None,ENV,['four.cog.tif']);native['oracle_cache'][field]=value
            with self.subTest(field=field),self.assertRaises(m.SuiteError):m.check_physical(native,{},'a'*64)
        for key in ('verification_timing_ms','host_timing_ms','worker_total_ms'):
            native=physical(None,ENV,['four.cog.tif']);native.pop(key)
            with self.subTest(key=key),self.assertRaises(m.SuiteError):m.check_physical(native,{},'a'*64)


    def test_host_definition_needs_no_numpy_or_gdal(self):
        import subprocess,sys
        code="import importlib; m=importlib.import_module('scripts.test.raster-sieve-persistence-online'); m.definition({n:n for n in m.fixture.SOURCES},'parent','reclassified.cog.tif')"
        result=subprocess.run([sys.executable,'-S','-c',code],capture_output=True,text=True)
        self.assertEqual(result.returncode,0,result.stderr)

    def test_fixed_six_success_fourteen_faults_and_single_source_definition(self):
        self.assertEqual(len(m.fixture.TARGETS),6);self.assertEqual(len(m.FAILURES),14)
        sources={n:n for n in m.fixture.SOURCES}
        for name in m.fixture.TARGETS:
            tasks=m.definition(sources,'parent',name)['tasks'];source,minimum,connectivity,stage=m.fixture.CASES[name]
            self.assertEqual([t['params']['locator']for t in tasks if t['operator']=='raster_load'],[source])
            sieve=tasks[-2];self.assertEqual(sieve['operator'],'raster_sieve')
            self.assertEqual(sieve['params']['min_pixels'],minimum);self.assertEqual(sieve['params']['connectivity'],connectivity)
            self.assertEqual(sieve['params']['band'],2 if stage=='direct'else 1)
            self.assertEqual(set(m.source_bindings(sources,name)),{'input.source'})
        for fault in m.FAILURES:
            tasks=m.definition(sources,'parent','four.cog.tif',invalid=fault)['tasks']
            self.assertEqual(tasks[-2]['operator'],'raster_sieve')
    def test_complete_6_success_28_bilingual_failures_189_full_checks_and_archive(self):
        client=Client();calls=[]
        def observed(repo,env,names):calls.append(tuple(names));return physical(repo,env,names)
        report=self.run_scene(client,observed);targets=tuple(m.fixture.TARGETS)
        self.assertEqual(calls,[targets[:i]for i in range(1,7)]+[targets]*28)
        self.assertEqual(len(client.executions),26);self.assertEqual(len(client.scans),6)
        self.assertEqual(client.preparation_scans,['source-scan'])
        self.assertCountEqual(client.revoked,[*m.fixture.SOURCES,*('outputs/'+name for name in targets)])
        self.assertEqual(report['source_scan_identity']['triggered_by'],44)
        self.assertEqual(sum(f['rejection_stage']=='develop_entry' for f in report['failed_parameters']),8)
        self.assertEqual(sum(f['rejection_stage']=='analysis_node' for f in report['failed_parameters']),20)
        self.assertEqual(report['physical_verification_calls'],34);self.assertEqual(report['full_target_checks'],189)
        self.assertEqual(sum(map(len,calls)),189);self.assertEqual(len(report['archived_cogs']),6)
        self.assertEqual([len(c['lineage'])for c in report['cases']],[len(m.case_inputs(n))for n in targets])
        headers=[h for method,path,h in client.headers if method=='POST'and path=='/api/v1/develop/executions']
        self.assertEqual([h['Accept-Language']for h in headers[6:]],['zh-cn','en']*14)
        self.assertEqual(len(report['identity']['permissions_verified']),12)
        self.assertEqual(report['stage_progress']['schema_version'],'addp.raster-sieve-progress/v1')
        self.assertTrue(report['oracle_cache']['removed'])
        stages=report['stage_progress']['stages'];self.assertEqual(stages[0]['stage'],'identity');self.assertEqual(stages[1]['stage'],'oracle_prepare');self.assertEqual(stages[-1]['stage'],'oracle_cleanup')
        self.assertTrue(all('physical_profile_ms'in s for s in stages if s['stage']in('physical','negative')))

    def test_entry_rejection_cannot_create_execution_or_change_diagnostic(self):
        for mutation in ('execution','field','http500'):
            class Bad(Client):
                def request(self,method,path,expected,body=None,headers=None):
                    result=super().request(method,path,expected,body,headers)
                    if expected==(400,):
                        if mutation=='execution': self.executions['unexpected']={}
                        elif mutation=='http500': result.status=500
                        else: result.payload['errors'][0]['path']='wrong'
                    return result
            client=Bad()
            with self.subTest(mutation=mutation),self.assertRaises(m.SuiteError): self.run_scene(client)
            self.assertEqual(len(client.revoked),14)
    def test_completed_withdrawals_cover_exactly_the_eight_sources_and_six_outputs(self):
        observed={*m.fixture.SOURCES,*('outputs/'+name for name in m.fixture.TARGETS)}
        for fault in ('missing','unrelated','duplicate','pending','missing_withdrawal'):
            issued=[{'item_fingerprint':name,'request_id':name} for name in sorted(observed)]
            report={'issued':issued,'pending':[],'revocations':dict.fromkeys(observed)}
            if fault=='missing': issued.pop()
            elif fault=='unrelated': issued[0]['item_fingerprint']='another'
            elif fault=='duplicate': issued[1]=issued[0]
            elif fault=='pending': report['pending'].append(issued[0])
            else: report['revocations'].pop(issued[0]['request_id'])
            with self.subTest(fault=fault),self.assertRaises(m.SuiteError): m.verify_metadata_receipts(report,observed)

    def test_role_bound_lineage_rejects_swaps_missing_extra_duplicates_and_operations(self):
        bindings={'input.source':'source'};expected=m.expected_lineage(bindings,'target')
        for fault in('swap','missing','duplicate','extra','output','mode','operator','source-port'):
            value=copy.deepcopy(expected)
            if fault=='swap':value['inputs'][0]['locator']='foreign'
            elif fault=='missing':value['inputs'].pop()
            elif fault=='duplicate':value['inputs'].append(copy.deepcopy(value['inputs'][0]))
            elif fault=='extra':value['inputs'].append({'port':'input.unused','locator':'unused'})
            elif fault=='output':value['outputs'][0]['port']='output.other'
            elif fault=='mode':value['outputs'][0]['write_mode']='replace'
            elif fault=='operator':value['operations'][0]['operator']='raster_sieve'
            else:value['operations'][0]['input_ports']=['input.other']
            with self.subTest(fault=fault),self.assertRaises(m.SuiteError):m.validate_lineage(value,bindings,'target')
        for ports in ({'input.other':'area'},{'input.area':'area'},{}):
            with self.assertRaises(m.SuiteError):m.expected_lineage(ports,'target')

    def test_signed_counts_empty_results_flags_and_original_cog_receipts_are_mandatory(self):
        for key in('full_pixel_and_mask_verification','independent_bfs_oracle_verified','original_coverage_verified','frozen_components_verified','classification_encoding_verified','nearest_overviews_verified','explicit_connectivity_verified','legal_zero_verified'):
            native=physical(None,ENV,['four.cog.tif']);native['targets']['four.cog.tif'][key]=False
            with self.subTest(key=key),self.assertRaises(m.SuiteError):m.check_physical(native,{},'a'*64)
        for field,value in [('valid_pixels',True),('negative_pixels',-1),('zero_pixels',m.fixture.WIDTH*m.fixture.HEIGHT),('overview_count',2)]:
            native=physical(None,ENV,['four.cog.tif']);native['targets']['four.cog.tif'][field]=value
            with self.assertRaises(m.SuiteError):m.check_physical(native,{},'a'*64)
        for name in('invalid.cog.tif',):
            native=physical(None,ENV,[name]);native['targets'][name]['valid_pixels']=1
            with self.assertRaises(m.SuiteError):m.check_physical(native,{},'a'*64)
        for field,value in [('path','wrong'),('sha256','wrong'),('size_bytes',True)]:
            native=physical(None,ENV,['four.cog.tif']);native['archived_cogs']['four.cog.tif'][field]=value
            with self.assertRaises(m.SuiteError):m.check_physical(native,{},'a'*64)

    def test_unlocated_artifact_and_meta_reject_fabricated_location(self):
        client=Client();self.run_scene(client)
        original=client.executions['exec-no-donor.cog.tif'];expectation=m.fixture.artifact_expectation('no-donor.cog.tif');target='addp://engine/3/path/outputs/no-donor.cog.tif?type=file'
        for key,value in [('source_crs','EPSG:3857'),('extent_srid',3857),('transform',[0,1,0,0,0,-1]),('bands',[])]:
            changed=copy.deepcopy(original);changed['metadata']['result']['final_result'][key]=value
            with self.subTest(key=key),self.assertRaises(m.SuiteError):m.validate_success(changed,[original['metadata']['lineage_facts']['inputs'][0]['locator']],target,'create',expectation)
        item=target_item('no-donor.cog.tif',1);item['attributes']['capabilities']={'spatial':{'srid':3857,'extent':[0,0,1,1]}}
        with self.assertRaises(m.SuiteError):m.validate_target_item(item,expectation,physical(None,ENV,['no-donor.cog.tif'])['targets']['no-donor.cog.tif'])
        for key,value in [('profile','plain_tiff'),('is_cloud_optimized',False),('is_cloud_optimized',None),('cog_check_level','')]:
            item=target_item('no-donor.cog.tif',1);item['attributes']['format_info']['tiff'][key]=value
            with self.subTest(key=key,value=value),self.assertRaises(m.SuiteError):m.validate_target_item(item,expectation,physical(None,ENV,['no-donor.cog.tif'])['targets']['no-donor.cog.tif'])
    def test_progress_has_exact_sieve_bounds_without_widening_other_suites(self):
        progress=m.SieveProgress({},m.SUITE)
        with progress.stage('negative',28):pass
        for name,index in [('negative',29),('physical',7),('identity',1),('negative',True),('other',0)]:
            with self.subTest(name=name,index=index),self.assertRaises(m.SuiteError):
                with progress.stage(name,index):pass
        progress.stages=[{}]*57
        with self.assertRaises(m.SuiteError):
            with progress.stage('oracle_cleanup'):pass

if __name__=='__main__':unittest.main()
