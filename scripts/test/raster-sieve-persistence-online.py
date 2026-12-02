#!/usr/bin/env python3
"""Registered raster -> raster classification sieve -> COG -> exact automatic scan and current lineage."""
from __future__ import annotations
from contextlib import contextmanager
import importlib
import json
import os
import re
from pathlib import Path
import subprocess
import sys
import time

raster=importlib.import_module('scripts.test.raster-workflow-online')
rasterize=importlib.import_module('scripts.test.vector-rasterize-persistence-online')
fixture=importlib.import_module('business.scripts.online-raster-sieve-fixture')
validate_scan=importlib.import_module('scripts.test.raster-nibble-capacity-online').validate_scan
source_edges=importlib.import_module('scripts.test.raster-disk-pressure-online').source_edges
support=raster.support
obj,array,positive,SuiteError=raster.obj,raster.array,raster.positive,raster.SuiteError
SUITE=fixture.SUITE
lineage_observer=importlib.import_module('scripts.utils.online_raster_lineage')
base = importlib.import_module('scripts.test.raster-statistics-percentile-workflow-online')
view = importlib.import_module('scripts.test.raster-viewshed-persistence-online')


class PreparedMetadata(view.PreparedViewshedMetadata):
    prefix = 'sieve'
    suite = SUITE
    fixture = fixture


def verify_metadata_receipts(report, fingerprints):
    issued = report['issued']
    revoked = report.get('revocations', {})
    if (len(fingerprints) != 14 or len(issued) != 14 or report['pending']
        or {row['item_fingerprint'] for row in issued} != fingerprints
        or len(revoked) != 14 or set(revoked) != {row['request_id'] for row in issued}):
        raise SuiteError('sieve requires fourteen distinct file Grants and completed withdrawals')
    # The shared withdrawal verifier binds each receipt and subsequent hidden observation to its target.


class SieveProgress(importlib.import_module('scripts.test.raster-profile-curvature-persistence-online').CurvatureProgress):
    SUITES={SUITE:'sieve-progress.json'}
    STAGES=importlib.import_module('scripts.test.raster-profile-curvature-persistence-online').CurvatureProgress.STAGES|{'identity','oracle_prepare','oracle_cleanup'}
    MEASURES={'submit_wait','internal_lineage','diagnostic','monitor_query','absence_checks','physical_verify_archive','metadata','archive_receipts'}

    @contextmanager
    def stage(self,name,index=0):
        # Six successes and 28 negatives belong only to this independent suite.
        maximum=28 if name=='negative'else 6 if name in('execution','automatic_scan','physical','lineage')else 0
        minimum=1 if maximum else 0
        if name not in self.STAGES or type(index)is not int or not minimum<=index<=maximum or len(self.stages)>=57:
            raise SuiteError('unknown exact SIEVE progress stage')
        start=time.monotonic();entry={'stage':name,'case_index':index,'status':'running','started_ms':round((start-self.started)*1000)}
        self.stages.append(entry);self.flush()
        try:yield
        except BaseException:
            entry.update(status='failed',duration_ms=round((time.monotonic()-start)*1000));self.result='failed';self.flush();raise
        else:
            entry.update(status='passed',duration_ms=round((time.monotonic()-start)*1000));self.flush()

    @contextmanager
    def measure(self,name):
        if name not in self.MEASURES or not self.stages or self.stages[-1]['status']!='running':raise SuiteError('unknown SIEVE measurement')
        start=time.monotonic()
        try:yield
        finally:
            values=self.stages[-1].setdefault('substage_ms',{});values[name]=values.get(name,0)+round((time.monotonic()-start)*1000)

    def physical_profile(self,native):
        self.stages[-1]['physical_profile_ms']={'worker_total_ms':native['worker_total_ms'],'worker':native['verification_timing_ms'],'host':native['host_timing_ms']}

    def snapshot(self):
        value=super().snapshot();value['schema_version']='addp.raster-sieve-progress/v1';return value


class DiagnosticClient(rasterize.DiagnosticClient):
    diagnostic_name='sieve-submission-error.json'
    diagnostic_schema='addp.raster-sieve-submission-diagnostic/v1'


FAILURES=('band','threshold_zero','threshold_negative','threshold_fractional','threshold_boolean',
          'connectivity_value','connectivity_fractional','connectivity_boolean','fractional','unsafe','int64','uint64','alpha','complex')
