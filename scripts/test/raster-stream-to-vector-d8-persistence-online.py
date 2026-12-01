#!/usr/bin/env python3
"""Registered D8 streams -> complete GeoPackage -> exact automatic scan and current lineage."""
from __future__ import annotations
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
fixture=importlib.import_module('business.scripts.online-raster-stream-to-vector-d8-fixture')
scan_ids=importlib.import_module('scripts.test.vector-pmtiles-workflow-online').scan_ids
validate_scan=importlib.import_module('scripts.test.raster-nibble-capacity-online').validate_scan
source_edges=importlib.import_module('scripts.test.raster-disk-pressure-online').source_edges
support=raster.support
obj,array,positive,SuiteError=raster.obj,raster.array,raster.positive,raster.SuiteError
SUITE=fixture.SUITE
view=importlib.import_module('scripts.test.raster-viewshed-persistence-online')
CLEANUP_RESERVE_SECONDS=45


class PreparedMetadata(view.PreparedViewshedMetadata):
    prefix='stream-to-vector-d8'
    suite=SUITE
    fixture=fixture

    def file_contract(self,name):
        if name.endswith('.gpkg'):
            return 'container','geopackage',('single',)
        return super().file_contract(name)



class DiagnosticClient(rasterize.DiagnosticClient):
    diagnostic_name='stream-to-vector-d8-submission-error.json'
    diagnostic_schema='addp.raster-stream-to-vector-d8-submission-diagnostic/v1'


FAILURES=('isolated','mixed_isolated','break','mask_values','coverage','alignment','code','cycle','band','stream_band')
SubmittedLanguageClient=importlib.import_module('scripts.test.raster-disk-pressure-online').SubmittedLanguageClient


def case_inputs(name):
    direction,streams,*_=fixture.CASES[name]
    return [direction]+([streams] if streams else [])


def definition(sources,parent,name,*,invalid=None,language='zh-cn'):
    if language not in ('zh-cn','en') or name not in fixture.TARGETS or invalid not in (None,*FAILURES) or (invalid and name!='metre.gpkg'):
        raise SuiteError('unknown exact D8 stream vector case')
    direction,streams,band,stream_band,stage=fixture.CASES[name]
    if invalid:
        direction={'code':'code.tif','cycle':'cycle.tif'}.get(invalid,'directions.tif')
        streams={'break':'broken-streams.tif','mask_values':'nonbinary-streams.tif','coverage':'coverage-streams.tif','alignment':'shifted-streams.tif','code':'code-streams.tif','isolated':'isolated-streams.tif','mixed_isolated':'mixed-streams.tif'}.get(invalid,'streams.tif')
    tasks=[{'id':'source','operator':'raster_load','depends_on':[],'params':{'locator':sources[direction]}}]
    prior='source'
    if stage=='fill':
        tasks.append({'id':'fill','operator':'raster_fill_depressions','depends_on':[prior],
            'params':{'input_raster':{'$ref':prior},'band':band,'elevation_unit':'metre'}})
        prior='fill';band=1
    if stage in ('fill','direction'):
        tasks.append({'id':'direction','operator':'raster_flow_direction_d8','depends_on':[prior],
            'params':{'input_raster':{'$ref':prior},'band':band,'elevation_unit':'metre'}})
        prior='direction';band=1
    if streams:
        tasks.append({'id':'streams','operator':'raster_load','depends_on':[],'params':{'locator':sources[streams]}})
    else:
        tasks.extend([{'id':'accumulate','operator':'raster_flow_accumulation_d8','depends_on':[prior],
            'params':{'input_raster':{'$ref':prior},'band':band}},
            {'id':'streams','operator':'raster_reclassify','depends_on':['accumulate'],'params':{
                'input_raster':{'$ref':'accumulate'},'band':1,'rules':[{'min':None,'max':2,'class':0},{'min':2,'max':None,'class':1}]}}])
    tasks.append({'id':'lines','operator':'raster_stream_to_vector_d8','depends_on':[prior,'streams'],
        'params':{'input_raster':{'$ref':prior},'stream_raster':{'$ref':'streams'},'band':99 if invalid=='band' else band,
            'stream_band':99 if invalid=='stream_band' else stream_band}})
    tasks.append({'id':'save','operator':'save','depends_on':['lines'],
        'params':{'input_df':{'$ref':'lines'},'target_parent_locator':parent,
            'target_name':f'failed-{invalid}-{language}.gpkg' if invalid else name,'mode':'fail'}})
    return {'tasks':tasks}


