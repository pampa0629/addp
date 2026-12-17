#!/usr/bin/env python3
"""One exact read-only SQL consumer flow, with engine-owned native expectations."""
from __future__ import annotations
from datetime import datetime, timedelta, timezone
from decimal import Decimal
from dataclasses import dataclass
from functools import partial
import argparse
from importlib import import_module
import json
import os
import re
from pathlib import Path
import subprocess
import sys
import time
import uuid
from urllib.parse import urlencode

if not __package__:
    sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
from scripts.test import online_browser

API=import_module('scripts.utils.online-api')
SUPPORT=import_module('scripts.test.security-transfer-protection-online')
REGISTRATION=import_module('scripts.test.online-engine-registration')
PERMISSIONS={'system.engine_catalog.read','meta.catalog.read','manager.data_item.read','manager.content.read','develop.task.read','develop.task.execute','develop.data_read.execute','system.execution_authorization.create'}


@dataclass(frozen=True)
class ConsumerProfile:
    engine_type: str
    namespace: str
    namespace_term: str
    source_columns: tuple[str, ...]
    sample_name: str
    empty_value: object
    text_cast: str
    catalog_tables: tuple[str, ...]

PROFILES = {
    'opengauss': ConsumerProfile('opengauss', 'public', 'schema', ('id','item_code'), '', None, 'VARCHAR(32)', ('addp_online_consumer_source','addp_online_consumer_target')),
    'highgo': ConsumerProfile('highgo', 'addp_business', 'schema', ('id','engine_name'), '', None, 'TEXT', ('addp_engine_probe','customers')),
    'oracle': ConsumerProfile('oracle', 'ADDP', 'schema', ('ID','SHAPE'), '', None, 'VARCHAR2(128)', ('CUSTOMER_LOCATIONS','ORDERS')),
    'clickhouse': ConsumerProfile('clickhouse', 'business', 'database', ('id','optional_text'), '', '', 'String', ('source','customers')),
    'doris': ConsumerProfile('doris', 'business', 'database', ('id','optional_text'), '', '', 'CHAR(128)', ('source','customers')),
    'gaussdb': ConsumerProfile('gaussdb', 'addp_acceptance', 'schema', ('id','name','amount','optional_text'), '高斯正式接入中文', None, 'TEXT', ('source',)),
    'starrocks': ConsumerProfile('starrocks', 'business', 'database', ('name','id','amount','optional_text'), '正式接入中文', '', 'CHAR(128)', ('source','customers','products','orders')),
}

# DM8 uses this flow from an eligible isolated local fixture, not the Hosted CLI.
DM8_PROFILE = ConsumerProfile('dameng', 'ADDP_BUSINESS', 'schema', ('ID','ITEM_CODE'),
    'DM8-001', None, 'VARCHAR(64)', ('ADDP_RELATIONAL_SAMPLE','ADDP_ENGINE_PROBE'))


def require(ok,message):
    if not ok:
        raise API.SuiteError(message)


def private_directory(profile):
    if profile.engine_type in ('clickhouse', 'doris', 'oracle', 'highgo', 'opengauss'):
        return Path(SUPPORT.required_environment('ADDP_ONLINE_SECRET_DIR'))
    fixture = import_module('business.scripts.online-gaussdb-consumer-fixture' if profile.engine_type == 'gaussdb' else 'business.starrocks.admission')
    return fixture.directory()


def prepare(profile, tenant, engine):
    if profile.engine_type == 'opengauss':
        calibrate_opengauss_audit()
    private = private_directory(profile)
    consumer = SUPPORT.GatewayClient(SUPPORT.required_environment('GATEWAY_URL'), SUPPORT.required_environment('ADDP_ONLINE_TEST_USER_ACCESS_TOKEN'), 30)
    preparer = SUPPORT.GatewayClient(SUPPORT.required_environment('GATEWAY_URL'), SUPPORT.required_environment('ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN'), 30)
    journal = create_grant_journal(private)
    prepare_exact_read_grants(profile, tenant, engine, private, journal, preparer, consumer)


def create_grant_journal(private):
    journal = private / 'readonly-sql-grants.json'
    with open(journal, 'x', opener=lambda path, flags: os.open(path, flags, 0o600)) as output:
        json.dump([], output)
    return journal


def prepare_exact_read_grants(profile, tenant, engine, private, journal, preparer, consumer):
    API.validate_user_identity(consumer, tenant, PERMISSIONS)
    participants = REGISTRATION.source_grant_participants(preparer, consumer, tenant, scan_preparation=True)
    scan = SUPPORT.wait_for_scan(preparer, engine, time.monotonic()+180, scan_depth='deep', targets=[
        f'addp://engine/{engine}/path/{profile.namespace}/{name}?type=table' for name in profile.catalog_tables])
    reads, metadata = [], []
    def checkpoint():
        journal.write_text(json.dumps(reads+metadata))
    def on_pending(engine_id, request_id, target):
        reads.append(dict(engine=engine_id, request_id=request_id, target=target, action='read'))
        checkpoint()
    if profile.engine_type == 'gaussdb':
        verify_gaussdb_future_table(preparer, consumer, engine, private, participants, journal)
    if profile.engine_type in ('opengauss', 'starrocks', 'doris', 'clickhouse', 'oracle'):
        verify_node_grants(profile, preparer, consumer, engine, participants, journal)
    REGISTRATION.initialize_exact_record_read_grants(preparer, consumer, tenant,
        [(engine, profile.namespace_term, profile.namespace, profile.catalog_tables[0])], scan_preparation=True, on_pending=on_pending)
    def on_metadata(rows):
        metadata[:] = rows
        checkpoint()
    grants = REGISTRATION.ExactRecordGrants(preparer, consumer, tenant, action='metadata_read', scan_preparation=True, on_change=on_metadata)
    for name in profile.catalog_tables[1:]:
        grants.grant(engine, profile.namespace, name, 'table', namespace_term=profile.namespace_term)
        consumer.request('POST', '/api/v1/system/engine-access/read-observations/current-source', (403,), {'targets':[grants.target(engine,profile.namespace,name,'table',profile.namespace_term)]})
    (private / 'readonly-sql-scan.json').write_text(json.dumps(scan))
    return participants