ENTRY_PARAMETERS = {
    'threshold_fractional': 'min_pixels', 'threshold_boolean': 'min_pixels',
    'connectivity_fractional': 'connectivity', 'connectivity_boolean': 'connectivity',
}


SubmittedLanguageClient=importlib.import_module('scripts.test.raster-disk-pressure-online').SubmittedLanguageClient


def case_inputs(name):return [fixture.CASES[name][0]]

def source_bindings(sources,name):return {'input.source':sources[fixture.CASES[name][0]]}


def definition(sources,parent,name,*,invalid=None,language='zh-cn'):
    if language not in('zh-cn','en')or name not in fixture.TARGETS or invalid not in(None,*FAILURES)or(invalid and name!='four.cog.tif'):raise SuiteError('unknown exact sieve case')
    source,minimum,connectivity,stage=fixture.CASES[name];band=2
    if invalid:
        source={'fractional':'fractional.tif','unsafe':'unsafe.tif','int64':'int64.tif','uint64':'uint64.tif','complex':'complex.tif'}.get(invalid,source)
        if invalid=='band':band=99
        elif invalid=='alpha':band=4
        if invalid.startswith('threshold_'):minimum={'threshold_zero':0,'threshold_negative':-1,'threshold_fractional':1.5,'threshold_boolean':True}[invalid]
        if invalid.startswith('connectivity_'):connectivity={'connectivity_value':6,'connectivity_fractional':4.5,'connectivity_boolean':True}[invalid]
    tasks=[{'id':'source','operator':'raster_load','depends_on':[],'params':{'locator':sources[source]}}];prior='source'
    if stage=='reclassify':
        tasks.append({'id':'classes','operator':'raster_reclassify','depends_on':['source'],'params':{'input_raster':{'$ref':'source'},'band':2,'rules':fixture.class_rules()}});prior='classes';band=1
    tasks.extend([{'id':'sieve','operator':'raster_sieve','depends_on':[prior],'params':{'input_raster':{'$ref':prior},'band':band,'min_pixels':minimum,'connectivity':connectivity}},
        {'id':'save','operator':'raster_save','depends_on':['sieve'],'params':{'input_raster':{'$ref':'sieve'},'target_parent_locator':parent,'target_name':f'failed-{invalid}-{language}.cog.tif'if invalid else name,'write_mode':'create','profile':'cog','blocksize':128,'overview_resampling':'nearest'}}])
    return {'tasks':tasks}


# Literal independent expectations; never import product diagnostics into the oracle.
MESSAGES={
 'band':('小斑块筛除必须显式选择有效的一基数据波段','Raster sieve requires an explicit valid one-based data band'),
 'threshold_zero':('小斑块筛除的min_pixels必须为正整数','Raster sieve min_pixels must be a positive integer'),
 'threshold_negative':('小斑块筛除的min_pixels必须为正整数','Raster sieve min_pixels must be a positive integer'),
 'threshold_fractional':('小斑块筛除的min_pixels必须为正整数','Raster sieve min_pixels must be a positive integer'),
 'threshold_boolean':('小斑块筛除的min_pixels必须为正整数','Raster sieve min_pixels must be a positive integer'),
 'connectivity_value':('小斑块筛除必须显式选择整数4或8邻接','Raster sieve requires explicit integer connectivity 4 or 8'),
 'connectivity_fractional':('小斑块筛除必须显式选择整数4或8邻接','Raster sieve requires explicit integer connectivity 4 or 8'),
 'connectivity_boolean':('小斑块筛除必须显式选择整数4或8邻接','Raster sieve requires explicit integer connectivity 4 or 8'),
 'fractional':('小斑块筛除的有效分类必须为安全范围内的精确整数','Raster sieve valid classes must be exact integers within the safe range'),
 'unsafe':('小斑块筛除的有效分类必须为安全范围内的精确整数','Raster sieve valid classes must be exact integers within the safe range'),
 'int64':('小斑块筛除的有效分类必须为安全范围内的精确整数','Raster sieve valid classes must be exact integers within the safe range'),
 'uint64':('小斑块筛除的有效分类必须为安全范围内的精确整数','Raster sieve valid classes must be exact integers within the safe range'),
 'alpha':('小斑块筛除不能选择alpha作为数据波段','Raster sieve cannot use an alpha band as data'),
 'complex':('小斑块筛除不支持复数数据或复数alpha','Raster sieve does not support complex data or alpha'),
}