MESSAGES={
    'isolated':('D8 河网转矢量线不支持孤立河网单像元，不能生成零长度线','D8 stream vectorization does not support isolated single stream cells; zero-length lines cannot be generated'),
    'mixed_isolated':('D8 河网转矢量线不支持孤立河网单像元，不能生成零长度线','D8 stream vectorization does not support isolated single stream cells; zero-length lines cannot be generated'),
    'break':('D8 河网转矢量线发现河网断流：非终点河网像元必须继续指向河网，不自动补线','D8 stream vectorization found a stream break: every nonterminal stream cell must continue to a stream cell; gaps are not filled automatically'),
    'mask_values':('D8 河网转矢量线的有效河网掩膜只允许0和1','D8 stream vectorization permits only 0 and 1 in the effective stream mask'),
    'coverage':('D8 河网转矢量线的流向与河网掩膜必须具有完全相同的有效覆盖，不能取交集或将缺失视为零','D8 stream vectorization requires exactly the same effective coverage for direction and stream mask; do not intersect coverage or treat missing cells as zero'),
    'alignment':('D8 河网转矢量线的流向与河网掩膜必须具有相同尺寸、完整仿射网格和等价CRS，请先显式对齐','D8 stream vectorization requires direction and stream mask to have the same dimensions, full affine grid and equivalent CRS; align explicitly'),
    'code':('D8 河网转矢量线遇到非法方向码，只允许0、1、2、4、8、16、32、64、128','D8 stream vectorization found an invalid direction code; only 0, 1, 2, 4, 8, 16, 32, 64, 128 are allowed'),
    'cycle':('D8 河网转矢量线检测到方向循环，整个工作流失败','D8 stream vectorization detected a direction cycle; the entire workflow fails'),
    'band':('D8 河网转矢量线必须显式选择有效的一基方向数据波段','D8 stream vectorization requires an explicit valid one-based direction band'),
    'stream_band':('D8 河网转矢量线必须显式选择有效的一基0／1河网掩膜数据波段','D8 stream vectorization requires an explicit valid one-based 0/1 stream-mask data band'),
}


def invalid_diagnostic(repository,env,identifier,problem,language,timeout):
    # Public safe projection hides computation causes. The exact owned execution
    # log must contain the submitted-language cause and the correct task stage.
    if problem not in MESSAGES or language not in ('zh-cn','en'):raise SuiteError('unknown D8 diagnostic')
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
                    and message.endswith('任务 lines 执行失败: '+cause)):
                    return {'execution_id':identifier,'task':'lines','cause':'invalid_'+problem,
                            'language':language,'source':'develop_runtime_log','exact_cause':cause}
        time.sleep(1)
    raise SuiteError('missing exact D8 task and submitted-language diagnostic')


def physical(repository,env,names,*,timeout=150):
    result=subprocess.run([sys.executable,'business/scripts/online-raster-stream-to-vector-d8-fixture.py','verify',*names],
        cwd=repository,env=dict(env),text=True,capture_output=True,timeout=min(150,timeout))
    if result.returncode:raise SuiteError('independent raster D8 stream vectorization physical verification failed: '+result.stderr[-1000:])
    return obj(json.loads(result.stdout),'raster D8 stream vectorization physical evidence')


vector_persistence=importlib.import_module('scripts.utils.online_vector_persistence')
validate_success=importlib.import_module('scripts.test.raster-zonal-statistics-persistence-online').validate_success
REQUIRED_PHYSICAL=('complete_geometry_attributes_verified','independent_edge_coverage_verified','downstream_centres_verified',
    'metre_lengths_verified','terminal_confluence_verified','link_id_order_verified','empty_schema_crs_verified')


