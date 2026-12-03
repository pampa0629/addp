#!/usr/bin/env python3
"""Sixteen complete COGs, 36 exact failures, 712 real COG rereads, fixed 600s."""
from __future__ import annotations
import copy
from dataclasses import dataclass
from datetime import datetime, timedelta, timezone
import hashlib
import importlib
import json
import math
import os
from pathlib import Path
import re
import subprocess
import sys
import time

base = importlib.import_module('scripts.test.raster-statistics-percentile-workflow-online')
fixture = importlib.import_module('business.scripts.online-raster-interpolate-idw-fixture')
lineage = importlib.import_module('scripts.utils.online_raster_lineage')
def source_edges(client, identifier):
    graph = obj(client.request('GET', f'/api/v1/meta/lineage/graph?subject_kind=data_item&item_id={identifier}&direction=downstream', (200,)).payload, 'source graph')
    if graph.get('truncated') is not False: raise SuiteError('source graph is incomplete')
    return sorted(json.dumps(edge, sort_keys=True) for edge in array(graph.get('edges'), 'edges')
                  if edge.get('status') == 'active' and edge.get('relation_kind') == 'derive')
raster, support, readonly = base.raster, base.support, base.readonly
obj, array, positive, SuiteError = base.obj, base.array, base.positive, base.SuiteError
SUITE, FAILURES = fixture.SUITE, fixture.FAILURES
SubmittedLanguageClient, BudgetClient = base.SubmittedLanguageClient, base.BudgetClient
encoded, immutable, archive_response = base.encoded, base.immutable, base.archive_response
MESSAGE_GROUPS = {'radius': ('IDW搜索半径必须为有限正米数且不能为布尔值', 'IDW search radius must be a finite positive number of metres, excluding booleans'), 'field': ('IDW必须显式选择一个现有非几何数值字段', 'IDW requires an explicit existing non-geometry numeric field'), 'value': ('IDW样本必须为有限非布尔实数，整数须能由Float64精确表示', 'IDW samples must be finite non-boolean real numbers with integers exactly representable as Float64'), 'duplicate': ('IDW不允许重复XY坐标，包括相同数值的重复点', 'IDW forbids duplicate XY coordinates, including duplicate points with equal values'), 'geometry': ('IDW仅接受非空、有效、有限XY的二维Point', 'IDW requires non-empty valid finite XY two-dimensional Points'), 'crs': ('IDW点和模板必须具有相同的明确二维投影CRS及相同已知水平线性单位', 'IDW points and template must share an explicit two-dimensional projected CRS with equal known horizontal linear units')}
CASES_BY_CAUSE = {
    'radius': ('radius_zero', 'radius_negative', 'radius_boolean', 'radius_string',),
    'field': ('field_missing', 'field_geometry',),
    'value': ('value_null', 'value_string', 'value_unsafe',),
    'duplicate': ('duplicate_equal', 'duplicate_different', 'duplicate_outside',),
    'geometry': ('null_geometry', 'line', 'multipoint', 'z_point',),
    'crs': ('different_crs', 'geographic',),
}
CAUSES = {case: cause for cause, cases in CASES_BY_CAUSE.items() for case in cases}
MESSAGES = {case: MESSAGE_GROUPS[cause] for case, cause in CAUSES.items()}

ENTRY_PARAMETERS = {
    'radius_boolean': 'radius_metres',
    'radius_string': 'radius_metres',
}


class DiagnosticClient(base.DiagnosticClient):
    diagnostic_name = 'raster-interpolate-idw-submission-error.json'
    diagnostic_schema = 'addp.raster-interpolate-idw-submission-diagnostic/v1'