def validate_success(execution,sources,target,mode,expectation,resource_type='file'):
    if expectation['extent_srid']:
        return raster.validate_success(execution,sources,target,mode,expectation,resource_type=resource_type)
    # The common located-raster checker requires six transform entries. Preserve
    # this suite's explicit missing-location facts rather than fabricate a grid.
    metadata=obj(execution.get('metadata'),'Develop metadata');result=obj(metadata.get('result'),'result')
    resource=obj(obj(obj(execution.get('outputs'),'outputs').get('save'),'save').get('resource'),'resource')
    if resource!={'locator':target,'type':resource_type,'write_mode':mode}:raise SuiteError('unlocated output identity differs')
    facts=obj(metadata.get('lineage_facts'),'lineage facts')
    if (facts.get('schema_version')!='addp.lineage-facts/v1' or [v.get('locator')for v in array(facts.get('inputs'),'inputs')]!=sources
        or array(facts.get('outputs'),'outputs')!=[{'port':'output.save','locator':target,'write_mode':mode}]):raise SuiteError('unlocated exact lineage differs')
    artifact=obj(result.get('final_result'),'artifact')
    expected={'artifact_type':'raster','format':'tiff','profile':'cog','width':fixture.WIDTH,'height':fixture.HEIGHT,'band_count':1,'source_crs':'','extent_srid':0,'transform':[]}
    if any(artifact.get(k)!=v for k,v in expected.items()):raise SuiteError('missing artifact location facts were fabricated')
    bands=array(artifact.get('bands'),'bands')
    if len(bands)!=1 or bands[0].get('dtype')!='Float64' or bands[0].get('nodata_is_nan')is not True or bands[0].get('nodata')is not None:raise SuiteError('unlocated band encoding differs')
    def public(value):
        if isinstance(value,dict):
            if {'access_plan','connection_info','access_key','secret_key','password','path','workspace'}&value.keys():raise SuiteError('private fields in unlocated artifact')
            for item in value.values():public(item)
        elif isinstance(value,list):
            for item in value:public(item)
    public(artifact)
    scans=array(result.get('meta_scan_runs'),'automatic scans')
    if len(scans)!=1 or scans[0].get('status')!='submitted' or scans[0].get('target_locator')!=target or not isinstance(scans[0].get('execution_id'),str)or not scans[0]['execution_id']:raise SuiteError('unlocated exact automatic scan differs')
    return facts,scans[0]['execution_id']


def validate_target_item(item,expectation,physical):
    if expectation['extent_srid']:return raster.validate_target_item(item,expectation,physical)
    if physical.get('cog_valid')is not True or physical.get('has_overviews')is not True:raise SuiteError('unlocated physical COG evidence missing')
    attrs=obj(item.get('attributes'),'attributes');media=obj(obj(attrs.get('type_info'),'type info').get('media'),'media');tiff=obj(obj(attrs.get('format_info'),'format info').get('tiff'),'TIFF')
    if (obj(attrs.get('item'),'item').get('format')!='tiff' or (media.get('width'),media.get('height'))!=(fixture.WIDTH,fixture.HEIGHT)
        or tiff.get('profile')!='cog' or tiff.get('is_cloud_optimized')is not True or tiff.get('cog_check_level')!='heuristic'
        or tiff.get('is_tiled')is not True or tiff.get('has_overviews')is not True):raise SuiteError('unlocated TIFF structure differs')
    capabilities=obj(attrs.get('capabilities', {}), 'capabilities')
    if capabilities.get('spatial')is not None:raise SuiteError('Meta fabricated missing spatial facts')


