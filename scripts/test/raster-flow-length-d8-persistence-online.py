#!/usr/bin/env python3
"""Registered raster -> raster D8 downstream flow length -> COG -> exact automatic scan and current lineage."""
from __future__ import annotations
import importlib
import json
import os
import copy
import uuid
from datetime import datetime, timedelta, timezone
from pathlib import Path
import subprocess
import sys
import time

raster=importlib.import_module('scripts.test.raster-workflow-online')
rasterize=importlib.import_module('scripts.test.vector-rasterize-persistence-online')
fixture=importlib.import_module('business.scripts.online-raster-flow-length-d8-fixture')
sampling = importlib.import_module('scripts.test.raster-sample-points-persistence-online')
base, registration, lineage = sampling.base, sampling.registration, sampling.lineage
validate_scan=importlib.import_module('scripts.test.raster-nibble-capacity-online').validate_scan
source_edges=importlib.import_module('scripts.test.raster-disk-pressure-online').source_edges
support=raster.support
obj,array,positive,SuiteError=raster.obj,raster.array,raster.positive,raster.SuiteError
SUITE=fixture.SUITE


class DiagnosticClient(rasterize.DiagnosticClient):
    diagnostic_name='flow-length-d8-submission-error.json'
    diagnostic_schema='addp.raster-flow-length-d8-submission-diagnostic/v1'


FAILURES=('code','terminal','outside','invalid','cycle','band','grid')
SubmittedLanguageClient=importlib.import_module('scripts.test.raster-disk-pressure-online').SubmittedLanguageClient


def definition(sources,parent,name,*,invalid=None,language='zh-cn'):
    if language not in ('zh-cn','en') or name not in fixture.TARGETS or invalid not in (None,*FAILURES) or (invalid and name!='length.cog.tif'):
        raise SuiteError('unknown exact D8 length case')
    source_name,band,stage=fixture.CASES[name]
    if invalid:source_name={'band':'directions.tif','grid':'rotated.tif'}.get(invalid,invalid+'.tif')
    tasks=[{'id':'source','operator':'raster_load','depends_on':[],'params':{'locator':sources[source_name]}}]
    prior='source'
    if stage=='fill':
        tasks.append({'id':'fill','operator':'raster_fill_depressions','depends_on':[prior],
            'params':{'input_raster':{'$ref':prior},'band':band,'elevation_unit':'metre'}})
        prior='fill';band=1
    if stage in ('fill','direction'):
        tasks.append({'id':'direction','operator':'raster_flow_direction_d8','depends_on':[prior],
            'params':{'input_raster':{'$ref':prior},'band':band,'elevation_unit':'metre'}})
        prior='direction';band=1
    tasks.append({'id':'length','operator':'raster_flow_length_d8','depends_on':[prior],
        'params':{'input_raster':{'$ref':prior},'band':99 if invalid=='band' else band,'method':'downstream'}})
    tasks.append({'id':'save','operator':'raster_save','depends_on':['length'],
        'params':{'input_raster':{'$ref':'length'},'target_parent_locator':parent,
            'target_name':f'failed-{invalid}-{language}.cog.tif' if invalid else name,
            'write_mode':'create','profile':'cog','blocksize':128}})
    return {'tasks':tasks}


MESSAGES={'code': ('D8 下游流长遇到非法方向码，只允许0、1、2、4、8、16、32、64、128', 'D8 downstream flow length found an invalid direction code; only 0, 1, 2, 4, 8, 16, 32, 64, 128 are allowed'), 'terminal': ('D8 下游流长的有效终点0必须位于图边或有效／无效覆盖边界', 'D8 downstream flow length terminal 0 must be on the image edge or valid/invalid coverage boundary'), 'outside': ('D8 下游流长方向必须指向图内有效像元，不能指向图外或无效覆盖', 'D8 downstream flow length direction must target an in-bounds valid pixel, not outside the grid or invalid coverage'), 'invalid': ('D8 下游流长方向必须指向图内有效像元，不能指向图外或无效覆盖', 'D8 downstream flow length direction must target an in-bounds valid pixel, not outside the grid or invalid coverage'), 'cycle': ('D8 下游流长检测到方向循环，整个工作流失败', 'D8 downstream flow length detected a direction cycle; the entire workflow fails'), 'band': ('D8 下游流长必须显式选择有效的一基方向数据波段', 'D8 downstream flow length requires an explicit valid one-based direction band'), 'grid': ('D8 下游流长需要已知线性单位的二维投影、北向无旋转网格，请先显式重投影', 'D8 downstream flow length requires a projected north-up grid with known linear units; reproject explicitly')}


