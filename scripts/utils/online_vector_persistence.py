"""Single acceptance path for raster-derived GeoPackage persistence."""
import copy
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass
from datetime import datetime, timedelta, timezone
import importlib
import math
from pathlib import Path
import re
import time
raster = importlib.import_module('scripts.test.raster-workflow-online')
support = raster.support
obj, array, positive, SuiteError = raster.obj, raster.array, raster.positive, raster.SuiteError


def validate_success(execution, source, target):
    metadata = obj(execution.get('metadata'), 'execution metadata')
    resource = {'locator': target, 'type': 'file', 'write_mode': 'replace'}
    if obj(obj(execution.get('outputs'), 'outputs').get('save'), 'save output').get('resource') != resource:
        raise SuiteError('vector stable file output differs')
    facts = obj(metadata.get('lineage_facts'), 'lineage facts')
    if (facts.get('schema_version') != 'addp.lineage-facts/v1'
        or [value.get('locator') for value in array(facts.get('inputs'), 'lineage inputs')] != [source]
        or [value.get('locator') for value in array(facts.get('outputs'), 'lineage outputs')] != [target]
        or facts['outputs'][0].get('write_mode') != 'replace'):
        raise SuiteError('vector resource lineage differs')
    scans = array(obj(metadata.get('result'), 'result').get('meta_scan_runs'), 'automatic scans')
    if len(scans) != 1 or scans[0].get('status') != 'submitted' or scans[0].get('target_locator') != target or not isinstance(scans[0].get('execution_id'), str) or not scans[0]['execution_id']:
        raise SuiteError('expected exactly one automatic scan of the precise output file')
    return facts, scans[0]['execution_id']


def validate_item(item, physical, name):
    size = item.get('size_bytes')
    if type(size) is not int or size <= 0 or type(physical.get('size_bytes')) is not int or size != physical['size_bytes'] or not item.get('scanned_at'):
        raise SuiteError('physical file and Meta sizes must be equal positive integers with a scan timestamp')
    attrs = obj(item.get('attributes'), 'GeoPackage attributes')
    descriptor = obj(attrs.get('item'), 'item facts')
    if any(descriptor.get(key) != value for key,value in {'layout': 'single', 'data_type': 'container', 'format': 'geopackage'}.items()):
        raise SuiteError('GeoPackage must be registered as one container file')
    types = obj(attrs.get('type_info'), 'type facts')
    children = array(obj(types.get('container'), 'container facts').get('children'), 'container children')
    layers = [entry for entry in children if entry.get('name') == physical['layer_name']]
    if (len(children) != 1 or len(layers) != 1 or layers[0].get('child_kind') != 'layer'
        or obj(layers[0].get('native'), 'layer native locator').get('table') != physical['layer_name']
        or 'table' in types or 'spatial' in obj(attrs.get('capabilities', {}), 'capabilities')):
        raise SuiteError('layer facts must remain inside the GeoPackage container boundary')
    if item.get('item_type') != 'file' or item.get('full_name') != 'outputs/' + name:
        raise SuiteError('GeoPackage file identity differs')
    return {'physical_size_bytes': size, 'meta_size_bytes': size, 'layer_name': physical['layer_name']}