def invalid_diagnostic(repository,env,identifier,problem,language,timeout):
    # Public safe projection hides computation causes. The exact owned execution
    # log must contain the submitted-language cause and the correct task stage.
    if problem not in MESSAGES or language not in ('zh-cn','en'):raise SuiteError('unknown sieve diagnostic')
    cause=MESSAGES[problem][language=='en']
    root=Path(env.get('ADDP_RUNTIME_LOG_ROOT',repository/'logs/runtime'))
    if not root.is_absolute():root=repository/root
    deadline=time.monotonic()+timeout
    while time.monotonic()<deadline:
        for path in (root/'develop').glob('*/*.jsonl'):
            for line in path.read_text().splitlines():
                try:event=json.loads(line)
                except json.JSONDecodeError:continue
                message=event.get('message','')
                if (event.get('module_name')=='develop' and event.get('role')=='backend'
                    and f'[DevExecutor] 工作流引擎调用失败: execution_id={identifier} err=' in message
                    and message.endswith('任务 sieve 执行失败: '+cause)):
                    return {'execution_id':identifier,'task':'sieve','cause':'invalid_'+problem,
                            'language':language,'source':'develop_runtime_log','exact_cause':cause}
        time.sleep(1)
    raise SuiteError('missing exact sieve task and submitted-language diagnostic')


def fixture_call(repository,env,action,names=()):
    if action not in ('verify','prepare-oracle','cleanup-oracle'):raise SuiteError('unknown exact oracle action')
    left = float(env['ADDP_ONLINE_SIEVE_PHASE_DEADLINE']) - time.monotonic()
    if left <= 0: raise SuiteError('sieve oracle budget exhausted')
    result=subprocess.run([sys.executable,'business/scripts/online-raster-sieve-fixture.py',action,*names],
        cwd=repository,env=dict(env),text=True,capture_output=True,timeout=min(150,left))
    if result.returncode:raise SuiteError('independent raster classification sieve physical verification failed: '+result.stderr[-1000:])
    return obj(json.loads(result.stdout),'raster classification sieve physical evidence')


def physical(repository,env,names):return fixture_call(repository,env,'verify',names)


def check_physical(native,previous,scope_hash):
    rasterize.check_physical(native,previous)
    if native.get('runtime_workspaces_removed') is not True:raise SuiteError('Runtime workspace cleanup proof missing')
    cache=obj(native.get('oracle_cache'),'oracle cache proof')
    targets=obj(native.get('targets'),'targets')
    if (cache!={'scope_sha256':scope_hash,'read_only_expected':True,'expected_arrays_loaded':len(targets),'full_target_checks':len(targets)}
        or cache.get('read_only_expected')is not True or type(cache.get('expected_arrays_loaded'))is not int or type(cache.get('full_target_checks'))is not int):raise SuiteError('oracle cache scope/count proof differs')
    for key,fields in [('verification_timing_ms',{'source_hash_ms','cache_load_ms','target_hash_ms','pixels_mask_metadata_ms','cog_layout_ms','overviews_ms'}),('host_timing_ms',{'worker_transport_ms','source_receipt_ms','archive_ms'})]:
        values=obj(native.get(key),'physical timings')
        if set(values)!=fields or any(type(v)is not int or not 0<=v<=600000 for v in values.values()):raise SuiteError('invalid bounded physical timings')
    if type(native.get('worker_total_ms'))is not int or not 0<=native['worker_total_ms']<=600000:raise SuiteError('invalid bounded worker timing')
    targets=obj(native.get('targets'),'targets');archive=obj(native.get('archived_cogs'),'archived COGs')
    if set(targets)!=set(archive):raise SuiteError('original COG archive inventory differs')
    for name,fact in targets.items():
        if name not in fixture.TARGETS:raise SuiteError('unknown exact SIEVE target')
        for key in ('full_pixel_and_mask_verification','cog_valid','independent_bfs_oracle_verified','original_coverage_verified','frozen_components_verified','classification_encoding_verified','nearest_overviews_verified','explicit_connectivity_verified','legal_zero_verified'):
            if fact.get(key)is not True:raise SuiteError('strict sieve physical evidence missing: '+key)
        if type(fact.get('size_bytes'))is not int or fact['size_bytes']<=0 or not isinstance(fact.get('sha256'),str)or not re.fullmatch('[0-9a-f]{64}',fact['sha256']):raise SuiteError('invalid physical COG size/hash')
        for key in ('valid_pixels','zero_pixels','negative_pixels'):
            if type(fact.get(key))is not int or not 0<=fact[key]<=fixture.WIDTH*fixture.HEIGHT:raise SuiteError('invalid sieve semantic count')
        if fact['zero_pixels']+fact['negative_pixels']>fact['valid_pixels']:raise SuiteError('signed counts exceed valid coverage')
        if name=='invalid.cog.tif'and fact['valid_pixels']:raise SuiteError('all-invalid sieve must stay NoData')
        if name!='invalid.cog.tif'and not fact['valid_pixels']:raise SuiteError('valid sieve coverage was discarded')
        if fact.get('has_overviews')is not True or type(fact.get('overview_count'))is not int or fact['overview_count']!=3:raise SuiteError('exact overview evidence differs')
        receipt=obj(archive[name],'original COG archive receipt')
        if type(receipt.get('size_bytes'))is not int or receipt!={'path':'sieve-cogs/'+name,'size_bytes':fact['size_bytes'],'sha256':fact['sha256']}:raise SuiteError('original COG archive byte identity differs')