def check_physical(native,previous,names):
    rasterize.check_physical(native,previous)
    targets=obj(native.get('targets'),'physical targets')
    sources = obj(native.get('sources'), 'physical sources')
    for files, wanted, key, prefix in (
        (sources, fixture.SOURCES, 'archived_sources', fixture.SOURCE_ARCHIVE),
        (targets, names, 'archived_geopackages', fixture.GEOPACKAGE_ARCHIVE),
    ):
        archive = obj(native.get(key), key)
        if set(files) != set(wanted) or set(archive) != set(wanted):
            raise SuiteError('exact source or GeoPackage archive inventory differs')
        for name, fact in files.items():
            size = positive(fact.get('size_bytes'), 'physical archive size')
            sha = fact.get('sha256')
            receipt = obj(archive[name], 'archive receipt')
            if (not isinstance(sha, str) or not re.fullmatch('[0-9a-f]{64}', sha)
                or positive(receipt.get('size_bytes'), 'archived size') != size
                or receipt != {'path': prefix+'/'+name, 'size_bytes': size, 'sha256': sha}):
                raise SuiteError('original source or GeoPackage archive size or SHA-256 differs')
    for name,fact in targets.items():
        if name not in fixture.CASES:raise SuiteError('unexpected physical vector output')
        if any(fact.get(key) is not True for key in REQUIRED_PHYSICAL):raise SuiteError('incomplete vector geometry/edge/attribute evidence')
        if fact.get('schema')!=[list(v) for v in fixture.SCHEMA] or fact.get('crs')!='EPSG:'+str(fixture.epsg(name)):
            raise SuiteError('typed vector schema or source CRS differs')
        for key in ('feature_count','edge_count','vertex_count'):
            if type(fact.get(key)) is not int or fact[key]<0:raise SuiteError('invalid vector counts')
        if fact['vertex_count']!=fact['edge_count']+fact['feature_count']:raise SuiteError('line vertex/edge conservation differs')
        if name in ('empty.gpkg','invalid.gpkg'):
            if any(fact[key]!=0 for key in ('feature_count','edge_count','vertex_count')):raise SuiteError('empty/all-invalid input emitted features')
        elif fact['feature_count']<1 or fact['edge_count']<fact['feature_count']:raise SuiteError('nonempty river omitted edges or emitted zero-length lines')
        skipped=fact.get('skipped_terminal_link_ids')
        if not isinstance(skipped,list) or any(type(v) is not int or v<=0 for v in skipped) or skipped!=sorted(set(skipped)):
            raise SuiteError('terminal-only segment evidence differs')
        if name in ('metre.gpkg','foot.gpkg','survey.gpkg') and 2 not in skipped:raise SuiteError('terminal confluence must reserve ID 2 without a feature')