def verify_gaussdb_future_table(preparer, consumer, engine, private, participants, journal):
    fixture = import_module('business.scripts.online-gaussdb-consumer-fixture')
    state = json.loads((private / 'gaussdb-state.json').read_text())
    operator, recipient = participants
    future = REGISTRATION.ExactRecordGrants.target(engine, 'addp_acceptance', 'node_future', 'table', 'schema')
    scope = dict(future, segments=future['segments'][:-1])
    command = str(uuid.uuid4())
    base = f'/api/v1/system/engines/{engine}/access_grants'
    body = dict(request_id=command, catalog_path=scope, node_recursive=False, action='read',
                recipient_type='user', recipient_id=recipient, expiry_mode='until_revoked',
                reason='Disposable GaussDB schema read for a future table')
    # Before the POST, persist the command and an existing leaf for the outer
    # cleanup hook. This also covers a lost POST or revoke response.
    current = REGISTRATION.ExactRecordGrants.target(engine, 'addp_acceptance', 'source', 'table', 'schema')
    journal.write_text(json.dumps([dict(engine=engine, request_id=command, target=current, action='read')]))
    receipt = preparer.request('POST', base, (201,), body).payload
    require(all(receipt.get(key) == body[key] for key in
                ('request_id', 'catalog_path', 'recipient_type', 'recipient_id', 'action', 'expiry_mode')) and
            receipt.get('node_recursive') is False and receipt.get('engine_id') == str(engine) and
            receipt.get('operator_principal_id') == operator and not receipt.get('item_fingerprint'),
            'GaussDB schema Grant did not bind the exact node and participants')
    # Test-owned isolated GaussDB. The original source role keeps native SELECT
    # even after platform withdrawal, so a native ACL cannot mask a regression.
    fixture.sql(state, """BEGIN;
CREATE TABLE addp_acceptance.node_future(id INTEGER PRIMARY KEY);
INSERT INTO addp_acceptance.node_future VALUES (37);
GRANT SELECT ON addp_acceptance.node_future TO fixture_reader;
CREATE SCHEMA node_control;
CREATE TABLE node_control.outside_source(id INTEGER PRIMARY KEY);
INSERT INTO node_control.outside_source VALUES (83);
GRANT USAGE ON SCHEMA node_control TO fixture_reader;
GRANT SELECT ON node_control.outside_source TO fixture_reader;
COMMIT;""")
    scan = SUPPORT.wait_for_scan(preparer, engine, time.monotonic()+180, scan_depth='basic',
                                 targets=[f'addp://engine/{engine}/path/addp_acceptance/node_future?type=table',
                                          f'addp://engine/{engine}/path/node_control/outside_source?type=table'])
    items = consumer.request('GET', f'/api/v1/meta/engines/{engine}/items?branch=addp_acceptance', (200,)).payload
    future_items = [item for item in items if item.get('full_name') == 'addp_acceptance.node_future']
    require(len(future_items) == 1, 'new table missing under the original schema grant')
    locator = SUPPORT.build_item_locator(engine, future_items[0])
    query = 'SELECT id FROM addp_acceptance.node_future ORDER BY id'
    before = fixture.table_read_count(state, 'node_future')
    allowed = sql_execution(consumer, engine, query, locator)
    require(allowed.get('status') == 'success' and
            allowed.get('metadata', {}).get('result', {}).get('summary', {}).get('preview_rows') == [{'id':37}],
            'schema Grant did not return the new table row')
    after = fixture.table_read_count(state, 'node_future')
    require(after - before == 1, 'allowed GaussDB query must issue exactly one business SELECT')
    existing, = [item for item in items if item.get('full_name') == 'addp_acceptance.source']
    current_before = fixture.table_read_count(state, 'source')
    existing_result = sql_execution(consumer, engine,
        'SELECT name FROM addp_acceptance.source WHERE id = 9007199254740993', SUPPORT.build_item_locator(engine, existing))
    require(existing_result.get('status') == 'success' and
            existing_result.get('metadata', {}).get('result', {}).get('summary', {}).get('preview_rows') == [{'name':'高斯正式接入中文'}],
            'schema Grant did not return the existing table row')
    current_reads = fixture.table_read_count(state, 'source') - current_before
    require(current_reads > 0, 'existing table query was absent from the owned source log')
    outside_before = fixture.table_read_count(state, 'outside_source', 'node_control')
    outside_result = sql_execution(consumer, engine, 'SELECT id FROM node_control.outside_source ORDER BY id',
                                      f'addp://engine/{engine}/path/node_control/outside_source?type=table')
    assert_source_read_denied(outside_result)
    outside_after = fixture.table_read_count(state, 'outside_source', 'node_control')
    outside_reads = outside_after - outside_before
    require(outside_reads == 0, 'schema Grant allowed a source read outside its namespace')
    join_before = fixture.table_read_count(state, 'node_future')
    joined = sql_execution(consumer, engine,
        'SELECT f.id FROM addp_acceptance.node_future f JOIN node_control.outside_source o ON f.id < o.id', locator)
    assert_source_read_denied(joined)
    join_after = fixture.table_read_count(state, 'node_future')
    join_reads = dict(node_future=join_after-join_before,
                      outside_source=fixture.table_read_count(state, 'outside_source', 'node_control')-outside_after)
    require(all(count == 0 for count in join_reads.values()), 'denied GaussDB JOIN issued a business SELECT')
    preparer.request('POST', base + '/' + command + '/revoke', (200,), {'reason':'End future-table read'})
    denied = sql_execution(consumer, engine, query, locator)
    require(len({result['execution_id'] for result in (allowed, existing_result, outside_result, joined, denied)}) == 5,
            'GaussDB cases must have distinct execution IDs')
    assert_source_read_denied(denied)
    final = fixture.table_read_count(state, 'node_future')
    require(final == join_after, 'withdrawn execution issued a new source SELECT')
    evidence = dict(engine_id=engine, principal_id=recipient, scope=scope, grant=command, scan=scan,
                    allowed_execution=allowed['execution_id'], denied_execution=denied['execution_id'],
                    allowed_source_selects=after-before, denied_source_selects=final-join_after,
                    existing_execution=existing_result['execution_id'], existing_source_selects=current_reads,
                    outside_denied_execution=outside_result['execution_id'], outside_source_selects=outside_reads,
                    join_denied_execution=joined['execution_id'], join_source_selects=join_reads)
    Path(SUPPORT.required_environment('ADDP_ONLINE_ARTIFACT_DIR'), 'gaussdb-node-read.json').write_text(json.dumps(evidence))
    journal.write_text('[]')


def cleanup(profile):
    journal = private_directory(profile) / 'readonly-sql-grants.json'
    preparer = SUPPORT.GatewayClient(SUPPORT.required_environment('GATEWAY_URL'), SUPPORT.required_environment('ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN'), 30)
    consumer = SUPPORT.GatewayClient(SUPPORT.required_environment('GATEWAY_URL'), SUPPORT.required_environment('ADDP_ONLINE_TEST_USER_ACCESS_TOKEN'), 30)
    directory = Path(SUPPORT.required_environment('ADDP_ONLINE_ARTIFACT_DIR'))
    cleanup_exact_read_grants(profile, journal, directory, preparer, consumer)


