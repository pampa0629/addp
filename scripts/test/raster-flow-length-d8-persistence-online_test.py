import copy
import importlib
from pathlib import Path
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch

m=importlib.import_module('scripts.test.raster-flow-length-d8-persistence-online')
ENV={'ADDP_ONLINE_TEST_TENANT_ID':'2','ADDP_ONLINE_FLOW_LENGTH_D8_NFS_ENGINE_ID':'3','ADDP_ONLINE_TEST_RUN_ID':'flow-length-d8-123-1'}


def physical(repository,env,names,timeout=600):
    return {'publication_staging_empty':True, 'runtime_business_mounts':0, 'runtime_workspaces_removed':True,'targets':{name:{'size_bytes':2048,'sha256':name,'cog_valid':True,'has_overviews':True,'full_pixel_and_mask_verification':True,'centre_steps_verified':True,'terminals_zero':True,'metre_unit_verified':True} for name in names}}


def target_item(name,identifier):
    expected=m.fixture.artifact_expectation(name if name in m.fixture.CASES else 'length.cog.tif')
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
        self.targets={};self.executions={};self.scans=[];self.parents={};self.calls=[];self.headers=[]
    def request(self,method,path,expected,body=None,headers=None):
        self.calls.append((method,path,body));self.headers.append((method,path,headers))
        if path.endswith('/auth/context'):
            data={'principal':{'id':33,'type':'user'},'context':{'type':'tenant','tenant_id':'2'},
                'token':{'type':'first_party_access_token'},'authorization':{'role_assignments':[{'role_key':'raster-consumer','permissions':sorted(m.raster.EDITOR_PERMISSIONS)}]}}
        elif '/meta/executions/' in path:
            scan=path.rsplit('/',1)[-1]
            parent = self.parents.get(scan)
            data=dict(execution_id=scan,parent_execution_id=parent,module='meta',task_type='scan',status='success',
                      tenant_id=2,triggered_by=self.actor if parent else 88,source='develop' if parent else 'meta',
                      scan_context=dict(engine_id=3,scan_depth='basic' if scan!='deep' else 'deep'))
        elif path.endswith('/workflow-engines'):data=[{'id':7,'engine_type':'geopython_workflow','connection_status':'online'}]
        elif path=='/api/v1/develop/executions' and method=='POST':
            tasks=body['content']['workflow_definition']['tasks'];name=tasks[-1]['params']['target_name'];identifier='exec-'+name
            if tasks[-1]['params'].get('write_mode')!='create' or 'mode' in tasks[-1]['params']:
                raise AssertionError('raster_save requires the formal write_mode parameter')
            collision = identifier in self.executions
            if collision:
                identifier += '-collision'
            run = self.executions[identifier] = dict(
                execution_id=identifier, triggered_by=33, module='develop', task_type='workflow',
                execution_config=dict(display_language=headers['Accept-Language'],engine_id=7,content=body['content']))
            if name.startswith('failed-') or collision or name in ('revoked.cog.tif','expired.cog.tif'):
                details = dict(category='execution_failed',code='develop.workflow.execution_failed')
                if name.startswith('failed-'):
                    problem = name.split('-')[1]
                    details.update(code='develop.workflow.invalid_params', diagnostic=dict(
                        schema_version='addp.execution-failure/v3',stage='execution',reason='operator_raster_d8_length_'+problem,
                        operator=dict(operator_id='raster_flow_length_d8',node_index=2,
                                      parameter='band' if problem=='band' else 'input_raster')))
                elif not collision:
                    details['code']='develop.workflow.file_admission_rejected'
                run.update(status='failed',outputs={'save':{}} if self.failure_publishes else {},
                           metadata={'result':{}},error_details=details)
                if details['code']=='develop.workflow.file_admission_rejected':
                    del run['metadata']
                if self.failure_scans:self.scans.append('invalid-scan')
            else:
                outputs, produced, refs = {}, [], []
                for save in (t for t in tasks if t['operator']=='raster_save'):
                    params=save['params']
                    leaf=params['target_name']
                    full=params['target_parent_locator'].split('/path/')[1].split('?')[0]+'/'+leaf
                    target='addp://engine/3/path/'+full+'?type=file'
                    resource=dict(locator=target,type='file',write_mode='create')
                    outputs[save['id']]={'resource':resource}
                    refs.append(dict(port='output.'+save['id'],locator=target,write_mode='create'))
                    produced.append(dict(task_id=save['id'],engine_id=3,path=full.split('/'),**resource))
                    scan='scan-'+full.replace('/','_')
                    self.scans.append(scan)
                    self.parents[scan]=identifier
                    item_id=100+len(self.targets)
                    self.targets[item_id]=target_item(full.removeprefix('outputs/'),item_id)
                    if self.corrupt_size:self.targets[item_id]['size_bytes']=2049
                facts=dict(schema_version='addp.lineage-facts/v1',inputs=[dict(port='input.source',locator=tasks[0]['params']['locator'])],
                           outputs=refs,operations=None)
                expectation=m.fixture.artifact_expectation(name if name in m.fixture.CASES else 'length.cog.tif')
                artifact={k:v for k,v in expectation.items() if k in {'width','height','band_count','source_crs','extent_srid','transform'}}
                artifact.update(artifact_type='raster',format='tiff',profile='cog',size_bytes=2048,
                    bands=[{'dtype':'Float64','nodata_is_nan':True,'nodata':None}])
                run.update(status='success',outputs=outputs,metadata=dict(lineage_facts=facts,
                           result=dict(final_result=artifact,produced_targets=produced)))
            data={'execution_id':identifier}
        elif '/develop/executions/' in path:data=self.executions[path.rsplit('/',1)[-1]]
        elif '/monitor/executions/' in path:data={'module':'develop',**self.executions[path.rsplit('/',1)[-1]]}
        elif path.endswith('/engines/3/items'):data=[*self.sources.values(),*self.targets.values()]
        elif '/meta/items/' in path:
            identifier=int(path.rsplit('/',1)[-1]);data=next((s for s in self.sources.values() if s['id']==identifier),self.targets.get(identifier))
        elif '/meta/lineage/graph?' in path:
            identifier=int(path.split('item_id=')[1].split('&')[0]);edges=[]
            for target_id,target in self.targets.items():
                parent=self.parents['scan-'+target['full_name'].replace('/','_')]
                for source in self.sources.values():
                    inputs=[fact['locator'] for fact in self.executions[parent]['metadata']['lineage_facts']['inputs']]
                    if not any('/path/'+source['full_name']+'?' in locator for locator in inputs):continue
                    if identifier not in (source['id'],target_id):continue
                    edges.append({'source':{'item_id':source['id']},'target':{'item_id':target_id},'status':'active','relation_kind':'derive',
                                  'evidence':{'execution_id':parent}})
            data={'edges':edges}
        elif '/meta/scan/runs?' in path:data={'total':len(self.scans),'items':[{'execution_id':s} for s in self.scans]}
        else:raise AssertionError((method,path,body))
        return SimpleNamespace(payload=copy.deepcopy(data))