def _run_scenario(repository,env,client,identity,tenant,physical_runner,diagnostic_runner,
                  prepare_metadata,operation_deadline,remaining):
    producer_env={key:value for key,value in env.items() if key!='ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN'}
    engine=positive(env['ADDP_ONLINE_STREAM_TO_VECTOR_D8_NFS_ENGINE_ID'],'NFS engine')
    scopes={name:f'addp://engine/{engine}/path/{name}?type=file' for name in fixture.SOURCES}
    initializer,source_identity=view.source_scan_client(env,client,identity,remaining)
    source_scan=support.wait_for_meta_scan(initializer,engine,operation_deadline,scope={'targets':list(scopes.values())})
    scanned=raster.wait_execution(initializer,'meta',source_scan,remaining())
    source_scan_identity=validate_scan(scanned,source_scan,None,tenant,int(source_identity['principal_id']),engine)
    directory=Path(env['ADDP_ONLINE_ARTIFACT_DIR'])
    view.immutable(directory/'meta-source-scan.json',view.encoded(scanned))
    view.check_scan_inventory(client,initializer,source_scan,[])
    metadata=prepare_metadata(engine,source_scan)
    items={name:metadata.find(name) for name in fixture.SOURCES}
    sources={name:scopes[name]+f'&item_id={items[name]["id"]}' for name in fixture.SOURCES}
    before={name:metadata.snapshot(item['id']) for name,item in items.items()}
    view.immutable(directory/'source-meta-before.json',view.encoded(before))
    runtimes=array(client.request('GET','/api/v1/develop/workflow-engines',(200,)).payload,'workflow engines')
    selected=[r for r in runtimes if r.get('engine_type')=='geopython_workflow' and r.get('connection_status')=='online']
    if len(selected)!=1:raise SuiteError('expected exactly one online product GeoPython Runtime')
    runtime=positive(selected[0].get('id'),'Runtime engine')
    parent=f'addp://engine/{engine}/path/outputs?type=directory'
    cases,names,previous,scans,target_meta=[],[],{},[],{}
    for name in fixture.TARGETS:
        target=f'addp://engine/{engine}/path/outputs/{name}?type=file'
        workflow=definition(sources,parent,name)
        language='zh-cn' if len(cases)%2==0 else 'en'
        identifier=raster.submit(SubmittedLanguageClient(client,language),runtime,workflow,
                                 execution_timeout=min(180,max(1,int(remaining()))))
        execution=raster.wait_execution(client,'develop',identifier,remaining())
        view.current(execution,identity,identifier,workflow,runtime,language,'success')
        inputs=case_inputs(name)
        facts,scan,result=validate_success(execution,[sources[n] for n in inputs],target)
        if isinstance(result.get('final_result'),dict) and result['final_result'].get('artifact_type')=='raster':
            raise SuiteError('vector save must not return RasterArtifact')
        if scan==source_scan or scan in scans:raise SuiteError('automatic output scans must be distinct')
        scans.append(scan)
        scanned=raster.wait_execution(client,'meta',scan,remaining())
        scan_identity=validate_scan(scanned,scan,identifier,tenant,int(identity['principal_id']),engine)
        monitor=obj(client.request('GET',f'/api/v1/monitor/executions/by-execution-id/{identifier}',(200,)).payload,'Monitor execution')
        view.readonly.actor(monitor,identity,'develop')
        if monitor.get('execution_id')!=identifier or monitor.get('status')!='success' or monitor.get('module')!='develop' or obj(monitor.get('metadata'),'Monitor metadata').get('lineage_facts')!=facts:
            raise SuiteError('Monitor status, owner or lineage differs')
        names.append(name);native=physical_runner(repository,producer_env,names,timeout=remaining());check_physical(native,previous,names);previous=native['targets'].copy()
        target_item=metadata.find('outputs/'+name,binding={'execution':identifier,'scan':scan,'locator':target})
        item=metadata.snapshot(target_item['id'])
        target_meta[item['id']]=item
        if not cases and (set(native['sources'])!=set(before) or any(
            type(before[n].get('size_bytes'))is not int or before[n]['size_bytes']!=fact['size_bytes']
            for n,fact in native['sources'].items())):
            raise SuiteError('D8 source physical and exact Meta sizes differ')
        sizes=vector_persistence.validate_item(item,native['targets'][name],name)
        lineage=[{'source_item_id':items[n]['id'],'target_item_id':item['id'],'execution_id':identifier} for n in inputs]
        cases.append({'name':name,'execution_id':identifier,'automatic_scan_execution_id':scan,'target_locator':target,
            'target_item_id':item['id'],'size_evidence':sizes,'physical':native['targets'][name],
            'lineage':lineage,'scan_identity':scan_identity,'monitor_verified':True})
    view.collect_public_lineage(client,[edge for case in cases for edge in case['lineage']],remaining)
    view.check_scan_inventory(client,initializer,source_scan,scans)
    before_scans=scan_ids(client)
    failures=[]
    old_edges={name:source_edges(client,item['id']) for name,item in items.items()}
    for problem in FAILURES:
        for language in ('zh-cn','en'):
            workflow=definition(sources,parent,'metre.gpkg',invalid=problem,language=language)
            identifier=raster.submit(SubmittedLanguageClient(client,language),runtime,workflow,
                                     execution_timeout=min(180,max(1,int(remaining()))))
            failed=raster.wait_execution(client,'develop',identifier,remaining(),expected='failed')
            view.current(failed,identity,identifier,workflow,runtime,language,'failed')
            if obj(failed.get('error_details'),'failed error').get('category')!='execution_failed':
                raise SuiteError('D8 stream vectorization failure has the wrong error category')
            diagnostic=diagnostic_runner(repository,producer_env,identifier,problem,language,remaining())
            observed=obj(client.request('GET',f'/api/v1/monitor/executions/by-execution-id/{identifier}',(200,)).payload,'failed Monitor execution')
            view.readonly.actor(observed,identity,'develop')
            if (observed.get('execution_id')!=identifier or observed.get('status')!='failed' or observed.get('module')!='develop'
                or obj(observed.get('error_details'),'Monitor failure').get('category')!='execution_failed'
                or obj(observed.get('metadata'),'failed Monitor metadata').get('lineage_facts',{}).get('outputs')):
                raise SuiteError('Monitor failed status/category or absence of output lineage differs')
            opposite=SubmittedLanguageClient(client,'en' if language=='zh-cn' else 'zh-cn')
            queried=raster.wait_execution(opposite,'develop',identifier,remaining(),expected='failed')
            if any(queried.get(key)!=failed.get(key) for key in ('error_msg','error_details','execution_config')):
                raise SuiteError('query language rewrote stored failure')
            failed_result=obj(failed.get('metadata'),'failed metadata').get('result')
            if failed_result is not None:failed_result=obj(failed_result,'failed result')
            if failed.get('outputs') or (failed_result is not None and failed_result.get('meta_scan_runs')):
                raise SuiteError('invalid parameter published a target or automatic scan')
            if scan_ids(client)!=before_scans:raise SuiteError('invalid parameter added a scan')
            if any(source_edges(client,item['id'])!=old_edges[name] for name,item in items.items()):
                raise SuiteError('invalid parameter added derived lineage')
            if failed.get('metadata',{}).get('lineage_facts',{}).get('outputs'):
                raise SuiteError('invalid parameter published output lineage')
            native=physical_runner(repository,producer_env,names,timeout=remaining());check_physical(native,previous,names)
            failures.append({'problem':problem,'language':language,'execution_id':identifier,'status':'failed','no_publication_or_scan_or_lineage':True,'monitor_verified':True,'query_language_did_not_rewrite_failure':True,'diagnostic':diagnostic})
    after={name:metadata.snapshot(item['id']) for name,item in items.items()}
    view.immutable(directory/'source-meta-after.json',view.encoded(after))
    if before!=after or {key:metadata.snapshot(key) for key in target_meta}!=target_meta:
        raise SuiteError('source or prior target metadata changed')
    view.check_scan_inventory(client,initializer,source_scan,scans)
    if (len(cases),len(failures))!=(8,20):
        raise SuiteError('exact D8 accumulation success and bilingual refusal counts differ')
    return {'schema_version':'addp.'+SUITE+'/v1','suite':SUITE,'result':'passed','run_id':env['ADDP_ONLINE_TEST_RUN_ID'],
        'identity':identity,'sources':sources,'source_scan_execution_id':source_scan,'source_scan_identity':source_scan_identity,
        'source_unchanged':True,'metadata_evidence':metadata.path.name,
        'cases':cases,'failed_parameters':failures,
        'physical':native,'cleanup_boundary':'owned NFS export/directory and disposable deployment; no business DELETE acceptance'}