def cleanup_exact_read_grants(profile, journal, directory, preparer, consumer, *, evidence_name=None):
    pending = json.loads(journal.read_text())
    revoked, expired, errors = [], [], []
    for row in pending:
        try:
            expires_at = row.get('expires_at')
            response = preparer.request(
                'POST', f"/api/v1/system/engines/{row['engine']}/access_grants/{row['request_id']}/revoke",
                (200,404,409) if expires_at else (200,404),
                {'reason':'Disposable read-only SQL acceptance finished'})
            observed=consumer.request('POST', '/api/v1/system/engine-access/metadata-checks/meta-query', (200,), {'targets':[row['target']]}).payload
            require(isinstance(observed,dict) and observed.get('observed_at') and observed.get('targets')==[dict(target=row['target'],visible=False)], 'revoked record remains visible')
            consumer.request('POST', '/api/v1/system/engine-access/read-observations/current-source', (403,), {'targets':[row['target']]})
            if expires_at and response.status == 409:
                require(response.payload.get('error_code') == 'engine_access_grant_expired'
                        and datetime.fromisoformat(observed['observed_at']) >= datetime.fromisoformat(expires_at),
                        'expected System to confirm natural expiry during Grant cleanup')
                expired.append(row)
            else:
                revoked.append(row)
        except (RuntimeError,OSError,ValueError):
            errors.append(row['request_id'])
    report = dict(grants=revoked, failed_requests=errors, metadata_hidden=not errors, read_denied=not errors)
    if expired:
        report['expired_grants'] = expired
    (directory / (evidence_name or f'{profile.engine_type}-grant-cleanup.json')).write_text(json.dumps(report))
    require(not errors,'read-only SQL Grant cleanup incomplete')
    return report


def validate_structure(item,profile):
    attrs=item.get('attributes',{})
    table=attrs.get('type_info',{}).get('table',{})
    require(item.get('row_count') is None and 'row_count' not in table and not attrs.get('capabilities'), 'public Meta leaked content statistics or enrichment')
    validate_fields(item,profile)


def select_source(items, profile):
    expected={profile.namespace+'.'+table for table in profile.catalog_tables}
    require(isinstance(items,list) and len(items)==len(expected) and
            {item.get('full_name') for item in items}==expected and
            all(item.get('item_type')=='table' for item in items),
            'scan leaked ungranted tables or omitted the expected examples')
    return next(item for item in items if item['full_name']==profile.namespace+'.source')


def validate_fields(item, profile):
    require(item.get('item_type')=='table' and item.get('full_name')==profile.namespace+'.source' and bool(item.get('fingerprint')), 'scanned read-only SQL item identity differs')
    attrs=item.get('attributes',{})
    require(attrs.get('schema_version')==1 and attrs.get('item',{}).get('data_type')=='table', 'Meta item attributes required')
    table=attrs.get('type_info',{}).get('table',{})
    fields=table.get('fields',[])
    require(table.get('primary_key')==['name','id'], f"read-only SQL native primary key order differs: {table.get('primary_key')!r}")
    require({f['name'] for f in fields if f.get('primary_key')}=={'name','id'}, 'read-only SQL primary key membership differs')
    require([f['name'] for f in fields]==list(profile.source_columns), 'read-only SQL source column order differs')
    by_name={field['name']:field for field in fields}
    require(by_name['id'].get('type')=='bigint' and by_name['id'].get('primary_key') is True and fields[2].get('type')=='decimal' and fields[2].get('precision')==38 and fields[2].get('scale')==18, 'read-only SQL bigint/Decimal schema lost')
    caps=attrs.get('capabilities',{})
    require(not any(key in caps for key in ('indexing','constraints','partitioning','spatial')), 'uncertified enrichment persisted')


def validate_item(item,profile):
    validate_fields(item,profile)
    count=item['attributes']['type_info']['table'].get('row_count')
    require(count==2,f'read-only SQL exact row count differs: {count!r}')


def validate_preview(payload, profile):
    data=payload.get('data',{})
    require(payload.get('preview_type')=='table' and data.get('columns')==list(profile.source_columns) and data.get('total')==2, 'read-only SQL preview shape differs')
    rows=data.get('rows',[])
    require(len(rows)==2 and all(isinstance(r.get('id'),str) and isinstance(r.get('amount'),str) for r in rows), 'bigint/Decimal must enter JSON as exact strings')
    values={r['id']:r for r in rows}
    require(set(values)=={'2','9007199254740993'}, 'bigint JSON lost precision')
    require(values['9007199254740993']['name']==profile.sample_name and values['9007199254740993']['amount']=='12345678901234567890.123456789012345678', 'Chinese or Decimal(38,18) changed')
    require(values['2']['name']=='保留尾空格  ' and Decimal(values['2']['amount'])==Decimal('-0.000000000000000001'), 'trailing spaces or negative Decimal changed')
    require(values['9007199254740993']['optional_text'] is None and values['2']['optional_text']==profile.empty_value, 'native NULL/empty-string semantics changed')
    return rows


def run_browser(report):
    output=Path(SUPPORT.required_environment('ADDP_ONLINE_ARTIFACT_DIR'))/(report['engine_type']+'-console.json')
    output.unlink(missing_ok=True)
    environment={**online_browser.browser_env(os.environ, *online_browser.USER_API),'ADDP_ONLINE_READONLY_SQL_EXPECTATIONS':json.dumps(report),'ADDP_ONLINE_READONLY_SQL_BROWSER_REPORT':str(output)}
    result=subprocess.run(['npm','exec','--','playwright','test','e2e/online/readonly-sql-consumer-flow.spec.js','--config=playwright.online.config.js'],cwd=Path(__file__).resolve().parents[2]/'console/frontend',env=environment)
    require(result.returncode==0 and output.is_file(), 'read-only SQL Console acceptance failed or omitted evidence')
    actual=json.loads(output.read_text())
    validate_browser_report(actual,report,PROFILES[report['engine_type']])
    return actual


def validate_browser_report(actual,report,profile):
    expected={key:report[key] for key in ('run_id','tenant_id','principal_id','engine_id')}
    require({key:actual.get(key) for key in expected}==expected,'Console consumer identity evidence differs')
    queries=actual.get('queries',[])
    require(len(queries)==2 and len({q.get('execution_id') for q in queries})==2, 'two distinct workbench executions required')
    for index,query in enumerate(queries):
        require(query.get('status')=='success' and query.get('effect')=='read', 'workbench read execution failed')
        fields=query.get('fields',[])
        require([field.get('name') for field in fields]==['id','name','amount','optional_text']+(['bound_text'] if index else []), 'workbench output schema differs')
        require(fields[0].get('type')=='bigint' and fields[2].get('type')=='decimal' and fields[2].get('precision')==38 and fields[2].get('scale')==18, 'workbench real bigint/Decimal schema lost')
        if index==0:
            validate_preview({'preview_type':'table','data':{'columns':list(profile.source_columns),'total':2,'rows':query.get('rows')}}, profile)
        else:
            rows=query.get('rows',[])
            expected_rows=[row for row in queries[0]['rows'] if int(row['id'])>=3]
            require(len(rows)==len(expected_rows)==1, 'integer parameter did not filter the source')
            require({key:rows[0].get(key) for key in expected_rows[0]}==expected_rows[0], 'parameter query changed exact values')
    require(all(row.get('bound_text')=="中文' OR 1=1 --" for row in queries[1]['rows']), 'text parameter was not bound exactly')