def run_vector_scenario(repository, env, client, *, suite, targets, source_name, engine_env, definition, physical_runner):
    timeout = float(env.get('ADDP_ONLINE_TEST_TIMEOUT_SECONDS', '600'))
    tenant = positive(env['ADDP_ONLINE_TEST_TENANT_ID'], 'tenant')
    if tenant <= 1:
        raise SuiteError('vector persistence acceptance forbids the default tenant')
    identity = raster.validate_identity(client, tenant, required_permissions=raster.EDITOR_PERMISSIONS)
    engine = positive(env[engine_env], 'NFS engine')
    # File catalog paths are relative to the engine export, without its host path.
    source_scope = f'addp://engine/{engine}/path/{source_name}?type=file'
    source_scan = support.wait_for_meta_scan(client, engine, time.monotonic() + timeout,
                                            scope={'targets': [source_scope]})
    source = support.find_fixture_item(client, engine, source_name, 'raster source')
    source_locator = source_scope + f'&item_id={source["id"]}'
    source_before = client.request('GET', f'/api/v1/meta/items/{source["id"]}', (200,)).payload
    runtimes = array(client.request('GET', '/api/v1/develop/workflow-engines', (200,)).payload, 'workflow engines')
    selected = [entry for entry in runtimes if entry.get('engine_type') == 'geopython_workflow' and entry.get('connection_status') == 'online']
    if len(selected) != 1:
        raise SuiteError('expected exactly one online product GeoPython Runtime')
    runtime = positive(selected[0].get('id'), 'Runtime engine')
    parent = f'addp://engine/{engine}/path/outputs?type=directory'
    cases, names, previous, scans = [], [], {}, []
    for name in targets:
        target = f'addp://engine/{engine}/path/outputs/{name}?type=file'
        identifier = raster.submit(client, runtime, definition(source_locator, parent, name))
        execution = raster.wait_execution(client, 'develop', identifier, timeout)
        facts, scan = validate_success(execution, source_locator, target)
        if scan in scans:
            raise SuiteError('different files must have distinct automatic scan executions')
        scans.append(scan)
        scanned = raster.wait_execution(client, 'meta', scan, timeout)
        if (type(scanned.get('tenant_id')) is not int or scanned['tenant_id'] != tenant
            or type(scanned.get('triggered_by')) is not int or scanned['triggered_by'] != int(identity['principal_id'])):
            raise SuiteError('automatic scan did not retain the same tenant/user identity')
        monitor = obj(client.request('GET', f'/api/v1/monitor/executions/by-execution-id/{identifier}', (200,)).payload, 'Monitor execution')
        if monitor.get('status') != 'success' or monitor.get('module') != 'develop' or obj(monitor.get('metadata'), 'Monitor metadata').get('lineage_facts') != facts:
            raise SuiteError('Monitor owner, terminal status or lineage differs')
        names.append(name)
        native = physical_runner(repository, env, names)
        if native.get('runtime_workspaces_removed') is not True:
            raise SuiteError('Runtime execution workspace cleanup was not verified')
        for prior, digest in previous.items():
            if native['targets'].get(prior) != digest:
                raise SuiteError('later vector execution changed an earlier GeoPackage')
        previous = native['targets'].copy()
        item = support.find_fixture_item(client, engine, 'outputs/' + name, 'vector GeoPackage')
        item = obj(client.request('GET', f'/api/v1/meta/items/{item["id"]}', (200,)).payload, 'GeoPackage detail')
        sizes = validate_item(item, native['targets'][name], name)
        lineage = raster.wait_lineage(client, source['id'], item['id'], identifier, timeout)
        cases.append({'name': name, 'execution_id': identifier, 'automatic_scan_execution_id': scan,
            'target_locator': target, 'target_item_id': item['id'], 'size_evidence': sizes,
            'physical': native['targets'][name], 'lineage': lineage, 'monitor_verified': True})
    if client.request('GET', f'/api/v1/meta/items/{source["id"]}', (200,)).payload != source_before:
        raise SuiteError('source metadata changed during vector persistence')
    return {'schema_version': 'addp.' + suite + '/v1', 'suite': suite, 'result': 'passed',
        'run_id': env['ADDP_ONLINE_TEST_RUN_ID'],
        'identity': identity, 'source_locator': source_locator, 'source_item_id': source['id'],
        'source_scan_execution_id': source_scan, 'source_unchanged': True,
        'cases': cases, 'physical': native,
        'cleanup_boundary': 'owned NFS export/directory and disposable deployment; no business DELETE acceptance'}


@dataclass(frozen=True)
class ZonalPublicationMatrix:
    failure_case: str
    rejections: int
    entry_rejections: int
    full_checks: int
    physical_calls: int
    terminal_responses: int