class Publication(m.D8Publication):
    def __init__(self, env, client, tenant, principal, engine, remaining, cleanup_remaining):
        self.consumer=self.issuer=client
        self.env=env
        self.client=client.client
        self.grants=SimpleNamespace(operator='88',observe=lambda *args:None,
            target=m.registration.DevelopFileReadGrants.target)
        self.tenant,self.engine,self.principal=tenant,engine,principal
        self.creates={}
        self.outstanding={}
        self.decisions={}
        self.evidence={}
        self.remaining=remaining
        self.cleanup_remaining=cleanup_remaining

    def prepare_files(self, expires):
        return self.issue(expires), 'source-scan'

    def issue(self, expires):
        self.key=str(m.uuid.uuid4())
        self.creates[self.key]=dict(state='active',expires_at=expires.isoformat())
        return self.key

    def revoke(self,key):
        self.creates[key]['state']='revoked'

    def candidates(self):
        return []

    def wait_partial(self, identifier, key):
        self.original=key

    def manual_second(self,identifier,name):
        self.manual=str(m.uuid.uuid4())
        return self.manual

    def check_scan_inventory(self,preparation,production,message):
        expected=list(production)
        if self.decisions and list(self.decisions.values())[-1]['status']=='pending':
            # The mock prepares the mixed response at submission.
            expected += ['scan-outputs_'+name.replace('/','_') for name in m.fixture.PAIRS[1]]
        m.require(sorted(expected)==sorted(self.client.scans),message)

    def observe_production(self,identifier,full,version,index):
        return {'scan_execution_id':'scan-'+full.replace('/','_')}

    def meta_snapshot(self,item_id,name,depth):
        item=self.client.request('GET','/api/v1/meta/items/'+str(item_id),(200,)).payload
        return item,item

    def write(self):
        pass

    def close(self):
        self.evidence['cleanup']='passed'
        self.client.closed=True