def require(ok, message):
    if not ok:
        raise SuiteError(message)


def pair_definition(sources, parent, names):
    dag = definition(sources, parent, 'length.cog.tif')
    save = dag['tasks'].pop()
    for index, name in enumerate(names):
        task = copy.deepcopy(save)
        task['id'] = f'save{index}'
        folder, _, leaf = name.rpartition('/')
        task['params'].update(target_name=leaf, target_parent_locator=parent.replace(
            '?type=directory', ('/'+folder if folder else '')+'?type=directory'))
        dag['tasks'].append(task)
    return dag


def physical(repository, env, names, timeout):
    result = subprocess.run([sys.executable, 'business/scripts/online-raster-flow-length-d8-fixture.py', 'verify', *names],
        cwd=repository, env=dict(env), text=True, capture_output=True, timeout=min(150, timeout))
    if result.returncode:
        raise SuiteError('independent D8 physical verification failed: '+result.stderr[-1000:])
    return obj(json.loads(result.stdout), 'D8 physical evidence')


def check_physical(native, previous):
    rasterize.check_physical(native, previous)
    require(native.get('publication_staging_empty') is True and type(native.get('runtime_business_mounts')) is int
            and native['runtime_business_mounts'] == 0, 'private staging or Runtime isolation differs')
    for fact in obj(native.get('targets'), 'physical targets').values():
        for key in ('full_pixel_and_mask_verification','cog_valid','has_overviews','centre_steps_verified','terminals_zero','metre_unit_verified'):
            require(fact.get(key) is True, 'missing strict D8 physical evidence: '+key)


def instant(raw):
    return datetime.fromisoformat(raw.replace('Z', '+00:00'))