def expected_lineage(bindings,target):
    if set(bindings)!={'input.source'}or any(not isinstance(v,str)or not v for v in bindings.values())or not isinstance(target,str)or not target:raise SuiteError('SIEVE requires exact role-bound source locators and one target')
    return {'schema_version':'addp.lineage-facts/v1','inputs':[{'port':p,'locator':bindings[p]}for p in sorted(bindings)],
        'outputs':[{'port':'output.save','locator':target,'write_mode':'create'}],
        'operations':[{'kind':'derive','operator':'raster_save','input_ports':sorted(bindings),'output_ports':['output.save']}]}


def validate_lineage(facts,bindings,target):
    lineage_observer.validate(facts,expected_lineage(bindings,target),public=False)


def _run_scenario(repository,env,client,progress,scope_hash,tenant,identity,physical_runner,diagnostic_runner,lineage_reader,
                  metadata,initializer,source_scan,source_scan_identity,engine,scopes,remaining,inventory_reader):
    full_checks=0;physical_calls=0
    directory = Path(env['ADDP_ONLINE_ARTIFACT_DIR'])
    items = {name: metadata.find(name) for name in fixture.SOURCES}
    sources = {name: scopes[name]+f'&item_id={items[name]["id"]}' for name in fixture.SOURCES}
    before = {name: metadata.snapshot(item['id']) for name,item in items.items()}
    base.immutable(directory/'source-meta-before.json', base.encoded(before))
    runtimes=array(client.request('GET','/api/v1/develop/workflow-engines',(200,)).payload,'workflow engines')
    selected=[r for r in runtimes if r.get('engine_type')=='geopython_workflow' and r.get('connection_status')=='online']
    if len(selected)!=1:raise SuiteError('expected exactly one online product GeoPython Runtime')
    runtime=positive(selected[0].get('id'),'Runtime engine')
    parent=f'addp://engine/{engine}/path/outputs?type=directory'
    cases,names,previous,scans=[],[],{},[]
    for name in fixture.TARGETS:
        case_index=len(cases)+1
        expectation=fixture.artifact_expectation(name)
        target=f'addp://engine/{engine}/path/outputs/{name}?type=file'
        with progress.stage('execution',case_index):
            with progress.measure('submit_wait'):
                workflow=definition(sources,parent,name)
                identifier=raster.submit(client,runtime,workflow)
                execution=raster.wait_execution(client,'develop',identifier,remaining())
            inputs=case_inputs(name)
            with progress.measure('internal_lineage'):
                evidence=lineage_observer.collect(env,SUITE,identifier,name,expected_lineage(source_bindings(sources,name),target),execution,
                                                   tenant,int(identity['principal_id']),workflow,lineage_reader)
            facts,scan=validate_success(execution,[sources[n] for n in inputs],target,'create',expectation,resource_type='file')
            lineage_observer.validate(facts,expected_lineage(source_bindings(sources,name),target),public=True)
            if scan in scans:raise SuiteError('automatic output scans must be distinct')
            scans.append(scan)
        with progress.stage('automatic_scan',case_index):
            scanned=raster.wait_execution(client,'meta',scan,remaining())
            scan_identity=validate_scan(scanned,scan,identifier,tenant,int(identity['principal_id']),engine)
            monitor=obj(client.request('GET',f'/api/v1/monitor/executions/by-execution-id/{identifier}',(200,)).payload,'Monitor execution')
            if monitor.get('status')!='success' or monitor.get('module')!='develop' or obj(monitor.get('metadata'),'Monitor metadata').get('lineage_facts')!=facts:
                raise SuiteError('Monitor status, owner or lineage differs')
        with progress.stage('physical',case_index):
            names.append(name)
            with progress.measure('physical_verify_archive'):
                native=physical_runner(repository,env,names);check_physical(native,previous,scope_hash);previous=native['targets'].copy()
            progress.physical_profile(native);full_checks+=len(names);physical_calls+=1
            with progress.measure('metadata'):
                target_item=metadata.find('outputs/'+name,binding={'execution':identifier,'scan':scan,'locator':target})
                item=metadata.snapshot(target_item['id'])
                validate_target_item(item,expectation,native['targets'][name])
                artifact=obj(obj(execution['metadata'].get('result'),'result').get('final_result'),'artifact')
                sizes=raster.strict_sizes(artifact,native['targets'][name],item,name)
        cases.append({'name':name,'execution_id':identifier,'automatic_scan_execution_id':scan,'target_locator':target,
            'target_item_id':item['id'],'size_evidence':sizes,'physical':native['targets'][name],
            'lineage':[],'lineage_evidence':evidence,'scan_identity':scan_identity,'monitor_verified':True})
    # Preserve every exact relation check, but let the ordinary collector work
    # while the other independent success chains run, rather than one tick each.
    for case_index,case in enumerate(cases,1):
        with progress.stage('lineage',case_index):
            case['lineage']=[raster.wait_lineage(client,items[n]['id'],case['target_item_id'],case['execution_id'],remaining())
                             for n in case_inputs(case['name'])]
    view.check_scan_inventory(client,initializer,source_scan,scans)
    known_executions=[case['execution_id'] for case in cases]
    failures=[]
    old_edges={name:source_edges(client,item['id']) for name,item in items.items()}
    for problem in FAILURES:
        for language in ('zh-cn','en'):
            with progress.stage('negative',len(failures)+1):
                dag = definition(sources,parent,'four.cog.tif',invalid=problem,language=language)
                failure = {'problem':problem,'language':language,'no_publication_or_scan_or_lineage':True}
                if problem in ENTRY_PARAMETERS:
                    raw = base.reject_workflow_parameter(client,runtime,dag,'sieve',ENTRY_PARAMETERS[problem],
                                                         language,min(180,max(1,int(remaining()))))
                    inventory_reader(env,tenant,known_executions)
                    receipt = base.immutable(directory/f'entry-{problem}-{language}.json',raw)
                    failure.update(rejection_stage='develop_entry',no_execution_created=True,
                                   submission={**receipt,'http_status':400})
                else:
                    with progress.measure('submit_wait'):
                        identifier=raster.submit(SubmittedLanguageClient(client,language),runtime,dag)
                        failed=raster.wait_execution(client,'develop',identifier,remaining(),expected='failed')
                    if obj(failed.get('error_details'),'failed error').get('category')!='execution_failed':
                        raise SuiteError('classification sieve failure has the wrong error category')
                    with progress.measure('diagnostic'):
                        diagnostic=diagnostic_runner(repository,env,identifier,problem,language,remaining())
                    with progress.measure('monitor_query'):
                        observed=obj(client.request('GET',f'/api/v1/monitor/executions/by-execution-id/{identifier}',(200,)).payload,'failed Monitor execution')
                        if (observed.get('status')!='failed' or observed.get('module')!='develop'
                            or obj(observed.get('error_details'),'Monitor failure').get('category')!='execution_failed'
                            or obj(observed.get('metadata'),'failed Monitor metadata').get('lineage_facts',{}).get('outputs')):
                            raise SuiteError('Monitor failed status/category or absence of output lineage differs')
                        opposite=SubmittedLanguageClient(client,'en' if language=='zh-cn' else 'zh-cn')
                        queried=raster.wait_execution(opposite,'develop',identifier,remaining(),expected='failed')
                        if any(queried.get(key)!=failed.get(key) for key in ('error_msg','error_details','execution_config')):
                            raise SuiteError('query language rewrote stored failure')
                    with progress.measure('absence_checks'):
                        failed_result=obj(failed.get('metadata'),'failed metadata').get('result')
                        if failed_result is not None:failed_result=obj(failed_result,'failed result')
                        if failed.get('outputs') or (failed_result is not None and failed_result.get('meta_scan_runs')):
                            raise SuiteError('invalid parameter published a target or automatic scan')
                        if failed.get('metadata',{}).get('lineage_facts',{}).get('outputs'):
                            raise SuiteError('invalid parameter published output lineage')
                    known_executions.append(identifier)
                    failure.update(rejection_stage='analysis_node',execution_id=identifier,status='failed',
                                   monitor_verified=True,query_language_did_not_rewrite_failure=True,diagnostic=diagnostic)
                view.check_scan_inventory(client,initializer,source_scan,scans)
                if any(source_edges(client,item['id'])!=old_edges[name] for name,item in items.items()):
                    raise SuiteError('invalid parameter added derived lineage')
                with progress.measure('physical_verify_archive'):
                    native=physical_runner(repository,env,names);check_physical(native,previous,scope_hash)
                progress.physical_profile(native);full_checks+=len(names);physical_calls+=1
                failures.append(failure)
    inventory_reader(env,tenant,known_executions)
    if len(known_executions)!=26 or sum(f['rejection_stage']=='develop_entry' for f in failures)!=8:
        raise SuiteError('expected eight entry refusals and twenty rejected sieve executions')
    with progress.stage('source_metadata'):
        after = {name:metadata.snapshot(item['id']) for name,item in items.items()}
        base.immutable(directory/'source-meta-after.json',base.encoded(after))
        if after != before:
            raise SuiteError('source metadata changed')
        with progress.measure('archive_receipts'):lineage_observer.verify_archive(env,SUITE,cases)
    if full_checks!=189 or physical_calls!=34:raise SuiteError('all 34 calls and 189 full target checks are required')
    return {'schema_version':'addp.'+SUITE+'/v1','suite':SUITE,'result':'passed','run_id':env['ADDP_ONLINE_TEST_RUN_ID'],
        'identity':identity,'sources':sources,'source_scan_execution_id':source_scan,'source_scan_identity':source_scan_identity,'metadata_evidence':metadata.path.name,'source_unchanged':True,
        'cases':cases,'failed_parameters':failures,'full_target_checks':full_checks,'physical_verification_calls':physical_calls,
        'physical':native,'archived_cogs':native['archived_cogs'],'cleanup_boundary':'owned NFS export/directory and disposable deployment; no business DELETE acceptance'}