def run(client,tenant,engine,timeout,profile):
    require(tenant>1,'disposable nondefault Tenant required')
    identity=API.validate_user_identity(client,tenant,PERMISSIONS)
    context=client.request('GET','/api/v1/system/auth/context',(200,)).payload
    actual={p for role in context['authorization']['role_assignments'] for p in role['permissions']}
    require(actual==PERMISSIONS,'consumer has extra permissions')
    engines=client.request('GET','/api/v1/system/engine-catalog/engines',(200,)).payload
    matches=[e for e in engines if e['id']==engine]
    require(len(matches)==1 and matches[0].get('engine_type')==profile.engine_type and 'connection_info' not in matches[0], 'read-only SQL registration identity or credential boundary differs')
    storage=matches[0].get('capabilities',{}).get('storage',{})
    require(storage.get('store',{}).get('batch_read') is True and not storage.get('store',{}).get('batch_write'), 'read-only capabilities differ')
    require(not os.environ.get('ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN') and not os.environ.get('ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN'),'preparation credentials leaked into consumer stage')
    scan=json.loads((private_directory(profile)/'readonly-sql-scan.json').read_text())
    items=client.request('GET',f'/api/v1/meta/engines/{engine}/items?branch={profile.namespace}',(200,)).payload
    item=select_source(items,profile)
    validate_structure(item,profile)
    metadata_only=[]
    for name in profile.catalog_tables[1:]:
        record=next(row for row in items if row['full_name']==profile.namespace+'.'+name)
        locator=SUPPORT.build_item_locator(engine,record)
        client.request('GET','/api/v1/manager/preview?'+urlencode({'locator':locator,'page':1,'page_size':20}),(403,))
        target=REGISTRATION.ExactRecordGrants.target(engine,profile.namespace,name,'table')
        client.request('POST','/api/v1/system/engine-access/read-observations/current-source',(403,),{'targets':[target]})
        metadata_only.append(dict(target=target,locator=locator,preview_status=403,content_readable=False))
    target=SUPPORT.build_item_locator(engine,item)
    preview=client.request('GET','/api/v1/manager/preview?'+urlencode({'locator':target,'page':1,'page_size':20}),(200,)).payload
    rows=validate_preview(preview,profile)
    protected={row['key']:row['value'] for row in preview['data']['item_meta']['attributes']}
    validate_item(dict(item,attributes=protected),profile)
    report={'suite':profile.engine_type+'-consumer-flow','engine_type':profile.engine_type,'namespace':profile.namespace,'source_columns':list(profile.source_columns),'sample_name':profile.sample_name,'text_cast':profile.text_cast,'run_id':SUPPORT.required_environment('ADDP_ONLINE_TEST_RUN_ID'),'tenant_id':tenant,'principal_id':str(context['principal']['id']),'engine_id':engine,'engine_name':matches[0]['name'],'scan_execution_id':scan,'item_id':item['id'],'locator':target,'rows':rows,'identity':identity,'permissions':sorted(PERMISSIONS),'catalog_tables':list(profile.catalog_tables),'metadata_only':metadata_only}
    report['browser']=run_browser(report)
    return report


def sql_execution(client, engine, query, locator, *, on_submitted=None):
    submitted = client.request('POST', '/api/v1/develop/executions', (200,), {
        'dev_type': 'query', 'trigger_type': 'manual', 'execution_config': {'engine_id': engine},
        'content': {'query_type': 'sql', 'query': query, 'target_locator': locator},
        'timeout': 120,
    }).payload['execution_id']
    require(isinstance(submitted, str) and submitted, 'missing Develop execution ID')
    if on_submitted is not None:
        on_submitted(submitted)
    deadline = time.monotonic() + 120
    while time.monotonic() < deadline:
        result = client.request('GET', f'/api/v1/develop/executions/{submitted}/result', (200,)).payload
        require(result.get('execution_id') == submitted, 'wrong execution result')
        if result.get('status') not in ('pending', 'running'):
            break
        time.sleep(1)
    else:
        raise API.SuiteError('Develop execution did not reach a terminal state within 120 seconds')
    return result


def assert_source_read_denied(result):
    details = result.get('error_details') or {}
    diagnostic = details.get('diagnostic') or {}
    require(result.get('status') == 'failed' and details.get('code') == 'develop.query.source_read_denied' and
            diagnostic.get('stage') == 'authorization' and diagnostic.get('reason') == 'permission_denied',
            'execution did not fail during source authorization')
    require((result.get('metadata') or {}).get('result') is None and not result.get('rows_affected'),
            'unauthorized execution returned a result')


def run_dameng_source_grants(consumer, preparer, tenant, engine, private, directory, *,
                             reader, read_audit, calibrate, close_audit):
    """Run with an isolated fixture's collector and native DM8 probe callbacks.

    calibrate(sql) runs a one-row read as the reader. close_audit(sql) runs
    the closing probe on a separate reader connection, waits for its log
    to be flushed, then returns the complete snapshot of the same stream.
    """
    audit = import_module('scripts.test.dameng-source-audit')
    require(re.fullmatch(r'ADDP_READ_[A-Z0-9]+', reader), 'expected a dedicated DM8 fixture reader')
    profile = DM8_PROFILE
    source, control = profile.catalog_tables
    locator = f'addp://engine/{engine}/path/{profile.namespace}/{source}?type=table'
    plain = ('SELECT a.ITEM_CODE AS "fixture_code" FROM ADDP_BUSINESS.ADDP_RELATIONAL_SAMPLE a '
             'WHERE a.ID = 1')
    join = ('SELECT a.ITEM_CODE AS "fixture_code" FROM ADDP_BUSINESS.ADDP_RELATIONAL_SAMPLE a '
            'JOIN ADDP_BUSINESS.ADDP_ENGINE_PROBE b ON a.ID = b.ID WHERE a.ID = 1')
    evidence = dict(tenant_id=tenant, engine_id=engine, checks={})
    checks = evidence['checks']

    def run_case(window_start, phase, query, locked_tables, expected_selects):
        prior_ids = {other.get('execution_id') for other in checks.values()}
        check = checks[phase] = {}

        def record_submission(execution_id):
            check['execution_id'] = execution_id
            require(execution_id not in prior_ids, 'expected a new Develop execution ID')

        result = sql_execution(consumer, engine, query, locator, on_submitted=record_submission)
        details = result.get('error_details') or {}
        diagnostic = details.get('diagnostic') or {}
        check.update(status=result.get('status'), code=details.get('code'),
                     stage=diagnostic.get('stage'), reason=diagnostic.get('reason'))
        window_end = None
        try:
            window_end = close_audit(audit.END)
            paths = tuple((profile.namespace, table) for table in locked_tables)
            check.update(audit.verify_window(window_start, window_end, reader, expected_selects, paths))
        except ValueError as error:
            check['source_audit_failed'] = True
            check['source_audit_reason'] = str(error)
            if window_end is not None:
                check['source_audit_shape'] = audit.diagnostic_shape(window_start, window_end, reader)
            raise API.SuiteError(f'DM8 audit for {phase} ({check["execution_id"]}): {error}') from error
        if expected_selects:
            summary = result.get('metadata', {}).get('result', {}).get('summary', {})
            require(result.get('status') == 'success' and summary.get('preview_rows') == [
                {'fixture_code': profile.sample_name}], 'authorized DM8 query did not return the fixture row')
        else:
            assert_source_read_denied(result)
        return window_end

    journal = create_grant_journal(private)
    try:
        try:
            _, evidence['principal_id'] = prepare_exact_read_grants(
                profile, tenant, engine, private, journal, preparer, consumer)
            window_start = read_audit()
            calibrate(plain)
            baseline = None
            try:
                baseline = close_audit(audit.END)
                evidence['calibration'] = audit.verify_window(window_start, baseline, reader, 1)
            except ValueError as error:
                evidence['calibration_failure'] = str(error)
                if baseline is not None:
                    evidence['calibration_audit_shape'] = audit.diagnostic_shape(window_start, baseline, reader)
                raise
            authorized = run_case(baseline, 'authorized', plain, (source,), 1)
            denied = run_case(authorized, 'ungranted_join', join, (source, control), 0)
        finally:
            cleanup_exact_read_grants(profile, journal, directory, preparer, consumer)
        run_case(denied, 'revoked', plain, (source,), 0)
    finally:
        (directory / 'dameng-develop-source-reads.json').write_text(json.dumps(evidence, indent=2))
    return evidence