def run_scenario(repository,env,client,physical_runner=physical,diagnostic_runner=invalid_diagnostic):
    deadline=float(env.get('ADDP_ONLINE_STREAM_TO_VECTOR_D8_DEADLINE','nan'))
    if env.get('ADDP_ONLINE_TEST_TIMEOUT_SECONDS','600')!='600' or not 0<deadline-time.monotonic()<=600:
        raise SuiteError('D8 watershed and stream topology require the fixed 600-second Online gate deadline')
    operation_deadline=deadline-CLEANUP_RESERVE_SECONDS

    def remaining():
        left=operation_deadline-time.monotonic()
        if left<=0:raise SuiteError('D8 watershed or stream phase budget exhausted')
        return left

    client=view.BudgetClient(client,remaining)
    tenant=positive(env['ADDP_ONLINE_TEST_TENANT_ID'],'tenant')
    if tenant<=1:raise SuiteError('raster D8 stream vectorization acceptance forbids the default tenant')
    identity=raster.validate_identity(client,tenant,required_permissions=raster.EDITOR_PERMISSIONS)
    metadata=None
    primary=None

    def prepare_metadata(engine,scan):
        nonlocal metadata
        metadata=PreparedMetadata(env,client,engine,identity,scan,remaining,grant_remaining=lambda:deadline-time.monotonic())
        return metadata

    try:
        report=_run_scenario(repository,env,client,identity,tenant,physical_runner,diagnostic_runner,
                             prepare_metadata,operation_deadline,remaining)
    except BaseException as failure:
        primary=failure
        raise
    finally:
        operation_deadline=deadline-1
        if metadata is not None:
            try:
                metadata.cleanup()
            except BaseException as failure:
                if primary is None:raise
                detail=str(primary) if isinstance(primary,SuiteError) else type(primary).__name__
                raise SuiteError(detail+'; metadata cleanup also failed: '+type(failure).__name__) from primary
    remaining()
    report['business_budget_ms']=600000
    report['elapsed_ms']=round((time.monotonic()-(deadline-600))*1000)
    return report


def main():
    env=dict(os.environ)
    report=run_scenario(Path(__file__).resolve().parents[2],env,
        DiagnosticClient(env['GATEWAY_URL'],env['ADDP_ONLINE_TEST_USER_ACCESS_TOKEN'],30,env['ADDP_ONLINE_ARTIFACT_DIR']))
    (Path(env['ADDP_ONLINE_ARTIFACT_DIR'])/'stream-to-vector-d8-persistence.json').write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n')
    print(json.dumps(report,ensure_ascii=False,sort_keys=True))


if __name__=='__main__':
    try:main()
    except Exception as error:
        print(f'Raster D8 stream vectorization persistence acceptance failed: {error if isinstance(error,SuiteError) else type(error).__name__}',file=sys.stderr)
        raise SystemExit(1)