class D8Publication(sampling.SamplingFilePublication):
    def __init__(self, env, client, tenant, principal, engine, remaining, cleanup_remaining):
        super().__init__(env, client, tenant, principal, engine, Path(env['ADDP_ONLINE_ARTIFACT_DIR']),
                         remaining, cleanup_remaining, fixture, result_format='tiff')
        self.access = f'/api/v1/system/engines/{engine}/access_grants'
        self.parent = self.path('outputs/sibling.tif')
        self.parent['segments'].pop()
        self.creates = self.evidence['creates'] = {}
        self.decisions = self.evidence['decisions'] = {}
        self.outstanding = {}

    def path(self, name):
        return self.grants.target(self.engine, name, 'nfs')

    def candidates(self):
        return array(self.consumer.request('GET', '/api/v1/system/engine-access/my-create-directories', (200,)).payload,
                     'directory candidates')

    def visible(self):
        return array(self.consumer.request('GET', f'/api/v1/meta/engines/{self.engine}/items', (200,)).payload, 'items')

    def issue(self, expires):
        key = str(uuid.uuid4())
        body = dict(request_id=key, action='create', node_recursive=False, catalog_path=self.parent,
                    recipient_type='user', recipient_id=self.grants.recipient, expiry_mode='at_time',
                    expires_at=expires.isoformat(), reason='Disposable D8 direct output creation')
        self.creates[key] = {'state': 'submitted', 'expires_at': body['expires_at']}
        self.write()
        receipt = self.issuer.request('POST', self.access, (201,), body).payload
        require(all(receipt.get(k) == v for k,v in body.items() if k not in ('expires_at','reason'))
                and receipt.get('node_recursive') is False and receipt.get('engine_id') == str(self.engine)
                and receipt.get('operator_principal_id') == self.grants.operator
                and instant(receipt['expires_at']) == expires, 'create Grant differs')
        self.creates[key].update(state='active', receipt=receipt)
        self.write()
        chosen, = self.candidates()
        require(set(chosen) == {'engine_id','engine_name','catalog_path','expires_at'}
                and chosen['engine_id'] == self.engine and chosen['catalog_path'] == self.parent
                and instant(chosen['expires_at']) == expires, 'directory projection differs')
        return key

    def revoke(self, key):
        row = self.creates[key]
        response = self.issuer.request('POST', self.access+'/'+key+'/revoke',
            (200,404) if row['state']=='submitted' else (200,), {'reason':'End disposable D8 creation'})
        if response.status == 200:
            receipt = response.payload
            require(receipt['request_id'] == key and receipt['revoked_request_ids'] == [key], 'wrong create revocation')
            row.update(state='revoked', revocation=receipt)
        else:
            row.update(state='not_issued')
        self.write()
        require(not self.candidates(), 'create remained visible after cleanup')

    def prepare_files(self, expires):
        require(not self.candidates() and not self.visible(), 'unexpected ordinary user access before grants')
        self.source_expiry = expires
        scan = support.wait_for_meta_scan(self.issuer, self.engine, time.monotonic()+self.remaining(), depth='basic')
        self.evidence['source_scan'] = scan
        key = self.issue(expires - timedelta(seconds=10))
        sibling = self.path('outputs/sibling.tif')
        require(not self.visible(), 'create disclosed sibling items')
        self.grants.observe(sibling, False)
        registration._ExactGrantLifecycle.observe(self.grants, sibling, False)
        self.evidence['create_only'] = dict(sibling_read=403, sibling_visible=False, item_count=0)
        for name in fixture.SOURCES:
            receipt = self.grants.grant(self.engine, name, file_format='tiff', expires_at=expires)
            self.evidence['source_grants'][name] = receipt
            self.file_fingerprints[name] = receipt['item_fingerprint']
            self.write()
        require(sorted(item['full_name'] for item in self.visible()) == sorted(fixture.SOURCES), 'input read scope differs')
        return key, scan

    def wait_partial(self, identifier, key):
        while True:
            self.remaining()
            execution = self.consumer.request('GET','/api/v1/develop/executions/'+identifier,(200,)).payload
            require(execution.get('status') == 'pending', 'partially approved workflow was claimed')
            pending = execution.get('file_approval_pending')
            if pending:
                require(type(pending.get('approved_count')) is int and pending['approved_count'] == 1
                        and pending['pending_targets'] == [dict(target_index=1, node_id='save1')]
                        and instant(pending['approval_deadline']) == instant(self.creates[key]['expires_at']),
                        'wrong pending target, count or deadline')
                self.evidence.setdefault('pending_targets', {})[identifier] = pending
                self.write()
                return
            time.sleep(min(.25, self.remaining()))

    def decision(self, identifier, names, origins, status, *, unstarted=False, create_state='active'):
        value = lineage.read_d8_admission(self.env, identifier, self.tenant, self.principal)
        targets, rows = value['targets'], value['decisions']
        require(value['status'] == status and len(targets) == len(names) and len(rows) == len(origins)
                and value['started'] is (not unstarted), 'D8 execution state or target count differs')
        require(value['create_state'] == create_state, 'original create Grant state differs')
        if status == 'success' or unstarted:
            require(value['publications'] == (0 if unstarted else len(names)), 'publication release count differs')
        for target, name in zip(targets, names):
            require(target['mode']=='fail' and target['target']==self.path('outputs/'+name) and target['engine_version'],
                    'frozen D8 target differs')
        for index, (row, origin) in enumerate(zip(rows, origins)):
            require(row['index']==index and row['grant']==origin and row['operator']==self.grants.operator
                    and str(uuid.UUID(row['approval_id']))==row['approval_id'] and row['approval_id']!=origin,
                    'original per-target approval differs')
        prior = self.decisions.get(identifier, {}).get('decisions', [])
        require(rows[:len(prior)] == prior, 'prior approval replaced')
        if status == 'pending':
            self.evidence.setdefault('pending_admission', {})[identifier] = value
        self.decisions[identifier] = value
        ids = [d['approval_id'] for entry in self.decisions.values() for d in entry['decisions']]
        require(len(ids)==len(set(ids)), 'approval reused across targets or executions')
        self.write()
        return value

    def manual_second(self, identifier, name):
        events = self.evidence['approvals'][identifier] = []
        def record(event):
            events.append(event)
            self.write()
        return registration.approve_geopackage_save(self.issuer,identifier,self.tenant,self.principal,
            self.path('outputs/'+name),on_evidence=record,target_index=1)['approval_id']

    def close(self):
        self.issuer.remaining = self.consumer.remaining = self.cleanup_remaining
        errors = []
        for key,row in self.creates.items():
            if row['state'] in ('active','submitted'):
                try:
                    self.revoke(key)
                except Exception:
                    errors.append(key)
        for path, identifier in self.outstanding.items():
            if not any(r['target']==self.path(path) for r in self.grants.pending):
                try:
                    self.grants.production_grant(self.engine,path,identifier,file_format='tiff',expires_at=self.source_expiry)
                except Exception:
                    errors.append(identifier)
        self.evidence['unverified_targets'] = self.outstanding
        try:
            super().close()
            require(not errors and not self.visible() and not self.candidates(), 'D8 cleanup could not be confirmed')
        except Exception:
            self.evidence['cleanup'] = 'failed'
            self.write()
            raise