def scenario(client,verify=physical):
    def collect(env,suite,identifier,name,wanted,execution,*rest):
        m.lineage.validate(execution['metadata']['lineage_facts'],wanted,public=True)
        return {}
    def admission(env,identifier,tenant,principal):
        run=client.executions[identifier]
        tasks=run['execution_config']['content']['workflow_definition']['tasks']
        targets=[]
        for t in tasks:
            if t['operator']=='raster_save':
                params=t['params']
                path=params['target_parent_locator'].split('/path/')[1].split('?')[0]+'/'+params['target_name']
                targets.append(dict(target=pub.path(path),engine_version='v1',mode='fail'))
        unstarted=identifier in ('exec-revoked.cog.tif','exec-expired.cog.tif')
        mixed=identifier=='exec-manual.cog.tif'
        pending=(mixed or unstarted) and identifier not in pub.decisions
        decisions=copy.deepcopy(pub.decisions.get(identifier,{}).get('decisions',[]))
        if not decisions:
            decisions.append(dict(index=0,operator='88',grant=pub.key,approval_id=str(m.uuid.uuid4())))
        if len(targets)==2 and not pending and not unstarted:
            decisions.append(dict(index=1,operator='88',grant=None if mixed else pub.key,
                                  approval_id=pub.manual if mixed else str(m.uuid.uuid4())))
        state = identifier[5:].split('.')[0] if unstarted and not pending else 'active'
        return dict(targets=targets,decisions=decisions,status='pending' if pending else run['status'],
                    publications=len(targets) if not pending and run['status']=='success' else 0,create_state=state,
                    started=not (pending or unstarted),code=run.get('error_details',{}).get('code'))
    def factory(*args):
        nonlocal pub
        pub=Publication(*args)
        return pub
    pub=None
    with patch.object(m, 'D8Publication', factory), patch.object(m.time,'sleep'), \
         patch.object(m.support,'wait_for_meta_scan',return_value='deep'), \
         patch.object(m.lineage,'collect',collect), patch.object(m.lineage,'verify_archive'), \
         patch.object(m.lineage,'read_d8_admission',admission), patch.object(m.lineage,'check_execution_inventory'), \
         patch.object(m.lineage,'read_failed_execution',return_value={'localized_message_matches':True}):
        return m.run_scenario(Path('.'),ENV,client,verify)