def run_dameng_node_grants(consumer, preparer, tenant, engine, private, directory, *,
                          reader, read_audit, calibrate, close_audit, create_table):
    """Run the shared node matrix against an exclusive DM8 source fixture."""
    audit = import_module('scripts.test.dameng-source-audit')
    require(re.fullmatch(r'ADDP_READ_[A-Z0-9]+', reader), 'expected a dedicated DM8 fixture reader')
    profile = DM8_PROFILE
    API.validate_user_identity(consumer, tenant, PERMISSIONS)
    participants = REGISTRATION.source_grant_participants(preparer, consumer, tenant, scan_preparation=True)
    table = f'{profile.namespace}.{profile.catalog_tables[0]}'
    before = read_audit()
    calibrate(f'SELECT ITEM_CODE FROM {table} WHERE ID = 1')
    calibration = audit.verify_window(before, close_audit(audit.END), reader, 1)

    def observe(before, tables, allowed):
        return audit.verify_window(before, close_audit(audit.END), reader, int(allowed), tables)

    journal = create_grant_journal(private)
    try:
        return verify_node_grants(profile, preparer, consumer, engine, participants, journal,
                                  directory=directory, dameng=(reader, read_audit, create_table, observe, calibration))
    finally:
        if json.loads(journal.read_text()):
            cleanup_exact_read_grants(profile, journal, directory, preparer, consumer,
                                      evidence_name='dameng-node-failure-cleanup.json')
        journal.unlink()


def verify_gaussdb_revoked_execution(client, tenant, engine, directory):
    report = json.loads((directory / 'gaussdb-consumer-flow.json').read_text())
    browser = report['browser']
    run_id = SUPPORT.required_environment('ADDP_ONLINE_TEST_RUN_ID')
    API.validate_user_identity(client, tenant, PERMISSIONS)
    identity = client.request('GET', '/api/v1/system/auth/context', (200,)).payload
    require(browser['principal_id'] == str(identity['principal']['id']) and
            browser['tenant_id'] == tenant and browser['engine_id'] == engine and
            browser['run_id'] == run_id, 'revocation check must use the original consumer and engine')
    cleanup = json.loads((directory / 'gaussdb-grant-cleanup.json').read_text())
    target = REGISTRATION.ExactRecordGrants.target(engine, 'addp_acceptance', 'source', 'table', 'schema')
    grants = cleanup['grants']
    require(cleanup['read_denied'] is True and not cleanup['failed_requests'] and len(grants) == 1 and
            grants[0]['engine'] == engine and grants[0]['action'] == 'read' and grants[0]['target'] == target,
            'confirmed revocation of the fixture source required')
    first = browser['queries'][0]
    require(first['status'] == 'success' and len(first['rows']) == 2 and
            first['query'] == 'SELECT id,name,amount,optional_text FROM addp_acceptance.source ORDER BY id',
            'successful reference query required before revocation')
    result = sql_execution(client, engine, first['query'], first['target_locator'])
    submitted = result['execution_id']
    require(submitted not in {q['execution_id'] for q in browser['queries']},
            'revocation check requires a fresh execution')
    assert_source_read_denied(result)
    details = result['error_details']
    diagnostic = details['diagnostic']
    evidence = dict(run_id=run_id, tenant_id=tenant, engine_id=engine, principal_id=browser['principal_id'],
                    allowed_execution=first['execution_id'], denied_execution=submitted, code=details['code'],
                    stage=diagnostic['stage'], result_delivered=False)
    (directory / 'gaussdb-revoked-execution.json').write_text(json.dumps(evidence))


ANALYTIC_SQL_READ = "SELECT optional_text FROM business.source WHERE id = 2"
STARROCKS_JOIN = ("SELECT a.name FROM business.source a "
                  "JOIN business.customers b ON a.id = b.customer_id")


def audit_business_selects(before, after, *, source_user='business_reader'):
    require(after.startswith(before), 'FE audit window was replaced or rotated')
    ids = []
    for line in after[len(before):].splitlines():
        metadata, separator, statement = line.partition('|Stmt=')
        if not separator or f'|User={source_user}|' not in metadata:
            continue
        normalized = statement.replace('`', '').lower()
        if not re.match(r"^\s*select\b", normalized) or not re.search(
                r"\b(?:from|join)\s+(?:(?:default_catalog|internal)\.)?"
                r"(?:(?:business\.)?(?:source|customers)|node_control\.source|"
                r"(?:business|node_future)\.node_grant_future)(?![\w$])", normalized):
            continue
        match = re.search(r"\|QueryId=([^|]+)", metadata)
        require(match and match[1] not in ('', 'null', 'NaN'), 'missing native FE query ID')
        ids.append(match[1])
    return ids


def audit_native_record_delta(before, after):
    previous, current = before.split(), after.split()
    require(current[:len(previous)] == previous, 'source audit window changed')
    ids = current[len(previous):]
    require(all(re.fullmatch(r'[0-9]+:[0-9]+', query_id) for query_id in ids),
            'unexpected source audit statement identity')
    return ids


def oracle_business_audit_delta(before, after):
    previous, current = before.split(), after.split()
    require(current[:len(previous)] == previous, 'Oracle audit window changed')
    outcomes = {}
    for row in current[len(previous):]:
        match = re.fullmatch(r'([0-9]+:[0-9]+):([0-9]+)', row)
        require(match and match[1] not in outcomes, 'invalid Oracle audit statement outcome')
        outcomes[match[1]] = int(match[2])
    return outcomes