def case_inputs(name):return [fixture.CASES[name][1],fixture.CASES[name][0]]
def definition(sources,parent,name,*,invalid=None,language='zh-cn'):
 if name not in fixture.CASES or invalid not in(None,*FAILURES)or language not in('zh-cn','en')or(invalid and name!='base.cog.tif'):raise SuiteError('unknown exact IDW case')
 template,points,radius=fixture.CASES[name]
 if invalid in FAILURES and invalid+'.gpkg'in fixture.VECTORS:points=invalid+'.gpkg'
 if invalid=='geographic':template='geographic.tif'
 tasks=[{'id':'reference','operator':'raster_load','depends_on':[],'params':{'locator':sources[template]}},
        {'id':'points','operator':'load','depends_on':[],'params':{'locator':sources[points]}}]
 params={'input_gdf':{'$ref':'points'},'reference_raster':{'$ref':'reference'},'field':'height_value','radius_metres':radius}
 if invalid and invalid.startswith('radius_'):params['radius_metres']={'radius_zero':0,'radius_negative':-1,'radius_boolean':True,'radius_string':'1'}[invalid]
 if invalid in('field_missing','field_geometry'):params['field']='absent'if invalid=='field_missing'else'shape'
 tasks.append({'id':'interpolate','operator':'raster_interpolate_idw','depends_on':['reference','points'],'params':params})
 tasks.append({'id':'save','operator':'raster_save','depends_on':['interpolate'],'params':{'input_raster':{'$ref':'interpolate'},'target_parent_locator':parent,'target_name':f'failed-{invalid}-{language}.cog.tif'if invalid else name,'write_mode':'create','profile':'cog','blocksize':128,'overview_resampling':'nearest'}})
 return {'tasks':tasks}

def expected_lineage(sources,name,target):
 inputs=[{'port':'input.'+role,'locator':sources[source]}for role,source in zip(('points','reference'),case_inputs(name))]
 return {'schema_version':'addp.lineage-facts/v1','inputs':inputs,'outputs':[{'port':'output.save','locator':target,'write_mode':'create'}],
 'operations':[{'kind':'derive','operator':'raster_save','input_ports':[v['port']for v in inputs],'output_ports':['output.save']}]}

validate_target_item = raster.validate_target_item

artifact_expectation = fixture.artifact_expectation

def check_physical(value,sources,previous,anchor,names):
 if (value.get('publication_staging_empty') is not True or type(value.get('runtime_business_mounts')) is not int or value['runtime_business_mounts'] != 0 or value.get('runtime_workspaces_removed')is not True or value.get('full_source_pixels_verified')is not True or value.get('full_source_vectors_verified')is not True or value.get('sources')!=sources or set(obj(value.get('targets'),'targets'))!=set(names) or type(value.get('full_cog_checks'))is not int or value['full_cog_checks']!=len(names) or value.get('oracle_sha256')!=anchor):raise SuiteError('complete source/COG/count/cleanup/oracle proof differs')
 oracle=obj(value.get('archived_oracle'),'original oracle')
 if set(oracle)!={fixture.ORACLE}or oracle[fixture.ORACLE].get('sha256')!=anchor or oracle[fixture.ORACLE].get('path')!='raster-interpolate-idw-oracle/'+fixture.ORACLE or type(oracle[fixture.ORACLE].get('size_bytes'))is not int or oracle[fixture.ORACLE]['size_bytes']<=0:raise SuiteError('frozen independent oracle archive differs')
 archives=obj(value.get('archived_cogs'),'original COGs')
 if set(archives)!=set(names)or set(obj(value.get('archived_sources'),'original sources'))!=set(fixture.SOURCES):raise SuiteError('archive inventory differs')
 for n,fact in sources.items():
  if type(fact.get('size_bytes'))is not int or fact['size_bytes']<=0 or not isinstance(fact.get('sha256'),str)or not re.fullmatch('[0-9a-f]{64}',fact['sha256'])or value['archived_sources'][n]!={'path':'raster-interpolate-idw-sources/'+n,**fact}:raise SuiteError('source original size/hash differs')
 flags=('cog_valid','full_pixel_and_mask_verification','independent_scalar_oracle_verified','template_mask_ignored_verified','nearest_overviews_verified','legal_zero_verified')
 for n,fact in value['targets'].items():
  if any(fact.get(k)is not True for k in flags)or type(fact.get('size_bytes'))is not int or fact['size_bytes']<=0 or not isinstance(fact.get('sha256'),str)or not re.fullmatch('[0-9a-f]{64}',fact['sha256'])or type(fact.get('overview_count'))is not int or fact['overview_count']!=fixture.overview_count(n) or fact.get('has_overviews')is not bool(fixture.overview_count(n)) or archives[n]!={'path':'raster-interpolate-idw-cogs/'+n,**{k:fact[k]for k in('size_bytes','sha256')}}:raise SuiteError('complete original COG/overview/size/hash differs')
  if n in previous and fact!=previous[n]:raise SuiteError('previous complete COG changed')