def invalid_diagnostic(execution, problem):
    details = obj(execution.get('error_details'), 'D8 rejection')
    expected = {'schema_version': 'addp.execution-failure/v3', 'stage': 'execution',
                'reason': 'operator_raster_d8_length_' + problem,
                'operator': {'operator_id': 'raster_flow_length_d8', 'node_index': 2,
                             'parameter': 'band' if problem == 'band' else 'input_raster'}}
    require(details.get('category') == 'execution_failed' and details.get('code') == 'develop.workflow.invalid_params'
            and sampling.encoded(details.get('diagnostic')) == sampling.encoded(expected),
            'wrong D8 rejection category, node or reason')
    return expected


def publication_facts(execution, engine, source, names):
    outputs, targets, resources, operations = {}, [], [], []
    for i, name in enumerate(names):
        node = 'save' if len(names) == 1 else f'save{i}'
        locator = f'addp://engine/{engine}/path/outputs/{name}?type=file'
        resource = dict(locator=locator, type='file', write_mode='create')
        outputs[node] = {'resource': resource}
        targets.append(dict(task_id=node, engine_id=engine, path=['outputs', *name.split('/')], **resource))
        resources.append(dict(port='output.'+node, locator=locator, write_mode='create'))
        operations.append(dict(kind='derive', operator='raster_save', input_ports=['input.source'],
                               output_ports=['output.'+node]))
    result = obj(execution['metadata'].get('result'), 'Develop result')
    require(execution.get('outputs') == outputs and result.get('produced_targets') == targets
            and 'meta_scan_runs' not in result, 'published D8 targets differ')
    wanted = dict(schema_version='addp.lineage-facts/v1', inputs=[dict(port='input.source', locator=source)],
                  outputs=resources, operations=operations)
    return wanted, obj(result.get('final_result'), 'D8 artifact')