def opengauss_business_audit():
    log = subprocess.check_output(
        ['bash', 'business/scripts/online-opengauss-consumer-fixture.sh', 'online-audit'],
        text=True, timeout=30)
    # openGauss appends its query ID and module after the configured log_line_prefix.
    header = re.compile(r'^pid=(\d+) user=addp_grant_reader +\d+ \[[^\]\r\n]+\] LOG:\s+'
                        r'(?:statement:|execute [^:]+:)\s*'
                        r'(?:DECLARE\s+addp_query_read_cursor\s+NO\s+SCROLL\s+CURSOR\s+FOR\s+)?(?:SELECT|WITH)\b', re.I)
    table = re.compile(r'\b(?:FROM|JOIN)\s+(?:ONLY\s+)?(?:'
                       r'"?public"?\s*\.\s*"?addp_online_consumer_(?:source|target|future)"?|'
                       r'"?node_control"?\s*\.\s*"?addp_online_consumer_source"?|'
                       r'"?node_future"?\s*\.\s*"?addp_online_consumer_future"?)(?![\w$])', re.I)
    return '\n'.join(f'{match[1]}:{index}'
                     for index, record in enumerate(re.split(r'(?m)(?=^pid=)', log))
                     if (match := header.match(record)) and table.search(record))


def calibrate_opengauss_audit():
    ids = opengauss_business_audit().splitlines()
    directory = Path(SUPPORT.required_environment('ADDP_ONLINE_ARTIFACT_DIR'))
    (directory / 'opengauss-source-audit-calibration.json').write_text(json.dumps(
        {'expected_source_selects': 1, 'source_selects': len(ids), 'native_query_ids': ids}))
    require(len(ids) == 1, 'openGauss calibration did not observe exactly one source business SELECT')


def clickhouse_audit_delta(before, after, execution_id):
    require(after.startswith(before), 'ClickHouse audit window changed')
    ids = after[len(before):].splitlines()
    require(all(query_id == execution_id for query_id in ids),
            'ClickHouse source query ID did not match the Develop execution')
    return ids


def analytic_source_audit(kind):
    return subprocess.check_output(
        ['bash', f'scripts/test/common-{kind}-decimal-gate.sh', 'online-audit'], text=True, timeout=30)


def verify_node_grants(profile, preparer, consumer, engine, participants, journal, *, directory=None, dameng=None):
    operator, recipient = participants
    if directory is None:
        directory = Path(SUPPORT.required_environment('ADDP_ONLINE_ARTIFACT_DIR'))
    evidence = dict(engine_id=engine, principal_id=recipient, grants={}, scans={}, checks={})
    base = f'/api/v1/system/engines/{engine}/access_grants'
    kind, namespace = profile.engine_type, profile.namespace_term
    existing = (profile.namespace, profile.catalog_tables[0])
    uppercase = kind in ('oracle', 'dameng')
    outside = ('NODE_CONTROL' if uppercase else 'node_control', existing[1])
    if kind == 'dameng':
        reader, read_audit, create_table, observe, calibration = dameng
        evidence.update(source_user=reader, calibration=calibration)
        field, row_id, existing_value = 'ITEM_CODE', 1, profile.sample_name
        outside_value, future_value, root_value = 'DM8-OUTSIDE', 'DM8-NODE-FUTURE', 'DM8-ROOT-FUTURE'
        future = (profile.namespace, 'NODE_GRANT_FUTURE')
    elif kind in ('starrocks', 'doris', 'clickhouse', 'oracle'):
        if kind == 'starrocks':
            fixture = import_module('business.starrocks.admission')
            read_audit, reader = fixture.read_business_audit, fixture.HOSTED_SOURCE_USER
            create_table = fixture.create_node_grant_table
            outside_value, future_value, root_value = 'SR-OUTSIDE', 'SR-NODE-FUTURE', 'SR-ROOT-FUTURE'
        else:
            reader = 'business_reader'
            read_audit = partial(analytic_source_audit, kind)
            prefix = kind.upper()
            outside_value, future_value, root_value = f'{prefix}-OUTSIDE', f'{prefix}-NODE-FUTURE', f'{prefix}-ROOT-FUTURE'

            def create_table(phase):
                subprocess.run(['bash', f'scripts/test/common-{kind}-decimal-gate.sh', f'online-node-{phase}'],
                               check=True, timeout=30)

        if kind == 'oracle':
            evidence['source_user'] = 'BUSINESS_READER'
            field, row_id, existing_value = 'NAME', 1, 'ADDP Demo Campus'
            future = (profile.namespace, 'NODE_GRANT_FUTURE')
        else:
            audit_delta = partial(audit_business_selects, source_user=reader)
            evidence['source_user'] = reader
            field, row_id, existing_value = 'optional_text', 2, ''
            future = (profile.namespace, 'node_grant_future')
    else:
        read_audit, audit_delta = opengauss_business_audit, audit_native_record_delta
        field, row_id, existing_value = 'item_code', 1, 'OG-1001'
        outside_value, future_value, root_value = 'OG-OUTSIDE', 'OG-NODE-FUTURE', 'OG-ROOT-FUTURE'
        future = (profile.namespace, 'addp_online_consumer_future')

        def create_table(phase):
            action = 'online-root-future' if phase == 'root' else 'online-node-future'
            subprocess.run(['bash', 'business/scripts/online-opengauss-consumer-fixture.sh', action],
                           check=True, timeout=30)

    root_future = ('NODE_FUTURE' if uppercase else 'node_future', future[1])

    def locator(table):
        return f'addp://engine/{engine}/path/{"/".join(table)}?type=table'

    def scan(table):
        target = locator(table)
        evidence['scans'][target] = SUPPORT.wait_for_scan(
            preparer, engine, time.monotonic()+180, scan_depth='basic', targets=[target])

    def grant(phase, table, *, expires_at=None):
        recursive = phase == 'root'
        target = REGISTRATION.ExactRecordGrants.target(engine, *table, 'table', namespace)
        scope = dict(target, segments=target['segments'][:1 if recursive else 2])
        command = str(uuid.uuid4())
        body = dict(request_id=command, catalog_path=scope, node_recursive=recursive, action='read',
                    recipient_type='user', recipient_id=recipient,
                    expiry_mode='at_time' if expires_at else 'until_revoked',
                    reason=f'Disposable {kind} {phase} read')
        if expires_at:
            body['expires_at'] = expires_at.isoformat()
        # Each phase owns one Grant. Keep its intent available to the outer stop
        # hook even if issuance or cleanup loses its HTTP response.
        pending = dict(engine=engine, request_id=command, target=target, action='read')
        if expires_at:
            pending['expires_at'] = body['expires_at']
        journal.write_text(json.dumps([pending]))
        receipt = preparer.request('POST', base, (201,), body).payload
        evidence['grants'][phase] = receipt
        require(all(receipt.get(key) == body[key] for key in
                    ('request_id', 'catalog_path', 'recipient_type', 'recipient_id', 'action', 'expiry_mode'))
                and receipt.get('node_recursive') is recursive and receipt.get('engine_id') == str(engine)
                and receipt.get('operator_principal_id') == operator and receipt.get('approval_mode') == 'independent'
                and receipt.get('revocation') is None
                and not receipt.get('item_fingerprint') and not receipt.get('boundary_hash'),
                f'{kind} {phase} Grant did not bind the exact scope and participants')
        if expires_at:
            require(datetime.fromisoformat(receipt['expires_at']) == expires_at,
                    f'{kind} root Grant expiry differs from the approved expiry')
        return target

    def check(phase, table, expected=None, *, join=None):
        alias = '"optional_text"' if uppercase else 'optional_text'
        query = f'SELECT a.{field} AS {alias} FROM {".".join(table)} a'
        if join:
            query += f' JOIN {".".join(join)} b ON a.id=b.id'
        query += f' WHERE a.id = {row_id}'
        before = read_audit()
        record = evidence['checks'][phase] = dict(query=query)
        def submitted(execution_id):
            require(all(other.get('execution_id') != execution_id for other in evidence['checks'].values()),
                    f'{kind} node checks must have distinct Develop execution IDs')
            record['execution_id'] = execution_id
        result = sql_execution(consumer, engine, query, locator(table), on_submitted=submitted)
        details = result.get('error_details') or {}
        record.update(status=result.get('status'), code=details.get('code'), diagnostic=details.get('diagnostic'))
        if kind == 'dameng':
            tables = (table, join) if join else (table,)
            try:
                record.update(observe(before, tables, expected is not None))
            except ValueError as error:
                record['source_audit_reason'] = str(error)
                raise API.SuiteError(f'DM8 audit for {phase} ({record["execution_id"]}): {error}') from error
            ids = record['native_select_ids']
        else:
            after = read_audit()
        if kind == 'clickhouse':
            ids = clickhouse_audit_delta(before, after, result['execution_id'])
        elif kind == 'oracle':
            outcomes = oracle_business_audit_delta(before, after)
            record['oracle_return_codes'] = outcomes
            ids = list(outcomes)
        elif kind != 'dameng':
            ids = audit_delta(before, after)
        record.update(source_selects=len(ids), native_query_ids=ids)
        if expected is None:
            assert_source_read_denied(result)
            require(not ids, f'denied {kind} node execution issued a business SELECT')
        else:
            summary = result.get('metadata', {}).get('result', {}).get('summary', {})
            require(result.get('status') == 'success' and summary.get('preview_rows') == [{'optional_text': expected}],
                    f'{kind} node Grant did not return the expected row')
            require(len(ids) == 1, f'authorized {kind} node execution must issue one business SELECT')
            if kind == 'oracle':
                require(outcomes[ids[0]] == 0, 'Oracle rejected the authorized node query')

    try:
        if kind in ('doris', 'starrocks', 'clickhouse', 'oracle', 'dameng'):
            create_table('outside')
        if kind == 'dameng':
            scan(existing)
        scan(outside)
        grant(namespace, existing)
        check(f'{namespace}_existing', existing, existing_value)
        create_table('namespace')
        scan(future)
        check(f'{namespace}_future', future, future_value)
        check(f'{namespace}_outside', outside)
        check(f'{namespace}_outside_join', existing, join=outside)
        cleanup_exact_read_grants(profile, journal, directory, preparer, consumer,
                                  evidence_name=f'{kind}-{namespace}-grant-cleanup.json')
        check(f'{namespace}_revoked', future)
        journal.write_text('[]')

        expires_at = datetime.now(timezone.utc).replace(microsecond=0) + timedelta(seconds=120)
        outside_target = grant('root', outside, expires_at=expires_at)
        check('root_existing', outside, outside_value)
        create_table('root')
        scan(root_future)
        check('root_future', root_future, root_value)
        time.sleep(max(0, (expires_at - datetime.now(timezone.utc)).total_seconds() + 1))
        observed = consumer.request('POST', '/api/v1/system/engine-access/metadata-checks/meta-query', (200,),
                                    {'targets':[outside_target]}).payload
        require(observed.get('targets') == [dict(target=outside_target, visible=False)]
                and datetime.fromisoformat(observed['observed_at']) >= expires_at,
                'System still displayed the expired root scope or observed it before expiry')
        evidence['root_expiry_observed_at'] = observed['observed_at']
        check('root_expired', root_future)
        cleanup = cleanup_exact_read_grants(profile, journal, directory, preparer, consumer,
                                            evidence_name=f'{kind}-root-grant-cleanup.json')
        require(len(cleanup.get('expired_grants', [])) == 1, 'root Grant must end by natural expiry')
        journal.write_text('[]')
    finally:
        (directory / f'{kind}-node-read.json').write_text(json.dumps(evidence))
    return evidence