def run_protected_zonal_scenario(repository, env, client, *, fixture, matrix, definition, case_inputs,
                                 expected_lineage, check_physical, validate_item, source_edges, current,
                                 entry_parameters, entry_issues, node_diagnostic, messages,
                                 physical_runner, lineage_reader, failed_reader, inventory_reader):
    '''Verify the approved, scanned and archived GeoPackage publication of a zonal matrix.'''
    base = importlib.import_module('scripts.test.raster-statistics-percentile-workflow-online')
    sampling = importlib.import_module('scripts.test.raster-sample-points-persistence-online')
    lineage = importlib.import_module('scripts.utils.online_raster_lineage')
    readonly = base.readonly
    SubmittedLanguageClient, BudgetClient = base.SubmittedLanguageClient, base.BudgetClient
    encoded, immutable, archive_response = base.encoded, base.immutable, base.archive_response
    suite, prefix = fixture.SUITE, fixture.PREFIX
    environment_prefix = 'ADDP_ONLINE_' + prefix.upper().replace('-', '_')
    env = dict(env); started = time.monotonic(); budget = float(env.get('ADDP_ONLINE_TEST_TIMEOUT_SECONDS', '600'))
    if not math.isfinite(budget) or budget != 600: raise SuiteError('vector zonal business budget must be exactly 600 seconds')
    source_expiry = (datetime.now(timezone.utc) + timedelta(seconds=budget)).replace(microsecond=0)
    def cleanup_remaining():
        left = budget-(time.monotonic()-started)
        if left <= 0: raise SuiteError('vector zonal business budget exhausted')
        return left
    def remaining():
        left = cleanup_remaining()-50
        if left <= 0: raise SuiteError('vector zonal business budget exhausted')
        return left
    client = BudgetClient(client, remaining); directory = Path(env['ADDP_ONLINE_ARTIFACT_DIR']); directory.mkdir(parents=True, exist_ok=True)
    stages = []; primary = cleanup_error = report = publication = None
    terminal_dir = directory/f'{prefix}-terminal-responses'
    terminal_dir.mkdir()
    terminal_evidence = {}

    def capture(label, response):
        receipt = archive_response(terminal_dir, label, response)
        terminal_evidence[label] = {**receipt, 'path': str(terminal_dir.relative_to(directory) / receipt['path'])}

    def wait_with_evidence(identifier, label, expected):
        return raster.wait_execution(client, 'develop', identifier, remaining(), expected=expected,
                                     on_terminal_response=lambda response: capture(label+'-develop', response))

    def monitor_with_evidence(identifier, label):
        response = client.request('GET', '/api/v1/monitor/executions/by-execution-id/'+identifier, (200,))
        capture(label+'-monitor', response)
        return response.payload

    def progress(status):
        (directory/f'{prefix}-progress.json').write_bytes(encoded({'suite': suite, 'result': status,
            'budget_ms': 600000, 'elapsed_ms': round((time.monotonic()-started)*1000), 'stages': stages}))
    try:
        tenant = positive(env['ADDP_ONLINE_TEST_TENANT_ID'], 'tenant')
        if tenant <= 1: raise SuiteError('vector zonal acceptance forbids default tenant')
        identity = raster.validate_identity(client, tenant, required_permissions=raster.EDITOR_PERMISSIONS)
        engine = positive(env[environment_prefix + '_NFS_ENGINE_ID'], 'NFS engine')
        scopes = {name: f'addp://engine/{engine}/path/{name}?type=file' for name in fixture.SOURCES}
        principal = int(identity['principal_id'])
        publication = sampling.SamplingFilePublication(env, client, tenant, principal, engine, directory, remaining, cleanup_remaining, fixture)
        scan = publication.prepare(scopes, expires_at=source_expiry)
        items = {name: support.find_fixture_item(client, engine, name, 'vector zonal source') for name in fixture.SOURCES}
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
        if set(expected) != set(fixture.CASES) or not isinstance(anchor, str) or not re.fullmatch('[0-9a-f]{64}', anchor): raise SuiteError('sixteen frozen independent expectations required')
        expected = copy.deepcopy(expected); env[environment_prefix + '_ORACLE_SHA256'] = anchor
        immutable(directory/f'{prefix}-expectations.json', encoded(expected))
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
            label = f'{index:02d}'
            execution = wait_with_evidence(identifier, label, 'success')
            current(execution, identity, identifier, dag, runtime, language, 'success')
            wanted = expected_lineage(sources, name, target)
            evidence = lineage.collect(env, suite, identifier, name, wanted, execution, tenant, int(identity['principal_id']), dag, lineage_reader); remaining()
            facts = sampling.validate_publication(execution, engine, name, target)
            lineage.validate(facts, wanted, public=True)
            proof = publication.produced(identifier, 'outputs/'+name)
            output_scan = proof['scan_execution_id']
            if output_scan in scans: raise SuiteError('duplicate automatic GeoPackage scan')
            scans.append(output_scan)
            scanned = raster.wait_execution(client, 'meta', output_scan, remaining())
            scan_identity = base.validate_scan(scanned, output_scan, identifier, tenant, principal, engine)
            if scanned.get('source') != 'develop' or scanned['scan_context'].get('scan_depth') != 'basic':
                raise SuiteError('output identification did not use the formal production basic scan')
            monitor = monitor_with_evidence(identifier, label)
            readonly.actor(monitor, identity, 'develop')
            if monitor.get('execution_id') != identifier or 'tenant_id' in monitor or monitor.get('status') != 'success' or obj(monitor.get('metadata'), 'metadata').get('lineage_facts') != facts: raise SuiteError('Monitor current output lineage differs')
            names.append(name); native = physical_runner(repository, env, 'verify', names, remaining()); remaining()
            check_physical(native, baseline['sources'], previous, anchor, names); previous = copy.deepcopy(native['targets'])
            physical_calls += 1; full_checks += len(names)
            item0 = support.find_fixture_item(client, engine, 'outputs/'+name, 'GeoPackage')
            item, item_facts = publication.meta_snapshot(item0['id'], 'outputs/'+name, 'basic')
            if item_facts['size_bytes'] != native['targets'][name]['size_bytes']:
                raise SuiteError('formal production item or physical registered size differs')
            immutable(directory/('target-'+name+'-basic-public.json'), encoded(item))
            immutable(directory/('target-'+name+'-basic-meta.json'), encoded(item_facts))
            cases.append({'name': name, 'execution_id': identifier, 'target_item_id': item['id'], 'target_locator': target,
                          'automatic_scan_execution_id': output_scan, 'scan_identity': scan_identity, 'lineage_evidence': evidence, 'physical': native['targets'][name]})
            stages[-1]['status'] = 'passed'; progress('running')
        # The production scan binds the exact DataItem. One separate scoped
        # enrichment checks the original layer/native field metadata for all 16.
        enriched = support.wait_for_meta_scan(publication.issuer, engine, time.monotonic()+remaining(),
            depth='deep', scope={'targets': [case['target_locator'] for case in cases]})
        enriched_identity = base.validate_scan(
            raster.wait_execution(publication.issuer, 'meta', enriched, remaining()), enriched, None,
            tenant, int(publication.grants.operator), engine)
        target_metadata_before = {}
        for case in cases:
            name = case['name']
            item, item_facts = publication.meta_snapshot(case['target_item_id'], 'outputs/'+name, 'deep')
            target_metadata_before[case['target_item_id']] = (item, item_facts)
            case['size_evidence'] = validate_item(item_facts, case['physical'], name, expected[name])
            immutable(directory/('target-'+name+'-public-before.json'), encoded(item))
            immutable(directory/('target-'+name+'-meta-before.json'), encoded(item_facts))
            case['lineage'] = [raster.wait_lineage(client, items[name]['id'], case['target_item_id'], case['execution_id'], remaining()) for name in case_inputs(case['name'])]
        preparation_scans = [scan, enriched]
        publication.check_scan_inventory(preparation_scans, scans, 'unexpected automatic scan inventory')
        edges = {name: source_edges(client, item['id']) for name, item in items.items()}

        def read_rejected_source(name):
            # BudgetClient temporarily sets the transport timeout. Keep that state local to this read.
            return source_edges(BudgetClient(copy.copy(client.client), remaining), items[name]['id'])

        known_executions = [case['execution_id'] for case in cases]
        for problem in fixture.FAILURES:
            for language in ('zh-cn', 'en'):
                stages.append({'problem': problem, 'language': language, 'status': 'running'}); progress('running')
                dag = definition(sources, parent, matrix.failure_case, invalid=problem, language=language)
                failure = {'problem': problem, 'language': language, 'no_publication_or_scan_or_lineage': True}
                parameter = entry_parameters.get(problem)
                if parameter is not None:
                    issue = entry_issues.get(problem, {})
                    raw = base.reject_workflow_parameter(
                        client, runtime, dag, 'analysis', parameter, language, min(180, max(1, int(remaining()))), **issue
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
                    label = f'failed-{problem}-{language}'
                    execution = wait_with_evidence(identifier, label, 'failed')
                    current(execution, identity, identifier, dag, runtime, language, 'failed')
                    details = obj(execution.get('error_details'), 'Develop error details')
                    diagnostic = node_diagnostic(problem, dag)
                    if (details.get('category') != 'execution_failed' or details.get('code') != 'develop.workflow.invalid_params'
                        or encoded(details.get('diagnostic')) != encoded(diagnostic)):
                        raise SuiteError('wrong exact failure task/cause')
                    cause = messages[problem][language == 'en']
                    failed_identity = failed_reader(env, identifier, tenant, principal, dag, expected_message=cause)
                    if failed_identity.get('localized_message_matches') is not True:
                        raise SuiteError('stored vector zonal node message differs from its submitted language')
                    remaining()
                    readonly.no_publication(execution)
                    monitor = monitor_with_evidence(identifier, label)
                    readonly.actor(monitor, identity, 'develop'); readonly.no_publication(monitor)
                    if monitor.get('execution_id') != identifier or 'tenant_id' in monitor or monitor.get('status') != 'failed' or encoded(obj(monitor.get('error_details'), 'Monitor error')) != encoded(details): raise SuiteError('Monitor failed identity/category differs')
                    queried = SubmittedLanguageClient(client, 'en' if language == 'zh-cn' else 'zh-cn').request('GET', '/api/v1/develop/executions/'+identifier, (200,)).payload
                    if any(encoded(queried.get(key)) != encoded(execution.get(key)) for key in ('error_msg', 'error_details', 'execution_config')): raise SuiteError('query language rewrote stored failure')
                    failure.update(rejection_stage='analysis_node', execution_id=identifier,
                                   diagnostic=diagnostic, exact_cause=cause, internal_execution_identity=failed_identity)
                publication.check_scan_inventory(preparation_scans, scans, 'failed execution added scan')
                # These reads observe one completed rejection. Finish them before the next submission.
                with ThreadPoolExecutor(max_workers=4) as audits:
                    physical_audit = audits.submit(physical_runner, repository, env, 'verify', names, remaining())
                    for name, observed in zip(items, audits.map(read_rejected_source, items), strict=True):
                        if observed != edges[name]:
                            raise SuiteError('failed execution added derived lineage')
                    native = physical_audit.result()
                remaining()
                check_physical(native, baseline['sources'], previous, anchor, names)
                physical_calls += 1; full_checks += len(names)
                if parameter is None:
                    full_name = publication.unresolved[identifier]
                    if publication.grants.production_grant(engine, full_name, identifier, expires_at=source_expiry) is not None:
                        raise SuiteError('failed execution produced an initial read Grant')
                    publication.unresolved.pop(identifier)
                failures.append(failure)
                stages[-1]['status'] = 'passed'; progress('running')
        inventory_reader(env, tenant, known_executions)
        remaining()
        if sum(failure['rejection_stage'] == 'develop_entry' for failure in failures) != matrix.entry_rejections:
            raise SuiteError('exact Develop entry rejection count differs')
        if (len(cases) != 16 or len(failures) != matrix.rejections
            or full_checks != matrix.full_checks or physical_calls != matrix.physical_calls):
            raise SuiteError('fixed GeoPackage success, rejection and physical check counts differ')
        if len(terminal_evidence) != matrix.terminal_responses:
            raise SuiteError('original Develop and Monitor terminal response count differs')
        target_metadata_after = {case['target_item_id']: publication.meta_snapshot(case['target_item_id'], 'outputs/'+case['name'], 'deep')
                         for case in cases}
        immutable(directory/'target-public-after.json', encoded({key: visible for key, (visible, _) in target_metadata_after.items()}))
        immutable(directory/'target-meta-after.json', encoded({key: facts for key, (_, facts) in target_metadata_after.items()}))
        if target_metadata_after != target_metadata_before:
            raise SuiteError('previous target metadata changed')
        sources_after = {name: publication.meta_snapshot(item['id'], name, 'basic') for name, item in items.items()}
        immutable(directory/'source-meta-after.json', encoded({name: visible for name, (visible, _) in sources_after.items()}))
        immutable(directory/'source-meta-facts-after.json', encoded({name: facts for name, (_, facts) in sources_after.items()}))
        source_metadata_after = {name: visible for name, (visible, _) in sources_after.items()}
        if source_metadata_after != before or sources_after != source_snapshots:
            raise SuiteError('source metadata changed')
        lineage.verify_archive(env, suite, cases); remaining()
        immutable(directory/f'{prefix}-expectations.json', encoded(expected))
        report = {'schema_version': 'addp.'+suite+'/v1', 'suite': suite, 'result': 'passed', 'identity': identity,
                  'run_id': env['ADDP_ONLINE_TEST_RUN_ID'], 'sources': sources, 'runtime_engine_id': runtime,
                  'source_scan_execution_id': scan, 'source_scan_identity': source_scan_identity, 'target_enrichment_scan': enriched_identity,
                  'cases': cases, 'failed_parameters': failures, 'full_target_checks': full_checks, 'physical_verification_calls': physical_calls,
                  'terminal_evidence': terminal_evidence,
                  'physical': native, 'archived_gpkgs': native['archived_gpkgs'], 'source_unchanged': True,'source_meta_unchanged':True,'target_meta_unchanged':True,'oracle_sha256': anchor,
                  'source_metadata_before': before, 'source_metadata_after': source_metadata_after,
                  'target_metadata_before': {case['name']: target_metadata_before[case['target_item_id']][0] for case in cases},
                  'target_metadata_after': {case['name']: target_metadata_after[case['target_item_id']][0] for case in cases}}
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