def run_scenario(repository,env,client,physical_runner=physical,diagnostic_runner=invalid_diagnostic,lineage_reader=lineage_observer.read_current,oracle_runner=fixture_call,*,inventory_reader=lineage_observer.check_execution_inventory):
    # Both first construction and cleanup run inside the unchanged business child budget.
    env=dict(env);progress=SieveProgress(env,SUITE);primary=None;cleanup_error=None;report=None;prepared=None
    deadline=float(env['ADDP_ONLINE_SIEVE_DEADLINE'])
    if env.get('ADDP_ONLINE_TEST_TIMEOUT_SECONDS')!='600' or not 0<deadline-time.monotonic()<=600:
        raise SuiteError('sieve requires the original 600-second Hosted deadline')
    operation_deadline=deadline-45
    def remaining():
        left=operation_deadline-time.monotonic()
        if left<=0: raise SuiteError('sieve business budget exhausted')
        return left
    client=base.BudgetClient(client,remaining)
    producer_env={key:value for key,value in env.items() if key!='ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN'}
    producer_env['ADDP_ONLINE_SIEVE_PHASE_DEADLINE']=str(operation_deadline)
    metadata=None
    try:
        with progress.stage('identity'):
            tenant=positive(env['ADDP_ONLINE_TEST_TENANT_ID'],'tenant')
            if tenant<=1:raise SuiteError('raster classification sieve acceptance forbids the default tenant')
            identity=raster.validate_identity(client,tenant,required_permissions=raster.EDITOR_PERMISSIONS)
        with progress.stage('oracle_prepare'):
            prepared=obj(oracle_runner(repository,producer_env,'prepare-oracle'),'oracle preparation')
            for key in ('scope_sha256','anchor_sha256'):
                if not isinstance(prepared.get(key),str)or not re.fullmatch('[0-9a-f]{64}',prepared[key]):raise SuiteError('invalid frozen oracle identity')
            if type(prepared.get('expected_array_count'))is not int or prepared['expected_array_count']!=6:raise SuiteError('oracle requires six independent arrays')
            if type(prepared.get('cache_bytes'))is not int or not 6*fixture.WIDTH*fixture.HEIGHT*8<prepared['cache_bytes']<6*(fixture.WIDTH*fixture.HEIGHT*8+1024):raise SuiteError('oracle byte bound differs')
            build=obj(prepared.get('timing_ms'),'oracle prepare timings')
            if set(build)!={'expected_build_ms','cache_write_ms'}or any(type(v)is not int or not 0<=v<=600000 for v in build.values()):raise SuiteError('oracle preparation timings differ')
            producer_env['ADDP_ONLINE_SIEVE_ORACLE_ANCHOR_SHA256']=prepared['anchor_sha256']
        engine=positive(env['ADDP_ONLINE_SIEVE_NFS_ENGINE_ID'],'NFS engine')
        scopes={name:f'addp://engine/{engine}/path/{name}?type=file' for name in fixture.SOURCES}
        with progress.stage('source_scan'):
            initializer,source_identity=view.source_scan_client(env,client,identity,remaining)
            scan=support.wait_for_meta_scan(initializer,engine,operation_deadline,scope={'targets':list(scopes.values())})
            scanned=raster.wait_execution(initializer,'meta',scan,remaining())
            scan_identity=validate_scan(scanned,scan,None,tenant,int(source_identity['principal_id']),engine)
            base.immutable(Path(env['ADDP_ONLINE_ARTIFACT_DIR'])/'meta-source-scan.json',base.encoded(scanned))
            view.check_scan_inventory(client,initializer,scan,[])
            metadata=PreparedMetadata(env,client,engine,identity,scan,remaining,grant_remaining=lambda:deadline-time.monotonic())
        report=_run_scenario(repository,producer_env,client,progress,prepared['scope_sha256'],tenant,identity,
                             physical_runner,diagnostic_runner,lineage_reader,metadata,initializer,scan,scan_identity,
                             engine,scopes,remaining,inventory_reader)
    except BaseException as error:primary=error
    finally:
        operation_deadline=deadline
        producer_env['ADDP_ONLINE_SIEVE_PHASE_DEADLINE']=str(deadline)
        if metadata is not None:
            try: metadata.cleanup()
            except BaseException as error: cleanup_error=error
        try:
            with progress.stage('oracle_cleanup'):
                removed=obj(oracle_runner(repository,producer_env,'cleanup-oracle'),'oracle cleanup')
                if removed.get('oracle_cache_removed')is not True:raise SuiteError('oracle cleanup proof missing')
        except BaseException as error:
            cleanup_error=error if cleanup_error is None else SuiteError(f"metadata and oracle cleanup failed: {cleanup_error}; {error}")
    if primary is not None:
        if cleanup_error is not None:
            detail=str(primary)if isinstance(primary,SuiteError)else type(primary).__name__
            raise SuiteError(detail+'; oracle cleanup also failed: '+type(cleanup_error).__name__)from primary
        raise primary
    if cleanup_error is not None:raise cleanup_error
    remaining()
    verify_metadata_receipts(metadata.report,{item['fingerprint'] for item in metadata.items.values()})
    report['oracle_cache']={'preparation':prepared,'removed':True,'verification_calls':report['physical_verification_calls'],'full_target_checks':report['full_target_checks']}
    report['stage_progress']=progress.finish();return report


def main():
    env=dict(os.environ)
    report=run_scenario(Path(__file__).resolve().parents[2],env,
        DiagnosticClient(env['GATEWAY_URL'],env['ADDP_ONLINE_TEST_USER_ACCESS_TOKEN'],30,env['ADDP_ONLINE_ARTIFACT_DIR']))
    if len(report['cases'])!=6 or len(report['failed_parameters'])!=28 or len(report['archived_cogs'])!=6:raise SuiteError('incomplete fixed SIEVE matrix')
    (Path(env['ADDP_ONLINE_ARTIFACT_DIR'])/'sieve-persistence.json').write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n')
    print(json.dumps(report,ensure_ascii=False,sort_keys=True))


if __name__=='__main__':
    try:main()
    except Exception as error:
        print(f'Raster classification sieve persistence acceptance failed: {error if isinstance(error,SuiteError) else type(error).__name__}',file=sys.stderr)
        raise SystemExit(1)