def verify_analytic_reads(profile, client, tenant, engine, directory, revoked):
    audit_reader = 'business_reader'
    if profile.engine_type == 'opengauss':
        read_audit = opengauss_business_audit
        join = ('SELECT a.id FROM public.addp_online_consumer_source a '
                'JOIN public.addp_online_consumer_target b ON a.id=b.id')
    elif profile.engine_type == 'highgo':
        fixture = import_module('business.scripts.online-highgo-consumer-fixture')
        fixture.guard()
        def read_audit():
            return '\n'.join(fixture.source_audit())
        join = 'SELECT a.id FROM addp_business.addp_engine_probe a JOIN addp_business.customers b ON a.id=b.id'
    elif profile.engine_type in ('clickhouse', 'doris', 'oracle'):
        read_audit = partial(analytic_source_audit, profile.engine_type)
        join = "SELECT a.id FROM business.source a JOIN business.customers b ON a.id=b.id"
    else:
        fixture = import_module('business.starrocks.admission')
        read_audit, audit_reader = fixture.read_business_audit, fixture.HOSTED_SOURCE_USER
        join = STARROCKS_JOIN
    identity = API.validate_user_identity(client, tenant, PERMISSIONS)
    context = client.request('GET', '/api/v1/system/auth/context', (200,)).payload
    principal_id = str(context['principal']['id'])
    source = profile.catalog_tables[0]
    locator = f'addp://engine/{engine}/path/{profile.namespace}/{source}?type=table'
    plain = ANALYTIC_SQL_READ
    expected_checks = {'authorized', 'ungranted_join'}
    if profile.engine_type == 'opengauss':
        plain = 'SELECT item_code AS optional_text FROM public.addp_online_consumer_source WHERE id = 1'
    if profile.engine_type == 'highgo':
        plain = 'SELECT engine_name AS optional_text FROM addp_business.addp_engine_probe WHERE id = 1'
    if profile.engine_type == 'oracle':
        plain = 'SELECT TO_CHAR(ID) AS "optional_text" FROM ADDP.CUSTOMER_LOCATIONS WHERE ID = 1'
        join = 'SELECT a.ID FROM ADDP.CUSTOMER_LOCATIONS a JOIN ADDP.ORDERS b ON a.ID=b.CUSTOMER_ID'
        expected_checks.add('spatial_authorized')
    evidence_path = directory / f'{profile.engine_type}-develop-source-reads.json'
    if revoked:
        evidence = json.loads(evidence_path.read_text())
        require(evidence['engine_id'] == engine and evidence['identity'] == identity and
                evidence['principal_id'] == principal_id and
                set(evidence['checks']) == expected_checks,
                'revocation check requires the original consumer and successful test window')
        cleanup = json.loads((directory / f'{profile.engine_type}-grant-cleanup.json').read_text())
        target = REGISTRATION.ExactRecordGrants.target(engine, profile.namespace, source, 'table', profile.namespace_term)
        require(not cleanup['failed_requests'] and any(row['engine'] == engine and
                row['action'] == 'read' and row['target'] == target for row in cleanup['grants']),
                'confirmed revocation of the fixture source required')
        cases = [('revoked', plain, False)]
    else:
        evidence = dict(identity=identity, principal_id=principal_id, engine_id=engine, checks={})
        cases = [('authorized', plain, True), ('ungranted_join', join, False)]
        if profile.engine_type == 'oracle':
            cases.insert(1, ('spatial_authorized',
                'SELECT MDSYS.SDO_UTIL.TO_WKTGEOMETRY(MDSYS.SDO_CS.TRANSFORM(SHAPE, 3857)) AS "wkt" '
                'FROM ADDP.CUSTOMER_LOCATIONS WHERE ID = 1', True))
    checks = evidence['checks']
    try:
        for phase, query, allowed in cases:
            before = read_audit()
            result = sql_execution(client, engine, query, locator)
            execution_id = result['execution_id']
            require(execution_id not in {check['execution_id'] for check in checks.values()},
                    'expected a new Develop execution ID')
            after = read_audit()
            if profile.engine_type == 'clickhouse':
                ids = clickhouse_audit_delta(before, after, execution_id)
            elif profile.engine_type == 'oracle':
                outcomes = oracle_business_audit_delta(before, after)
                ids = list(outcomes)
            elif profile.engine_type in ('highgo', 'opengauss'):
                ids = audit_native_record_delta(before, after)
            else:
                ids = audit_business_selects(before, after, source_user=audit_reader)
            details = result.get('error_details') or {}
            diagnostic = details.get('diagnostic') or {}
            checks[phase] = dict(execution_id=execution_id, status=result.get('status'),
                                 query=query, source_selects=len(ids), native_query_ids=ids,
                                 audit_start_bytes=len(before.encode()), audit_end_bytes=len(after.encode()),
                                 code=details.get('code'), stage=diagnostic.get('stage'),
                                 reason=diagnostic.get('reason'))
            if profile.engine_type == 'oracle':
                checks[phase]['oracle_return_codes'] = outcomes
            if allowed:
                summary = result.get('metadata', {}).get('result', {}).get('summary', {})
                rows = summary.get('preview_rows')
                if phase == 'spatial_authorized':
                    matches = isinstance(rows, list) and len(rows) == 1 and str(rows[0].get('wkt', '')).startswith('POINT (')
                else:
                    expected_text = {'oracle': '1', 'highgo': 'HighGo V4.5 Business', 'opengauss': 'OG-1001'}.get(profile.engine_type, '')
                    matches = rows == [{'optional_text': expected_text}]
                require(result.get('status') == 'success' and matches, 'authorized query did not return the fixture row')
                require(len(ids) == 1, 'expected exactly one source business SELECT')
                if profile.engine_type == 'oracle':
                    require(outcomes[ids[0]] == 0, 'Oracle rejected the authorized query')
            else:
                assert_source_read_denied(result)
                require(not ids, 'denied execution emitted a business SELECT')
    finally:
        evidence_path.write_text(json.dumps(evidence, ensure_ascii=False, indent=2))
    return evidence