def fixture_call(repository, env, action, names, timeout):
    if action not in ('oracle', 'verify', 'cleanup-oracle'): raise SuiteError('unknown oracle action')
    result = subprocess.run([sys.executable, 'business/scripts/online-raster-interpolate-idw-fixture.py', action, *names],
                            cwd=repository, env=dict(env), capture_output=True, text=True, timeout=min(150, timeout))
    if result.returncode: raise SuiteError('independent IDW COG verification failed: '+result.stderr[-1000:])
    return obj(json.loads(result.stdout), 'IDW physical evidence')

def current(execution, identity, identifier, dag, runtime, language, status):
    readonly.actor(execution, identity, 'develop'); readonly.execution_snapshot(execution, dag, runtime)
    if 'tenant_id' in execution:
        raise SuiteError('public Develop receipt exposes tenant_id')
    if (execution.get('execution_id') != identifier or execution.get('task_type') != 'workflow'
        or execution.get('status') != status or execution['execution_config'].get('display_language') != language):
        raise SuiteError('current execution identity/status/language differs')



sampling = importlib.import_module('scripts.test.raster-sample-points-persistence-online')
registration, online_api = sampling.registration, sampling.online_api

def validate_publication(execution, engine, name, target, *, expected_artifact=artifact_expectation):
    resource = {'locator': target, 'type': 'file', 'write_mode': 'create'}
    produced = {'task_id': 'save', 'engine_id': engine, 'path': ['outputs', name], **resource}
    metadata = obj(execution.get('metadata'), 'Develop metadata')
    result = obj(metadata.get('result'), 'Develop result')
    if (execution.get('outputs') != {'save': {'resource': resource}}
        or result.get('produced_targets') != [produced] or 'meta_scan_runs' in result):
        raise SuiteError('approved COG and produced target differ')
    artifact = obj(result.get('final_result'), 'COG declaration')
    raster.validate_raster_artifact(artifact, expected_artifact(name))
    return obj(metadata.get('lineage_facts'), 'lineage facts'), artifact


@dataclass(frozen=True)
class COGPublicationMatrix:
    failure_target: str
    successes: int
    rejections: int
    entry_rejections: int
    full_checks: int
    physical_calls: int
    terminal_responses: int