def run_scenario(repository, env, client, physical_runner=physical):
    started = time.monotonic()
    budget = float(env.get('ADDP_ONLINE_TEST_TIMEOUT_SECONDS', '600'))
    require(budget == 600, 'D8 budget must be 600 seconds')

    def cleanup_remaining():
        left = budget - (time.monotonic() - started)
        require(left > 0, 'D8 cleanup deadline exceeded')
        return left

    def remaining():
        left = cleanup_remaining() - 45
        require(left > 0, 'D8 business deadline exceeded')
        return left

    tenant = positive(env['ADDP_ONLINE_TEST_TENANT_ID'], 'tenant')
    require(tenant > 1, 'D8 forbids the default tenant')
    engine = positive(env['ADDP_ONLINE_FLOW_LENGTH_D8_NFS_ENGINE_ID'], 'NFS engine')
    client = sampling.BudgetClient(client, remaining)
    identity = raster.validate_identity(client, tenant, required_permissions=raster.EDITOR_PERMISSIONS)
    principal = int(identity['principal_id'])
    parent = f'addp://engine/{engine}/path/outputs?type=directory'
    runtimes = array(client.request('GET','/api/v1/develop/workflow-engines',(200,)).payload, 'runtimes')
    selected = [r for r in runtimes if r.get('engine_type')=='geopython_workflow' and r.get('connection_status')=='online']
    require(len(selected) == 1, 'expected one product GeoPython Runtime')
    runtime = positive(selected[0]['id'], 'Runtime engine')
    cases, names, scans, executions, failures, admissions = [], [], [], [], [], []
    previous = {}
    pub = D8Publication(env, client, tenant, principal, engine, remaining, cleanup_remaining)

    def verify():
        native = physical_runner(repository, env, names, remaining())
        check_physical(native, previous)
        require(set(native['targets']) == set(names), 'unexpected physical target inventory')
        previous.update(copy.deepcopy(native['targets']))
        return native

    def submit(dag, language='zh-cn'):
        identifier = raster.submit(SubmittedLanguageClient(client, language), runtime, dag,
                                   execution_timeout=min(180, max(1, int(remaining()))))
        executions.append(identifier)
        return identifier

    def terminal(identifier, dag, status, language='zh-cn', *, unstarted=False):
        execution = raster.wait_execution(client, 'develop', identifier, remaining(), expected=status)
        sampling.current(execution, identity, identifier, dag, runtime, language, status)
        monitor = obj(client.request('GET', '/api/v1/monitor/executions/by-execution-id/'+identifier,
                                     (200,)).payload, 'Monitor execution')
        base.readonly.actor(monitor, identity, 'develop')
        require(monitor.get('execution_id') == identifier and monitor.get('status') == status
                and 'tenant_id' not in monitor, 'Monitor identity or status differs')
        if status == 'failed':
            for view in (execution, monitor):
                # An admission rejection has no execution metadata to serialize.
                if unstarted:
                    require(not view.get('started_at') and not view.get('outputs'), 'rejected workflow started')
                    if 'metadata' not in view:
                        continue
                base.readonly.no_publication(view)
            require(monitor.get('error_details') == execution.get('error_details'), 'Monitor failure differs')
        else:
            require(monitor['metadata']['lineage_facts'] == execution['metadata']['lineage_facts'],
                    'Monitor lineage differs')
        return execution

    def snapshots(group, depth):
        return {name: pub.meta_snapshot(item['id'], name, depth) for name, item in group.items()}

    def unchanged():
        pub.check_scan_inventory([scan, enriched], scans, 'failed execution added scan')
        require(all(source_edges(client, item['id']) == edges[name] for name,item in items.items()),
                'failed execution added derived lineage')
        return verify()

    try:
        expires = (datetime.now(timezone.utc) + timedelta(seconds=budget)).replace(microsecond=0)
        key, scan = pub.prepare_files(expires)
        operator = int(pub.grants.operator)
        validate_scan(raster.wait_execution(pub.issuer, 'meta', scan, remaining()), scan, None, tenant, operator, engine)
        items = {name: support.find_fixture_item(client,engine,name,'D8 source') for name in fixture.SOURCES}
        sources = {name:f'addp://engine/{engine}/path/{name}?type=file&item_id={item["id"]}' for name,item in items.items()}
        before = snapshots(items, 'basic')
        pub.check_scan_inventory([scan], [], 'unexpected preparation scan')
        outputs = {}
        archives = []
        groups = [(name,) for name in fixture.TARGETS] + list(fixture.PAIRS)
        for group in groups:
            case = group[0] if len(group)==1 else 'length.cog.tif'
            source = fixture.CASES[case][0]
            dag = definition(sources, parent, case) if len(group)==1 else pair_definition(sources, parent, group)
            identifier = submit(dag)
            pub.outstanding.update({'outputs/'+name:identifier for name in group})
            origins = [key]*len(group)
            manual = None
            if group == fixture.PAIRS[1]:
                pub.wait_partial(identifier, key)
                pub.decision(identifier, group, [key], 'pending', unstarted=True)
                pub.check_scan_inventory([scan], scans, 'partial approval started a scan')
                verify()
                manual = pub.manual_second(identifier, group[1])
                origins[1] = None
            execution = terminal(identifier, dag, 'success')
            scope = pub.decision(identifier, group, origins, 'success')
            if manual is not None:
                require(scope['decisions'][1]['approval_id'] == manual, 'manual approval differs')
            wanted, artifact = publication_facts(execution, engine, sources[source], group)
            archive = lineage.collect(env, SUITE, identifier, group[0], wanted, execution, tenant, principal, dag)
            archives.append(dict(name=group[0], lineage_evidence=archive))
            raster.validate_raster_artifact(artifact, fixture.artifact_expectation(case))
            names.extend(group)
            native = verify()
            for i, name in enumerate(group):
                full = 'outputs/'+name
                proof = pub.observe_production(identifier, full, scope['targets'][i]['engine_version'], identifier+':'+str(i))
                del pub.outstanding[full]
                output_scan = proof['scan_execution_id']
                require(output_scan not in scans, 'duplicate automatic scan')
                scans.append(output_scan)
                scanned = raster.wait_execution(client,'meta',output_scan,remaining())
                scan_identity = validate_scan(scanned, output_scan, identifier, tenant, principal, engine)
                require(scanned.get('source') == 'develop' and scanned['scan_context'].get('scan_depth') == 'basic',
                        'missing formal Basic production scan')
                item = outputs[full] = support.find_fixture_item(client,engine,full,'D8 COG')
                _, facts = pub.meta_snapshot(item['id'], full, 'basic')
                physical_fact = native['targets'][name]
                # Only the final save has an artifact declaration in the public result.
                if i == len(group)-1:
                    sizes = raster.strict_sizes(artifact, physical_fact, facts, name)
                else:
                    size = facts['size_bytes']
                    require(type(size) is int and size > 0 and size == physical_fact['size_bytes'], 'COG size differs')
                    sizes = dict(object_size_bytes=size, data_item_size_bytes=size)
                cases.append(dict(name=name, execution_id=identifier, automatic_scan_execution_id=output_scan,
                                  target_locator=wanted['outputs'][i]['locator'], target_item_id=item['id'],
                                  source=source, size_evidence=sizes, physical=physical_fact,
                                  scan_identity=scan_identity, monitor_verified=True, lineage_evidence=archive))
        enriched = support.wait_for_meta_scan(pub.issuer, engine, time.monotonic()+remaining(), depth='deep',
                                              scope={'targets':[c['target_locator'] for c in cases]})
        validate_scan(raster.wait_execution(pub.issuer,'meta',enriched,remaining()), enriched, None, tenant, operator, engine)
        deep = snapshots(outputs, 'deep')
        for row in cases:
            name = row['name']
            _, facts = deep['outputs/'+name]
            expectation = fixture.artifact_expectation(name if name in fixture.CASES else 'length.cog.tif')
            raster.validate_target_item(facts, expectation, row['physical'])
            require(facts['size_bytes']==row['size_evidence']['data_item_size_bytes'], 'deep scan changed size')
            row['lineage'] = raster.wait_lineage(client, items[row['source']]['id'], row['target_item_id'],
                                                 row['execution_id'], remaining())
        edges = {name:source_edges(client,item['id']) for name,item in items.items()}
        for problem in FAILURES:
            for language in ('zh-cn','en'):
                dag = definition(sources, parent, 'length.cog.tif', invalid=problem, language=language)
                identifier = submit(dag, language)
                failed = terminal(identifier, dag, 'failed', language)
                pub.decision(identifier, [dag['tasks'][-1]['params']['target_name']], [key], 'failed')
                diagnostic = invalid_diagnostic(failed, problem)
                cause = MESSAGES[problem][language=='en']
                proof = lineage.read_failed_execution(env, identifier, tenant, principal, dag, expected_message=cause)
                require(proof.get('localized_message_matches') is True, 'wrong stored D8 reason')
                opposite = SubmittedLanguageClient(client, 'en' if language=='zh-cn' else 'zh-cn')
                queried = opposite.request('GET','/api/v1/develop/executions/'+identifier,(200,)).payload
                require(base.stored_failure_snapshot(queried) == base.stored_failure_snapshot(failed),
                        'query language rewrote stored failure')
                unchanged()
                failures.append(dict(problem=problem, language=language, execution_id=identifier, status='failed',
                                     no_publication_or_scan_or_lineage=True, monitor_verified=True,
                                     query_language_did_not_rewrite_failure=True, diagnostic=diagnostic, exact_cause=cause))
        for label in ('collision','revoked','expired'):
            collision = label == 'collision'
            group = ['length.cog.tif'] if collision else [label+'.cog.tif', 'nested/'+label+'.cog.tif']
            dag = definition(sources, parent, group[0]) if collision else pair_definition(sources, parent, group)
            if label == 'expired':
                expiry = (datetime.now(timezone.utc)+timedelta(seconds=25)).replace(microsecond=0)
                key = pub.issue(expiry)
            identifier = submit(dag)
            if not collision:
                pub.wait_partial(identifier, key)
                pub.decision(identifier, group, [key], 'pending', unstarted=True)
                if label == 'revoked':
                    pub.revoke(key)
                    replacement = pub.issue(expires)
                else:
                    delay = max(0, (expiry-datetime.now(timezone.utc)).total_seconds())+.5
                    require(delay < remaining(), 'insufficient time for natural expiry')
                    time.sleep(delay)
                    require(not pub.candidates(), 'expired create still available')

            terminal(identifier, dag, 'failed', unstarted=not collision)
            decision = pub.decision(identifier, group, [key], 'failed', unstarted=not collision,
                                    create_state='active' if collision else label)
            code = 'develop.workflow.execution_failed' if collision else 'develop.workflow.file_admission_rejected'
            require(decision['code'] == code, 'unexpected D8 failure stage')
            lineage.read_failed_execution(env, identifier, tenant, principal, dag)
            if label == 'expired':
                pub.creates[key]['state'] = 'expired'
                pub.write()
            elif label == 'revoked':
                pub.revoke(replacement)
            native = unchanged()
            admissions.append(dict(case=label, execution_id=identifier, code=code, no_effect=True))
        require(len(cases)==10 and len(failures)==14 and len(executions)==25, 'D8 matrix incomplete')
        lineage.check_execution_inventory(env, tenant, executions)
        lineage.verify_archive(env, SUITE, archives)
        require(snapshots(items,'basic')==before and snapshots(outputs,'deep')==deep, 'D8 metadata changed')
        pub.grants.observe(pub.path('outputs/sibling.tif'), False)
    finally:
        pub.close()
    require(pub.evidence['cleanup']=='passed' and datetime.now(timezone.utc)<expires, 'grant cleanup not confirmed')
    cleanup_remaining()
    return dict(schema_version='addp.'+SUITE+'/v1', suite=SUITE, result='passed', run_id=env['ADDP_ONLINE_TEST_RUN_ID'],
                identity=identity, sources=sources, source_scan_execution_id=scan, source_unchanged=True, cases=cases,
                failed_parameters=failures, admission_rejections=admissions, physical=native, grant_cleanup='passed',
                elapsed_ms=round((time.monotonic()-started)*1000))


def main():
    env=dict(os.environ)
    report=run_scenario(Path(__file__).resolve().parents[2],env,
        DiagnosticClient(env['GATEWAY_URL'],env['ADDP_ONLINE_TEST_USER_ACCESS_TOKEN'],30,env['ADDP_ONLINE_ARTIFACT_DIR']))
    (Path(env['ADDP_ONLINE_ARTIFACT_DIR'])/'flow-length-d8-persistence.json').write_text(json.dumps(report,ensure_ascii=False,indent=2)+'\n')
    print(json.dumps(report,ensure_ascii=False,sort_keys=True))


if __name__=='__main__':
    try:main()
    except Exception as error:
        print(f'Raster D8 downstream flow length persistence acceptance failed: {error if isinstance(error,SuiteError) else type(error).__name__}',file=sys.stderr)
        raise SystemExit(1)