class FlowLengthD8PersistenceTest(unittest.TestCase):
    def test_create_is_direct_only_and_unknown_issuance_is_cleaned_by_original_request(self):
        pub = Publication({},SimpleNamespace(client=Client()),2,33,3,lambda:600,lambda:45)
        pub.access = '/api/v1/system/engines/3/access_grants'
        pub.parent = pub.path('outputs/sibling.tif')
        pub.parent['segments'].pop()
        pub.grants.recipient = '33'
        pub.issuer = Mock()
        pub.issuer.request.side_effect = TimeoutError
        with self.assertRaises(TimeoutError):
            m.D8Publication.issue(pub,m.datetime.now(m.timezone.utc)+m.timedelta(minutes=5))
        key, = pub.creates
        body = pub.issuer.request.call_args.args[-1]
        self.assertEqual(body['request_id'],key)
        self.assertIs(body['node_recursive'],False)
        self.assertEqual(body['catalog_path']['segments'][-1],dict(term='directory',kind='directory',name='outputs'))
        self.assertEqual((body['recipient_type'],body['recipient_id'],body['action']),('user','33','create'))
        pub.issuer.request.side_effect = None
        pub.issuer.request.return_value = SimpleNamespace(status=200,payload=dict(request_id=key,revoked_request_ids=[key]))
        pub.revoke = m.D8Publication.revoke.__get__(pub)
        pub.visible = lambda: []
        with patch.object(m.sampling.SamplingFilePublication,'close') as cleanup:
            m.D8Publication.close(pub)
            cleanup.assert_called_once()
        self.assertEqual(pub.issuer.request.call_count,2)
        self.assertEqual(pub.issuer.request.call_args.args[1],pub.access+'/'+key+'/revoke')
        self.assertEqual(pub.creates[key]['state'],'revoked')

    def test_partial_approval_requires_original_target_and_exact_deadline(self):
        pub = Publication({},SimpleNamespace(client=Client()),2,33,3,lambda:600,lambda:45)
        key = pub.issue(m.datetime.now(m.timezone.utc)+m.timedelta(minutes=5))
        valid = dict(approved_count=1,pending_targets=[dict(target_index=1,node_id='save1')],
                     approval_deadline=pub.creates[key]['expires_at'])
        pub.consumer = Mock()
        for change in ({},{'approved_count':True},{'pending_targets':[dict(target_index=0,node_id='save0')]},
                       {'approval_deadline':'2099-01-01T00:00:00Z'}):
            pub.consumer.request.return_value = SimpleNamespace(payload=dict(status='pending',file_approval_pending={**valid,**change}))
            if change:
                with self.assertRaises(m.SuiteError):
                    m.D8Publication.wait_partial(pub,'original',key)
            else:
                m.D8Publication.wait_partial(pub,'original',key)
                self.assertEqual(pub.evidence['pending_targets']['original'],valid)

    def test_prior_decision_cannot_be_replaced_or_released_after_revocation(self):
        pub = Publication({},SimpleNamespace(client=Client()),2,33,3,lambda:600,lambda:45)
        names = m.fixture.PAIRS[1]
        key = str(m.uuid.uuid4())
        original = dict(index=0,grant=key,operator='88',approval_id=str(m.uuid.uuid4()))
        pending = dict(status='pending',started=False,decisions=[original],publications=0,create_state='active',
                       targets=[dict(mode='fail',target=pub.path('outputs/'+name),engine_version='1') for name in names])
        with patch.object(m.lineage,'read_d8_admission',return_value=pending) as read:
            pub.decision('old',names,[key],'pending',unstarted=True)
            for diff in [dict(started=True),dict(publications=1),dict(create_state='active'),
                         dict(decisions=[dict(original,grant=str(m.uuid.uuid4()))]),
                         dict(decisions=[dict(original,approval_id=str(m.uuid.uuid4()))])]:
                read.return_value = {**pending,'status':'failed','create_state':'revoked',**diff}
                with self.subTest(diff=diff),self.assertRaises(m.SuiteError):
                    pub.decision('old',names,[key],'failed',unstarted=True,create_state='revoked')

    def test_private_runtime_and_empty_staging_are_required_even_on_failure(self):
        for key,value in [('publication_staging_empty',False),('runtime_business_mounts',1),('runtime_business_mounts',False)]:
            native=physical(None,None,[])
            native[key]=value
            with self.assertRaises(m.SuiteError):
                m.check_physical(native,{})

    def test_six_exact_dags_selected_band_and_invalid_parameters_use_canonical_save(self):
        sources={n:n for n in m.fixture.SOURCES}
        canonical=m.raster.workflow('source',3,'b1','create')['tasks'][-1]['params']
        for name in m.fixture.TARGETS:
            tasks=m.definition(sources,'parent',name)['tasks']
            self.assertEqual(set(tasks[-1]['params']),set(canonical))
            self.assertEqual(tasks[-1]['params']['write_mode'],'create')
            self.assertEqual(tasks[-2]['operator'],'raster_flow_length_d8')
            self.assertEqual(set(tasks[-2]['params']),{'input_raster','band','method'})
            self.assertEqual(tasks[-2]['params']['method'],'downstream')
            source,band,stage=m.fixture.CASES[name]
            self.assertEqual(tasks[0]['params']['locator'],source)
            self.assertEqual(tasks[-2]['params']['band'],band if stage=='direct' else 1)
            self.assertEqual(len(tasks),{'direct':3,'direction':4,'fill':5}[stage])
            if stage=='fill':self.assertEqual(tasks[1]['operator'],'raster_fill_depressions')
            if stage in ('fill','direction'):self.assertEqual(tasks[-3]['operator'],'raster_flow_direction_d8')
        for fault in m.FAILURES:
            tasks=m.definition(sources,'parent','length.cog.tif',invalid=fault)['tasks']
            self.assertEqual(tasks[-2]['params']['band'],99 if fault=='band' else 2)
            self.assertEqual(tasks[0]['params']['locator'],{'grid':'rotated.tif','band':'directions.tif'}.get(fault,fault+'.tif'))
        for name in ('../outside.tif','unknown.tif'):
            with self.assertRaises(m.SuiteError):m.definition(sources,'parent',name)

    def test_complete_scene_preserves_twelve_permissions_six_exact_scans_and_current_source_lineage(self):
        client=Client();report=scenario(client)
        self.assertEqual(report['result'],'passed');self.assertEqual([c['name'] for c in report['cases'][:6]],list(m.fixture.TARGETS))
        self.assertEqual(len(client.scans),10);self.assertEqual(len(report['failed_parameters']),14)
        self.assertFalse({item['id'] for item in client.sources.values()} & set(client.targets))
        self.assertEqual(len(report['identity']['permissions_verified']),12)
        self.assertTrue(client.closed)
        self.assertEqual([r['case'] for r in report['admission_rejections']],['collision','revoked','expired'])
        for case in report['cases']:
            self.assertEqual(case['lineage']['execution_id'],case['execution_id'])

    def test_strict_sizes_safe_scan_identity_and_failure_publication_are_fail_closed(self):
        for attr,value in [('corrupt_size',True),('actor',True),('actor','33'),('actor',34),('failure_publishes',True),('failure_scans',True)]:
            client=Client();setattr(client,attr,value)
            with self.subTest(attr=attr,value=value),self.assertRaises(m.SuiteError):scenario(client)

    def test_physical_prior_file_change_missing_workspace_and_incomplete_content_are_rejected(self):
        for kind in ['prior','workspace','full_pixel_and_mask_verification','cog_valid','has_overviews','centre_steps_verified','terminals_zero','metre_unit_verified']:
            def verify(repository,env,names,timeout):
                result=physical(repository,env,names)
                if kind=='workspace':result.pop('runtime_workspaces_removed')
                elif kind=='prior':
                    if len(names)>1:result['targets'][names[0]]['sha256']='changed'
                else:result['targets'][names[0]][kind]=False
                return result
            with self.subTest(kind=kind),self.assertRaises(m.SuiteError):scenario(Client(),verify)

    def test_artifact_physical_and_meta_sizes_remain_strict_positive_equal_integers(self):
        for position in range(3):
            for size in (True,0,-1,'2048',2049):
                entries=[{'size_bytes':2048} for _ in range(3)];entries[position]['size_bytes']=size
                with self.subTest(position=position,size=size),self.assertRaises(m.SuiteError):m.raster.strict_sizes(*entries,'clean.tif')

    def test_original_object_output_contract_remains_strict(self):
        client=Client();scenario(client)
        execution=client.executions['exec-length.cog.tif']
        target=execution['outputs']['save']['resource']['locator']
        sources=[i['locator'] for i in execution['metadata']['lineage_facts']['inputs']]
        with self.assertRaisesRegex(m.SuiteError,'wrong locator/type'):
            m.raster.validate_success(execution,sources,target,'create',m.fixture.artifact_expectation('length.cog.tif'))

    def test_diagnostic_reuses_sanitizer_with_suite_specific_filename(self):
        self.assertTrue(issubclass(m.DiagnosticClient,m.rasterize.DiagnosticClient))
        self.assertEqual(m.DiagnosticClient.diagnostic_name,'flow-length-d8-submission-error.json')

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
            with self.subTest(field=field,value=value),self.assertRaises(m.SuiteError):scenario(Changed())

    def test_failed_execution_cannot_add_active_derived_lineage(self):
        class Changed(Client):
            def request(self,method,path,expected,body=None,headers=None):
                response=super().request(method,path,expected,body,headers)
                if '/meta/lineage/graph?' in path and any(e['status']=='failed' for e in self.executions.values()):
                    response.payload['edges'].append({'status':'active','relation_kind':'derive','evidence':{'execution_id':'failed'}})
                return response
        with self.assertRaises(m.SuiteError):scenario(Changed())

    def test_exact_failure_diagnostic_rejects_wrong_execution_task_cause_and_owner(self):
        client=Client()
        scenario(client)
        original=client.executions['exec-failed-code-en.cog.tif']
        for field, value in [('node_index',3),('parameter','band'),('operator_id','raster_load')]:
            changed=copy.deepcopy(original)
            changed['error_details']['diagnostic']['operator'][field]=value
            with self.assertRaises(m.SuiteError):
                m.invalid_diagnostic(changed,'code')
        with self.assertRaises(m.SuiteError):
            m.invalid_diagnostic(original,'invalid')

    def test_all_fourteen_failures_use_real_submission_language_headers_and_unique_targets(self):
        client=Client();report=scenario(client)
        self.assertEqual({(f['problem'],f['language']) for f in report['failed_parameters']},{(p,l) for p in m.FAILURES for l in ('zh-cn','en')})
        submitted=[h['Accept-Language'] for method,path,h in client.headers if method=='POST' and path=='/api/v1/develop/executions' and h]
        self.assertEqual(submitted,['zh-cn']*8+['zh-cn','en']*7+['zh-cn']*3)
        self.assertEqual(len(client.executions),25)


    def test_safe_failure_category_is_required(self):
        class Wrong(Client):
            def request(self,method,path,expected,body=None,headers=None):
                response=super().request(method,path,expected,body,headers)
                if '/develop/executions/exec-failed-' in path:response.payload['error_details']={'category':'permission_denied'}
                return response
        with self.assertRaises(m.SuiteError):scenario(Wrong())

    def test_registered_but_unused_sources_cannot_enter_current_execution_inputs(self):
        class Wrong(Client):
            def request(self,method,path,expected,body=None,headers=None):
                response=super().request(method,path,expected,body,headers)
                if '/develop/executions/exec-length.cog.tif' in path:
                    response.payload['metadata']['lineage_facts']['inputs'].append({'locator':'addp://engine/3/path/feet.tif?type=file&item_id=11'})
                return response
        with self.assertRaises(m.SuiteError):scenario(Wrong())

    def test_failed_monitor_cannot_hide_failure_or_publish_lineage(self):
        class Wrong(Client):
            def request(self,method,path,expected,body=None,headers=None):
                response=super().request(method,path,expected,body,headers)
                if '/monitor/executions/' in path and 'failed-' in path:response.payload['status']='success'
                return response
        with self.assertRaises(m.SuiteError):scenario(Wrong())

    def test_opposite_query_cannot_rewrite_the_failure(self):
        class Wrong(Client):
            def request(self,method,path,expected,body=None,headers=None):
                response=super().request(method,path,expected,body,headers)
                if '/develop/executions/' in path and 'failed-' in path and headers:
                    response.payload['error_msg']='query changed old error'
                return response
        with self.assertRaises(m.SuiteError):scenario(Wrong())