def run_protected_cog_scenario(repository, env, client, *, fixture, matrix, definition, node_id, operator_id,
                               expected_lineage, case_inputs, check_physical, entry_parameters,
                               causes, messages, physical_runner, lineage_reader, failed_reader,
                               inventory_reader):
    suite = fixture.SUITE
    env = dict(env); started = time.monotonic(); budget = float(env.get('ADDP_ONLINE_TEST_TIMEOUT_SECONDS', '600'))
    if not math.isfinite(budget) or budget != 600: raise SuiteError('COG business budget must be exactly 600 seconds')
    source_expiry = (datetime.now(timezone.utc) + timedelta(seconds=budget)).replace(microsecond=0)
    def cleanup_remaining():
        left = budget-(time.monotonic()-started)
        if left <= 0: raise SuiteError('COG business budget exhausted')
        return left
    def remaining():
        left = cleanup_remaining()-50
        if left <= 0: raise SuiteError('COG business budget exhausted')
        return left
    client = BudgetClient(client, remaining); directory = Path(env['ADDP_ONLINE_ARTIFACT_DIR']); directory.mkdir(parents=True, exist_ok=True)
    responses = directory/(fixture.PREFIX.removeprefix('raster-').removeprefix('interpolate-')+'-terminal-responses')
    responses.mkdir()
    stages = []; primary = cleanup_error = report = publication = None
    def progress(status):
        evidence = {'suite': suite, 'result': status, 'budget_ms': 600000,
                    'elapsed_ms': round((time.monotonic()-started)*1000), 'stages': stages}
        if status == 'failed' and isinstance(primary, registration.MetadataGrantError):
            evidence['failure'] = registration.metadata_error_evidence(primary)
        (directory/(fixture.PREFIX+'-progress.json')).write_bytes(encoded(evidence))
    try:
        tenant = positive(env['ADDP_ONLINE_TEST_TENANT_ID'], 'tenant')
        if tenant <= 1: raise SuiteError('IDW acceptance forbids default tenant')
        identity = raster.validate_identity(client, tenant, required_permissions=raster.EDITOR_PERMISSIONS)
        engine = positive(env['ADDP_ONLINE_'+fixture.PREFIX.upper().replace('-', '_')+'_NFS_ENGINE_ID'], 'NFS engine')
        scopes = {name: f'addp://engine/{engine}/path/{name}?type=file' for name in fixture.SOURCES}
        principal = int(identity['principal_id'])
        publication = sampling.SamplingFilePublication(env, client, tenant, principal, engine, directory, remaining, cleanup_remaining, fixture, result_format="tiff")
        scan = publication.prepare(scopes, expires_at=source_expiry)
        items = {name: support.find_fixture_item(client, engine, name, 'COG source') for name in fixture.SOURCES}
        sources = {name: scopes[name]+f'&item_id={items[name]["id"]}' for name in fixture.SOURCES}
        source_scan_identity = base.validate_scan(raster.wait_execution(publication.issuer, 'meta', scan, remaining()), scan, None, tenant, int(publication.grants.operator), engine)
        source_snapshots = {name: publication.meta_snapshot(item['id'], name, 'basic') for name, item in items.items()}
        before = {name: visible for name, (visible, _) in source_snapshots.items()}
        source_facts_before = {name: facts for name, (_, facts) in source_snapshots.items()}
        immutable(directory/'source-meta-before.json', encoded(before))
        immutable(directory/'source-meta-facts-before.json', encoded(source_facts_before))
        selected = [v for v in array(client.request('GET', '/api/v1/develop/workflow-engines', (200,)).payload, 'runtimes')
                    if v.get('engine_type') == 'geopython_workflow' and v.get('connection_status') == 'online']
        if len(selected) != 1: raise SuiteError('exactly one same-source product Runtime is required')
        runtime = positive(selected[0].get('id'), 'Runtime'); parent = f'addp://engine/{engine}/path/outputs?type=directory'
        baseline = physical_runner(repository, env, 'oracle', [], remaining()); remaining()
        anchor = baseline.get('oracle_sha256'); expected = obj(baseline.get('expectations'), 'independent expectations')
        if set(expected) != set(fixture.CASES) or not isinstance(anchor, str) or not re.fullmatch('[0-9a-f]{64}', anchor): raise SuiteError('complete frozen independent expectations required')
        expected = copy.deepcopy(expected); env['ADDP_ONLINE_'+fixture.PREFIX.upper().replace('-', '_')+'_ORACLE_SHA256'] = anchor
        immutable(directory/(fixture.PREFIX+'-expectations.json'), encoded(expected))
        check_physical(baseline, baseline.get('sources'), {}, anchor, [])
        for name in fixture.SOURCES:
            if source_facts_before[name]['size_bytes'] != baseline['sources'][name]['size_bytes']:
                raise SuiteError(f'physical/Meta source size differs for {name}')
        publication.check_scan_inventory([scan], [], 'unexpected source initialization scan')
        physical_calls, full_checks = 1, 0; cases, failures, names, scans, previous = [], [], [], [], {}
        for index, name in enumerate(fixture.CASES, 1):
            stages.append({'case': name, 'status': 'running'}); progress('running')
            language = 'zh-cn' if index % 2 else 'en'; dag = definition(sources, parent, name); target = parent.replace('/outputs?type=directory', '/outputs/'+name+'?type=file')
            identifier = raster.submit(SubmittedLanguageClient(client, language), runtime, dag, execution_timeout=min(180, max(1, int(remaining()))))
            publication.approve(identifier, 'outputs/'+name)
            execution = base.archive_develop_terminal(client, identifier, remaining(), responses, f'{index:02}-develop'); current(execution, identity, identifier, dag, runtime, language, 'success')
            wanted = expected_lineage(sources, name, target)
            evidence = lineage.collect(env, suite, identifier, name, wanted, execution, tenant, int(identity['principal_id']), dag, lineage_reader); remaining()
            facts, artifact = validate_publication(execution, engine, name, target, expected_artifact=fixture.artifact_expectation)
            lineage.validate(facts, wanted, public=True)
            proof = publication.produced(identifier, 'outputs/'+name)
            output_scan = proof['scan_execution_id']
            if output_scan in scans: raise SuiteError('duplicate automatic COG scan')
            scans.append(output_scan)
            scanned = raster.wait_execution(client, 'meta', output_scan, remaining())
            scan_identity = base.validate_scan(scanned, output_scan, identifier, tenant, principal, engine)
            if scanned.get('source') != 'develop' or scanned['scan_context'].get('scan_depth') != 'basic':
                raise SuiteError('output identification did not use the formal production basic scan')
            monitor_response = client.request('GET', '/api/v1/monitor/executions/by-execution-id/'+identifier, (200,))
            archive_response(responses, f'{index:02}-monitor', monitor_response)
            monitor = monitor_response.payload
            readonly.actor(monitor, identity, 'develop')
            if monitor.get('execution_id') != identifier or 'tenant_id' in monitor or monitor.get('status') != 'success' or obj(monitor.get('metadata'), 'metadata').get('lineage_facts') != facts: raise SuiteError('Monitor current output lineage differs')
            names.append(name); native = physical_runner(repository, env, 'verify', names, remaining()); remaining()
            check_physical(native, baseline['sources'], previous, anchor, names); previous = copy.deepcopy(native['targets'])
            physical_calls += 1; full_checks += len(names)
            item0 = support.find_fixture_item(client, engine, 'outputs/'+name, 'COG')
            item, item_facts = publication.meta_snapshot(item0['id'], 'outputs/'+name, 'basic')
            sizes = raster.strict_sizes(artifact, native['targets'][name], item_facts, name)
            immutable(directory/('target-'+name+'-basic-public.json'), encoded(item))
            immutable(directory/('target-'+name+'-basic-meta.json'), encoded(item_facts))
            cases.append({'name': name, 'execution_id': identifier, 'target_item_id': item['id'], 'target_locator': target,
                          'size_evidence': sizes, 'automatic_scan_execution_id': output_scan, 'scan_identity': scan_identity, 'lineage_evidence': evidence, 'physical': native['targets'][name]})
            stages[-1]['status'] = 'passed'; progress('running')
        # The production scan binds the exact DataItem. One separate scoped
        # enrichment checks the raster's dimensions, COG profile and spatial facts.
        enriched = support.wait_for_meta_scan(publication.issuer, engine, time.monotonic()+remaining(),
            depth='deep', scope={'targets': [case['target_locator'] for case in cases]})
        enriched_identity = base.validate_scan(
            raster.wait_execution(publication.issuer, 'meta', enriched, remaining()), enriched, None,
            tenant, int(publication.grants.operator), engine)
        target_snapshots = {}
        for case in cases:
            name = case['name']
            item, item_facts = publication.meta_snapshot(case['target_item_id'], 'outputs/'+name, 'deep')
            target_snapshots[case['target_item_id']] = (item, item_facts)
            validate_target_item(item_facts, fixture.artifact_expectation(name), case['physical'])
            if item_facts['size_bytes'] != case['size_evidence']['data_item_size_bytes']:
                raise SuiteError('deep scan changed the registered COG size')
            immutable(directory/('target-'+name+'-public-before.json'), encoded(item))
            immutable(directory/('target-'+name+'-meta-before.json'), encoded(item_facts))
            case['lineage'] = [raster.wait_lineage(client, items[name]['id'], case['target_item_id'], case['execution_id'], remaining()) for name in case_inputs(case['name'])]
        preparation_scans = [scan, enriched]
        publication.check_scan_inventory(preparation_scans, scans, 'unexpected automatic scan inventory')
        edges = {name: source_edges(client, item['id']) for name, item in items.items()}
        known_executions = [case['execution_id'] for case in cases]
        for problem in fixture.FAILURES:
            for language in ('zh-cn', 'en'):
                stages.append({'problem': problem, 'language': language, 'status': 'running'}); progress('running')
                dag = definition(sources, parent, matrix.failure_target, invalid=problem, language=language)
                failure = {'problem': problem, 'language': language, 'no_publication_or_scan_or_lineage': True}
                parameter = entry_parameters.get(problem)
                if parameter is not None:
                    raw = base.reject_workflow_parameter(
                        client, runtime, dag, node_id, parameter, language, min(180, max(1, int(remaining())))
                    )
                    inventory_reader(env, tenant, known_executions)
                    remaining()
                    receipt = immutable(directory/f'entry-{problem}-{language}.json', raw)
                    failure.update(rejection_stage='develop_entry', no_execution_created=True,
                                   submission={**receipt, 'http_status': 400})
                else:
                    identifier = raster.submit(SubmittedLanguageClient(client, language), runtime, dag, execution_timeout=min(180, max(1, int(remaining()))))
                    known_executions.append(identifier)
                    publication.approve(identifier, 'outputs/'+dag['tasks'][-1]['params']['target_name'])
                    execution = base.archive_develop_terminal(client, identifier, remaining(), responses, f'failed-{problem}-{language}-develop', expected='failed'); current(execution, identity, identifier, dag, runtime, language, 'failed')
                    details = obj(execution.get('error_details'), 'Develop error details')
                    diagnostic = raster.surface_node_diagnostic(dag, node_id, operator_id, causes[problem])
                    if (details.get('category') != 'execution_failed' or details.get('code') != 'develop.workflow.invalid_params'
                        or encoded(details.get('diagnostic')) != encoded(diagnostic)):
                        raise SuiteError('wrong exact failure task/cause')
                    cause = messages[problem][language == 'en']
                    failed_identity = failed_reader(env, identifier, tenant, principal, dag, expected_message=cause)
                    if failed_identity.get('localized_message_matches') is not True:
                        raise SuiteError('stored raster node message differs from its submitted language')
                    remaining()
                    readonly.no_publication(execution)
                    monitor_response = client.request('GET', '/api/v1/monitor/executions/by-execution-id/'+identifier, (200,))
                    archive_response(responses, f'failed-{problem}-{language}-monitor', monitor_response)
                    monitor = monitor_response.payload
                    readonly.actor(monitor, identity, 'develop'); readonly.no_publication(monitor)
                    if monitor.get('execution_id') != identifier or 'tenant_id' in monitor or monitor.get('status') != 'failed' or encoded(obj(monitor.get('error_details'), 'Monitor error')) != encoded(details): raise SuiteError('Monitor failed identity/category differs')
                    queried = SubmittedLanguageClient(client, 'en' if language == 'zh-cn' else 'zh-cn').request('GET', '/api/v1/develop/executions/'+identifier, (200,)).payload
                    if base.stored_failure_snapshot(queried) != base.stored_failure_snapshot(execution):
                        raise SuiteError('query language rewrote stored failure')
                    failure.update(rejection_stage='analysis_node', execution_id=identifier,
                                   diagnostic=diagnostic, exact_cause=cause, internal_execution_identity=failed_identity)
                publication.check_scan_inventory(preparation_scans, scans, 'failed execution added scan')
                if any(source_edges(client, item['id']) != edges[name] for name, item in items.items()): raise SuiteError('failed execution added derived lineage')
                native = physical_runner(repository, env, 'verify', names, remaining()); remaining(); check_physical(native, baseline['sources'], previous, anchor, names)
                physical_calls += 1; full_checks += len(names)
                if parameter is None:
                    full_name = publication.unresolved[identifier]
                    if publication.grants.production_grant(
                        engine, full_name, identifier, file_format='tiff', expires_at=source_expiry) is not None:
                        raise SuiteError('failed execution produced an initial read Grant')
                    publication.unresolved.pop(identifier)
                failures.append(failure)
                stages[-1]['status'] = 'passed'; progress('running')
        inventory_reader(env, tenant, known_executions)
        remaining()
        if sum(failure['rejection_stage'] == 'develop_entry' for failure in failures) != matrix.entry_rejections:
            raise SuiteError('exact Develop entry rejection count differs')
        if (len(cases), len(failures), full_checks, physical_calls) != (
            matrix.successes, matrix.rejections, matrix.full_checks, matrix.physical_calls,
        ):
            raise SuiteError('fixed success, rejection, COG check or physical-call count differs')
        if len(list(responses.glob('*.json'))) != matrix.terminal_responses:
            raise SuiteError('exact Develop and Monitor terminal response inventory differs')
        targets_after = {case['target_item_id']: publication.meta_snapshot(case['target_item_id'], 'outputs/'+case['name'], 'deep')
                         for case in cases}
        immutable(directory/'target-public-after.json', encoded({key: visible for key, (visible, _) in targets_after.items()}))
        immutable(directory/'target-meta-after.json', encoded({key: facts for key, (_, facts) in targets_after.items()}))
        if targets_after != target_snapshots:
            raise SuiteError('target metadata changed')
        sources_after = {name: publication.meta_snapshot(item['id'], name, 'basic') for name, item in items.items()}
        immutable(directory/'source-meta-after.json', encoded({name: visible for name, (visible, _) in sources_after.items()}))
        immutable(directory/'source-meta-facts-after.json', encoded({name: facts for name, (_, facts) in sources_after.items()}))
        if sources_after != source_snapshots:
            raise SuiteError('source metadata changed')
        lineage.verify_archive(env, suite, cases); remaining()
        immutable(directory/(fixture.PREFIX+'-expectations.json'), encoded(expected))
        report = {'schema_version': 'addp.'+suite+'/v1', 'suite': suite, 'result': 'passed', 'identity': identity,
                  'run_id': env['ADDP_ONLINE_TEST_RUN_ID'], 'sources': sources, 'runtime_engine_id': runtime,
                  'source_scan_execution_id': scan, 'source_scan_identity': source_scan_identity, 'target_enrichment_scan': enriched_identity,
                  'cases': cases, 'failed_parameters': failures, 'full_target_checks': full_checks, 'physical_verification_calls': physical_calls,
                  'physical': native, 'archived_cogs': native['archived_cogs'], 'source_unchanged': True,'source_meta_unchanged':True,'target_meta_unchanged':True,'oracle_sha256': anchor}
    except BaseException as error: primary = error
    finally:
        try:
            if publication is not None:
                publication.close()
        except BaseException as error: cleanup_error = error
        try:
            removed = physical_runner(repository, env, 'cleanup-oracle', [], cleanup_remaining()); cleanup_remaining()
            if removed.get('oracle_cache_removed') is not True: raise SuiteError('oracle cleanup proof missing')
        except BaseException as error:
            if cleanup_error is None: cleanup_error = error
    if primary is not None:
        progress('failed')
        if cleanup_error is not None: raise SuiteError(str(primary)+'; grant or oracle cleanup also failed: '+type(cleanup_error).__name__) from primary
        raise primary
    if cleanup_error is not None: progress('failed'); raise cleanup_error
    if datetime.now(timezone.utc) >= source_expiry:
        progress('failed')
        raise SuiteError('source Grant cleanup was not confirmed before its expiry')
    report['oracle_cache_removed'] = True; report['grant_cleanup'] = publication.evidence['cleanup']
    cleanup_remaining(); progress('passed'); cleanup_remaining()
    report.update(elapsed_ms=round((time.monotonic()-started)*1000), business_budget_ms=600000)
    if report['elapsed_ms'] > 600000: raise SuiteError('business budget exceeded')
    return report