def main():
    parser=argparse.ArgumentParser()
    parser.add_argument('--engine-type',choices=PROFILES,required=True)
    parser.add_argument('operation',nargs='?',choices=['prepare','cleanup','verify-revoked'])
    arguments=parser.parse_args()
    profile=PROFILES[arguments.engine_type]
    require(os.environ.get('ADDP_ONLINE_HOSTED')=='1' and os.environ.get('ADDP_ONLINE_TEST')=='1','Hosted Online entry required')
    tenant=SUPPORT.positive_int(SUPPORT.required_environment('ADDP_ONLINE_TEST_TENANT_ID'),'Tenant')
    engine=SUPPORT.positive_int(SUPPORT.required_environment('ADDP_ONLINE_CONSUMER_ENGINE_ID'),'read-only SQL')
    if arguments.operation:
        require(os.environ.get('GITHUB_ACTIONS')=='true' and os.environ.get('RUNNER_OS')=='Linux' and os.environ.get('ADDP_ONLINE_HOST')=='1','disposable Hosted Linux required')
        if arguments.operation=='prepare': prepare(profile,tenant,engine)
        elif arguments.operation=='cleanup': cleanup(profile)
        else:
            require(not os.environ.get('ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN')
                    and not os.environ.get('ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN'), 'isolated SQL consumer required')
            client=SUPPORT.GatewayClient(SUPPORT.required_environment('GATEWAY_URL'),SUPPORT.required_environment('ADDP_ONLINE_TEST_USER_ACCESS_TOKEN'),30)
            directory = Path(SUPPORT.required_environment('ADDP_ONLINE_ARTIFACT_DIR'))
            if profile.engine_type in ('clickhouse', 'starrocks', 'doris', 'oracle', 'highgo', 'opengauss'):
                verify_analytic_reads(profile, client, tenant, engine, directory, revoked=True)
            else:
                verify_gaussdb_revoked_execution(client, tenant, engine, directory)
        return 0
    client=SUPPORT.GatewayClient(SUPPORT.required_environment('GATEWAY_URL'),SUPPORT.required_environment('ADDP_ONLINE_TEST_USER_ACCESS_TOKEN'),30)
    directory = Path(SUPPORT.required_environment('ADDP_ONLINE_ARTIFACT_DIR'))
    if profile.engine_type in ('clickhouse', 'doris', 'oracle', 'highgo', 'opengauss'):
        report = verify_analytic_reads(profile, client, tenant, engine, directory, revoked=False)
        print(json.dumps(report, ensure_ascii=False, sort_keys=True))
        return 0
    report=run(client,tenant,engine,float(os.environ.get('ADDP_ONLINE_TEST_TIMEOUT_SECONDS','900')),profile)
    (directory / (profile.engine_type+'-consumer-flow.json')).write_text(json.dumps(report,ensure_ascii=False,indent=2))
    if profile.engine_type == 'starrocks':
        verify_analytic_reads(profile, client, tenant, engine, directory, revoked=False)
    print(json.dumps(report,ensure_ascii=False,sort_keys=True))
    return 0


if __name__=='__main__':
    try:
        raise SystemExit(main())
    except (RuntimeError,OSError,ValueError,KeyError) as error:
        print(str(error),file=sys.stderr)
        raise SystemExit(1)