MATRIX = COGPublicationMatrix('base.cog.tif', successes=16, rejections=36, entry_rejections=4, full_checks=712, physical_calls=53, terminal_responses=96)


def run_scenario(repository, env, client, physical_runner=fixture_call, lineage_reader=lineage.read_current,
                 *, failed_reader=lineage.read_failed_execution,
                 inventory_reader=lineage.check_execution_inventory):
    return run_protected_cog_scenario(
        repository, env, client, fixture=fixture, matrix=MATRIX, definition=definition,
        node_id='interpolate', operator_id='raster_interpolate_idw',
        expected_lineage=expected_lineage, case_inputs=case_inputs, check_physical=check_physical,
        entry_parameters=ENTRY_PARAMETERS, causes=CAUSES, messages=MESSAGES,
        physical_runner=physical_runner, lineage_reader=lineage_reader, failed_reader=failed_reader,
        inventory_reader=inventory_reader,
    )


def main():
    env = dict(os.environ)
    report = run_scenario(Path(__file__).resolve().parents[2], env, DiagnosticClient(env['GATEWAY_URL'], env['ADDP_ONLINE_TEST_USER_ACCESS_TOKEN'], 30, env['ADDP_ONLINE_ARTIFACT_DIR']))
    (Path(env['ADDP_ONLINE_ARTIFACT_DIR'])/'raster-interpolate-idw-persistence.json').write_bytes(encoded(report)); print(json.dumps(report, ensure_ascii=False, sort_keys=True))

if __name__ == '__main__':
    try: main()
    except Exception as error:
        detail = str(error) if isinstance(error, (SuiteError, registration.MetadataGrantError)) else type(error).__name__
        print(f'IDW persistence acceptance failed: {detail}', file=sys.stderr); raise SystemExit(1)
