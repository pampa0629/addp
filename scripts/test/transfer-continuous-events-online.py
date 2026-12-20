"""Continuous Worker and safe tenant execution events on disposable Hosted T4."""
from __future__ import annotations

from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack, contextmanager
from datetime import datetime, timezone, timedelta
from importlib import import_module
import base64
import json
import hashlib
import hmac
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import math
import os
from pathlib import Path
import re
import signal
import select
import secrets
import struct
import subprocess
import sys
import tempfile
import threading
import time
import uuid
import urllib.error
import urllib.parse

from scripts.test import online_browser

API = import_module('scripts.utils.online-api')
FAULTS = import_module('scripts.test.continuous-execution-faults')
REGISTRATION = import_module('scripts.test.online-engine-registration')
SuiteError = API.SuiteError
SUITE = 'transfer-continuous-events'
ROOT = Path(__file__).resolve().parents[2]
OWNER = '/api/v1/transfer'
MONITOR = '/api/v1/monitor/executions/by-execution-id'
AUTH = '/api/v1/system/auth/context'
IAM = '/api/v1/system/tenant/role_assignments'
TERMINAL = {'success', 'failed', 'cancelled', 'timeout'}
CDC_STOP_REQUEST_TIMEOUT = 60
CDC_TASK_KINDS = {'cdc', 'cdc-rebuilt', 'cdc-peer'}
REQUIRED = {'transfer.task.create', 'transfer.task.delete', 'transfer.task.execute', 'transfer.task.read',
            'transfer.task.update', 'monitor.execution.read', 'meta.catalog.read',
            'meta.scan_task.execute', 'meta.scan_task.read', 'system.execution_authorization.create',
            'monitor.alert_incident.read', 'monitor.alert_incident.update',
            'monitor.alert_rule.read', 'monitor.alert_rule.create', 'monitor.alert_rule.delete',
            'monitor.notification_destination.create', 'monitor.notification_destination.read',
            'monitor.notification_destination.delete', 'monitor.notification_delivery.read'}
PRIVATE = {'execution_config', 'authorization_ref', 'execution_authorization_id', 'parameters',
           'raw_response', 'runtime_response', 'connection_info', 'password', 'access_token', 'lease_token',
           'lease_owner', 'lease_expires_at', 'lease_until', 'owner_instance_id', 'fencing_token',
           'actor_principal_id', 'actor_tenant_membership_id', 'issued_authorization_version',
           'authorization_expires_at'}
EVENT_FIELDS = {'id', 'execution_id', 'attempt', 'occurred_at', 'kind', 'step_id', 'counters'}
MONITOR_FIELDS = set('id execution_id module task_type source source_task_id source_task_name '
                     'parent_execution_id status progress current_step execution_boundary retry_of_execution_id '
                     'attempt max_attempts trigger_type triggered_by started_at completed_at created_at updated_at '
                     'execution_time_ms rows_affected records_read records_written bytes_read bytes_written '
                     'metadata error_details steps steps_attempt_unverified steps_truncated diagnostics_truncated '
                     'queue_duration_ms run_duration_ms lease_state recovery_reason'.split())
OWNER_FIELDS = set('id execution_id task_id status start_time end_time records_read records_written bytes_read '
                   'bytes_written error_details metadata trigger_type trigger_by'.split())
OWNER_METADATA = set('initial_authorization metadata_scan lineage_facts continuous stop_reason recovery_reason recovered_from_execution_id recovery_attempt '
                     'recovery_consecutive_failures recovery_backoff_seconds recovery_not_before recovery_circuit_state'.split())
KAFKA_PERMISSIONS = {'transfer.task.create', 'transfer.task.delete', 'transfer.task.execute', 'transfer.task.read',
                     'transfer.task.update', 'meta.catalog.read', 'system.execution_authorization.create',
                     'manager.data_item.read', 'manager.content.read'}
PHYSICAL_ACTIONS = {'produce-grant-1', 'produce-grant-2', 'produce-grant-3', 'produce-grant-future',
                    'verify-grant-1', 'verify-grant-2', 'verify-grant-replay-1', 'verify-grant-replay-2',
                    'produce-initial', 'produce-after-recovery', 'produce-invalid', 'mutate-cdc', 'alter-cdc', 'verify-cdc-altered',
                    'produce-dlq-invalid', 'produce-dlq-valid', 'verify-dlq-target-empty', 'verify-dlq-target-valid',
                    'insert-cdc-peer-marker', 'verify-cdc-peer-initial', 'verify-cdc-peer-marker',
                    'verify-kafka-initial', 'verify-kafka-recovered', 'verify-cdc-initial',
                    'verify-cdc-mutated', 'verify-cdc-rebuilt', 'verify-scheduled', 'verify-clean', 'risk-mutate-cdc',
                    'risk-pause-source', 'risk-unpause-source', 'performance-fill', 'performance-clear', 'performance-target-unlock'}
OWNER_OUTAGE_CHECKS = ['previously_readable', 'event_transport_failure_isolated', 'event_transport_recovered',
                       'real_owner_503', 'old_details_tree_steps_events_cleared', 'old_list_and_total_cleared',
                       'recovered_authorized_reads', 'no_samples']
PHASES = {'preflight', 'source_scan', 'source_catalog', 'kafka_initial', 'kafka_visibility', 'kafka_browser', 'worker_recovery',
          'kafka_record_failure', 'owner_unavailable', 'reader_revocation', 'kafka_hard_delete', 'kafka_graceful',
          'cdc_initial', 'cdc_owner_outage', 'cdc_grant_expiry', 'cdc_grant_connect_restart', 'cdc_grant_reauthorize', 'cdc_system_outage', 'cdc_grant_revocation',
          'cdc_mutation', 'cdc_monitor_initial', 'cdc_pause', 'cdc_buffer_growth', 'cdc_monitor_resume',
          'cdc_approval', 'cdc_resume', 'cdc_risk', 'cdc_stop', 'scheduled_create', 'scheduled_admission',
          'scheduled_pause', 'scheduled_completion', 'scheduled_scan', 'scheduled_result', 'cleanup', 'deleted_history'}


class KafkaHardDeleteFailure(SuiteError):
    """Only closed failure facts are published; the original exception stays private."""
    def __init__(self, step, error, delete_status):
        super().__init__('Kafka hard-delete verification failed')
        cause = error.__cause__
        if isinstance(cause, TimeoutError) or isinstance(cause, urllib.error.URLError) and isinstance(cause.reason, TimeoutError):
            reason = 'transport_timeout'
        elif isinstance(cause, urllib.error.URLError):
            reason = 'transport_unavailable'
        elif isinstance(cause, json.JSONDecodeError):
            reason = 'invalid_response'
        elif isinstance(error, subprocess.SubprocessError):
            reason = 'observer_failed'
        elif isinstance(error, SuiteError) and str(error) == 'continuous Hosted acceptance interrupted':
            reason = 'interrupted'
        else:
            reason = 'contract_failed'
        self.diagnostic = {'step': step, 'reason': reason, 'delete_request_timeout_seconds': 60}
        if delete_status is not None:
            self.diagnostic['delete_http_status'] = delete_status


def require(condition, message):
    if not condition:
        raise SuiteError(message)


def canonical_uuid(value):
    try:
        parsed = uuid.UUID(value)
        require(parsed.int > 0 and str(parsed) == value, 'execution UUID must be canonical')
    except (ValueError, TypeError, AttributeError):
        raise SuiteError('execution UUID must be canonical') from None
    return value


def assert_safe(value):
    if isinstance(value, dict):
        require(not PRIVATE.intersection(value), 'diagnostic exposed private execution fields')
        for child in value.values():
            assert_safe(child)
    elif isinstance(value, list):
        for child in value:
            assert_safe(child)
    elif isinstance(value, str):
        require('business-value-sentinel' not in value, 'diagnostic exposed business samples')


def assert_projection(item, execution_id, *, monitor=False, tenant=None):
    require(isinstance(item, dict) and set(item) <= (MONITOR_FIELDS if monitor else OWNER_FIELDS),
            'execution projection exposed undeclared fields')
    require(item.get('execution_id') == execution_id, 'execution identity changed')
    assert_safe(item)
    if monitor:
        require(item.get('module') == 'transfer' and item.get('task_type') == 'sync'
                and item.get('execution_boundary') == 'continuous', 'Monitor changed execution ownership/boundary')
        require(all(isinstance(item.get(key), int) and not isinstance(item[key], bool) and item[key] >= 0
                    for key in ('queue_duration_ms', 'run_duration_ms')),
                'Monitor durations must be nonnegative integers')
        require(item.get('lease_state') == 'none', 'Monitor continuous projection used a bounded lease state')
        metadata = item.get('metadata')
        require(isinstance(metadata, dict) and set(metadata) <= {
            'continuous', 'lineage_facts', 'stop_reason', 'recovery_reason', 'recovered_from_execution_id',
            'recovery_attempt', 'recovery_consecutive_failures', 'recovery_not_before', 'recovery_circuit_state'},
            'generic diagnostic exposed arbitrary metadata')
    else:
        require(isinstance(item.get('metadata'), dict) and set(item['metadata']) <= OWNER_METADATA,
                'Owner exposed arbitrary metadata')
        if 'initial_authorization' in item['metadata']:
            initial = item['metadata']['initial_authorization']
            require(isinstance(initial, dict) and set(initial) <= {'status', 'code'}
                    and isinstance(initial.get('status'), str) and initial['status'] in {'pending', 'issued', 'denied'}
                    and ('code' not in initial or isinstance(initial['code'], str)),
                    'Owner exposed invalid initial authorization status facts')
            codes = {'pending': {None, 'system_unavailable', 'authorization_pending', 'scan_pending', 'scan_failed'},
                     'issued': {None},
                     'denied': {'production_ineligible', 'source_access_denied', 'execution_permission_denied',
                                'target_history_exists', 'engine_changed'}}
            require(initial.get('code') in codes[initial['status']],
                    'Owner exposed invalid initial authorization status facts')
        scan = item['metadata'].get('metadata_scan')
        if scan is not None:
            require(isinstance(scan, dict) and set(scan) <= {'status', 'attempt', 'execution_id', 'basic_execution_id', 'error_code'},
                    'Owner exposed private metadata scan facts')
    error = item.get('error_details') or {}
    require(isinstance(error, dict) and set(error) <= {'category', 'code', 'error_code', 'message', 'failed_targets_count'},
            'execution exposed private failure details')


def events(client, prefix, execution_id, *, evidence=None, after_first=None):
    """Drain cursor pages and reject duplicates, unknown fields, samples and offset payloads."""
    cursor, first_cursor, result = 0, 0, []
    for page_index in range(600):
        page = client.request('GET', f'{prefix}/{execution_id}/events?after={cursor}&limit=2', (200,)).payload
        require(set(page) == {'items', 'next_cursor', 'has_more', 'retained_after'}, 'event page contract changed')
        require(isinstance(page['items'], list) and len(page['items']) <= 2 and isinstance(page['has_more'], bool),
                'event pagination is invalid')
        try:
            retained = datetime.fromisoformat(page['retained_after'].replace('Z', '+00:00'))
            require(retained.tzinfo is not None, 'retention boundary needs a timezone')
        except (ValueError, TypeError, AttributeError):
            raise SuiteError('retention boundary is invalid') from None
        assert_safe(page)
        for item in page['items']:
            require(isinstance(item, dict) and set(item) <= EVENT_FIELDS, 'event exposed undeclared fields')
            identity = API.require_positive_int(item, 'id')
            require(identity > cursor and item.get('execution_id') == execution_id and item.get('attempt') == 1,
                    'event cursor, identity or continuous attempt changed')
            require(item.get('kind') in {'started', 'progress', 'completed', 'failed', 'cancelled', 'timeout', 'truncated'},
                    'event kind is invalid')
            try:
                occurred = datetime.fromisoformat(item['occurred_at'].replace('Z', '+00:00'))
                require(occurred.tzinfo is not None and occurred >= retained,
                        'event timestamp is outside its retention window')
            except (KeyError, ValueError, TypeError, AttributeError):
                raise SuiteError('event timestamp is invalid') from None
            counters = item.get('counters')
            require(isinstance(counters, dict) and set(counters) <= {'records_read', 'records_written'},
                    'continuous event exposed undeclared counters')
            require(all(isinstance(n, int) and not isinstance(n, bool) and n >= 0 for n in counters.values()),
                    'event counters must be nonnegative integers')
            cursor = identity
            result.append(item)
        require(isinstance(page['next_cursor'], int) and not isinstance(page['next_cursor'], bool)
                and page['next_cursor'] == (cursor if page['items'] else 0),
                'event next_cursor does not match the last fact')
        if page_index == 0:
            first_cursor = cursor
            if after_first is not None:
                require(first_cursor > 0, 'live pagination did not capture an initial cursor')
                after_first()
                # New commits can follow a page that was the tail when read.
                continue
        if not page['has_more']:
            if evidence is not None:
                evidence.update(page_size=2, page_count=page_index + 1, event_count=len(result),
                                first_cursor=first_cursor, last_cursor=cursor)
            return result
        require(bool(page['items']), 'event page did not advance')
    raise SuiteError('event page count exceeded the execution budget')


def lifecycle_events(items, terminal=None):
    kinds = [item['kind'] for item in items]
    require(kinds and kinds[0] == 'started' and kinds.count('started') == 1, 'Worker started event missing or duplicated')
    require(any(item['kind'] == 'progress' and item['counters'].get('records_written', 0) > 0 for item in items),
            'committed progress event missing')
    endings = [kind for kind in kinds if kind in {'completed', 'failed', 'cancelled', 'timeout'}]
    require(endings == ([terminal] if terminal else []), 'terminal events missing or duplicated')
    if terminal:
        require(kinds[-1] == terminal, 'events appeared after the terminal fact')


def approve_cdc_target(approver, tenant, task_id, engine, target_name, *, namespace='public', namespace_type='schema', lifetime=timedelta(hours=1)):
    path = f'{OWNER}/task-definitions/{task_id}/cdc-target-approval'
    review = approver.request('GET', path, (200,)).payload
    target = review['target']
    expected = {'tenant_id': tenant, 'task_id': task_id, 'engine_id': engine,
                'parent_locator': f'addp://engine/{engine}/path/{namespace}?type={namespace_type}', 'table_name': target_name}
    require(all(target.get(k) == v for k, v in expected.items()), 'unexpected CDC approval target')
    revision = (review.get('approval') or {}).get('revision', 0)
    decision = {'target': target, 'decision': 'approve', 'reviewed_revision': revision,
                'expires_at': (datetime.now(timezone.utc) + lifetime).isoformat()}
    result = approver.request('POST', path, (200,), decision).payload
    require(result['target'] == target and result['approval']['revision'] == revision + 1,
            'CDC approval did not bind the reviewed target revision')
    return result


def cdc_source_lease_probe(tenant, task):
    system, _ = API._tenant_service_client(os.environ, tenant, 'system')
    transfer, _ = API._tenant_service_client(os.environ, tenant, 'transfer')
    owner = API.GatewayClient(os.environ['TRANSFER_URL'], system.token, 30, name='TRANSFER_URL')
    authorizer = API.GatewayClient(os.environ['SYSTEM_URL'], transfer.token, 30, name='SYSTEM_URL')
    binding = owner.request('GET', f'{OWNER}/runtime/tasks/{task}/cdc-source', (200,)).payload
    source = binding['source']
    subject = source['subject']
    request = {**{key: binding[key] for key in ('apply_identity', 'definition_hash')},
               **{key: source[key] for key in ('capture_id', 'generation')},
               **{key: subject[key] for key in ('principal_id', 'membership_id')}}
    require(binding['tenant_id'] == tenant and binding['task_id'] == task and source['generation'] == 1,
            'unexpected capture owner binding')

    def decision(expected, challenge, expires_at):
        request['challenge'] = challenge
        result = authorizer.request('POST', f'/api/v1/system/runtime/cdc-tasks/{task}/source-lease',
                                    (expected,), request).payload
        if expected == 403:
            require(set(result).isdisjoint({'assertion', 'expires_at', 'connection_info'}), 'denied lease disclosed a result')
            return
        require(set(result) == {'assertion'}, 'CDC renewal must return only the signed decision')
        protected, payload, signature = result['assertion'].split('.')
        def decode(part):
            return base64.urlsafe_b64decode(part + '=' * (-len(part) % 4))
        require(json.loads(decode(protected)) == {'alg': 'EdDSA', 'typ': 'addp-cdc-source+jws'},
                'unexpected CDC signing profile')
        with tempfile.TemporaryDirectory() as directory:
            message = Path(directory, 'message')
            sig = Path(directory, 'signature')
            message.write_bytes(f'{protected}.{payload}'.encode('ascii'))
            sig.write_bytes(decode(signature))
            public = Path(os.environ['ADDP_ONLINE_SECRET_DIR'], 'cdc-source-public.pem')
            verified = subprocess.run(['openssl', 'pkeyutl', '-verify', '-pubin', '-inkey', str(public),
                                       '-rawin', '-in', str(message), '-sigfile', str(sig)], capture_output=True)
            require(verified.returncode == 0, 'CDC decision signature failed independent verification')
        decision = json.loads(decode(payload))
        digest = hashlib.sha256(json.dumps(binding, ensure_ascii=False, separators=(',', ':')).encode()).hexdigest()
        require(set(decision) == {'binding', 'challenge', 'checked_at', 'expires_at'} and decision['binding'] == digest
                and decision['challenge'] == request['challenge'], 'signed CDC decision binding mismatch')
        deadline = datetime.fromisoformat(decision['expires_at'].replace('Z', '+00:00'))
        checked = datetime.fromisoformat(decision['checked_at'].replace('Z', '+00:00'))
        require(checked < deadline <= checked + timedelta(seconds=60), 'invalid signed CDC decision window')
        now = datetime.now(timezone.utc)
        require(now < deadline <= now + timedelta(seconds=60), 'CDC lease exceeded its authorized window')
        if expires_at is not None:
            require(deadline == expires_at, 'CDC lease exceeded or changed the earlier Grant expiry')
        return result['assertion']

    def check(expected, *, expires_at=None):
        if expected != 200:
            decision(expected, str(uuid.uuid4()), None)
            return
        secret = Path(os.environ['ADDP_ONLINE_SECRET_DIR'])
        digest = hashlib.sha256(json.dumps(binding, ensure_ascii=False, separators=(',', ':')).encode()).hexdigest()
        command = ['java', '-cp', str(secret / 'cdc-guard-classes'), 'SourceLeaseProbe',
                   str(secret / 'cdc-source-public.pem'), digest, 'expire' if expires_at else 'verify']
        with subprocess.Popen(command, stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True) as guard:
            try:
                challenge = str(uuid.UUID(guard.stdout.readline().strip()))
                assertion = decision(expected, challenge, expires_at)
                output, _ = guard.communicate(assertion + '\n', timeout=65)
                require(guard.returncode == 0 and output.splitlines() == ['connected', 'passed'],
                        'signed CDC source socket verification failed')
            finally:
                if guard.poll() is None:
                    guard.kill()
    return check


def platform_state(service, selector):
    identifier = os.environ[selector]
    require(re.fullmatch(r'[0-9a-f]{64}', identifier), 'Hosted CDC application identity mismatch')
    data, = json.loads(subprocess.check_output(['docker', 'inspect', identifier], text=True, timeout=10))
    labels = data['Config']['Labels']
    require(data['Id'] == identifier and data['State']['Running']
            and labels.get('com.docker.compose.project') == 'addp-platform'
            and labels.get('com.docker.compose.service') == service
            and labels.get('com.docker.compose.project.working_dir') == str(ROOT),
            'Hosted CDC application identity mismatch')
    if os.environ.get('ADDP_ONLINE_CONTINUOUS_CASE') == 'mysql-target':
        expected = f"cdc-mysql-{os.environ['GITHUB_RUN_ID']}-{os.environ['GITHUB_RUN_ATTEMPT']}"
        require(f'ADDP_ONLINE_TEST_RUN_ID={expected}' in data['Config']['Env'] and not data['State']['Paused'],
                'rotation requires this run’s live containers')
    return identifier, data['State']


def cdc_apply_facts(tenant, task_id, engine_id):
    platform = import_module('scripts.test.execution-retention-readonly-online')
    pg_id = os.environ['ADDP_ONLINE_SCAN_POSTGRES_ID']
    statement = """BEGIN READ ONLY;
SET LOCAL statement_timeout='3s'; SET LOCAL lock_timeout='1s';
SELECT jsonb_build_object('generation',r.generation,'topic',r.topic_name,'group',r.consumer_group,
 'connector',r.connector_name,'source',r.source_identity,'apply',t.apply_identity,
 'partition',s.partition,'type',s.position_type,'version',s.position_version,
 'position',s.position,'updated_execution',s.updated_execution_id,
 'active_execution',l.execution_id,'owner',l.owner_instance_id,'fencing',l.fencing_token)
FROM transfer.transfer_tasks t
JOIN transfer.capture_resources r ON r.task_id=t.id AND r.tenant_id=t.tenant_id
JOIN transfer.sync_states s ON s.task_id=t.id AND s.source_identity=r.source_identity
LEFT JOIN transfer.runtime_leases l ON l.task_id=t.id AND l.lease_until>clock_timestamp()
WHERE t.id=:'task'::bigint AND t.tenant_id=:'tenant'::bigint AND t.deleted_at IS NULL
  AND r.status='running' AND r.source_type='postgresql' AND r.source_engine_id=:'engine'::bigint
  AND r.source_database='continuous_fixture' AND r.source_schema='public' AND r.source_table='continuous_source';
COMMIT;
"""
    raw = platform.sql(statement, expected_suite=SUITE, postgres_id=pg_id,
                       variables={'tenant': tenant, 'task': task_id, 'engine': engine_id})
    return json.loads(raw) if raw else None


def worker_oauth(system, tenant, secret, expected):
    basic = base64.b64encode(f'addp-transfer-continuous-worker:{secret}'.encode()).decode()
    return system.request('POST', '/api/v1/system/oauth/token', (expected,),
                          encoded_body=urllib.parse.urlencode({'tenant_id': str(tenant), 'grant_type': 'client_credentials',
                                                               'audience': 'addp.api', 'scope': 'addp.api'}).encode(),
                          content_type='application/x-www-form-urlencoded', authorization_header='Basic ' + basic).payload


def rotate_worker_identity(tenant, checkpoint):
    require(os.environ.get('ADDP_ONLINE_HOSTED') == '1' and os.environ.get('ADDP_ONLINE_CONTINUOUS_CASE') == 'mysql-target'
            and os.environ.get('SYSTEM_URL') == 'http://127.0.0.1:8180', 'rotation requires the isolated MySQL deployment')
    worker = 'transfer-continuous-worker'
    worker_id, _ = platform_state(worker, 'ADDP_ONLINE_CDC_WORKER_ID')
    system_id, _ = platform_state('system-backend', 'ADDP_ONLINE_CDC_SYSTEM_ID')
    key = 'TRANSFER_CONTINUOUS_WORKER_SERVICE_CLIENT_SECRET'
    old = os.environ[key]
    new = secrets.token_hex(32)
    compose_env = dict(os.environ, COMPOSE_FILE=os.environ['ADDP_ONLINE_CDC_COMPOSE_FILE'])
    compose_env[key] = new

    def compose(*args):
        return subprocess.run(['docker', 'compose', *args], env=compose_env, cwd=ROOT, timeout=120,
                              check=True, text=True, capture_output=True).stdout.strip()

    require(compose('ps', '-q', worker) == worker_id and compose('ps', '-q', 'system-backend') == system_id,
            'rotation deployment changed before shutdown')
    system = API.GatewayClient(os.environ['SYSTEM_URL'], '', 15)
    started = time.monotonic()
    issued = worker_oauth(system, tenant, old, 200)
    token = issued['access_token']
    lifetime = issued['expires_in']
    require(token and type(lifetime) is int and 0 < lifetime <= 300, 'invalid Worker token lifetime')

    def identity(bearer, status):
        return system.request('GET', AUTH, (status,), authorization_header='Bearer ' + bearer).payload

    before = identity(token, 200)
    require(before['client']['client_id'] == 'addp-transfer-continuous-worker' and before['principal']['id']
            and before['token']['type'] == 'service_access_token'
            and before['principal']['type'] == 'service_principal' and before['context']['tenant_id'] == str(tenant),
            'Worker identity does not match the isolated Tenant')
    checkpoint('stop_worker')
    subprocess.run(['docker', 'stop', '--time', '30', worker_id], check=True, capture_output=True, timeout=45)
    checkpoint('replace_system')
    compose('up', '-d', '--no-deps', '--force-recreate', '--wait', 'system-backend')
    require(compose('ps', '-q', 'system-backend') not in ('', system_id), 'System was not replaced')
    checkpoint('check_credentials')
    rejected = worker_oauth(system, tenant, old, 401)
    require(rejected.get('error') == 'invalid_client' and 'access_token' not in rejected,
            'old Worker secret was not rejected')
    denied = identity(token, 401)
    elapsed = time.monotonic() - started
    require(elapsed < lifetime and 'principal' not in denied, 'old Worker token rejection not proven before expiry')
    fresh = worker_oauth(system, tenant, new, 200)['access_token']
    after = identity(fresh, 200)
    require(fresh and fresh != token and all(after[k] == before[k] for k in ('principal', 'context', 'client')),
            'rotated Worker identity changed')
    checkpoint('worker_offline', old_secret_http=401, old_token_http=401, old_token_lifetime_s=lifetime,
               rejection_elapsed_ms=round(elapsed * 1000), new_identity_http=200)

    def restart():
        compose('up', '-d', '--no-deps', '--force-recreate', '--wait', worker)
        require(compose('ps', '-q', worker) not in ('', worker_id), 'Worker was not replaced')
    return restart


def change_worker_credential(action, evidence, checkpoint):
    try:
        subprocess.run(['go', 'run', './cmd/online-test-fixture', '--suite', SUITE, '--cdc-worker-credential', action],
                       cwd=ROOT / 'system/backend', check=True, capture_output=True, timeout=90)
    except subprocess.CalledProcessError as exc:
        # Expose only a fixed reason code. Fixture output can contain deployment details.
        reasons = {b'CDC credential changes require': 'scope', b'unexpected worker fixture database': 'database',
                   b'worker does not match': 'identity', b'other clients changed': 'other_clients',
                   b'connect disposable PostgreSQL': 'connect'}
        evidence['fixture_failure'] = next((code for key, code in reasons.items() if key in (exc.stderr or b'')),
                                           'reconciliation')
        checkpoint()
        raise


def verify_worker_disable(tenant, task, pg, original, approved, verify, claimed, report, checkpoint):
    platform = import_module('scripts.test.execution-retention-readonly-online')
    binding = cdc_capture_binding(tenant, task, pg, 1)
    topic = binding['topic']
    apply_id = canonical_uuid(approved['target']['apply_identity'])
    evidence = report['worker_disable'] = {'task_id': task, 'generation': 1, 'original_execution': original}
    def processes():
        return [platform_state(service, selector)[1]['StartedAt'] for service, selector in (
            ('system-backend', 'ADDP_ONLINE_CDC_SYSTEM_ID'),
            ('transfer-continuous-worker', 'ADDP_ONLINE_CDC_WORKER_ID'))]

    started = processes()
    def credential(action):
        evidence['stage'] = action
        checkpoint()
        require(processes() == started, 'CDC deployment restarted during Worker disable')
        change_worker_credential(action, evidence, checkpoint)

    def facts():
        return cdc_apply_facts(tenant, task, pg)

    def caught_up():
        current = facts()
        if current and current['active_execution'] == current['updated_execution'] and current['active_execution']:
            pos = kafka_checkpoint_offset(current)
            if (current['position']['values'].get('initial_snapshot_completed') == 'true'
                    and cdc_broker_partition(topic)['high_watermark'] == pos
                    and verify('verify-mysql-position', apply_id, pos)):
                return current

    before = until(caught_up)
    require(before['active_execution'] == original and before['apply'] == apply_id and before['generation'] == 1
            and verify('verify-mysql-initial'), 'unexpected Worker disable baseline')
    start = evidence['initial_next_offset'] = kafka_checkpoint_offset(before)
    credential('disable')
    evidence['stage'] = 'stop'
    checkpoint()
    def stopped():
        result = platform.sql("""BEGIN READ ONLY;
SELECT jsonb_build_object('elapsed_ms',round(extract(epoch FROM (s.stopped_at-c.updated_at))*1000),
 'denied',e.error_details->>'code'='cdc_worker_authorization_denied',
 'released',NOT EXISTS(SELECT 1 FROM transfer.runtime_leases l WHERE l.task_id=s.task_id
    AND l.execution_id=s.execution_id AND l.owner_instance_id<>'' AND l.lease_until>clock_timestamp()),
 'issued',EXISTS(SELECT 1 FROM system.audit_logs a WHERE a.principal_id=c.service_principal_id
    AND a.tenant_id=s.tenant_id AND a.created_at>=c.updated_at AND a.resource_path=:'path' AND a.http_status=200))
FROM transfer.runtime_sessions s JOIN common.task_executions e ON e.execution_id=s.execution_id
 JOIN system.oauth_clients c ON c.client_id='addp-transfer-continuous-worker' AND c.status='disabled'
WHERE s.task_id=:'task'::bigint AND s.tenant_id=:'tenant'::bigint AND s.execution_id=:'execution'
 AND s.stopped_at IS NOT NULL AND e.status='failed';
COMMIT;""", expected_suite=SUITE, postgres_id=os.environ['ADDP_ONLINE_SCAN_POSTGRES_ID'],
                              variables={'task': task, 'tenant': tenant, 'execution': original,
                                         'path': f'/api/v1/system/runtime/cdc-tasks/{task}/target-connection'})
        return json.loads(result) if result else None

    decision = until(stopped, timeout=32)
    evidence.update(decision)
    checkpoint()
    require(decision['denied'] and decision['released'] and not decision['issued']
            and 0 <= decision['elapsed_ms'] <= 30000, 'Worker did not stop after credential disable')
    require(verify('emit-mysql-disabled'), 'failed to update source while Worker disabled')
    evidence['broker_events'] = until(lambda: read_cdc_transaction(topic, start, [('u', 1)]))
    blocked = facts()
    require(blocked and blocked['updated_execution'] == original and blocked['position'] == before['position']
            and verify('verify-mysql-initial') and verify('verify-mysql-position', apply_id, start)
            and stopped() == decision, 'disabled Worker advanced rows, positions or target access')
    evidence.update(disabled_next_offset=start, rows_unchanged=True)
    credential('restore')
    evidence['stage'] = 'recover'
    checkpoint()
    after = until(caught_up)
    recovered = canonical_uuid(after['active_execution'])
    require(recovered != original and after['fencing'] > before['fencing'] and kafka_checkpoint_offset(after) == start+1
            and all(after[k] == before[k] for k in ('generation', 'topic', 'group', 'connector', 'source', 'apply'))
            and cdc_capture_binding(tenant, task, pg, 1) == binding
            and verify('verify-mysql-disabled') and processes() == started, 'Worker recovery did not replay original position')
    until(lambda: claimed(recovered), timeout=20)
    evidence.update(stage='passed', recovered_execution=recovered, next_offset=start+1, same_processes=True)
    report['checks'].append('mysql_worker_disabled_in_place_stopped_then_recovered_original_position')
    checkpoint()
    return recovered


def worker_checks():
    proxy = os.environ['ADDP_ONLINE_CDC_LINK_ID']
    log = subprocess.check_output(['docker', 'exec', proxy, 'cat', '/tmp/check.log'], timeout=5, text=True)
    return [(round(float(ts)*1000), int(status)) for ts, status in (line.split() for line in log.splitlines())]


def verify_worker_system_outage(tenant, task, pg, original, approved, verify, claimed, report, checkpoint):
    require(os.environ.get('ADDP_ONLINE_HOSTED') == '1'
            and os.environ.get('ADDP_ONLINE_CONTINUOUS_CASE') == 'mysql-target',
            'Worker outage requires the isolated MySQL deployment')
    platform = import_module('scripts.test.execution-retention-readonly-online')
    binding = cdc_capture_binding(tenant, task, pg, 1)
    topic = binding['topic']
    apply_id = canonical_uuid(approved['target']['apply_identity'])
    evidence = report['worker_system_outage'] = dict(task_id=task, generation=1, original_execution=original)

    def processes():
        return [platform_state(service, selector)[1]['StartedAt'] for service, selector in (
            ('system-backend', 'ADDP_ONLINE_CDC_SYSTEM_ID'),
            ('transfer-continuous-worker', 'ADDP_ONLINE_CDC_WORKER_ID'),
            ('worker-system-link', 'ADDP_ONLINE_CDC_LINK_ID'))]

    started = processes()
    proxy = os.environ['ADDP_ONLINE_CDC_LINK_ID']

    def link(*args):
        return subprocess.check_output(['docker', 'exec', proxy, *args], timeout=5, text=True)

    def observe():
        raw = platform.sql("""BEGIN READ ONLY;
SET LOCAL statement_timeout='3s';
SELECT jsonb_build_object('now',floor(extract(epoch FROM clock_timestamp())*1000),
 'heartbeat',round(extract(epoch FROM l.heartbeat_at)*1000),
 'deadline',round(extract(epoch FROM l.lease_until)*1000),
 'renewed',l.heartbeat_at>l.claimed_at, 'fencing',s.fencing_token,
 'stopped',round(extract(epoch FROM s.stopped_at)*1000),
 'retry_denied',EXISTS(SELECT 1 FROM transfer.runtime_sessions n JOIN common.task_executions e
   ON e.execution_id=n.execution_id WHERE n.tenant_id=s.tenant_id AND n.task_id=s.task_id
   AND n.fencing_token>s.fencing_token AND n.stopped_at IS NOT NULL AND e.status='failed'
   AND e.error_details->>'code'='cdc_worker_authorization_unavailable'),
 'issued',EXISTS(SELECT 1 FROM system.audit_logs a JOIN system.oauth_clients c
   ON c.service_principal_id=a.principal_id WHERE c.client_id='addp-transfer-continuous-worker'
   AND a.tenant_id=s.tenant_id AND a.created_at>=s.stopped_at AND a.resource_path=:'path' AND a.http_status=200))
FROM transfer.runtime_sessions s LEFT JOIN transfer.runtime_leases l ON l.task_id=s.task_id
 AND l.execution_id=s.execution_id AND l.fencing_token=s.fencing_token AND l.owner_instance_id=s.owner_instance_id
WHERE s.tenant_id=:'tenant'::bigint AND s.task_id=:'task'::bigint AND s.execution_id=:'execution';
COMMIT;""", expected_suite=SUITE, postgres_id=os.environ['ADDP_ONLINE_SCAN_POSTGRES_ID'],
                           variables={'task': task, 'tenant': tenant, 'execution': original,
                                      'path': f'/api/v1/system/runtime/cdc-tasks/{task}/target-connection'})
        return json.loads(raw)

    def committed(rows):
        current = cdc_apply_facts(tenant, task, pg)
        if current and current['active_execution'] and current['active_execution'] == current['updated_execution']:
            pos = kafka_checkpoint_offset(current)
            if (current['position']['values'].get('initial_snapshot_completed') == 'true'
                    and cdc_broker_partition(topic)['high_watermark'] == pos
                    and verify('verify-mysql-position', apply_id, pos) and verify(rows)):
                return current

    before = until(lambda: committed('verify-mysql-disabled'))
    start = kafka_checkpoint_offset(before)
    require(before['active_execution'] == original and before['generation'] == 1 and before['apply'] == apply_id
            and before['topic'] == topic, 'Worker outage baseline changed')

    def fresh():
        state = observe()
        if state['renewed'] and state['deadline']-state['now'] > 25000:
            return state

    lease = until(fresh, timeout=32)
    heartbeat, deadline = lease['heartbeat'], lease['deadline']
    prior = worker_checks()
    require(lease['fencing'] == before['fencing'] and 29000 <= deadline-heartbeat <= 30000
            and prior[-1][1] == 200 and abs(heartbeat-prior[-1][0]) < 1000,
            'missing 30 second Worker authorization renewal')
    evidence.update(stage='disconnect', initial_next_offset=start, heartbeat_ms=heartbeat,
                    deadline_ms=deadline, original_fencing=lease['fencing'])
    checkpoint()

    def disconnected():
        failures = worker_checks()[len(prior):]
        require(all(status == 444 for _, status in failures), 'Worker received a response while disconnected')
        return [ts-heartbeat for ts, _ in failures]

    def expired():
        current = observe()
        if current['deadline'] is not None:
            require((current['heartbeat'], current['deadline']) == (heartbeat, deadline),
                    'Worker renewed without authorization')
        if current['now'] >= deadline:
            return current
        require(current['stopped'] is None and current['deadline'] == deadline,
                'Worker lost its original lease before cutoff')

    try:
        link('touch', '/tmp/no-check')
        first = until(disconnected, timeout=15)[0]
        require(8000 <= first <= 12000 and verify('emit-mysql-grace'), 'missing first failed Worker heartbeat')
        evidence['grace_events'] = until(lambda: read_cdc_transaction(topic, start, [('u', 1)]))
        grace = until(lambda: committed('verify-mysql-grace'))
        require(grace['active_execution'] == original and kafka_checkpoint_offset(grace) == start+1
                and not expired(), 'original Worker did not apply within authorization window')
        evidence.update(stage='cutoff', grace_next_offset=start+1)
        checkpoint()
        cutoff = until(expired, timeout=25)
        failed = disconnected()
        require(any(18000 <= ms <= 22000 for ms in failed), 'missing second failed Worker heartbeat')
        evidence.update(stage='hold', failed_checks_ms=failed, observed_cutoff_ms=cutoff['now'])
        checkpoint()
        require(verify('emit-mysql-disabled'), 'failed to update source after authorization cutoff')
        stopped = until(lambda: observe()['stopped'], timeout=6)
        require(deadline <= stopped <= deadline+5000, 'unexpected original Worker stop acknowledgement')
        link('touch', '/tmp/offline')
        at_loss = observe()['now']
        evidence['held_events'] = until(lambda: read_cdc_transaction(topic, start+1, [('u', 1)]))

        def retry():
            state = observe()
            if state['retry_denied'] and any(heartbeat+ms >= at_loss for ms in disconnected()):
                return state

        decision = until(retry, timeout=35)
        blocked = cdc_apply_facts(tenant, task, pg)
        require(not decision['issued'] and (decision['deadline'] is None or decision['deadline'] == deadline)
                and blocked and blocked['active_execution'] != original and blocked['updated_execution'] == original
                and blocked['position'] == grace['position'] and verify('verify-mysql-grace')
                and verify('verify-mysql-position', apply_id, start+1),
                'Worker advanced rows, positions, lease or target access after cutoff')
        evidence.update(stage='restore', stopped_ms=stopped, retry_denied=True, rows_unchanged=True,
                        held_platform_next_offset=start+1, held_target_next_offset=start+1)
        checkpoint()
    finally:
        link('rm', '-f', '/tmp/offline', '/tmp/no-check')

    after = until(lambda: committed('verify-mysql-disabled'))
    recovered = canonical_uuid(after['active_execution'])
    require(recovered != original and after['fencing'] > before['fencing'] and kafka_checkpoint_offset(after) == start+2
            and all(after[k] == before[k] for k in ('generation', 'topic', 'group', 'connector', 'source', 'apply'))
            and cdc_capture_binding(tenant, task, pg, 1) == binding and processes() == started
            and worker_checks()[-1][1] == 200, 'Worker did not recover the original CDC stream')
    until(lambda: claimed(recovered), timeout=20)
    evidence.update(stage='passed', recovered_execution=recovered, recovered_fencing=after['fencing'],
                    next_offset=start+2, same_processes=True)
    report['checks'].append('mysql_worker_system_outage_no_renewal_cutoff_and_original_position_recovery')
    checkpoint()
    return recovered


def verify_worker_rotation(client, tenant, task, pg, original, approved, verify, claimed, report, checkpoint):
    evidence = report['worker_rotation'] = {'task_id': task, 'initial_execution': original}

    def record(stage, **facts):
        evidence.update(stage=stage, **facts)
        checkpoint()

    record('baseline')
    binding = cdc_capture_binding(tenant, task, pg, 1)
    topic = binding['topic']
    apply_id = canonical_uuid(approved['target']['apply_identity'])

    def committed(execution, rows):
        facts = cdc_apply_facts(tenant, task, pg)
        if not facts or facts['active_execution'] != execution or facts['updated_execution'] != execution:
            return None
        offset = kafka_checkpoint_offset(facts)
        if (facts['position']['values'].get('initial_snapshot_completed') == 'true'
                and cdc_broker_partition(topic)['high_watermark'] == offset
                and verify('verify-mysql-position', apply_id, offset) and verify(rows)):
            return facts, offset

    before, start = until(lambda: committed(original, 'verify-mysql-disabled'))
    require(before['topic'] == topic and before['generation'] == 1 and before['apply'] == apply_id
            and start >= 2 and before['fencing'] > 0, 'unexpected original CDC binding')
    record('authenticate', generation=1, initial_next_offset=start, topic_sha256=hashlib.sha256(topic.encode()).hexdigest())
    restart = rotate_worker_identity(tenant, record)
    stopped = wait_status(client, original, 'cancelled')
    require(stopped['metadata'].get('stop_reason') == 'worker_shutdown', 'original Worker did not shut down cleanly')
    require(physical('mutate-cdc'), 'failed to mutate owned source rows')
    delivered = until(lambda: read_cdc_transaction(topic, start, [('u', 1), ('d', 2), ('c', 3)]))
    offline = cdc_apply_facts(tenant, task, pg)
    require(offline and offline['active_execution'] is None and offline['updated_execution'] == original
            and offline['position'] == before['position'] and offline['apply'] == apply_id
            and verify('verify-mysql-position', apply_id, start) and verify('verify-mysql-disabled'),
            'offline Worker positions or rows changed')
    record('replace_worker', offline_events=delivered, offline_platform_next_offset=start, offline_target_next_offset=start)
    restart()
    record('recovery')
    recovery = until(lambda: next((item for item in history(client, task) if item['status'] == 'running'
                                   and item['metadata'].get('recovered_from_execution_id') == original), None))
    recovered = canonical_uuid(recovery['execution_id'])
    require(recovered != original and recovery['metadata'].get('recovery_reason') == 'worker_shutdown',
            'replacement Worker did not recover the original execution')
    until(lambda: claimed(recovered), timeout=20)
    record('replay', recovered_execution=recovered)
    after, end = until(lambda: committed(recovered, 'verify-mysql-mutated'))
    require(end == start + 3 and after['owner'] != before['owner'] and after['fencing'] > before['fencing']
            and all(after[k] == before[k] for k in ('generation', 'topic', 'group', 'connector', 'source', 'apply'))
            and cdc_capture_binding(tenant, task, pg, 1) == binding, 'rotation changed CDC binding or progress')
    record('replayed', same_capture=True, new_fenced_owner=True, final_platform_next_offset=end, final_target_next_offset=end)
    report['checks'].append('mysql_worker_rotation_rejects_old_credentials_and_resumes_from_checkpoint')
    return recovered


@contextmanager
def hold_target_transactions(fixture):
    # Each SQL client keeps its transaction open on stdin. Closing it also releases
    # the lock if an observation or credential change fails.
    with ExitStack() as stack:
        for kind in ('postgresql', 'mysql'):
            proc = stack.enter_context(subprocess.Popen([*fixture, 'hold-mysql-inflight', kind], cwd=ROOT,
                stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True))
            stack.callback(proc.stdin.close)
            proc.stdin.write("BEGIN; SELECT 'held' FROM apply_gate WHERE id=1 FOR UPDATE;\n")
            proc.stdin.flush()
            require(select.select([proc.stdout], [], [], 10)[0] and proc.stdout.readline().strip() == 'held',
                    'failed to hold disposable target gate')
        yield


def check_inflight_position(current, baseline, physical, marker, count, advance):
    require(current and current['generation'] == 1 and
            all(current[k] == baseline[k] for k in ('source', 'topic', 'group', 'connector', 'apply')),
            'CDC target binding changed')
    expected = kafka_checkpoint_offset(baseline) + advance
    require(kafka_checkpoint_offset(current) == expected and physical == [
        str(expected), str(count), 'business-value-sentinel-' + marker, 'business-value-sentinel-delete'],
        'CDC transaction rows, commit count or offsets differ')
    if advance == 0:
        require(current['position'] == baseline['position'] and
                current['updated_execution'] == baseline['updated_execution'], 'uncommitted execution advanced')
    else:
        require(current['active_execution'] and current['active_execution'] == current['updated_execution']
                and current['active_execution'] != baseline['active_execution']
                and current['fencing'] > baseline['fencing'], 'missing fresh CDC execution or fence')


def check_inflight_stops(evidence):
    # Check all reasons after collecting both databases' rollback and replay evidence.
    # A lease timeout is not evidence that the Worker received an explicit denial.
    for kind in evidence['tasks']:
        disabled = evidence['disable'][kind]['stop']
        require(disabled['disabled'] and disabled['code'] == 'cdc_worker_authorization_denied'
                and 0 <= disabled['elapsed_ms'] <= 30000, 'missing live Worker denial')
        expiry = evidence['expiry'][kind]['stop']
        require(expiry['expired'] and expiry['apply_failure'] and 0 <= expiry['elapsed_ms'] <= 5000,
                'approval did not cancel blocked apply')
        revoked = evidence['revoke'][kind]['stop']
        require(revoked['revoked'] and revoked['apply_failure'], 'post-revocation write was not rejected')


def verify_inflight_targets(tenant, pg, mysql_task, mysql_engine, pg_task, approver, fixture, report, checkpoint):
    require(os.environ.get('ADDP_ONLINE_HOSTED') == '1' and os.environ.get('ADDP_ONLINE_CDC_INFLIGHT') == '1'
            and os.environ.get('ADDP_ONLINE_CONTINUOUS_CASE') == 'mysql-target',
            'in-flight CDC checks require a dedicated Hosted deployment')
    tasks = {'postgresql': pg_task, 'mysql': mysql_task}
    bindings = {k: cdc_capture_binding(tenant, task, pg, 1) for k, task in tasks.items()}
    require(len({v['topic'] for v in bindings.values()}) == 2, 'independent CDC topics required')
    platform = import_module('scripts.test.execution-retention-readonly-online')
    system = platform_state('system-backend', 'ADDP_ONLINE_CDC_SYSTEM_ID')
    worker = platform_state('transfer-continuous-worker', 'ADDP_ONLINE_CDC_WORKER_ID')
    evidence = report['inflight_targets'] = {'tasks': tasks}

    def observe(statement, **params):
        return platform.sql('BEGIN READ ONLY; SET LOCAL statement_timeout=\'3s\';\n' + statement + '\nCOMMIT;',
                            expected_suite=SUITE, postgres_id=os.environ['ADDP_ONLINE_SCAN_POSTGRES_ID'],
                            variables=params)

    def physical_state(action, *args):
        return subprocess.check_output([*fixture, action + '-mysql-inflight', *args], cwd=ROOT,
                                       stderr=subprocess.DEVNULL, timeout=12, text=True).splitlines()

    def caught_up(kind):
        current = cdc_apply_facts(tenant, tasks[kind], pg)
        if (current and current['active_execution'] and current['active_execution'] == current['updated_execution']
                and current['position']['values'].get('initial_snapshot_completed') == 'true'
                and kafka_checkpoint_offset(current) == cdc_broker_partition(bindings[kind]['topic'])['high_watermark']):
            return current

    def approve(kind, lifetime=timedelta(hours=1)):
        scope = {'namespace': 'cdc_business', 'namespace_type': 'database'} if kind == 'mysql' else {}
        return approve_cdc_target(approver, tenant, tasks[kind], mysql_engine if kind == 'mysql' else pg,
                                  'continuous_cdc_target', lifetime=lifetime, **scope)

    def lock_snapshot():
        # Only counts and database timestamps leave the isolated deployment. The
        # approval handler uses tenant + id, Renew starts with a primary key lookup.
        return json.loads(observe("""SELECT jsonb_build_object(
 'at_ms',round(extract(epoch FROM clock_timestamp())*1000),
 'approval_waiters',count(*) FILTER (WHERE query ILIKE '%WHERE%tenant_id = % AND id = %'),
 'other_task_waiters',count(*) FILTER (WHERE query NOT ILIKE '%WHERE%tenant_id = % AND id = %'),
 'leases', (SELECT jsonb_object_agg(task_id,round(extract(epoch FROM lease_until)*1000))
   FROM transfer.runtime_leases WHERE task_id IN (:'pg'::bigint, :'mysql'::bigint)))
FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock'
 AND query ILIKE '%transfer_tasks%FOR UPDATE%' AND cardinality(pg_blocking_pids(pid))>0;""",
                                  pg=pg_task, mysql=mysql_task))

    def renewals_during_write():
        rows = json.loads(observe("""SELECT coalesce(jsonb_object_agg(task_id, jsonb_build_object(
 'heartbeat_ms',round(extract(epoch FROM heartbeat_at)*1000),
 'deadline_ms',round(extract(epoch FROM lease_until)*1000))), '{}'::jsonb)
FROM transfer.runtime_leases
WHERE ((task_id=:'pg'::bigint AND execution_id=:'pg_exec' AND fencing_token=:'pg_fence'::bigint)
 OR (task_id=:'mysql'::bigint AND execution_id=:'mysql_exec' AND fencing_token=:'mysql_fence'::bigint))
 AND heartbeat_at>to_timestamp(:'after_ms'::double precision/1000) AND lease_until>clock_timestamp();""",
            pg=pg_task, mysql=mysql_task, after_ms=item['before']['at_ms'],
            pg_exec=item['postgresql']['execution'], pg_fence=item['postgresql']['fencing'],
            mysql_exec=item['mysql']['execution'], mysql_fence=item['mysql']['fencing']))
        if len(rows) == 2 and all(rows[k]['deadline_ms'] > item['before']['leases'][k] for k in rows):
            return rows

    def stopped(kind):
        raw = observe("""SELECT jsonb_build_object('code',e.error_details->>'code',
 'apply_failure',e.error_details->>'message' LIKE 'apply continuous partition %',
 'disabled',c.status='disabled','revoked',a.revoked_at IS NOT NULL,
 'stopped_ms',round(extract(epoch FROM s.stopped_at)*1000),
 'disabled_ms',CASE WHEN c.status='disabled' THEN round(extract(epoch FROM c.updated_at)*1000) END,
 'expired',a.expires_at<=clock_timestamp(),
 'elapsed_ms',round(extract(epoch FROM (s.stopped_at-CASE WHEN c.status='disabled' THEN c.updated_at
      WHEN a.revoked_at IS NOT NULL THEN a.revoked_at ELSE a.expires_at END))*1000))
FROM transfer.runtime_sessions s JOIN common.task_executions e ON e.execution_id=s.execution_id
 JOIN transfer.cdc_target_approvals a ON a.task_id=s.task_id AND a.tenant_id=s.tenant_id
 JOIN system.oauth_clients c ON c.client_id='addp-transfer-continuous-worker'
WHERE s.tenant_id=:'tenant'::bigint AND s.task_id=:'task'::bigint AND s.execution_id=:'execution'
 AND s.stopped_at IS NOT NULL AND e.status='failed';""", tenant=tenant, task=tasks[kind],
                      execution=base[kind]['active_execution'])
        return json.loads(raw) if raw else None

    def revoke(kind):
        reviewed = reviews[kind]
        return approver.request('POST', f'{OWNER}/task-definitions/{tasks[kind]}/cdc-target-approval', (200,),
            {'decision': 'revoke', 'target': reviewed['target'],
             'reviewed_revision': reviewed['approval']['revision']}).payload

    for kind in tasks:
        until(lambda: caught_up(kind))
    physical_state('install')
    previous = 'initial'
    count = 0
    for mode in ('disable', 'expiry', 'revoke'):
        item = evidence[mode] = {'stage': 'baseline'}
        checkpoint()
        base = {k: until(lambda: caught_up(k)) for k in tasks}
        for k, old in base.items():
            check_inflight_position(old, old, physical_state('state', k, old['apply']), previous, count, 0)
            item[k] = dict(initial_next_offset=kafka_checkpoint_offset(old), execution=old['active_execution'],
                           fencing=old['fencing'], generation=old['generation'])
        checkpoint()
        with ThreadPoolExecutor(max_workers=2) as pool:
            with hold_target_transactions(fixture):
                if mode == 'disable':
                    # Do not enter a new locked batch with the next renewal already pending.
                    until(lambda: observe("""SELECT count(*) FROM transfer.runtime_leases
                        WHERE task_id IN (:'pg'::bigint, :'mysql'::bigint)
                        AND lease_until>clock_timestamp()+interval '23 seconds';""",
                        pg=pg_task, mysql=mysql_task) == '2', timeout=22)
                elif mode == 'expiry':
                    for k in tasks:
                        approve(k, timedelta(seconds=15))
                elif mode == 'revoke':
                    reviews = {k: approve(k) for k in tasks}
                item['stage'] = 'wait_for_both_targets'
                checkpoint()
                physical_state('emit', mode)
                until(lambda: all(physical_state('waiting', k) == ['1'] for k in tasks), timeout=12)
                require(observe("""SELECT count(*) FROM transfer.cdc_target_approvals
                  WHERE task_id IN (:'pg'::bigint, :'mysql'::bigint) AND tenant_id=:'tenant'::bigint
                  AND revoked_at IS NULL AND expires_at>clock_timestamp();""",
                  pg=pg_task, mysql=mysql_task, tenant=tenant) == '2', 'approval already inactive before lock wait')
                item.update(stage='blocked_before_commit', both_waiting=True)
                checkpoint()
                if mode == 'revoke':
                    report['uncertain_mutation'] = True
                    checkpoint()
                    requests = {k: pool.submit(revoke, k) for k in tasks}

                    def both_revocations_waiting():
                        item['waiting'] = lock_snapshot()
                        checkpoint()
                        return item['waiting']['approval_waiters'] == 2

                    until(both_revocations_waiting, timeout=6)
                    require(not any(req.done() for req in requests.values()), 'revocation overtook admitted write')
                else:
                    item['before'] = lock_snapshot()
                    if mode == 'disable':
                        item['renewed_while_locked'] = until(renewals_during_write, timeout=15,
                            timeout_message='original CDC claims did not renew during blocked target writes')
                        require(all(physical_state('waiting', k) == ['1'] for k in tasks),
                                'target transaction left lock wait before disable')
                        checkpoint()
                        change_worker_credential('disable', item, checkpoint)
                    item['locks'] = []

                    def collect_stops():
                        snapshot = lock_snapshot()
                        locks = item['locks']
                        if not locks or snapshot['other_task_waiters'] != locks[-1]['other_task_waiters']:
                            locks.append(snapshot)
                            checkpoint()
                        for k in tasks:
                            if 'stop' not in item[k] and (decision := stopped(k)):
                                item[k]['stop'] = decision
                                remaining = physical_state('waiting', k)
                                require(remaining in (['0'], ['1']), 'unexpected target waiter count')
                                item[k]['server_wait_after_ack'] = remaining == ['1']
                                checkpoint()
                        return all('stop' in item[k] for k in tasks)

                    until(collect_stops, timeout=32)
                    item['auth_checks_ms_status'] = [(ts, status) for ts, status in worker_checks()
                                                     if ts >= item['before']['at_ms'] - 10000]
                    item['stopped_while_locked'] = True
            if mode == 'revoke':
                for k, request in requests.items():
                    result = request.result()
                    require(result['approval']['revoked_at'] and result['approval']['revision'] ==
                            reviews[k]['approval']['revision'] + 1, 'revocation mismatch')
                report['uncertain_mutation'] = False
                for k in tasks:
                    current = until(lambda: caught_up(k))
                    require(kafka_checkpoint_offset(current) == kafka_checkpoint_offset(base[k])+1
                            and current['updated_execution'] == base[k]['active_execution'],
                            'admitted batch did not finish before revocation')
                    base[k] = current
                previous = 'revoke'
                count += 1
                physical_state('emit', 'held')
                for k in tasks:
                    decision = until(lambda: stopped(k), timeout=32)
                    item[k]['stop'] = decision

        item['stage'] = 'check_uncommitted'
        checkpoint()
        for k, old in base.items():
            pos = kafka_checkpoint_offset(old)
            item[k]['pending'] = until(lambda: read_cdc_transaction(bindings[k]['topic'], pos, [('u', 1)]))
            check_inflight_position(cdc_apply_facts(tenant, tasks[k], pg), old,
                                    physical_state('state', k, old['apply']), previous, count, 0)
            item[k].update(held_next_offset=pos, held_commits=count, rows_unchanged=True)
        item['stage'] = 'restore'
        checkpoint()
        if mode == 'disable':
            change_worker_credential('restore', item, checkpoint)
        else:
            for k in tasks:
                approve(k)
        previous = 'held' if mode == 'revoke' else mode
        count += 1
        for k, old in base.items():
            # The automatic recovery policy can open the circuit for five minutes after repeated failures.
            current = until(lambda: caught_up(k), timeout=340)
            check_inflight_position(current, old, physical_state('state', k, old['apply']), previous, count, 1)
            require(cdc_capture_binding(tenant, tasks[k], pg, 1) == bindings[k], 'CDC capture replaced')
            item[k].update(recovered_execution=current['active_execution'], new_fencing=current['fencing'],
                           next_offset=kafka_checkpoint_offset(current), commits=count)
        for service, selector, prior in [('system-backend', 'ADDP_ONLINE_CDC_SYSTEM_ID', system),
                                          ('transfer-continuous-worker', 'ADDP_ONLINE_CDC_WORKER_ID', worker)]:
            require(platform_state(service, selector)[1]['StartedAt'] == prior[1]['StartedAt'],
                    'CDC process restarted during in-flight transaction verification')
        item['stage'] = 'replay_verified'
        checkpoint()
    check_inflight_stops(evidence)
    for mode in ('disable', 'expiry', 'revoke'):
        report['checks'].append('cdc_target_inflight_' + mode + '_postgres_and_mysql')
    checkpoint()


def mysql_target_lifecycle(client, peer, preparer, tenant, run_id, pg, tasks, mutate, launch, report, checkpoint, revoke_source, grant_source, create):
    engine = int(os.environ['ADDP_ONLINE_CONTINUOUS_MYSQL_ENGINE_ID'])
    require(engine > 0 and engine != pg, 'distinct MySQL target engine required')
    config = task_config('cdc', pg, None)
    config['target']['parent_locator'] = f'addp://engine/{engine}/path/cdc_business?type=database'
    table = config['target']['name']
    name = f'online-{run_id}-cdc-mysql'
    created = mutate(client, f'{OWNER}/task-definitions', {'name': name, 'task_type':'sync', 'enabled':False,
                     'auto_scan_metadata':False, 'batch_size':100, 'config':config}, (201,))
    task = API.require_positive_int(created, 'id')
    API.assert_tenant(created, tenant, 'MySQL CDC task')
    tasks.append((task, 'cdc', name))
    report['resources'].append(f'{OWNER}/task-definitions/{task}')
    checkpoint()
    fixture = ['bash', 'business/scripts/online-continuous-fixture.sh']
    def verify(action, *ids):
        return subprocess.run([*fixture, action, *map(str, ids)], cwd=ROOT, capture_output=True, timeout=20).returncode == 0
    def approve():
        return approve_cdc_target(preparer, tenant, task, engine, table, namespace='cdc_business', namespace_type='database')
    require(verify('verify-mysql-empty'), 'saving the task changed the MySQL target')
    approved = approve()
    version = approved['target']['engine_version']
    require(type(version) is int and version > 0, 'approved target engine version required')
    key = f'{tenant}-{engine}-{version}.json'
    private = Path(os.environ['ADDP_ONLINE_SECRET_DIR'])
    for folder in ('mysql-system', 'mysql-transfer'):
        (private / folder / 'pending').rename(private / folder / key)
    first = launch(task)
    if os.environ.get('ADDP_ONLINE_CDC_INFLIGHT') == '1':
        pg_task = create('cdc')
        launch(pg_task)
        verify_inflight_targets(tenant, pg, task, engine, pg_task, preparer, fixture, report, checkpoint)
        return
    original = first
    until(lambda: verify('verify-mysql-initial'))
    require(verify('verify-mysql-bound', tenant, task, engine, version, approved['approval']['revision']),
            'System registration did not match the approved physical MySQL table')
    require_transfer_fixture(tenant, task)
    platform = import_module('scripts.test.execution-retention-readonly-online')

    def dedicated_worker_claim(execution):
        raw = platform.sql("""BEGIN READ ONLY;
SET LOCAL statement_timeout='3s'; SET LOCAL lock_timeout='1s';
SELECT EXISTS (
 SELECT 1 FROM transfer.runtime_leases l
 JOIN transfer.runtime_sessions s ON s.task_id=l.task_id AND s.execution_id=l.execution_id
  AND s.owner_instance_id=l.owner_instance_id AND s.fencing_token=l.fencing_token
 JOIN system.audit_logs a ON a.tenant_id=s.tenant_id AND a.created_at >= s.started_at
 JOIN system.oauth_clients c ON c.service_principal_id=a.principal_id
 WHERE s.tenant_id=:'tenant'::bigint AND s.task_id=:'task'::bigint AND s.execution_id=:'execution'
  AND s.stopped_at IS NULL AND l.lease_until > clock_timestamp() AND l.claim_proof_hash IS NOT NULL
  AND c.client_id='addp-transfer-continuous-worker'
  AND a.event_name='http.request.completed' AND a.principal_type='service_principal'
  AND a.http_method='POST' AND a.resource_path=:'target_path' AND a.http_status=200
);
COMMIT;""", expected_suite=SUITE, postgres_id=os.environ['ADDP_ONLINE_SCAN_POSTGRES_ID'],
            variables={'tenant': tenant, 'task': task, 'execution': execution,
                       'target_path': f'/api/v1/system/runtime/cdc-tasks/{task}/target-connection'})
        return raw == 't'

    until(lambda: dedicated_worker_claim(original), timeout=20)
    report['checks'].append('mysql_target_connection_issued_to_dedicated_worker_with_active_claim')
    checkpoint()
    recovered = verify_worker_disable(tenant, task, pg, original, approved, verify,
                                      dedicated_worker_claim, report, checkpoint)
    recovered = verify_worker_system_outage(tenant, task, pg, recovered, approved, verify,
                                            dedicated_worker_claim, report, checkpoint)
    first = verify_worker_rotation(client, tenant, task, pg, recovered, approved, verify,
                                   dedicated_worker_claim, report, checkpoint)
    require(verify('verify-mysql-bound', tenant, task, engine, version, approved['approval']['revision']),
            'rotated Worker changed the approved physical target')
    report['worker_rotation']['stage'] = 'passed'
    binding = cdc_capture_binding(tenant, task, pg, 1)
    connect = cdc_connect_container()
    offsets = report['mysql_connect_offsets'] = {}
    def source_offset():
        return cdc_connect_source_offset(connect, binding['connector'])

    offsets['after_worker_recovery'] = source_offset()
    checkpoint()
    offsets['before_pause'] = offsets['after_worker_recovery'] or until(
        source_offset, timeout_message='resumable Connect source offset was not persisted before Grant revocation')
    checkpoint()
    path = f'{OWNER}/task-definitions/{task}'
    mutate(client, path + '/pause')
    wait_status(client, first, 'cancelled')
    state, original_session = cdc_source_session(binding)
    require(state == 'active', 'expected a live source replication session before revocation')
    check_lease = cdc_source_lease_probe(tenant, task)
    check_lease(200)
    revoke_source()
    revoked_at = time.monotonic()
    rejected = mutate(peer, path + '/resume', {}, (403,))
    assert_safe(rejected)
    require('execution' not in rejected and 'connection_info' not in rejected,
            'revoked CDC source authorization exposed a connection or created an execution')
    state, observed_session = cdc_source_session(binding)
    report['source_session_after_revocation'] = {
        'generation': 1, 'state': state, 'same_session': observed_session == original_session if state == 'active' else None,
        'elapsed_ms_since_revocation_response': round(1000 * (time.monotonic() - revoked_at)),
    }
    checkpoint()
    check_lease(403)
    expiry = (datetime.now(timezone.utc) + timedelta(seconds=20)).replace(microsecond=0)
    grant_source(expiry)
    check_lease(200, expires_at=expiry)
    remaining = (expiry - datetime.now(timezone.utc)).total_seconds()
    if remaining > 0:
        time.sleep(remaining)
    check_lease(403)
    revoke_source()
    grant_source()
    check_lease(200)
    report['checks'].append('cdc_source_lease_real_grant_renew_revoke_expire_restore')
    current = offsets['before_resume'] = source_offset()
    checkpoint()
    require(current is not None and current['offset']['lsn'] >= offsets['before_pause']['offset']['lsn'],
            'persisted CDC Connect source offset disappeared or regressed before resume')
    first = launch(task, 'resume')
    report['checks'].append('cdc_alternate_operator_denied_after_original_source_grant_revoked')
    require(physical('alter-cdc'), 'failed to change the owned source schema')
    wait_status(client, first, 'failed')
    path = f'{OWNER}/task-definitions/{task}/schema-change'
    change = peer.request('GET', path, (200,)).payload
    fields = [{'source':'scan_extra','target':'scan_extra','target_type':'string','nullable':True}]
    require(change.get('execution_id') == first and change.get('task_id') == task and change.get('approvable') is True
            and change.get('status') == 'pending' and change.get('suggested_fields') == fields,
            'MySQL schema drift did not block the exact task and field')
    require(verify('verify-mysql-blocked'), 'MySQL added the blocked column before approval')
    applied = mutate(peer, path + '/approve', {'fields': fields})
    require(applied.get('status') == 'applied', 'approved MySQL additive field was not applied')
    approved = approve()
    client.request('PUT', f'{OWNER}/task-definitions/{task}/cdc-source-authorization', (204,))
    resumed = launch(task, 'resume')
    require(resumed != first, 'resume reused blocked execution')
    until(lambda: verify('verify-mysql-resumed'))
    require(verify('verify-mysql-bound', tenant, task, engine, version, approved['approval']['revision']),
            'resumed MySQL target binding or approval revision differs')
    report['mysql_target'] = {'source_commit':os.environ['GITHUB_SHA'], 'task_id':task, 'target_engine_id':engine,
                              'target_version':version, 'first_execution':original, 'resumed_execution':resumed,
                              'registration_revision':approved['approval']['revision']}
    report['checks'].extend(['separate_mysql_api_credential_mounts', 'exact_mysql_registration_and_table_identity',
                             'mysql_snapshot_insert_update_pk_delete', 'mysql_add_column_approval_and_resumed_write'])
    checkpoint()

    verify_mysql_approval_loss(client, preparer, tenant, task, pg, approved, resumed,
                              mutate, launch, verify, report, checkpoint)


def verify_mysql_approval_loss(client, approver, tenant, task, pg, approved, execution,
                              mutate, launch, verify, report, checkpoint):
    require_transfer_fixture(tenant, task)
    target = approved['target']
    apply_id = canonical_uuid(target['apply_identity'])
    topic = cdc_capture_binding(tenant, task, pg, 1)['topic']
    path = f'{OWNER}/task-definitions/{task}'
    platform = import_module('scripts.test.execution-retention-readonly-online')

    def facts():
        # Return only the decision and position facts for this execution. Raw errors stay private.
        sql = """BEGIN READ ONLY;
SELECT jsonb_build_object('offset',(s.position->'values'->>'next_offset')::bigint,
  'revision',a.revision, 'expired',a.expires_at <= clock_timestamp(), 'revoked',a.revoked_at IS NOT NULL,
  'apply_denied',e.status='failed' AND e.error_details->>'message'='apply continuous partition "0": 没有权限访问该资源')
FROM transfer.capture_resources r JOIN transfer.sync_states s ON s.task_id=r.task_id AND s.source_identity=r.source_identity
 JOIN transfer.cdc_target_approvals a ON a.task_id=r.task_id AND a.tenant_id=r.tenant_id
 JOIN common.task_executions e ON e.tenant_id=r.tenant_id AND e.module='transfer' AND e.source_task_id=r.task_id::text
WHERE r.tenant_id=:'tenant'::bigint AND r.task_id=:'task'::bigint AND r.topic_name=:'topic' AND s.partition='0'
 AND a.apply_identity=:'apply' AND e.execution_id=:'execution';
COMMIT;"""
        result = platform.sql(sql, expected_suite=SUITE, postgres_id=os.environ['ADDP_ONLINE_SCAN_POSTGRES_ID'],
                              variables={'tenant': tenant, 'task': task, 'topic': topic, 'apply': apply_id,
                                         'execution': execution})
        return json.loads(result)

    evidence = report['mysql_target']['approval_loss'] = {}
    for mode, deleted, inserted, rows in [('revoked', 3, 4, 'verify-mysql-resumed'),
                                          ('expired', 4, 5, 'verify-mysql-replayed')]:
        report['mysql_target']['approval_loss_stage'] = mode
        checkpoint()
        if mode == 'expired':
            # Quiesce automatic recovery before a new approval allows replay.
            mutate(client, path + '/pause')
            until(lambda: all(item['status'] in TERMINAL for item in history(client, task)))
            approved = approve_cdc_target(approver, tenant, task, target['engine_id'], target['table_name'],
                                          namespace='cdc_business', namespace_type='database',
                                          lifetime=timedelta(seconds=90))
            execution = launch(task, 'resume')
            until(lambda: verify(rows))
        require(verify(rows), 'MySQL approval loss baseline rows differ')
        offset = cdc_broker_partition(topic)['high_watermark']
        require(type(offset) is int and offset > 0, 'invalid MySQL CDC topic baseline')
        until(lambda: facts()['offset'] == offset and verify('verify-mysql-position', apply_id, offset))
        wait_status(client, execution, 'running')
        revision = approved['approval']['revision']
        before = facts()
        require(before['revision'] == revision and not before['expired'] and not before['revoked'],
                'MySQL CDC approval was not active at baseline')
        if mode == 'revoked':
            decision = mutate(approver, path + '/cdc-target-approval',
                              {'target': target, 'decision': 'revoke', 'reviewed_revision': revision})
            revision += 1
            require(decision['target'] == target and decision['approval']['revision'] == revision
                    and decision['approval']['revoked_at'], 'revocation receipt differs')
        until(lambda: facts()[mode])
        if mode == 'expired':
            before = cdc_apply_facts(tenant, task, pg)
            require(before and before['active_execution'] == execution and before['apply'] == apply_id
                    and kafka_checkpoint_offset(before) == offset, 'missing original MySQL claim')
            def registration():
                line = subprocess.check_output(['bash', 'business/scripts/online-continuous-fixture.sh',
                    'verify-mysql-expiry', apply_id], cwd=ROOT, stderr=subprocess.DEVNULL, text=True, timeout=20)
                return line.strip().split('\t')
            old = registration()
            check_mysql_registration(old, approved, True)
        cdc_source_lease_probe(tenant, task)(200)
        wait_status(client, execution, 'running')
        require(verify('emit-mysql-' + mode), 'PostgreSQL source transaction failed')
        delivered = until(lambda: read_cdc_transaction(topic, offset, [('u', 1), ('d', deleted), ('c', inserted)]))
        wait_status(client, execution, 'failed')
        state = facts()
        require(state['revision'] == revision and state[mode] and state['apply_denied'] is True,
                'Worker failure did not identify the rejected target write')
        require(state['offset'] == offset and verify('verify-mysql-position', apply_id, offset) and verify(rows),
                'MySQL rows or committed positions changed after approval loss')
        evidence[mode] = {'baseline_next_offset': offset, 'execution': execution, 'revision': revision, 'broker_events': delivered,
                          'target_next_offset': offset, 'platform_next_offset': state['offset'],
                          'worker_apply_denied': True, 'rows_unchanged': True}
        report['checks'].append('mysql_target_' + mode + '_write_denied_without_position_advance')
        checkpoint()

    # Both approvals expired. Do not pause or explicitly resume: only automatic
    # recovery may refresh the existing registration and drain these events.
    renewed = approve_cdc_target(approver, tenant, task, target['engine_id'], target['table_name'],
                                 namespace='cdc_business', namespace_type='database')
    require(renewed['target'] == target and renewed['approval']['revision'] == revision + 1,
            'renewal did not bind the original task and target')
    expected = offset + len(delivered)
    def replayed():
        current = cdc_apply_facts(tenant, task, pg)
        if current and current['active_execution'] and current['active_execution'] == current['updated_execution'] and kafka_checkpoint_offset(current) == expected:
            return current
    after = until(replayed, timeout=340)
    check_mysql_registration(registration(), renewed, False, old[1])
    require(after['active_execution'] != execution and after['fencing'] > before['fencing']
            and all(after[k] == before[k] for k in ('generation', 'topic', 'group', 'connector', 'source', 'apply'))
            and cdc_broker_partition(topic)['high_watermark'] == expected
            and verify('verify-mysql-position', apply_id, expected) and verify('verify-mysql-renewed'),
            'automatic MySQL renewal did not replay the original position')
    evidence['renewal'] = dict(previous_revision=revision, revision=revision+1, both_expired=True,
        same_table=True, generation=after['generation'], recovered_execution=after['active_execution'],
        original_next_offset=offset, next_offset=expected)
    report['checks'].append('mysql_target_dual_expiry_renewed_without_explicit_resume')
    checkpoint()


def check_mysql_registration(row, approved, expired, original_table=None):
    approval = approved['approval']
    require(len(row) == 4 and row[0] == str(approval['revision']) and re.fullmatch(r'[1-9][0-9]*', row[1])
            and (original_table is None or row[1] == original_table) and row[2] == str(int(expired))
            and datetime.fromisoformat(row[3].replace('Z','+00:00')) ==
                datetime.fromisoformat(approval['expires_at'].replace('Z','+00:00')),
            'MySQL registration expiry, revision or physical table differs')


def task_config(kind, pg, kafka):
    require(kind in CDC_TASK_KINDS | {'kafka', 'kafka-graceful'} and pg > 0, 'invalid physical source identity')
    is_kafka = kind not in CDC_TASK_KINDS
    source_table = 'continuous_scan_sibling' if kind == 'cdc-peer' else 'continuous_source'
    source = {'locator': f'addp://engine/{pg}/path/public/{source_table}?type=table',
              'data_type': 'table', 'representation': 'native'}
    detection = {'type': 'cdc', 'bootstrap': 'initial_snapshot'}
    if is_kafka:
        require(type(kafka) is int and kafka > 0, 'invalid business Kafka Engine identity')
        source = {'locator': f'addp://engine/{kafka}/path/continuous_events?type=topic', 'representation': 'native',
                  'change_stream': {'envelope': 'record', 'encoding': 'json',
                                    'key': {'source': 'value', 'fields': ['id']},
                                    'start': {'mode': 'committed', 'initial': 'earliest'}, 'poll_batch_size': 100}}
        detection = {'type': 'kafka'}
    config = {'runtime': {'boundary': 'continuous',
                        'record_failure': {'mode': 'dead_letter' if kind == 'kafka-graceful' else 'block'}},
            'load': {'mode': 'incremental', 'change_detection': detection}, 'source': source,
            'target': {'parent_locator': f'addp://engine/{pg}/path/public?type=schema',
                       'name': f"continuous_{kind.replace('-', '_')}_target", 'data_type': 'table', 'representation': 'native',
                       'policy': {'apply_mode': 'upsert' if is_kafka else 'upsert_delete', 'keys': ['id']}},
            'transforms': [{'type': 'field_mapping', 'version': 'v1', 'mode': 'project',
                            'fields': [{'source': 'id', 'target': 'id', 'target_type': 'bigint', 'nullable': False},
                                       {'source': 'label', 'target': 'label', 'target_type': 'string', 'nullable': False}]}]}

    if kind == 'cdc-rebuilt':
        config['transforms'][0]['fields'].append({'source': 'scan_extra', 'target': 'scan_extra',
                                                 'target_type': 'string', 'nullable': True})
    return config


def physical(action, *, observe=None):
    require(action in PHYSICAL_ACTIONS, 'invalid physical fixture action')
    require(observe is None or action in {'verify-cdc-initial', 'verify-kafka-initial'},
            'physical observation is limited to initial target probes')
    result = subprocess.run(['bash', 'business/scripts/online-continuous-fixture.sh', action], cwd=ROOT,
                            capture_output=True, timeout=20)
    # stdout/stderr can contain business values or database connection facts; never publish them.
    if observe is not None:
        observe({0: 'matched', 2: 'query_failed', 3: 'rows_mismatch'}.get(result.returncode, 'command_failed'))
    return result.returncode == 0


def until(operation, timeout=120, *, timeout_message='continuous execution did not converge before the deadline'):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        value = operation()
        if value:
            return value
        time.sleep(1)
    raise SuiteError(timeout_message)


CDC_RISK_CODES = {'cdc_source_recovery_lost', 'cdc_buffer_recovery_lost'}
CDC_PERFORMANCE_SECONDS = {'cdc_consumer_stalled': 180, 'cdc_capture_delayed': 180, 'cdc_backlog_high': 300}
CDC_PERFORMANCE_CODES = set(CDC_PERFORMANCE_SECONDS)
CDC_ALERT_BROWSER_PHASES = {
    f'cdc_alert{group}_{state}': (codes, state)
    for group, codes in [('', CDC_PERFORMANCE_CODES), ('_capture', {'cdc_capture_failed'}), ('_risk', CDC_RISK_CODES)]
    for state in ('open', 'unknown', 'resolved')
}

CDC_BACKLOG_THRESHOLD = '256'
RULES = '/api/v1/monitor/alert-rules'
ALERTS = '/api/v1/monitor/alerts'
DESTINATIONS = '/api/v1/monitor/webhook-destinations'
DELIVERIES = '/api/v1/monitor/webhook-deliveries'


def record_cdc_alert_browser(evidence, observe, phase, task_id, generation, destination_id, execution_id, incidents, deliveries):
    binding = {'task_id': task_id, 'generation': generation, 'destination_id': destination_id,
        'incidents': {code: row['id'] for code, row in incidents.items()},
        'delivery_ids': [row['delivery_id'] for row in deliveries],
        'last_observed_at': {code: row['last_observed_at'] for code, row in incidents.items()}
            if CDC_ALERT_BROWSER_PHASES[phase][1] == 'unknown' else {}}
    evidence.setdefault('browser', {})[phase] = observe(phase, execution_id, binding)


class CDCRiskReceiver:
    """Actual loopback HTTP receipts, authenticated independently of delivery audit."""
    def __init__(self, task_id):
        self.task_id = task_id
        self.secret = os.urandom(32).hex()
        self.receipts = {}
        self.failure = False
        self.lock = threading.Lock()
        receiver = self

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *_):
                pass

            def do_POST(self):
                self.connection.settimeout(3)
                try:
                    require(self.path == '/cdc-risk', 'unexpected webhook path')
                    require(self.headers.get('Content-Type') == 'application/json'
                            and self.headers.get('Transfer-Encoding') is None, 'invalid webhook framing')
                    for header in ('Content-Length', 'X-ADDP-Webhook-ID', 'X-ADDP-Webhook-Timestamp',
                                   'X-ADDP-Webhook-Signature'):
                        require(len(self.headers.get_all(header, [])) == 1, 'ambiguous webhook header')
                    length = int(self.headers['Content-Length'])
                    require(0 < length <= 65536, 'webhook exceeds bound')
                    raw = self.rfile.read(length)
                    require(len(raw) == length, 'incomplete webhook')
                    receiver.accept(raw, self.headers)
                    self.send_response(202)
                except Exception:
                    with receiver.lock:
                        receiver.failure = True
                    self.send_response(400)
                self.send_header('Content-Length', '0')
                self.end_headers()

        self.server = ThreadingHTTPServer(('127.0.0.1', 0), Handler)
        self.server.daemon_threads = True
        self.url = f'http://127.0.0.1:{self.server.server_port}/cdc-risk'
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()

    def accept(self, raw, headers):
        timestamp = headers['X-ADDP-Webhook-Timestamp']
        require(re.fullmatch(r'[0-9]{10}', timestamp) and abs(time.time() - int(timestamp)) <= 30,
                'webhook timestamp invalid')
        signature = 'v1=' + hmac.new(self.secret.encode(), timestamp.encode() + b'.' + raw, hashlib.sha256).hexdigest()
        require(hmac.compare_digest(signature, headers['X-ADDP-Webhook-Signature']), 'webhook signature invalid')

        def unique(pairs):
            result = dict(pairs)
            require(len(result) == len(pairs), 'duplicate webhook field')
            return result

        body = json.loads(raw, object_pairs_hook=unique)
        require(set(body) == {'schema_version', 'delivery_id', 'event', 'incident', 'console_url'}
                and body['schema_version'] == 'monitor.alert.webhook/v1', 'webhook schema invalid')
        delivery = canonical_uuid(body['delivery_id'])
        require(headers['X-ADDP-Webhook-ID'] == delivery, 'webhook delivery identity mismatch')
        event, incident = body['event'], body['incident']
        require(set(event) == {'event_id', 'type', 'occurred_at', 'from_severity', 'to_severity'}
                and event['type'] in {'opened', 'resolved'}, 'webhook event invalid')
        canonical_uuid(event['event_id'])
        require(set(incident) == {'id', 'module', 'task_type', 'source_task_id', 'execution_id', 'signal_code',
                                  'severity', 'status', 'opened_at', 'resolved_at'}, 'webhook incident fields invalid')
        require(event['to_severity'] == incident['severity'], 'webhook event severity differs from incident')
        assert_safe(body)
        if incident['signal_code'] not in CDC_RISK_CODES | CDC_PERFORMANCE_CODES | {'cdc_capture_failed'}:
            return  # The same tenant may also emit ordinary continuous-task alerts.
        require(incident['module'] == 'transfer' and incident['task_type'] == 'sync'
                and incident['source_task_id'] == str(self.task_id)
                and incident['severity'] == ('warning' if incident['signal_code'] in CDC_PERFORMANCE_CODES | {'cdc_capture_failed'} else 'critical')
                and type(incident['id']) is int and incident['id'] > 0, 'webhook risk identity mismatch')
        require(incident['status'] == ('open' if event['type'] == 'opened' else 'resolved'),
                'webhook risk transition mismatch')
        receipt = {'delivery_id': delivery, 'event_id': event['event_id'], 'incident_id': incident['id'],
                   'event_type': event['type'], 'signal_code': incident['signal_code'], 'http_status': 202}
        with self.lock:
            require(len(self.receipts) < 16 or delivery in self.receipts, 'webhook receipt bound exceeded')
            require(delivery not in self.receipts or self.receipts[delivery] == receipt, 'delivery identity reused')
            self.receipts[delivery] = receipt

    def snapshot(self):
        with self.lock:
            require(not self.failure, 'signed CDC webhook receiver rejected a request')
            return list(self.receipts.values())

    def close(self):
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=5)
        require(not self.thread.is_alive() and self.server.socket.fileno() == -1, 'webhook receiver survived cleanup')


def cdc_risk_alerts(client, task_id, generation, *, codes=CDC_RISK_CODES):
    page = client.request('GET', ALERTS + '?module=transfer&page_size=100', (200,)).payload
    require(type(page) is dict and type(page.get('data')) is list and page.get('total', 101) <= 100,
            'risk alert inventory incomplete')
    result = {}
    for item in page['data']:
        if item.get('source_task_id') != str(task_id) or item.get('signal_code') not in codes:
            continue
        assert_safe(item)
        require(item.get('tenant_id') == int(os.environ['ADDP_ONLINE_TEST_TENANT_ID'])
                and item.get('module') == 'transfer' and item.get('task_type') == 'sync'
                and item.get('severity') == ('warning' if item.get('signal_code') in CDC_PERFORMANCE_CODES | {'cdc_capture_failed'} else 'critical')
                and item.get('details', {}).get('generation') == str(generation),
                'risk alert binding invalid')
        code = item['signal_code']
        require(code not in result, 'duplicate CDC generation risk incident')
        result[code] = item
    return result


def cdc_risk_sample(client, task_id, generation, field, status, *, after):
    capture = client.request('GET', f'{OWNER}/task-definitions/{task_id}', (200,)).payload.get('capture') or {}
    require(capture.get('generation') == generation, 'risk fault changed generation')
    value = capture.get(field)
    if value is None:
        return None
    assert_safe(value)
    sampled = cdc_sample_time(value, datetime.now(timezone.utc))
    if sampled is None or sampled <= after or value.get('status') != status:
        return None
    return value


def cdc_risk_container(variable, service):
    FAULTS.SUPPORT.deployment_secret()
    container_id = os.environ.get(variable, '')
    require(re.fullmatch(r'[0-9a-f]{64}', container_id), 'risk fault container not pinned')
    result = subprocess.run(['docker', 'inspect', container_id], check=True, capture_output=True, text=True, timeout=10)
    container, = json.loads(result.stdout)
    labels = container['Config']['Labels']
    require(container['Id'] == container_id and container['State']['Running'] is True
            and labels.get('com.docker.compose.project') == 'addp-infra'
            and labels.get('com.docker.compose.service') == service
            and labels.get('com.docker.compose.project.working_dir') == str(ROOT), 'risk fault container ownership mismatch')
    return container_id


def cdc_risk_trim(binding, offset):
    require(type(offset) is int and offset > 0, 'risk trim offset invalid')
    broker = cdc_risk_container('ADDP_ONLINE_DLQ_REDPANDA_ID', 'redpanda')
    require(bool(os.environ.get('INFRA_KAFKA_ADMIN_PASSWORD')), 'risk trim Infra owner identity missing')
    # Shell program is constant; the private topic and position are positional args.
    subprocess.run(['docker', 'exec', '-e', 'INFRA_KAFKA_ADMIN_PASSWORD', '-e', 'INFRA_KAFKA_ADMIN_USERNAME', broker, 'sh', '-c',
        'exec rpk topic trim-prefix "$1" --offset "$2" --partitions 0 --no-confirm '
        '-X brokers=redpanda:29092 -X "user=${INFRA_KAFKA_ADMIN_USERNAME:-admin}" -X "pass=$INFRA_KAFKA_ADMIN_PASSWORD" '
        '-X sasl.mechanism=SCRAM-SHA-256', '_', binding['topic'], str(offset)],
        check=True, capture_output=True, text=True, timeout=20)


def verify_capture_failure(client, task_id, generation, binding, delivered, receiver, proof, stage, observe_alert_page):
    """Fault only this Hosted Connector; target consumption is already paused."""
    code = 'cdc_capture_failed'
    connect = cdc_risk_container('ADDP_ONLINE_CDC_CONNECT_ID', 'kafka-connect')
    connector_paused = component_paused = False
    evidence = proof['capture_failure'] = {'result': 'failed', 'trigger_seconds': 60}

    def control(action):
        subprocess.run(['docker', 'exec', connect, 'curl', '-fsS', '--max-time', '10', '-X', 'PUT',
            'http://127.0.0.1:8083/connectors/' + binding['connector'] + '/' + action],
            check=True, capture_output=True, timeout=15)

    def health(state, *, after=None):
        capture = client.request('GET', f'{OWNER}/task-definitions/{task_id}', (200,)).payload.get('capture') or {}
        require(capture.get('generation') == generation, 'capture fault changed generation')
        value = capture.get('health_observation')
        if value is None:
            return None
        require(isinstance(value, dict) and set(value) <= {'state', 'reason', 'sampled_at', 'expires_at', 'failed_since'},
                'capture health exposed private fields')
        assert_safe(value)
        sampled = cdc_sample_time(value, datetime.now(timezone.utc))
        return value if sampled and (after is None or sampled > after) and value.get('state') == state else None

    def incidents(status):
        values = cdc_risk_alerts(client, task_id, generation, codes={code})
        return values if len(values) == 1 and values[code]['status'] == status else None

    try:
        stage('capture_failure_start')
        until(lambda: health('healthy'))
        require(not cdc_risk_alerts(client, task_id, generation, codes={code}), 'healthy capture has a failure warning')
        connector_paused = True
        control('pause')
        first = until(lambda: health('failed'))
        since = datetime.fromisoformat(first['failed_since'].replace('Z', '+00:00'))
        opened = until(lambda: incidents('open'))
        incident = opened[code]
        require(incident['severity'] == 'warning' and incident['details']['trigger_seconds'] == 60,
                'capture failure warning policy differs')
        sampled = datetime.fromisoformat(incident['details']['sampled_at'].replace('Z', '+00:00'))
        require((sampled - since).total_seconds() >= 60, 'capture warning opened before 60 seconds of evidence')
        evidence.update(incident_id=incident['id'], failed_since=first['failed_since'], opened_sampled_at=incident['details']['sampled_at'])
        evidence['opened_deliveries'] = until(lambda: delivered(opened, 'opened'))
        record_cdc_alert_browser(evidence, observe_alert_page, 'cdc_alert_capture_open', task_id, generation,
            proof['destination_id'], proof['paused_execution_id'], opened, evidence['opened_deliveries'])
        until(lambda: incidents('acknowledged'))
        stage('capture_failure_unknown')
        component_paused = True
        subprocess.run(['docker', 'pause', connect], check=True, capture_output=True, timeout=15)
        unavailable_after = datetime.now(timezone.utc)
        until(lambda: health('unknown', after=unavailable_after))
        frozen = until(lambda: incidents('acknowledged'))[code]
        deadline = time.monotonic() + 32
        checks = 0
        while time.monotonic() < deadline:
            current = incidents('acknowledged')
            require(current and current[code]['id'] == incident['id']
                    and current[code]['last_observed_at'] == frozen['last_observed_at'], 'capture unknown changed confirmed warning')
            require(not any(r['signal_code'] == code and r['event_type'] == 'resolved' for r in receiver.snapshot()),
                    'capture unknown sent a recovery notification')
            checks += 1
            time.sleep(2)
        evidence['missing_sample_checks'] = checks
        record_cdc_alert_browser(evidence, observe_alert_page, 'cdc_alert_capture_unknown', task_id, generation,
            proof['destination_id'], proof['paused_execution_id'], {code: frozen}, evidence['opened_deliveries'])
        retained = incidents('acknowledged')
        require(retained and retained[code]['id'] == incident['id']
                and retained[code]['last_observed_at'] == frozen['last_observed_at'], 'capture unknown page changed warning')
        require(not any(r['signal_code'] == code and r['event_type'] == 'resolved' for r in receiver.snapshot()),
                'capture unknown page sent recovery')
        subprocess.run(['docker', 'unpause', connect], check=True, capture_output=True, timeout=15)
        component_paused = False
        refreshed = datetime.now(timezone.utc)
        until(lambda: health('failed', after=refreshed))
        require(incidents('acknowledged')[code]['id'] == incident['id'], 'reconfirmed capture failure replaced warning')
        stage('capture_failure_recovery')
        control('resume')
        connector_paused = False
        until(lambda: health('healthy'))
        resolved = until(lambda: incidents('resolved'))
        require(resolved[code]['id'] == incident['id'], 'capture recovery replaced warning')
        evidence['resolved_deliveries'] = until(lambda: delivered(resolved, 'resolved'))
        record_cdc_alert_browser(evidence, observe_alert_page, 'cdc_alert_capture_resolved', task_id, generation,
            proof['destination_id'], proof['paused_execution_id'], resolved,
            evidence['opened_deliveries'] + evidence['resolved_deliveries'])
        evidence['result'] = 'passed'
    finally:
        original_failure = sys.exc_info()[0] is not None
        errors = []
        if component_paused:
            try: subprocess.run(['docker', 'unpause', connect], check=True, capture_output=True, timeout=15)
            except Exception: errors.append('capture_component_unpause_failed')
        if connector_paused:
            try: control('resume')
            except Exception: errors.append('capture_connector_resume_failed')
        evidence['fault_cleanup'] = 'failed' if errors else 'passed'
        evidence['cleanup_failures'] = errors
        if errors and not original_failure:
            raise SuiteError('capture fault cleanup failed')


def cdc_performance_lifecycle(tenant, task_id, generation, rules, destination_id):
    """Independent Infra oracle: one read-only snapshot, only this Hosted task."""
    require_transfer_fixture(tenant, task_id)
    postgres_id = os.environ.get('ADDP_ONLINE_SCAN_POSTGRES_ID', '')
    require(type(generation) is int and generation > 0 and type(destination_id) is int and destination_id > 0
            and type(rules) is dict and rules and set(rules) <= CDC_PERFORMANCE_CODES
            and all(type(v) is int and v > 0 for v in rules.values()) and len(set(rules.values())) == len(rules)
            and re.fullmatch(r'[0-9a-f]{64}', postgres_id), 'performance lifecycle fixture identity mismatch')
    postgres = import_module('scripts.test.execution-retention-readonly-online')
    query = """BEGIN READ ONLY;
SET LOCAL statement_timeout='3s'; SET LOCAL lock_timeout='1s';
WITH selected AS (
 SELECT r.id, r.rule_type, r.cdc_window FROM monitor.alert_rules r
 JOIN jsonb_each_text(:'rules'::jsonb) wanted ON r.id=wanted.value::bigint AND r.rule_type=wanted.key
 WHERE r.tenant_id=:'tenant'::bigint AND r.module='transfer' AND r.task_type='sync'
   AND r.source_task_id=:'task'
), incidents AS (
 SELECT i.id, i.alert_rule_id FROM monitor.alert_incidents i JOIN selected r ON r.id=i.alert_rule_id
 WHERE i.tenant_id=:'tenant'::bigint AND i.module='transfer' AND i.task_type='sync'
   AND i.source_task_id=:'task' AND i.details->>'generation'=:'generation'
)
SELECT jsonb_object_agg(r.rule_type, jsonb_build_object('window',r.cdc_window,
 'incidents',(SELECT count(*) FROM incidents i WHERE i.alert_rule_id=r.id),
 'events',(SELECT count(*) FROM monitor.alert_events e JOIN incidents i ON i.id=e.incident_id
           WHERE i.alert_rule_id=r.id AND e.tenant_id=:'tenant'::bigint),
 'deliveries',(SELECT count(*) FROM monitor.webhook_deliveries d JOIN incidents i ON i.id=d.incident_id
               WHERE i.alert_rule_id=r.id AND d.tenant_id=:'tenant'::bigint AND d.destination_id=:'destination'::bigint)))
FROM selected r;
COMMIT;
"""
    try:
        value = json.loads(postgres.sql(query, expected_suite=SUITE, postgres_id=postgres_id,
            variables={'tenant':tenant, 'task':task_id, 'generation':generation,
                       'rules':json.dumps(rules), 'destination':destination_id}))
    except (OSError, ValueError, RuntimeError, subprocess.SubprocessError):
        raise SuiteError('performance lifecycle snapshot unavailable') from None
    require(type(value) is dict and set(value) == set(rules), 'performance lifecycle rule scope changed')
    fields = {'reset_at','generation','sampled_at','expires_at','trigger_since','recovery_since','previous_value','state','active'}
    for row in value.values():
        require(type(row) is dict and set(row) == {'window','incidents','events','deliveries'}
                and type(row['window']) is dict and set(row['window']) <= fields
                and all(type(row[k]) is int and row[k] >= 0 for k in ('incidents','events','deliveries')),
                'performance lifecycle exposed invalid fields')
    assert_safe(value)
    return value


def verify_cdc_performance(client, task_id, generation, engine_id, binding, destination_id,
                           mutate, delivered, receiver, proof, stage, launch, rebuild_evaluator, observe_alert_page):
    """Real bounded workload and native faults, exclusively on this Hosted deployment."""
    connect = cdc_risk_container('ADDP_ONLINE_CDC_CONNECT_ID', 'kafka-connect')
    broker = cdc_risk_container('ADDP_ONLINE_DLQ_REDPANDA_ID', 'redpanda')
    evidence = proof['performance'] = {'result': 'failed', 'trigger_seconds': CDC_PERFORMANCE_SECONDS.copy(),
                                     'backlog_threshold': CDC_BACKLOG_THRESHOLD,
                                     'source_rows': 60000, 'throttled_cpu_quota': 3000,
                                     'connector_batch_size': 64, 'connector_queue_size': 128}
    rules, paused, lock = {}, set(), None
    source_dirty = throttled = connector_tuned = False
    original_cpu = original_config = None
    samples = []
    consumption_codes = CDC_PERFORMANCE_CODES - {'cdc_capture_delayed'}
    pretrigger = evidence['pretrigger_pause'] = {'result': 'failed'}

    def lifecycle(codes):
        return cdc_performance_lifecycle(int(os.environ['ADDP_ONLINE_TEST_TENANT_ID']), task_id,
            generation, {code:rules[code] for code in codes}, destination_id)

    def require_empty(rows):
        require(all(row[key] == 0 for row in rows.values() for key in ('incidents','events','deliveries')),
                'pretrigger performance lifecycle was not empty')

    def docker(*args, data=None):
        return subprocess.run(['docker', *args], input=data, check=True, capture_output=True, timeout=15).stdout.decode().strip()

    config_url = 'http://127.0.0.1:8083/connectors/' + binding['connector'] + '/config'

    def connector_config(value=None):
        # Config contains credentials: stdin only, never command arguments or evidence.
        args = ['exec', '-i', connect, 'curl', '-fsS', '--max-time', '10']
        if value is not None:
            args += ['-X', 'PUT', '-H', 'Content-Type: application/json', '--data-binary', '@-']
        return json.loads(docker(*args, config_url, data=json.dumps(value).encode() if value is not None else None))

    def restore_cpu():
        nonlocal throttled
        docker('update', '--cpu-quota', '-1', connect)
        require(docker('exec', connect, 'cat', '/sys/fs/cgroup/cpu.max') == original_cpu,
                'Connect effective CPU limit was not restored')
        throttled = False
        evidence['cpu_restored'] = True

    def restore_connector():
        nonlocal connector_tuned
        connector_config(original_config)
        require(connector_config() == original_config, 'Connect configuration was not restored')
        connector_tuned = False
        evidence['connector_config_restored'] = True

    def rule_rows():
        rows = client.request('GET', RULES, (200,), response_type=list).payload
        require(isinstance(rows, list), 'performance rule inventory invalid')
        return {r['rule_type']: r for r in rows if r.get('id') in rules.values()}

    def sample():
        task = client.request('GET', f'{OWNER}/task-definitions/{task_id}', (200,)).payload
        capture = task.get('capture') or {}
        require(capture.get('generation') == generation, 'performance fault changed generation')
        value = {k: capture.get(k) for k in ('buffer_observation', 'delay_observation')}
        value['task_state'] = {k: task.get(k) for k in ('desired_state', 'status', 'last_execution_id')}
        assert_safe(value)
        return value

    def incidents(status):
        values = cdc_risk_alerts(client, task_id, generation, codes=CDC_PERFORMANCE_CODES)
        return values if set(values) == CDC_PERFORMANCE_CODES and all(v['status'] == status for v in values.values()) else None

    def unlock():
        if lock is None:
            return
        if lock.poll() is None:
            try:
                lock.stdin.write(b'ROLLBACK;\n\\q\n')
                lock.stdin.flush()
                lock.stdin.close()
                lock.wait(timeout=10)
            except (OSError, subprocess.TimeoutExpired):
                require(physical('performance-target-unlock'), 'owned target lock release failed')
                lock.wait(timeout=10)
        require(lock.poll() is not None, 'owned lock client survived cleanup')

    try:
        stage('performance_baseline')
        native = json.loads(docker('inspect', '--format', '{{json .HostConfig}}', connect))
        require(native['NanoCpus'] == 0 and native['CpuQuota'] in (0, -1)
                and native['CpuPeriod'] in (0, 100000), 'performance fault requires unlimited Hosted CPU profile')
        original_cpu = docker('exec', connect, 'cat', '/sys/fs/cgroup/cpu.max')
        require(original_cpu == 'max 100000', 'unexpected Hosted effective CPU profile')
        evidence['original_cpu_max'] = original_cpu
        original_config = connector_config()
        tuned = dict(original_config, **{'max.batch.size': '64', 'max.queue.size': '128'})
        connector_tuned = True
        connector_config(tuned)
        require(connector_config() == tuned, 'owned Connector fault configuration not applied')
        def initialized():
            current = sample()['buffer_observation'] or {}
            return current if current.get('status') == 'available' and current.get('initial_snapshot_completed') is True and current.get('lag_offsets') == '0' else None
        baseline = until(initialized)
        evidence['baseline'] = baseline
        for code in sorted(CDC_PERFORMANCE_CODES):
            definition = {'name': f'cdc-performance-{task_id}-{code}',
                'module': 'transfer', 'task_type': 'sync', 'source_task_id': str(task_id),
                'rule_type': code, 'severity': 'warning', 'enabled': True,
                'routes': [{'channel': 'webhook', 'destination_id': destination_id}]}
            if code == 'cdc_backlog_high':
                definition['backlog_threshold'] = CDC_BACKLOG_THRESHOLD
            row = mutate(client, RULES, definition, (201,))
            rules[code] = API.require_positive_int(row, 'id')
        evidence['rule_ids'] = rules.copy()
        lock = subprocess.Popen(['bash', 'business/scripts/online-continuous-fixture.sh', 'performance-target-lock'],
            cwd=ROOT, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
        lock.stdin.write(b"BEGIN;\nSET LOCAL lock_timeout='3s';\nLOCK TABLE public.continuous_cdc_target IN ACCESS EXCLUSIVE MODE;\n\\echo ADDP_CDC_PERFORMANCE_LOCKED\n")
        lock.stdin.flush()
        require(select.select([lock.stdout], [], [], 10)[0]
                and lock.stdout.readline().strip() == b'ADDP_CDC_PERFORMANCE_LOCKED', 'owned target lock not established')
        stage('performance_cpu_fault')
        throttled = True
        docker('update', '--cpu-quota', '3000', connect)
        evidence['fault_cpu_max'] = docker('exec', connect, 'cat', '/sys/fs/cgroup/cpu.max')
        require(evidence['fault_cpu_max'] == '3000 100000',
                'owned Connect CPU fault not applied')
        stage('performance_workload')
        source_dirty = True
        evidence['source_fill_succeeded'] = physical('performance-fill')
        require(evidence['source_fill_succeeded'], 'bounded performance workload failed')
        evidence['workload_committed_at'] = datetime.now(timezone.utc).isoformat()
        stage('performance_pending')
        def pending():
            rows = lifecycle(CDC_PERFORMANCE_CODES)
            require_empty(rows)
            require(not cdc_risk_alerts(client, task_id, generation, codes=CDC_PERFORMANCE_CODES),
                    'performance warning opened before its sustained evidence window')
            require(not any(r['signal_code'] in CDC_PERFORMANCE_CODES for r in receiver.snapshot()),
                    'pretrigger performance notification was received')
            for code in consumption_codes:
                window = rows[code]['window']
                if window.get('state') != 'pending' or window.get('active') or window.get('generation') != str(generation):
                    return None
                at = cdc_sample_time(window, datetime.now(timezone.utc))
                if at is None or not window.get('trigger_since'):
                    return None
                elapsed = (at - datetime.fromisoformat(window['trigger_since'].replace('Z', '+00:00'))).total_seconds()
                require(elapsed < 150, 'pending consumer window too close to opening before pause')
                if elapsed < 30:
                    return None
            return rows
        pretrigger['before_pause'] = until(pending, timeout=150)
        pending_buffer = sample()['buffer_observation'] or {}
        pretrigger['buffer_before_pause'] = pending_buffer
        require(pending_buffer.get('status') == 'available'
                and cdc_sample_time(pending_buffer, datetime.now(timezone.utc)) is not None
                and int(pending_buffer['lag_offsets']) > int(CDC_BACKLOG_THRESHOLD),
                'pretrigger pending window lacks real locked-consumer backlog')
        stage('performance_pretrigger_pause')
        mutate(client, f'{OWNER}/task-definitions/{task_id}/pause')
        paused_task = sample()['task_state']
        require(paused_task['desired_state'] == 'paused', 'pretrigger task did not pause')
        pending_execution = canonical_uuid(paused_task['last_execution_id'])
        wait_status(client, pending_execution, 'cancelled')
        pretrigger['paused_execution_id'] = pending_execution
        def pending_cleared():
            rows = lifecycle(consumption_codes)
            require_empty(rows)
            return rows if all(row['window'].get('state') == 'paused'
                and row['window'].get('generation') == str(generation) and row['window'].get('active') is False
                and not row['window'].get('trigger_since') and not row['window'].get('recovery_since')
                for row in rows.values()) else None
        pretrigger['paused'] = until(pending_cleared)
        deadline, checks = time.monotonic() + 16, 0
        while time.monotonic() < deadline:
            require(pending_cleared(), 'paused pretrigger window was not kept clear')
            require(not any(r['signal_code'] in consumption_codes for r in receiver.snapshot()),
                    'paused pretrigger notification was received')
            checks += 1
            time.sleep(2)
        pretrigger['pause_hold_checks'] = checks
        stage('performance_evaluator_rebuild')
        rebuilt = rebuild_evaluator()
        require(type(rebuilt) is dict and set(rebuilt) == {'old_pid','replacement_pid','executable_sha256'}
                and all(type(rebuilt[k]) is int and rebuilt[k] > 1 for k in ('old_pid','replacement_pid'))
                and rebuilt['old_pid'] != rebuilt['replacement_pid']
                and type(rebuilt['executable_sha256']) is str
                and re.fullmatch(r'[0-9a-f]{64}', rebuilt['executable_sha256']),
                'evaluator rebuild lacks a distinct owned Monitor process')
        pretrigger['evaluator_rebuild'] = rebuilt
        rebuilt_at = datetime.now(timezone.utc)
        pretrigger['rebuilt_at'] = rebuilt_at.isoformat()
        def rebuilt_evaluated_pause():
            rows = pending_cleared()
            return rows if rows and all(row['window'].get('reset_at')
                and datetime.fromisoformat(row['window']['reset_at'].replace('Z', '+00:00')) > rebuilt_at
                for row in rows.values()) else None
        pretrigger['after_rebuild'] = until(rebuilt_evaluated_pause)
        rebuilt_task = sample()['task_state']
        require(rebuilt_task['desired_state'] == 'paused' and rebuilt_task['last_execution_id'] == pending_execution,
                'evaluator rebuild changed the paused task execution')
        require(not any(r['signal_code'] in consumption_codes for r in receiver.snapshot()),
                'rebuilt paused evaluator emitted a performance notification')
        stage('performance_pretrigger_resume')
        pretrigger['resume_requested_at'] = datetime.now(timezone.utc).isoformat()
        pending_resumed = launch(task_id, 'resume', http_timeout=60)
        require(pending_resumed != pending_execution, 'pretrigger resume reused an ended execution')
        pretrigger['resumed_execution_id'] = pending_resumed
        pretrigger['resumed_pending'] = {}
        pretrigger['insufficient_last'] = {}
        stage('performance_trigger')
        def opened():
            current = sample()
            delay = current['delay_observation'] or {}
            if delay.get('sampled_at') and (not samples or samples[-1]['delay_observation'].get('sampled_at') != delay['sampled_at']):
                require(len(samples) < 48, 'performance evidence exceeded sample budget')
                samples.append(current)
                evidence['samples'] = samples
                evidence['latest_rule_windows'] = {k: v['cdc_evaluation'] for k, v in rule_rows().items()}
            rows = lifecycle(consumption_codes)
            for code, row in rows.items():
                window = row['window']
                if not window.get('trigger_since'):
                    continue
                at = cdc_sample_time(window, datetime.now(timezone.utc))
                if at is None:
                    continue
                since = datetime.fromisoformat(window['trigger_since'].replace('Z', '+00:00'))
                require(since > datetime.fromisoformat(pretrigger['resume_requested_at']),
                        'resumed performance trigger reused its pre-pause window')
                elapsed = (at - since).total_seconds()
                if elapsed < CDC_PERFORMANCE_SECONDS[code]:
                    require(window.get('active') is False, 'performance rule activated before full resumed window')
                    require_empty({code:row})
                    pretrigger['resumed_pending'].setdefault(code, row)
                    pretrigger['insufficient_last'][code] = row
            values = cdc_risk_alerts(client, task_id, generation, codes=CDC_PERFORMANCE_CODES)
            evidence['latest_incidents'] = values
            return values if set(values) == CDC_PERFORMANCE_CODES and all(v['status'] == 'open' for v in values.values()) else None
        active = until(opened, timeout=600)
        require(set(pretrigger['insufficient_last']) == consumption_codes,
                'resumed performance windows lacked actual insufficient samples')
        for code, row in pretrigger['insufficient_last'].items():
            window = row['window']
            elapsed = (datetime.fromisoformat(window['sampled_at'].replace('Z', '+00:00'))
                       - datetime.fromisoformat(window['trigger_since'].replace('Z', '+00:00'))).total_seconds()
            require(CDC_PERFORMANCE_SECONDS[code] - 30 <= elapsed < CDC_PERFORMANCE_SECONDS[code],
                    'resumed insufficient evidence did not reach the original threshold boundary')
        windows = rule_rows()
        for code, incident in active.items():
            window = windows[code]['cdc_evaluation']
            since = datetime.fromisoformat(window['trigger_since'].replace('Z', '+00:00'))
            at = datetime.fromisoformat(incident['details']['sampled_at'].replace('Z', '+00:00'))
            seconds = CDC_PERFORMANCE_SECONDS[code]
            require(incident['severity'] == 'warning' and incident['details']['trigger_seconds'] == seconds
                    and window['active'] and (at - since).total_seconds() >= seconds,
                    'performance warning lacks its real sustained window')
            if code in consumption_codes:
                require(since == datetime.fromisoformat(pretrigger['insufficient_last'][code]['window']['trigger_since'].replace('Z', '+00:00')),
                        'opened performance window differs from its insufficient evidence')
        pretrigger['result'] = 'passed'
        backlog = active['cdc_backlog_high']['details']
        require(windows['cdc_backlog_high']['backlog_threshold'] == CDC_BACKLOG_THRESHOLD
                and backlog['backlog_threshold'] == CDC_BACKLOG_THRESHOLD
                and int(backlog['lag_offsets']) > int(CDC_BACKLOG_THRESHOLD),
                'backlog warning differs from this task optional threshold')
        delayed = [r['delay_observation'] for r in samples if r['delay_observation']
                   and r['delay_observation'].get('delay_seconds') is not None
                   and r['delay_observation']['delay_seconds'] > 60]
        require(len(delayed) >= 2 and int(delayed[-1]['event_count']) > int(delayed[0]['event_count']),
                'delay warning lacked actual streaming event activity')
        evidence['opened_windows'] = {k: v['cdc_evaluation'] for k, v in windows.items()}
        evidence['incident_ids'] = {k: v['id'] for k, v in active.items()}
        evidence['opened_deliveries'] = until(lambda: delivered(active, 'opened'))
        def observe_alerts(phase, values, deliveries, execution_id):
            record_cdc_alert_browser(evidence, observe_alert_page, phase, task_id, generation,
                destination_id, execution_id, values, deliveries)
        stage('performance_alert_open_page')
        observe_alerts('cdc_alert_open', active, evidence['opened_deliveries'], pending_resumed)
        until(lambda: incidents('acknowledged'))

        stage('performance_task_pause')
        mutate(client, f'{OWNER}/task-definitions/{task_id}/pause')
        task_state = sample()['task_state']
        require(task_state['desired_state'] == 'paused', 'performance task did not pause')
        paused_execution = canonical_uuid(task_state['last_execution_id'])
        wait_status(client, paused_execution, 'cancelled')
        evidence['paused_execution_id'] = paused_execution
        def evaluation_paused():
            rows = rule_rows()
            return all(rows[code]['cdc_evaluation']['state'] == 'paused' for code in consumption_codes)
        until(evaluation_paused)
        frozen_pause = until(lambda: incidents('acknowledged'))
        evidence['paused_incidents'] = {k: frozen_pause[k] for k in consumption_codes}
        deadline, checks = time.monotonic() + 32, 0
        while time.monotonic() < deadline:
            rows = rule_rows()
            current = incidents('acknowledged')
            require(rows['cdc_capture_delayed']['cdc_evaluation']['state'] != 'paused',
                    'consumer pause also paused capture delay evaluation')
            require(current and all(rows[k]['cdc_evaluation']['state'] == 'paused'
                    and not rows[k]['cdc_evaluation'].get('trigger_since')
                    and not rows[k]['cdc_evaluation'].get('recovery_since')
                    and current[k]['id'] == frozen_pause[k]['id']
                    and current[k]['last_observed_at'] == frozen_pause[k]['last_observed_at']
                    for k in consumption_codes), 'pause changed confirmed consumption incidents or retained windows')
            require(not any(r['signal_code'] in consumption_codes and r['event_type'] == 'resolved'
                            for r in receiver.snapshot()), 'pause sent a consumption recovery')
            checks += 1
            time.sleep(2)
        evidence['pause_hold_checks'] = checks
        stage('performance_task_resume')
        resumed_execution = launch(task_id, 'resume', http_timeout=60)
        require(resumed_execution != paused_execution, 'performance resume reused ended execution')
        evidence['resumed_execution_id'] = resumed_execution

        stage('performance_unknown')
        for identity in (connect, broker):
            paused.add(identity)
            docker('pause', identity)
        missing_after = datetime.now(timezone.utc)
        missing_samples = {}
        def missing():
            current = sample()
            for field in ('buffer_observation', 'delay_observation'):
                if field in missing_samples:
                    continue
                v = current[field] or {}
                at = cdc_sample_time(v, datetime.now(timezone.utc))
                if v.get('status') == 'unavailable' and at and at > missing_after:
                    missing_samples[field] = v
            evidence['missing_samples'] = missing_samples.copy()
            rows = rule_rows()
            return missing_samples if len(missing_samples) == 2 and len(rows) == len(rules) and all(r['cdc_evaluation']['state'] == 'unknown' for r in rows.values()) else None
        until(missing)
        frozen = until(lambda: incidents('acknowledged'))
        deadline, checks = time.monotonic() + 32, 0
        while time.monotonic() < deadline:
            rows = rule_rows()
            require(len(rows) == len(rules) and all(r['cdc_evaluation']['state'] == 'unknown' for r in rows.values()),
                    'missing performance observations did not remain unknown')
            current = incidents('acknowledged')
            require(current and all(current[k]['id'] == frozen[k]['id']
                    and current[k]['last_observed_at'] == frozen[k]['last_observed_at'] for k in CDC_PERFORMANCE_CODES),
                    'unknown samples changed confirmed performance incidents')
            require(not any(r['signal_code'] in CDC_PERFORMANCE_CODES and r['event_type'] == 'resolved'
                            for r in receiver.snapshot()), 'missing sample sent a performance recovery')
            checks += 1
            time.sleep(2)
        evidence['unknown_hold_checks'] = checks
        observe_alerts('cdc_alert_unknown', frozen, evidence['opened_deliveries'], resumed_execution)
        current = incidents('acknowledged')
        require(current and all(current[k]['id']==frozen[k]['id']
                and current[k]['last_observed_at']==frozen[k]['last_observed_at'] for k in CDC_PERFORMANCE_CODES),
                'unknown page changed confirmed performance incidents')
        require(not any(r['signal_code'] in CDC_PERFORMANCE_CODES and r['event_type']=='resolved'
                        for r in receiver.snapshot()), 'unknown page received a recovery notification')

        # Preserve a completed minute from this same real outage for the chart.
        # A task-created-before-window gap is not evidence of fault-time missing data.
        def history_gap():
            end = datetime.now(timezone.utc).replace(second=0, microsecond=0)
            query = urllib.parse.urlencode({'generation': generation,
                'start': (end - timedelta(hours=1)).isoformat(), 'end': end.isoformat()})
            value = client.request('GET', f'{OWNER}/task-definitions/{task_id}/cdc-metric-history?{query}', (200,)).payload
            require(value['task_id'] == task_id and value['generation'] == generation,
                    'fault history task identity changed')
            for point in value['points']:
                if point['recorded_at'] is None:
                    continue
                at = datetime.fromisoformat(point['recorded_at'].replace('Z', '+00:00'))
                observation = point['buffer_observation']
                if at > missing_after and (observation is None or observation['status'] != 'available'
                        or cdc_sample_time(observation, at) is None):
                    return {'timestamp': point['timestamp'], 'recorded_at': point['recorded_at']}
            return None
        evidence['history_gap'] = until(history_gap, timeout=88)

        stage('performance_recovery')
        for identity in (broker, connect):
            docker('unpause', identity)
            paused.remove(identity)
        restore_cpu()
        restore_connector()
        unlock()
        # New committed source events, rather than idle wall time, close delay.
        recovery_samples, backlog_recovery_samples, next_write = [], [], 0
        def recovered():
            nonlocal next_write
            if time.monotonic() >= next_write:
                require(physical('risk-mutate-cdc'), 'performance recovery source event failed')
                next_write = time.monotonic() + 2
            current = sample()
            delay = current['delay_observation'] or {}
            if delay.get('sampled_at') and (not recovery_samples or recovery_samples[-1].get('sampled_at') != delay['sampled_at']):
                require(len(recovery_samples) < 32, 'recovery sample budget exceeded')
                recovery_samples.append(delay)
                evidence['recovery_samples'] = recovery_samples
            buffer = current['buffer_observation'] or {}
            at = cdc_sample_time(buffer, datetime.now(timezone.utc))
            if buffer.get('status') != 'available' or not at or int(buffer['lag_offsets']) * 2 >= int(CDC_BACKLOG_THRESHOLD):
                backlog_recovery_samples.clear()
            elif not backlog_recovery_samples or buffer['sampled_at'] != backlog_recovery_samples[-1]['sampled_at']:
                if backlog_recovery_samples and at > datetime.fromisoformat(backlog_recovery_samples[-1]['expires_at'].replace('Z', '+00:00')):
                    backlog_recovery_samples.clear()
                require(len(backlog_recovery_samples) < 32, 'backlog recovery sample budget exceeded')
                backlog_recovery_samples.append(buffer)
            evidence['backlog_recovery_samples'] = backlog_recovery_samples.copy()
            closed = incidents('resolved')
            if not closed or len(backlog_recovery_samples) < 2:
                return None
            span = (datetime.fromisoformat(backlog_recovery_samples[-1]['sampled_at'].replace('Z', '+00:00'))
                    - datetime.fromisoformat(backlog_recovery_samples[0]['sampled_at'].replace('Z', '+00:00'))).total_seconds()
            return closed if span >= 60 else None
        closed = until(recovered, timeout=240)
        require({k: v['id'] for k, v in closed.items()} == evidence['incident_ids'], 'recovery replaced performance incident identity')
        good = [v for v in recovery_samples if v.get('delay_seconds') is not None and 0 <= v['delay_seconds'] <= 30]
        require(len(good) >= 2 and int(good[-1]['event_count']) > int(good[0]['event_count'])
                and (datetime.fromisoformat(good[-1]['sampled_at'].replace('Z', '+00:00'))
                     - datetime.fromisoformat(good[0]['sampled_at'].replace('Z', '+00:00'))).total_seconds() >= 60,
                'delay closed without 60 seconds of fresh healthy events')
        backlog_window = rule_rows()['cdc_backlog_high']['cdc_evaluation']
        require(len(backlog_recovery_samples) >= 2
                and (datetime.fromisoformat(backlog_recovery_samples[-1]['sampled_at'].replace('Z', '+00:00'))
                     - datetime.fromisoformat(backlog_recovery_samples[0]['sampled_at'].replace('Z', '+00:00'))).total_seconds() >= 60
                and not backlog_window['active']
                and (datetime.fromisoformat(backlog_window['sampled_at'].replace('Z', '+00:00'))
                     - datetime.fromisoformat(backlog_window['recovery_since'].replace('Z', '+00:00'))).total_seconds() >= 60,
                'backlog closed without 60 seconds strictly below half its threshold')
        evidence['backlog_recovery_window'] = backlog_window
        evidence['resolved_deliveries'] = until(lambda: delivered(closed, 'resolved'))
        observe_alerts('cdc_alert_resolved', closed, evidence['opened_deliveries']+evidence['resolved_deliveries'], resumed_execution)
        stage('performance_source_cleanup')
        require(physical('performance-clear'), 'performance source rows survived cleanup')
        source_dirty = False
        evidence['source_rows_cleared'] = True
        cleared_at = datetime.now(timezone.utc)
        stage('performance_cleanup_catchup')
        def cleanup_caught_up():
            value = cdc_risk_sample(client, task_id, generation, 'buffer_observation', 'available', after=cleared_at)
            return value if value and value.get('lag_offsets') == '0' else None
        evidence['cleanup_buffer_sample'] = until(cleanup_caught_up, timeout=180)
        stage('performance_target_verification')
        until(lambda: physical('verify-cdc-altered'))
        evidence['target_rowset_verified'] = True
        evidence['result'] = 'passed'
        return resumed_execution
    finally:
        failure = sys.exc_info()[0] is not None
        errors = []
        for identity in (broker, connect):
            if identity in paused:
                try:
                    docker('unpause', identity)
                except Exception:
                    errors.append('component_unpause_failed')
        if throttled and original_cpu is not None:
            try:
                restore_cpu()
            except Exception:
                errors.append('cpu_restore_failed')
        if connector_tuned and original_config is not None:
            try:
                restore_connector()
            except Exception:
                errors.append('connector_config_restore_failed')
        try:
            unlock()
        except Exception:
            errors.append('target_unlock_failed')
        if source_dirty:
            try:
                require(physical('performance-clear'), 'performance source cleanup failed')
            except Exception:
                errors.append('source_cleanup_failed')
        for identity in rules.values():
            try:
                client.request('DELETE', f'{RULES}/{identity}', (200,))
            except Exception:
                errors.append('rule_cleanup_failed')
        try:
            require(not rule_rows(), 'performance rules remain')
            evidence['rules_deleted'] = True
        except Exception:
            errors.append('rule_cleanup_readback_failed')
        for stream in (lock.stdin, lock.stdout) if lock is not None else ():
            if not stream.closed:
                stream.close()
        evidence['cleanup'] = 'failed' if errors else 'passed'
        evidence['cleanup_failures'] = errors
        if errors and not failure:
            raise SuiteError('performance fault cleanup failed')


def verify_cdc_risk_closure(client, tenant, task_id, engine_id, execution_id, name, run_id,
                            mutate, create, launch, report, checkpoint, rebuild_evaluator, observe_alert_page):
    proof = report['cdc_risk_closure'] = {'task_id': task_id, 'cleanup': 'pending', 'stage': 'baseline'}
    healthy = until(lambda: cdc_task_sample(client, task_id, engine_id))
    generation = healthy['generation']
    proof['generation'] = generation
    binding = cdc_capture_binding(tenant, task_id, engine_id, generation)
    receiver = CDCRiskReceiver(task_id)
    destination_id = None
    paused = broker_paused = False

    def stage(value):
        proof['stage'] = value
        checkpoint()

    def alerts_ready(codes, status):
        values = cdc_risk_alerts(client, task_id, generation)
        return values if set(values) == set(codes) and all(v['status'] == status for v in values.values()) else None

    def delivered(incidents, event_type):
        receipts = receiver.snapshot()
        rows = client.request('GET', DELIVERIES + f'?destination_id={destination_id}&page_size=100', (200,)).payload
        require(type(rows) is dict and type(rows.get('data')) is list and rows.get('total', 101) <= 100,
                'risk delivery audit incomplete')
        result = []
        for code, incident in incidents.items():
            matched = [r for r in rows['data'] if r['incident_id'] == incident['id'] and r['event_type'] == event_type]
            require(len(matched) <= 1, 'risk transition created duplicate delivery')
            if not matched or matched[0]['status'] != 'delivered':
                return None
            row = matched[0]
            receipt = next((r for r in receipts if r['delivery_id'] == row['delivery_id']), None)
            if receipt is None:
                return None
            require(receipt['signal_code'] == code and receipt['incident_id'] == incident['id']
                    and receipt['event_type'] == event_type and row.get('last_http_status') == 202,
                    'risk receipt and delivery audit differ')
            result.append(receipt)
        return result

    try:
        require(not cdc_risk_alerts(client, task_id, generation), 'healthy task already has loss incidents')
        destination = mutate(client, DESTINATIONS, {'name': f'online-{run_id}-cdc-risk', 'url': receiver.url,
            'secret': receiver.secret, 'enabled': True, 'event_types': ['opened', 'resolved']}, (201,))
        destination_id = API.require_positive_int(destination, 'id')
        proof['destination_id'] = destination_id
        execution_id = verify_cdc_performance(client, task_id, generation, engine_id, binding, destination_id,
                                              mutate, delivered, receiver, proof, stage, launch, rebuild_evaluator, observe_alert_page)
        stage('buffer_pause')
        mutate(client, f'{OWNER}/task-definitions/{task_id}/pause')
        paused_task = client.request('GET', f'{OWNER}/task-definitions/{task_id}', (200,)).payload
        require(paused_task.get('id') == task_id and paused_task.get('desired_state') == 'paused'
                and (paused_task.get('capture') or {}).get('generation') == generation,
                'risk pause changed task or capture identity')
        paused_execution = canonical_uuid(paused_task.get('last_execution_id'))
        cancelled = wait_status(client, paused_execution, 'cancelled')
        proof['paused_execution_id'] = paused_execution
        if paused_execution != execution_id:
            previous = detail(client, execution_id)
            require(previous.get('task_id') == task_id and previous.get('status') == 'failed'
                    and cancelled.get('task_id') == task_id
                    and cancelled.get('metadata', {}).get('recovered_from_execution_id') == execution_id,
                    'risk pause execution lacks its exact recovery origin')
            proof['execution_recovery'] = {'from_execution_id': execution_id, 'execution_id': paused_execution,
                'previous_status': previous['status'], 'reason': cancelled['metadata'].get('recovery_reason')}
            if paused_execution not in report['executions']:
                report['executions'].append(paused_execution)
        verify_capture_failure(client, task_id, generation, binding, delivered, receiver, proof, stage, observe_alert_page)
        stage('buffer_pause_settled')
        settled_after = datetime.now(timezone.utc)
        before = until(lambda: cdc_task_sample(client, task_id, engine_id, generation, after=settled_after))
        proof['paused_buffer'] = before['buffer']
        stage('buffer_growth')
        require(physical('risk-mutate-cdc'), 'risk source mutation failed')
        def growth():
            sample = cdc_task_sample(client, task_id, engine_id, generation)
            if sample is None:
                return None
            require(sample['buffer']['committed_offset'] == before['buffer']['committed_offset'],
                    'paused risk consumer committed events')
            return sample if int(sample['buffer']['latest_offset']) > int(before['buffer']['committed_offset']) else None
        grown = until(growth)
        proof['grown_buffer'] = grown['buffer']
        stage('buffer_trim')
        cdc_risk_trim(binding, int(grown['buffer']['latest_offset']))
        trimmed_at = datetime.now(timezone.utc)
        stage('buffer_loss_sample')
        lost = until(lambda: cdc_risk_sample(client, task_id, generation, 'buffer_observation', 'available', after=trimmed_at))
        require(lost.get('recovery_state') == 'lost' and int(lost['earliest_offset']) > int(lost['committed_offset']),
                'trim did not prove lost recovery range')
        proof['lost_buffer'] = lost
        stage('buffer_alert_and_delivery')
        buffer_alert = until(lambda: alerts_ready({'cdc_buffer_recovery_lost'}, 'open'))
        require(buffer_alert['cdc_buffer_recovery_lost']['details']['reason'] == 'buffer_position_lost', 'wrong buffer loss reason')
        proof['opened_deliveries'] = until(lambda: delivered(buffer_alert, 'opened'))
        stage('source_fault')
        connect = cdc_risk_container('ADDP_ONLINE_CDC_CONNECT_ID', 'kafka-connect')
        subprocess.run(['docker', 'exec', connect, 'curl', '-fsS', '--max-time', '10', '-X', 'DELETE',
            'http://127.0.0.1:8083/connectors/' + binding['connector']], check=True, capture_output=True, timeout=15)
        def inactive():
            value = subprocess.run(['bash', 'business/scripts/online-continuous-fixture.sh', 'observe-cdc-source',
                binding['slot'], binding['publication']], cwd=ROOT, check=True, capture_output=True, text=True, timeout=15)
            native = json.loads(value.stdout)
            require(native.get('identity_matches') is True, 'source fault ownership mismatch')
            return native.get('slot_active') is False
        until(inactive, timeout=30)
        subprocess.run(['bash', 'business/scripts/online-continuous-fixture.sh', 'risk-drop-slot',
            binding['slot'], binding['publication']], cwd=ROOT, check=True, capture_output=True, timeout=15)
        dropped_at = datetime.now(timezone.utc)
        until(lambda: cdc_risk_sample(client, task_id, generation, 'postgresql_observation', 'missing', after=dropped_at))
        opened = until(lambda: alerts_ready(CDC_RISK_CODES, 'open'))
        require(opened['cdc_source_recovery_lost']['details']['reason'] == 'slot_missing', 'wrong source loss reason')
        proof['opened_deliveries'] = until(lambda: delivered(opened, 'opened'))
        record_cdc_alert_browser(proof, observe_alert_page, 'cdc_alert_risk_open', task_id, generation,
            destination_id, paused_execution, opened, proof['opened_deliveries'])
        until(lambda: alerts_ready(CDC_RISK_CODES, 'acknowledged'))
        stage('missing_sample')
        paused = True  # Also unpause if the pause command outcome becomes uncertain.
        require(physical('risk-pause-source'), 'source pause failed')
        broker = cdc_risk_container('ADDP_ONLINE_DLQ_REDPANDA_ID', 'redpanda')
        broker_paused = True
        subprocess.run(['docker', 'pause', broker], check=True, capture_output=True, timeout=15)
        paused_at = datetime.now(timezone.utc)
        missing = {}
        for field in ('postgresql_observation', 'buffer_observation'):
            missing[field] = until(lambda field=field: cdc_risk_sample(client, task_id, generation, field, 'unavailable', after=paused_at))
        proof['missing_samples'] = missing
        frozen = until(lambda: alerts_ready(CDC_RISK_CODES, 'acknowledged'))
        # Span two normal 15-second evaluations without changing product intervals.
        deadline = time.monotonic() + 32
        samples = 0
        def retained_risks():
            current = alerts_ready(CDC_RISK_CODES, 'acknowledged')
            require(current and all(current[code]['id'] == frozen[code]['id']
                    and current[code]['last_observed_at'] == frozen[code]['last_observed_at']
                    and not current[code].get('resolved_at') for code in CDC_RISK_CODES),
                    'unknown sample changed acknowledged risk')
            require(not any(r['event_type'] == 'resolved' and r['signal_code'] in CDC_RISK_CODES for r in receiver.snapshot()),
                    'unknown sample sent recovery')
        while time.monotonic() < deadline:
            retained_risks()
            samples += 1
            time.sleep(2)
        proof['missing_sample_checks'] = samples
        record_cdc_alert_browser(proof, observe_alert_page, 'cdc_alert_risk_unknown', task_id, generation,
            destination_id, paused_execution, frozen, proof['opened_deliveries'])
        retained_risks()
        proof['acknowledged_incident_preserved'] = True
        subprocess.run(['docker', 'unpause', broker], check=True, capture_output=True, timeout=15)
        broker_paused = False
        require(physical('risk-unpause-source'), 'source unpause failed')
        paused = False
        restored_at = datetime.now(timezone.utc)
        until(lambda: cdc_risk_sample(client, task_id, generation, 'postgresql_observation', 'missing', after=restored_at))
        restored_buffer = until(lambda: cdc_risk_sample(client, task_id, generation, 'buffer_observation', 'available', after=restored_at))
        require(restored_buffer['recovery_state'] == 'lost', 'sampling recovery concealed lost buffer range')
        still_active = alerts_ready(CDC_RISK_CODES, 'acknowledged')
        require(still_active and {k: v['id'] for k, v in still_active.items()} == {k: v['id'] for k, v in opened.items()},
                'fault disappeared without explicit close')
        proof['confirmed_fault_after_sampling_resumed'] = True
        stage('confirmed_close')
        mutate(client, f'{OWNER}/task-definitions/{task_id}/stop', {'confirmed': True, 'confirmation_text': name})
        closed = until(lambda: alerts_ready(CDC_RISK_CODES, 'resolved'))
        require({v['id'] for v in closed.values()} == {v['id'] for v in opened.values()}, 'close replaced risk incidents')
        proof['resolved_deliveries'] = until(lambda: delivered(closed, 'resolved'))
        record_cdc_alert_browser(proof, observe_alert_page, 'cdc_alert_risk_resolved', task_id, generation,
            destination_id, paused_execution, closed, proof['opened_deliveries'] + proof['resolved_deliveries'])
        require(physical('verify-clean'), 'fault generation capture resources remain')
        stage('replacement_task')
        # Stop is irreversible. Rebaseline through a new, independently owned definition.
        new_task = create('cdc-rebuilt')
        require(new_task != task_id, 'CDC replacement reused stopped task')
        proof['replacement_task_id'] = new_task
        new_execution = launch(new_task)
        def rebuilt():
            value = cdc_task_sample(client, new_task, engine_id)
            return value if value and value['buffer']['lag_offsets'] == '0' else None
        new = until(rebuilt)
        require(new['execution_id'] == new_execution and new['buffer']['lag_offsets'] == '0', 'replacement capture not healthy')
        until(lambda: physical('verify-cdc-rebuilt'))
        require(not cdc_risk_alerts(client, new_task, new['generation']), 'healthy replacement has loss incident')
        require(all(v['status'] == 'resolved' for v in cdc_risk_alerts(client, task_id, generation).values()),
                'healthy new generation reopened old risks')
        new_name = client.request('GET', f'{OWNER}/task-definitions/{new_task}', (200,)).payload['name']
        mutate(client, f'{OWNER}/task-definitions/{new_task}/stop', {'confirmed': True, 'confirmation_text': new_name})
        wait_status(client, new_execution, 'cancelled')
        require(physical('verify-clean'), 'new generation capture resources remain')
        proof.update(replacement_generation=new['generation'], replacement_execution_id=new_execution,
                     original_incident_ids={k: v['id'] for k, v in opened.items()}, result='passed')
        stage('completed')
        return paused_execution
    finally:
        original_failure = sys.exc_info()[0] is not None
        cleanup_errors = []
        if broker_paused:
            try:
                subprocess.run(['docker', 'unpause', broker], check=True, capture_output=True, timeout=15)
            except Exception:
                cleanup_errors.append('risk_broker_unpause_failed')
        if paused:
            try:
                require(physical('risk-unpause-source'), 'fault source remained paused')
            except Exception:
                cleanup_errors.append('source_unpause_failed')
        try:
            if destination_id is not None:
                client.request('DELETE', f'{DESTINATIONS}/{destination_id}', (200,))
                remaining = client.request('GET', DESTINATIONS, (200,), response_type=list).payload
                require(isinstance(remaining, list) and all(d['id'] != destination_id for d in remaining),
                        'risk webhook destination remains')
                proof['destination_deleted'] = True
        except Exception:
            cleanup_errors.append('destination_cleanup_failed')
        try:
            receiver.close()
            proof['receiver_closed'] = True
        except Exception:
            cleanup_errors.append('receiver_cleanup_failed')
        proof['cleanup'] = 'failed' if cleanup_errors else 'passed'
        proof['cleanup_failures'] = cleanup_errors
        checkpoint()
        if cleanup_errors and not original_failure:
            raise SuiteError('CDC risk acceptance cleanup failed')


def cdc_capture_binding(tenant, task_id, engine_id, generation, *, source_table='continuous_source'):
    require_transfer_fixture(tenant, task_id)
    postgres_id = os.environ.get('ADDP_ONLINE_SCAN_POSTGRES_ID', '')
    require(type(generation) is int and generation > 0 and type(engine_id) is int and engine_id > 0
            and os.environ.get('ADDP_ONLINE_CONTINUOUS_PG_ENGINE_ID') == str(engine_id)
            and source_table in {'continuous_source', 'continuous_scan_sibling'}
            and re.fullmatch(r'[0-9a-f]{64}', postgres_id), 'CDC observation fixture identity mismatch')
    postgres = import_module('scripts.test.execution-retention-readonly-online')
    query = """BEGIN READ ONLY;
SET LOCAL statement_timeout='3s'; SET LOCAL lock_timeout='1s';
SELECT jsonb_build_object('slot', p.slot_name, 'publication', p.publication_name, 'connector', r.connector_name, 'topic', r.topic_name)
FROM transfer.capture_resources r JOIN transfer.postgresql_capture_resources p ON p.capture_resource_id=r.id
JOIN transfer.transfer_tasks t ON t.id=r.task_id AND t.tenant_id=r.tenant_id
WHERE r.tenant_id=:'tenant'::bigint AND r.task_id=:'task'::bigint
 AND r.generation=:'generation'::bigint AND r.source_engine_id=:'engine'::bigint
 AND r.source_type='postgresql' AND r.source_database='continuous_fixture'
 AND r.source_schema='public' AND r.source_table=:'source_table' AND r.status='running'
 AND t.deleted_at IS NULL AND p.slot_owned AND p.publication_owned;
COMMIT;
"""
    try:
        binding = json.loads(postgres.sql(query, expected_suite=SUITE, postgres_id=postgres_id,
            variables={'tenant': tenant, 'task': task_id, 'engine': engine_id, 'generation': generation,
                       'source_table': source_table}))
    except (OSError, ValueError, RuntimeError, subprocess.SubprocessError):
        raise SuiteError('CDC observation binding unavailable') from None
    require(isinstance(binding, dict) and set(binding) == {'slot', 'publication', 'connector', 'topic'}
            and all(isinstance(binding[k], str) and re.fullmatch(r'[a-z0-9_]{1,63}', binding[k])
                    for k in ('slot', 'publication'))
            and isinstance(binding['connector'], str) and re.fullmatch(r'[a-zA-Z0-9_.-]{1,255}', binding['connector'])
            and isinstance(binding['topic'], str) and re.fullmatch(r'__addp_cdc\.[a-zA-Z0-9_.-]{1,240}', binding['topic']),
            'CDC observation binding invalid')
    return binding


def cdc_connect_container():
    container_id = os.environ.get('ADDP_ONLINE_CDC_CONNECT_ID', '')
    require(re.fullmatch(r'[0-9a-f]{64}', container_id), 'CDC observation Connect identity mismatch')
    inspected = subprocess.run(['docker', 'inspect', container_id], check=True,
                               capture_output=True, text=True, timeout=10)
    container, = json.loads(inspected.stdout)
    labels = container['Config']['Labels']
    require(container['Id'] == container_id and container['State']['Running'] is True
            and labels.get('com.docker.compose.project') == 'addp-infra'
            and labels.get('com.docker.compose.service') == 'kafka-connect'
            and labels.get('com.docker.compose.project.working_dir') == str(ROOT),
            'CDC observation Connect identity mismatch')
    return container_id


def cdc_connect_source_offset(container, connector):
    path = f'/connectors/{urllib.parse.quote(connector, safe="")}/offsets'
    # The stock MySQL-target fixture uses Connect's container-local listener, like its readiness check.
    if os.environ.get('ADDP_ONLINE_CONTINUOUS_CASE') == 'mysql-target':
        request = ['http://127.0.0.1:8083' + path]
    else:
        request = ['--cacert', '/run/addp-connect/ca.pem', '--netrc-file', '/run/addp-connect/health.netrc',
                   'https://localhost:8083' + path]
    try:
        result = subprocess.run(
            ['docker', 'exec', container, 'curl', '-fsS', '--max-time', '8', *request],
            check=True, capture_output=True, text=True, timeout=10)
        reply = json.loads(result.stdout)
    except (OSError, ValueError, subprocess.SubprocessError):
        raise SuiteError('CDC Connect source offset observation unavailable') from None
    require(isinstance(reply, dict) and isinstance(reply.get('offsets'), list),
            'CDC Connect source offset response invalid')
    if not reply['offsets']:
        return None
    require(len(reply['offsets']) == 1, 'CDC Connect source offset partition differs')
    entry = reply['offsets'][0]
    require(isinstance(entry, dict) and entry.get('partition') == {'server': connector}
            and isinstance(entry.get('offset'), dict), 'CDC Connect source offset partition differs')
    position = entry['offset']
    if ('snapshot' in position and position.get('last_snapshot_record') is not True
            and position.get('snapshot_completed') is not True):
        return None
    offset = {key: position[key] for key in ('lsn', 'lsn_proc', 'lsn_commit', 'txId', 'ts_usec')
              if key in position and position[key] is not None}
    require(all(type(value) is int and value >= 0 for value in offset.values())
            and offset.get('lsn', 0) > 0, 'CDC Connect source offset position invalid')
    return {'partition': entry['partition'], 'offset': offset}


def cdc_source_observation(binding):
    try:
        source = subprocess.run(['bash', 'business/scripts/online-continuous-fixture.sh', 'observe-cdc-source',
                                 binding['slot'], binding['publication']], cwd=ROOT,
                                check=True, capture_output=True, text=True, timeout=20)
        return json.loads(source.stdout) if source.stdout.strip() else None
    except (OSError, ValueError, subprocess.SubprocessError):
        raise SuiteError('CDC native source observation unavailable') from None


def cdc_source_session(binding):
    observation = cdc_source_observation(binding)
    if observation is None:
        return 'binding_absent', None
    require(observation.get('identity_matches') is True, 'source session observation identity mismatch')
    session = observation['capture_session']
    if observation['slot_active'] is False and session is None:
        return 'inactive', None
    require(observation['slot_active'] is True and type(session) is list and len(session) == 2
            and type(session[0]) is int and session[0] > 0 and isinstance(session[1], str) and session[1],
            'active source session could not be identified')
    return 'active', session


def cdc_native_observation(binding):
    """Exact, read-only physical probes; raw names and responses never enter the report."""
    try:
        container_id = cdc_connect_container()
        pg = cdc_source_observation(binding)
        bean = 'debezium.postgres:context=streaming,server=' + binding['connector'] + ',type=connector-metrics'
        request = {'type': 'read', 'mbean': bean, 'attribute': ['Connected', 'MilliSecondsBehindSource']}
        response = subprocess.run(['docker', 'exec', '-i', container_id, 'curl', '-fsS', '--max-time', '5',
                                   '-H', 'Content-Type: application/json', '--data-binary', '@-',
                                   'http://127.0.0.1:8778/jolokia/'], input=json.dumps(request),
                                  check=True, capture_output=True, text=True, timeout=10)
        delay = json.loads(response.stdout)
    except (KeyError, OSError, ValueError, RuntimeError, subprocess.SubprocessError):
        raise SuiteError('CDC native observation unavailable') from None
    require(isinstance(pg, dict) and pg.get('identity_matches') is True,
            'CDC native source identity mismatch')
    require(isinstance(delay, dict) and delay.get('status') == 200
            and delay.get('request', {}).get('mbean') == bean
            and isinstance(delay.get('value'), dict), 'CDC native delay identity mismatch')
    return pg, delay['value']


def verify_cdc_metric_history(client, task_id, generation):
    end = datetime.now(timezone.utc).replace(second=0, microsecond=0)
    start = end - timedelta(hours=1)
    query = urllib.parse.urlencode({'generation': generation, 'start': start.isoformat(), 'end': end.isoformat()})
    value = client.request('GET', f'{OWNER}/task-definitions/{task_id}/cdc-metric-history?{query}', (200,)).payload
    require(type(value) is dict and set(value) == {'task_id', 'generation', 'start', 'end', 'step_seconds', 'queried_at', 'points'}
            and value['task_id'] == task_id and value['generation'] == generation and value['step_seconds'] == 60
            and datetime.fromisoformat(value['start'].replace('Z', '+00:00')) == start
            and datetime.fromisoformat(value['end'].replace('Z', '+00:00')) == end
            and type(value['points']) is list and len(value['points']) == 60, 'CDC task metric history identity/window invalid')
    recorded, lag, pg_samples, delay_samples = [], [], [], []
    fields = {'timestamp', 'recorded_at', 'consumption_state', 'buffer_observation', 'postgresql_observation', 'delay_observation'}
    observation_fields = {
        'buffer_observation': {'initial_snapshot_completed', 'status', 'sampled_at', 'expires_at', 'earliest_offset', 'latest_offset', 'committed_offset', 'lag_offsets', 'recovery_state'},
        'postgresql_observation': {'status', 'sampled_at', 'expires_at', 'slot_active', 'wal_status', 'retained_wal_bytes', 'unacknowledged_wal_bytes', 'safe_wal_size_bytes', 'wal_keep_unlimited', 'risk_state'},
        'delay_observation': {'status', 'sampled_at', 'expires_at', 'connected', 'delay_seconds', 'event_count', 'last_event_age_seconds'}}
    for index, point in enumerate(value['points']):
        require(type(point) is dict and set(point) == fields
                and datetime.fromisoformat(point['timestamp'].replace('Z', '+00:00')) == start + timedelta(minutes=index),
                'CDC history interval or safe fields invalid')
        if point['recorded_at'] is None:
            require(point['consumption_state'] == '' and all(point[key] is None for key in observation_fields),
                    'CDC history gap fabricated a sample')
            continue
        at = datetime.fromisoformat(point['recorded_at'].replace('Z', '+00:00'))
        require(start + timedelta(minutes=index) <= at < start + timedelta(minutes=index+1)
                and point['consumption_state'] in {'running', 'paused', 'stopped'}, 'CDC history actual sample invalid')
        recorded.append(at)
        for key, allowed in observation_fields.items():
            observation = point[key]
            require(observation is None or type(observation) is dict and set(observation) == allowed,
                    'CDC history exposed non-public fields')
            if observation is None or observation.get('status') != 'available' or cdc_sample_time(observation, at) is None:
                continue
            if key == 'buffer_observation' and observation['lag_offsets'] is not None:
                require(type(observation['lag_offsets']) is str and re.fullmatch(r'0|[1-9][0-9]*', observation['lag_offsets']),
                        'CDC history offset distance lost exactness')
                lag.append((at, int(observation['lag_offsets'])))
            elif key == 'postgresql_observation' and observation['retained_wal_bytes'] is not None:
                pg_samples.append(at)
            elif key == 'delay_observation' and observation['delay_seconds'] is not None:
                delay_samples.append(at)
    high = [at for at, count in lag if count > int(CDC_BACKLOG_THRESHOLD)]
    require(high and any(at > min(high) and count == 0 for at, count in lag)
            and pg_samples and delay_samples, 'CDC history lacks real backlog growth/recovery, WAL or capture delay')
    return {'result': 'passed', 'recorded_samples': len(recorded), 'backlog_high_then_zero': True, 'response': value}


def cdc_sample_time(value, now):
    try:
        sample = datetime.fromisoformat(value['sampled_at'].replace('Z', '+00:00'))
        expires = datetime.fromisoformat(value['expires_at'].replace('Z', '+00:00'))
        require(sample.tzinfo is not None and expires.tzinfo is not None and sample < expires,
                'CDC observation time invalid')
    except (KeyError, TypeError, ValueError, AttributeError):
        raise SuiteError('CDC observation time invalid') from None
    return sample if sample <= now < expires else None


def cdc_task_sample(client, task_id, engine_id, generation=None, *, after=None):
    task = client.request('GET', f'{OWNER}/task-definitions/{task_id}', (200,)).payload
    require(task.get('id') == task_id and task.get('config', {}).get('source', {}).get('locator') ==
            f'addp://engine/{engine_id}/path/public/continuous_source?type=table', 'CDC task source identity mismatch')
    capture = task.get('capture') or {}
    require(capture.get('source_type') == 'postgresql' and type(capture.get('generation')) is int
            and capture['generation'] > 0 and (generation is None or capture['generation'] == generation),
            'CDC task generation mismatch')
    require(set(capture) <= {'source_type', 'generation', 'status', 'connector_status', 'source_status',
            'last_observed_at', 'stopped_at', 'source_recovery', 'source_transactions',
            'postgresql_observation', 'delay_observation', 'buffer_observation', 'health_observation'}, 'CDC capture exposed private fields')
    require(capture.get('status') == 'running', 'CDC capture generation is not running')
    assert_safe(capture)
    allowed = {
        'postgresql_observation': {'status', 'sampled_at', 'expires_at', 'slot_active', 'wal_status',
            'retained_wal_bytes', 'unacknowledged_wal_bytes', 'safe_wal_size_bytes', 'wal_keep_unlimited', 'risk_state'},
        'delay_observation': {'status', 'sampled_at', 'expires_at', 'connected', 'delay_seconds', 'event_count', 'last_event_age_seconds'},
        'buffer_observation': {'status', 'sampled_at', 'expires_at', 'earliest_offset', 'latest_offset',
            'committed_offset', 'lag_offsets', 'recovery_state', 'initial_snapshot_completed'},
    }
    now = datetime.now(timezone.utc)
    for field, keys in allowed.items():
        value = capture.get(field)
        if value is None:
            return None
        require(isinstance(value, dict) and set(value) == keys, 'CDC observation fields invalid')
        sample = cdc_sample_time(value, now)
        if sample is None or value['status'] != 'available' or after is not None and sample <= after:
            return None
    pg, delay, buffer = (capture[field] for field in allowed)
    if buffer['recovery_state'] == 'not_started' and buffer['committed_offset'] is None:
        return None
    require(type(pg['slot_active']) is bool and type(pg['wal_keep_unlimited']) is bool
            and pg['wal_status'] in {'reserved', 'extended', 'unreserved', 'lost'}
            and pg['risk_state'] == pg['wal_status'], 'CDC source observation invalid')
    for field in ('retained_wal_bytes', 'unacknowledged_wal_bytes', 'safe_wal_size_bytes'):
        value = pg[field]
        require(value is None or isinstance(value, str) and re.fullmatch(r'0|[1-9][0-9]*', value)
                and int(value) <= 18446744073709551615, 'CDC WAL byte distance invalid')
    require(pg['retained_wal_bytes'] is not None and pg['unacknowledged_wal_bytes'] is not None,
            'CDC WAL byte distance missing')
    require(type(delay['connected']) is bool and (delay['delay_seconds'] is None or
            type(delay['delay_seconds']) in (int, float) and math.isfinite(delay['delay_seconds'])),
            'CDC capture delay invalid')
    for field in ('earliest_offset', 'latest_offset', 'committed_offset', 'lag_offsets'):
        require(isinstance(buffer[field], str) and re.fullmatch(r'0|[1-9][0-9]*', buffer[field])
                and int(buffer[field]) <= 9223372036854775807, 'CDC buffer position invalid')
    require(buffer['recovery_state'] == 'available'
            and int(buffer['earliest_offset']) <= int(buffer['committed_offset']) <= int(buffer['latest_offset'])
            and int(buffer['latest_offset']) - int(buffer['committed_offset']) == int(buffer['lag_offsets']),
            'CDC buffer positions inconsistent')
    if not pg['slot_active'] or not delay['connected']:
        return None
    return {'task_id': task_id, 'generation': capture['generation'], 'desired_state': task['desired_state'],
            'execution_id': canonical_uuid(task['last_execution_id']), 'source': dict(pg),
            'delay': dict(delay), 'buffer': dict(buffer)}


def cdc_observation(client, task_id, tenant, engine_id, generation=None, *, after=None, event_delay=False):
    sample = cdc_task_sample(client, task_id, engine_id, generation, after=after)
    if sample is None:
        return None
    binding = cdc_capture_binding(tenant, task_id, engine_id, sample['generation'])
    pg, delay = cdc_native_observation(binding)
    require(pg.get('slot_active') is True and pg.get('wal_status') == sample['source']['wal_status']
            and pg.get('wal_keep_unlimited') is sample['source']['wal_keep_unlimited'],
            'CDC native WAL state mismatch')
    for key in ('retained_wal_bytes', 'unacknowledged_wal_bytes', 'safe_wal_size_bytes'):
        require(pg.get(key) is None or isinstance(pg[key], str) and re.fullmatch(r'0|[1-9][0-9]*', pg[key]),
                'CDC native WAL distance invalid')
    require((pg['safe_wal_size_bytes'] is None) == (sample['source']['safe_wal_size_bytes'] is None),
            'CDC native WAL headroom mismatch')
    ms = delay.get('MilliSecondsBehindSource')
    require(delay.get('Connected') is True and type(ms) in (int, float) and math.isfinite(ms) and int(ms) == ms,
            'CDC native delay invalid')
    expected = None if ms == -1 else ms / 1000
    if sample['delay']['delay_seconds'] != expected or event_delay and expected is None:
        return None  # Only read again while the existing sampling window remains open.
    observed_at = datetime.now(timezone.utc)
    if any(cdc_sample_time(sample[field], observed_at) is None for field in ('source', 'delay', 'buffer')):
        return None
    require(all(name not in json.dumps(sample) for name in binding.values()), 'CDC task exposed private resource names')
    sample['native_source_identity_verified'] = True
    sample['native_wal_state_verified'] = True
    sample['exact_connector_delay_verified'] = True
    return sample


def verify_cdc_task_monitoring(client, task_id, tenant, engine_id, execution_id, launch, mutate, phase, observe_page):
    phase('cdc_monitor_initial')
    def initial_ready():
        value = cdc_observation(client, task_id, tenant, engine_id)
        return value if value is not None and value['buffer']['lag_offsets'] == '0' else None
    initial = until(initial_ready)
    require(initial['desired_state'] == 'running' and initial['execution_id'] == execution_id
            and initial['buffer']['lag_offsets'] == '0',
            'CDC initial task progress mismatch')
    browser = {'initial': observe_page('cdc_initial', initial)}
    generation = initial['generation']
    phase('cdc_pause')
    mutate(client, f'{OWNER}/task-definitions/{task_id}/pause')
    wait_status(client, execution_id, 'cancelled')
    paused_at = datetime.now(timezone.utc)
    paused = until(lambda: cdc_observation(client, task_id, tenant, engine_id, generation, after=paused_at))
    require(paused['desired_state'] == 'paused' and paused['execution_id'] == execution_id
            and paused['buffer']['lag_offsets'] == '0', 'CDC pause did not preserve the task position')
    phase('cdc_mutation')
    require(physical('mutate-cdc'), 'CDC mutation fixture failed')
    written_at = datetime.now(timezone.utc)
    phase('cdc_buffer_growth')
    def grown():
        value = cdc_observation(client, task_id, tenant, engine_id, generation, after=written_at, event_delay=True)
        if value is None or int(value['buffer']['lag_offsets']) < 3:
            return None
        require(value['desired_state'] == 'paused' and value['execution_id'] == execution_id
                and value['buffer']['committed_offset'] == paused['buffer']['committed_offset']
                and int(value['buffer']['latest_offset']) - int(paused['buffer']['latest_offset']) == 3
                and value['buffer']['lag_offsets'] == '3', 'CDC paused backlog did not match the event batch')
        require(physical('verify-cdc-initial'), 'CDC paused target changed')
        return value
    growth = until(grown)
    browser['growth'] = observe_page('cdc_growth', growth)
    phase('cdc_monitor_resume')
    resumed_id = launch(task_id, 'resume')
    require(resumed_id != execution_id, 'CDC resume reused execution identity')
    resumed_at = datetime.now(timezone.utc)
    def caught_up(after):
        value = cdc_observation(client, task_id, tenant, engine_id, generation, after=after, event_delay=True)
        if value is None or value['buffer']['lag_offsets'] != '0':
            return None
        require(value['desired_state'] == 'running' and value['execution_id'] == resumed_id
                and value['buffer']['committed_offset'] == growth['buffer']['latest_offset'],
                'CDC resume task progress mismatch')
        require(physical('verify-cdc-mutated'), 'CDC resumed target rowset mismatch')
        return value
    resumed = until(lambda: caught_up(resumed_at))
    sustained = until(lambda: caught_up(datetime.fromisoformat(resumed['buffer']['sampled_at'].replace('Z', '+00:00'))))
    browser['resumed'] = observe_page('cdc_resumed', sustained)
    return resumed_id, {'browser': browser, 'initial_execution_id': execution_id, 'resumed_execution_id': resumed_id,
                        'generation': generation, 'event_count': 3,
                        'samples': {'initial': initial, 'paused': paused, 'growth': growth,
                                    'resumed': resumed, 'sustained': sustained}}


SCAN_TABLES = frozenset({
    'continuous_scan_sibling', 'continuous_kafka_target', 'continuous_cdc_target', 'continuous_scheduled_target',
})
SCAN_SIBLING = 'continuous_scan_sibling'


def read_scan_catalog(engine_id, tenant, *, evidence=None):
    """Read only the owned physical scan facts, independently of tenant visibility."""
    postgres_id = os.environ.get('ADDP_ONLINE_SCAN_POSTGRES_ID', '')
    require(type(tenant) is int and tenant > 1 and type(engine_id) is int and engine_id > 0
            and os.environ.get('ONLINE_SUITE') == SUITE
            and os.environ.get('ADDP_ONLINE_TEST_TENANT_ID') == str(tenant)
            and os.environ.get('ADDP_ONLINE_CONTINUOUS_PG_ENGINE_ID') == str(engine_id)
            and re.fullmatch(r'[0-9a-f]{64}', postgres_id), 'scan state requires the exact Hosted fixture identities')
    if evidence is not None:
        evidence.update(source='hosted_postgres_readonly', state='read_started')
    postgres = import_module('scripts.test.execution-retention-readonly-online')
    names = ', '.join(f"'public.{name}'" for name in sorted(SCAN_TABLES))
    query = f"""BEGIN READ ONLY;
SET LOCAL statement_timeout='3s'; SET LOCAL lock_timeout='1s';
WITH RECURSIVE fixture_items AS (
  SELECT id, tenant_id, engine_id, node_id, item_type, full_name, fingerprint,
         row_count, size_bytes, data_updated_at, scanned_at, scanned_depth,
         (SELECT jsonb_agg(field->>'name')
          FROM jsonb_array_elements(CASE
            WHEN jsonb_typeof(attributes #> '{{type_info,table,fields}}') = 'array'
            THEN attributes #> '{{type_info,table,fields}}' ELSE '[]'::jsonb END) AS field) AS fields
  FROM meta.meta_item
  WHERE tenant_id = :'tenant'::bigint AND engine_id = :'engine'::bigint
    AND full_name IN ({names}) AND deleted_at IS NULL
  ORDER BY id LIMIT {len(SCAN_TABLES) + 1}
), ancestors AS (
  SELECT n.id, n.tenant_id, n.engine_id, n.parent_node_id, n.scan_status,
         n.scanned_at, n.scanned_depth, 1 AS level
  FROM meta.meta_node n JOIN fixture_items s ON n.id = s.node_id
    AND n.tenant_id = s.tenant_id AND n.engine_id = s.engine_id
  WHERE n.deleted_at IS NULL AND s.full_name = 'public.{SCAN_SIBLING}'
  UNION ALL
  SELECT n.id, n.tenant_id, n.engine_id, n.parent_node_id, n.scan_status,
         n.scanned_at, n.scanned_depth, a.level + 1
  FROM meta.meta_node n JOIN ancestors a ON n.id = a.parent_node_id
    AND n.tenant_id = a.tenant_id AND n.engine_id = a.engine_id
  WHERE n.deleted_at IS NULL AND a.level < 128
)
SELECT jsonb_build_object(
  'items', COALESCE((SELECT jsonb_agg(to_jsonb(i)) FROM fixture_items i), '[]'::jsonb),
  'ancestors', COALESCE((SELECT jsonb_agg(to_jsonb(a) - 'level' ORDER BY a.level) FROM ancestors a), '[]'::jsonb));
COMMIT;
"""
    try:
        raw = postgres.sql(query, expected_suite=SUITE, postgres_id=postgres_id,
                           variables={'tenant': tenant, 'engine': engine_id})
        require(0 < len(raw.encode()) <= 65536, 'bounded Hosted scan state read unavailable')
        snapshot = json.loads(raw)
    except (KeyError, OSError, ValueError, RuntimeError, subprocess.SubprocessError):
        raise SuiteError('bounded Hosted scan state read unavailable') from None
    require(isinstance(snapshot, dict) and isinstance(snapshot.get('items'), list)
            and isinstance(snapshot.get('ancestors'), list), 'Hosted scan state response is invalid')
    if evidence is not None:
        evidence.update(state='identity_check', matching_items=len(snapshot['items']))

    items = {}
    ids = set()
    for item in snapshot['items']:
        full_name = item.get('full_name') if isinstance(item, dict) else None
        name = full_name[7:] if isinstance(full_name, str) and full_name.startswith('public.') else None
        require(name in SCAN_TABLES and item.get('tenant_id') == tenant and item.get('engine_id') == engine_id
                and item.get('item_type') == 'table' and bool(item.get('fingerprint')), 'Meta target identity changed')
        item_id = API.require_positive_int(item, 'id')
        API.require_positive_int(item, 'node_id')
        require(name not in items and item_id not in ids, 'Meta target identity is duplicated')
        ids.add(item_id)
        items[name] = item
    require(SCAN_SIBLING in items, 'physical scan sibling is missing')
    boundary = scan_boundary(items[SCAN_SIBLING], snapshot['ancestors'], engine_id, tenant)
    if evidence is not None:
        evidence.update(state='identity_verified')
    return items, boundary


def require_transfer_fixture(tenant, task_id):
    require(type(tenant) is int and tenant > 1 and type(task_id) is int and task_id > 0
            and os.environ.get('ONLINE_SUITE') == SUITE
            and os.environ.get('ADDP_ONLINE_TEST_TENANT_ID') == str(tenant),
            'Transfer observation requires the exact Hosted task scope')


def runtime_cleanup_facts(tenant, task_id, execution_id):
    require_transfer_fixture(tenant, task_id)
    execution_id = canonical_uuid(execution_id)
    postgres_id = os.environ.get('ADDP_ONLINE_SCAN_POSTGRES_ID', '')
    require(re.fullmatch(r'[0-9a-f]{64}', postgres_id), 'runtime cleanup requires the exact Hosted PostgreSQL')
    postgres = import_module('scripts.test.execution-retention-readonly-online')
    statement = """BEGIN READ ONLY;
SET LOCAL statement_timeout='3s'; SET LOCAL lock_timeout='1s';
SELECT jsonb_build_object(
  'task_present', EXISTS(SELECT 1 FROM transfer.transfer_tasks
    WHERE tenant_id = :'tenant'::bigint AND id = :'task'::bigint AND deleted_at IS NULL),
  'sessions', count(*), 'open', count(*) FILTER (WHERE stopped_at IS NULL),
  'selected', count(*) FILTER (WHERE execution_id = :'execution'),
  'selected_open', count(*) FILTER (WHERE execution_id = :'execution' AND stopped_at IS NULL),
  'operations', (SELECT count(*) FROM transfer.cleanup_operations
    WHERE tenant_id = :'tenant'::bigint AND task_id = :'task'::bigint))
FROM transfer.runtime_sessions WHERE tenant_id = :'tenant'::bigint AND task_id = :'task'::bigint;
COMMIT;
"""
    try:
        facts = json.loads(postgres.sql(statement, expected_suite=SUITE, postgres_id=postgres_id,
                           variables={'tenant': tenant, 'task': task_id, 'execution': execution_id}))
    except (KeyError, OSError, ValueError, RuntimeError, subprocess.SubprocessError):
        raise SuiteError('Hosted runtime cleanup facts unavailable') from None
    require(isinstance(facts, dict) and type(facts.get('task_present')) is bool
            and all(type(facts.get(key)) is int and facts[key] >= 0
                    for key in ('sessions', 'open', 'selected', 'selected_open', 'operations')),
            'Hosted runtime cleanup facts are invalid')
    return facts


def kafka_dlq_exists(tenant, task_id):
    require_transfer_fixture(tenant, task_id)
    FAULTS.SUPPORT.deployment_secret()
    name = f'__addp_dlq.{tenant}.{task_id}'
    if os.environ.get('ADDP_ONLINE_CONTINUOUS_CASE') == 'infra-broker-dlq':
        topics = json.loads(infra_broker_command('topic', 'list', '--format', 'json', as_transfer=True))
        return any(topic['name'] == name for topic in topics)
    broker_id = os.environ.get('ADDP_ONLINE_DLQ_REDPANDA_ID', '')
    require(re.fullmatch(r'[0-9a-f]{64}', broker_id) and bool(os.environ.get('INFRA_KAFKA_TRANSFER_PASSWORD')),
            'Kafka DLQ observation requires the exact Hosted broker and Transfer identity')
    inspected = subprocess.run(['docker', 'inspect', 'addp-redpanda'], check=True,
                               capture_output=True, text=True, timeout=10)
    broker, = json.loads(inspected.stdout)
    labels = broker['Config']['Labels']
    require(broker['Id'] == broker_id and broker['State']['Running']
            and labels.get('com.docker.compose.project') == 'addp-infra'
            and labels.get('com.docker.compose.service') == 'redpanda'
            and labels.get('com.docker.compose.project.working_dir') == str(ROOT),
            'refusing Kafka outside this exclusive deployment')
    result = subprocess.run(['docker', 'exec', '-e', 'INFRA_KAFKA_TRANSFER_PASSWORD', broker_id, 'sh', '-c',
        'exec rpk topic list --format json -X brokers=redpanda:29092 -X user=transfer '
        '-X "pass=$INFRA_KAFKA_TRANSFER_PASSWORD" -X sasl.mechanism=SCRAM-SHA-256'],
        capture_output=True, text=True, check=True, timeout=20)
    require(len(result.stdout) <= 65536, 'Hosted DLQ observation exceeds its bound')
    topics = json.loads(result.stdout)
    require(type(topics) is list and len(topics) < 1000
            and all(type(item) is dict and isinstance(item.get('name'), str) for item in topics),
            'Hosted DLQ listing is invalid')
    return name in {item['name'] for item in topics}


def verify_kafka_hard_delete(client, tenant, task_id, old_execution):
    path = f'{OWNER}/task-definitions/{task_id}'
    step, delete_status = 'pre_delete_facts', None
    try:
        def stopped_except_old():
            facts = runtime_cleanup_facts(tenant, task_id, old_execution)
            require(facts['task_present'] and facts['operations'] == 0, 'hard-exit task is missing or already has cleanup operations')
            require(facts['selected'] == facts['selected_open'] == 1, 'original Kafka invocation must lack an exit confirmation')
            return facts if facts['sessions'] >= 2 and facts['open'] == 1 else None

        before = until(stopped_except_old)
        # Only this DELETE must cover the Owner's existing 45-second stop window.
        deletion_client = API.GatewayClient(client.base_url, client.token, 60)
        step = 'delete_request'
        rejection = deletion_client.request('DELETE', path, (502, 503))
        delete_status = rejection.status
        step = 'delete_response'
        assert_safe(rejection.payload)
        step = 'definition_read'
        current = client.request('GET', path, (200,)).payload
        step = 'definition_verify'
        require(current.get('id') == task_id and current.get('desired_state') == 'stopped',
                'hard-exit deletion did not preserve the stopped task')
        API.assert_tenant(current, tenant, 'hard-exit Kafka task')
        step = 'post_delete_facts'
        after = runtime_cleanup_facts(tenant, task_id, old_execution)
        step = 'post_delete_verify'
        require(after == before, 'hard-exit deletion changed sessions or registered an external operation')
        return {'task_id': task_id, 'execution_id': old_execution, 'delete_status': rejection.status,
                'original_invocation_unconfirmed': True, 'task_retained': True, 'no_delete_dispatch': True}
    except Exception as error:
        raise KafkaHardDeleteFailure(step, error, delete_status) from error


def scan_timestamp(item):
    try:
        stamp = datetime.fromisoformat(item['scanned_at'].replace('Z', '+00:00'))
        if stamp.tzinfo is not None:
            return stamp
    except (KeyError, ValueError, TypeError, AttributeError):
        pass
    raise SuiteError('scan timestamp is invalid')


def scan_boundary(sibling, ancestors, engine_id, tenant):
    def scan_state(item, fields):
        scan_timestamp(item)
        require(item.get('scanned_depth') in ('basic', 'deep'), 'scan boundary requires a completed baseline scan depth')
        return {key: item.get(key) for key in fields.split()}

    require(2 <= len(ancestors) <= 128, 'scan baseline must include schema and root')
    parent_id = sibling['node_id']
    seen = set()
    nodes = []
    for node in ancestors:
        require(isinstance(node, dict) and type(parent_id) is int and parent_id > 0
                and parent_id not in seen and node.get('id') == parent_id
                and node.get('tenant_id') == tenant and node.get('engine_id') == engine_id,
                'scan boundary ancestor identity changed')
        require(node.get('scan_status') in ('pending', 'running', 'completed', 'failed'),
                'Hosted scan ancestor has an invalid scan status')
        nodes.append(scan_state(node, 'id tenant_id engine_id parent_node_id scan_status scanned_at scanned_depth'))
        seen.add(parent_id)
        parent_id = node.get('parent_node_id')
    require(parent_id is None, 'Hosted scan ancestor chain is incomplete')
    return {'sibling': scan_state(sibling, 'id tenant_id engine_id node_id item_type full_name fingerprint row_count size_bytes data_updated_at scanned_at scanned_depth'),
            'ancestors': nodes}


def read_unchanged_scan_catalog(engine_id, tenant, boundary):
    items, observed = read_scan_catalog(engine_id, tenant)
    require(observed == boundary, 'automatic target scan changed sibling facts or ancestor scan state')
    return items


def wait_target_scan(engine_id, tenant, name, expected_fields, boundary):
    sibling = boundary['sibling']
    after = max(scan_timestamp(item) for item in [sibling, *boundary['ancestors']])
    def scanned():
        # The target and outside facts come from the same PostgreSQL snapshot.
        item = read_unchanged_scan_catalog(engine_id, tenant, boundary).get(name)
        if item is None:
            return None
        require(item['node_id'] == sibling['node_id'] and item['id'] != sibling['id'], 'Meta target parent or identity changed')
        fields = item.get('fields')
        if (item.get('scanned_depth') != 'deep' or not item.get('scanned_at') or not isinstance(fields, list)
                or len(fields) != len(expected_fields) or not all(isinstance(field, str) for field in fields)
                or set(fields) != expected_fields or scan_timestamp(item) <= after):
            return None
        return {'target_locator': f'addp://engine/{engine_id}/path/public/{name}?type=table',
                'item_id': item['id'], 'scanned_at': item['scanned_at'], 'fields': sorted(fields)}
    return until(scanned)


def assert_schema_scan_origin(initiator, approver, scan_id, approver_id):
    result = approver.request('GET', f'/api/v1/meta/executions/{scan_id}', (200,)).payload
    require(result.get('execution_id') == scan_id and not result.get('parent_execution_id'),
            'approval scan invented a parent execution')
    require(result.get('triggered_by') == int(approver_id), 'approval scan changed its approving User')
    require(result.get('status') not in {'failed', 'cancelled', 'timeout'}, 'approval target scan failed')
    assert_safe(result)
    initiator.request('GET', f'/api/v1/meta/executions/{scan_id}', (404,))
    return result


def apply_cdc_schema_approval(client, task_id, blocked_execution, mutate, *, initiator,
                              initial_scan_id, initial_reader, initial_principal, initiator_id, approver_id):
    require(int(initiator_id) > 0 and int(approver_id) > 0 and int(initiator_id) != int(approver_id),
            'schema approval requires two distinct User Principals')
    initial = initial_reader.request('GET', f'/api/v1/meta/executions/{initial_scan_id}', (200,)).payload
    require(initial.get('triggered_by') == int(initial_principal), 'initial scan changed its preparing User')
    for reader in (initiator, client):
        reader.request('GET', f'/api/v1/meta/executions/{initial_scan_id}', (404,))
    historical = detail(initiator, blocked_execution)
    require(historical.get('trigger_by') == int(initiator_id), 'blocked CDC changed its initiating User')
    path = f'{OWNER}/task-definitions/{task_id}/schema-change'
    change = client.request('GET', path, (200,)).payload
    approval = {'fields': [{'source': 'scan_extra', 'target': 'scan_extra', 'target_type': 'string', 'nullable': True}]}
    require(change.get('task_id') == task_id and change.get('execution_id') == blocked_execution
            and change.get('status') == 'pending' and change.get('approvable') is True
            and change.get('suggested_fields') == approval['fields'], 'CDC additive approval facts changed')
    applied = mutate(client, path + '/approve', approval)
    require(applied.get('id') == change.get('id') and applied.get('status') == 'applied'
            and applied.get('metadata_scan_status') == 'success' and applied.get('metadata_scan_attempt') == 1
            and applied.get('to_revision') == change.get('from_revision', 0) + 1, 'CDC approval scan did not submit exactly once')
    scan_id = canonical_uuid(applied.get('metadata_scan_execution_id'))
    def scanned():
        result = assert_schema_scan_origin(initiator, client, scan_id, approver_id)
        return result.get('status') == 'success'
    until(scanned)
    require(detail(initiator, blocked_execution).get('trigger_by') == historical['trigger_by'],
            'approval rewrote the historical CDC User')
    return path, approval, scan_id


def detail(client, execution_id):
    item = client.request('GET', f'{OWNER}/executions/{execution_id}', (200,)).payload
    assert_projection(item, execution_id)
    return item


def wait_status(client, execution_id, expected):
    def check():
        item = detail(client, execution_id)
        if item.get('status') == expected:
            return item
        require(item.get('status') not in TERMINAL, 'execution reached an unexpected terminal status')
    return until(check)


def history(client, task_id):
    page = client.request('GET', f'{OWNER}/task-definitions/{task_id}/executions?page_size=100', (200,)).payload
    require(isinstance(page.get('data'), list) and page.get('total') == len(page['data']) <= 100,
            'fixture history is incomplete')
    for item in page['data']:
        assert_projection(item, canonical_uuid(item.get('execution_id')))
    return page['data']


def invisible(client, execution_id, owner_status, monitor_status, *, cursor=0):
    for suffix in ('', '/progress', f'/events?after={cursor}&limit=2'):
        response = client.request('GET', f'{OWNER}/executions/{execution_id}{suffix}', (owner_status,))
        assert_safe(response.payload)
        require('execution_id' not in response.payload and 'items' not in response.payload, 'Owner denial leaked execution facts')
    for suffix in ('', f'/events?after={cursor}&limit=2', '/tree'):
        response = client.request('GET', f'{MONITOR}/{execution_id}{suffix}', (monitor_status,))
        assert_safe(response.payload)
        require('execution_id' not in response.payload and 'items' not in response.payload, 'Monitor denial leaked execution facts')


def hidden_monitor_total(client):
    page = client.request('GET', '/api/v1/monitor/executions?module=transfer&task_type=sync&page=1&page_size=1', (200,)).payload
    require(isinstance(page, dict) and set(page) == {'executions', 'total', 'page', 'page_size'}
            and page['executions'] == [] and type(page['total']) is int and page['total'] == 0
            and type(page['page']) is int and page['page'] == 1
            and type(page['page_size']) is int and page['page_size'] == 1,
            'Monitor list or total exposed inaccessible executions')
    assert_safe(page)
    return page['total']


def identity(client, tenant, permissions):
    summary = API.validate_user_identity(client, tenant, permissions)
    context = client.request('GET', AUTH, (200,)).payload
    binding = (context.get('principal', {}).get('id'), context.get('context', {}).get('tenant_membership_id'))
    require(all(isinstance(part, str) and part.isdecimal() and int(part) > 0 for part in binding), 'User binding is incomplete')
    summary['principal_id'], summary['membership_id'] = binding
    return summary, binding


def revoke(reader, admin, login, tenant, execution_id, mutate):
    _, binding = identity(reader, tenant, {'monitor.execution.read', 'transfer.task.read'})
    owner_pages, monitor_pages = {}, {}
    owner_facts = events(reader, f'{OWNER}/executions', execution_id, evidence=owner_pages)
    monitor_facts = events(reader, MONITOR, execution_id, evidence=monitor_pages)
    require(owner_facts == monitor_facts and owner_pages == monitor_pages
            and monitor_pages['page_count'] >= 2 and monitor_pages['event_count'] > 2,
            'revocation must follow real multi-page Owner and Monitor event reads')
    cursor = monitor_pages['first_cursor']
    target_id = os.environ['ADDP_ONLINE_PARENT_ASSIGNMENT_ID']
    username = os.environ['ADDP_ONLINE_PARENT_USER_USERNAME']
    require(re.fullmatch(r'[1-9][0-9]*', target_id) and username == 'external-online-transfer-reader', 'dedicated Owner reader required')
    controller = admin.request('GET', AUTH, (200,)).payload
    require(controller.get('principal', {}).get('type') == 'user' and
            controller.get('context', {}).get('tenant_id') == str(tenant), 'IAM controller Tenant changed')
    assignments = controller.get('authorization', {}).get('role_assignments', [])
    roles = {item['role_key'] for item in assignments}
    permissions = {p for item in assignments for p in item['permissions']}
    require('tenant.administrator' in roles and not (roles & (API.FORBIDDEN_ADMIN_ROLES - {'tenant.administrator'}))
            and {'iam.tenant_role_assignment.read', 'iam.tenant_role_assignment.revoke'} <= permissions,
            'dedicated Tenant IAM controller required')
    require(controller.get('principal', {}).get('id') != binding[0], 'controller cannot be the reader')
    path = f'{IAM}/{target_id}'

    def assignment(item, status):
        require(item.get('id') == target_id and item.get('principal_type') == 'user' and
                (item.get('principal_id'), item.get('membership_id')) == binding and
                item.get('username') == username and item.get('role_key') == 'online.external_online_transfer_reader' and
                item.get('scope_type') == 'tenant' and item.get('status') == status, 'Owner assignment binding changed')
    assignment(admin.request('GET', path, (200,)).payload, 'active')
    assignment(mutate(admin, path + '/revoke', {'reason': 'Disposable continuous execution Owner read revocation'}, (200,)), 'revoked')
    invisible(reader, execution_id, 401, 401, cursor=cursor)
    issued = mutate(login, '/api/v1/system/login', {'username': username,
                     'password': os.environ['ADDP_ONLINE_PARENT_USER_PASSWORD']}, (200,))
    token = (issued.get('session') or {}).get('access_token')
    require(issued.get('next_action') == 'session_issued' and isinstance(token, str) and token != reader.token,
            'formal re-login must issue a fresh reader token')
    fresh = API.GatewayClient(reader.base_url, token, reader.timeout)
    _, fresh_binding = identity(fresh, tenant, {'monitor.execution.read'})
    require(fresh_binding == binding, 're-login changed the reader identity')
    fresh_context = fresh.request('GET', AUTH, (200,)).payload
    require(not any('transfer.task.read' in item['permissions'] for item in fresh_context['authorization']['role_assignments']),
            'fresh reader retained revoked Owner permission')
    invisible(fresh, execution_id, 403, 404, cursor=cursor)
    total = hidden_monitor_total(fresh)
    return {'execution_id': execution_id, 'tenant_id': str(tenant), 'principal_id': binding[0],
            'owner_pages': owner_pages, 'monitor_pages': monitor_pages,
            'saved_cursor_denied_with_old_token': True, 'saved_cursor_denied_with_fresh_token': True,
            'fresh_monitor_only_total': total}


def wait_browser_marker(control, name, marker, process):
    deadline = time.monotonic() + 100
    path = control / (name + '.json')
    while not path.exists():
        require(process.poll() is None and time.monotonic() < deadline,
                'browser did not reach its controlled observation: ' + name)
        time.sleep(.2)
    require(json.loads(path.read_text()) == marker, 'browser control identity changed')


def write_browser_marker(control, name, marker):
    temporary = control / (name + '.tmp')
    temporary.write_text(json.dumps(marker))
    temporary.replace(control / (name + '.json'))


def observe_browser_owner_outage(control, marker, process, faults):
    def observation():
        write_browser_marker(control, 'owner_stopped', marker)
        wait_browser_marker(control, 'owner_failure_observed', marker, process)
    proof = faults.stop_owner_during(observation)
    require(isinstance(proof, dict) and set(proof) == {'owner_pid', 'stopped_verified', 'resumed_verified'}
            and type(proof['owner_pid']) is int and proof['owner_pid'] > 1
            and proof['stopped_verified'] is True and proof['resumed_verified'] is True,
            'Owner fault did not prove stopped and restored process identity')
    return proof


def run_browser(phase, execution_ids, subject, run_id, secret, action=None, *, faults=None, finish=None, cdc=None, metric_history=None, alert_observation=None):
    cdc_phase = phase in {'cdc_initial', 'cdc_growth', 'cdc_resumed'}
    require(cdc_phase == (cdc is not None), 'CDC browser task binding changed')
    if cdc_phase:
        require(isinstance(cdc, dict) and set(cdc) == {'task_id', 'engine_id', 'generation', 'desired_state', 'committed_offset', 'latest_offset', 'lag_offsets'}
                and all(type(cdc[key]) is int and cdc[key] > 0 for key in ('task_id', 'engine_id', 'generation'))
                and cdc['desired_state'] == ('paused' if phase == 'cdc_growth' else 'running')
                and all(isinstance(cdc[key], str) and re.fullmatch(r'0|[1-9][0-9]*', cdc[key]) for key in ('committed_offset', 'latest_offset', 'lag_offsets'))
                and int(cdc['latest_offset']) - int(cdc['committed_offset']) == int(cdc['lag_offsets'])
                and cdc['lag_offsets'] == ('3' if phase == 'cdc_growth' else '0'), 'CDC browser observation invalid')
    alert_phase = phase in CDC_ALERT_BROWSER_PHASES
    require(alert_phase == (alert_observation is not None), 'alert browser binding changed')
    if alert_phase:
        a = alert_observation
        codes, alert_state = CDC_ALERT_BROWSER_PHASES[phase]
        require(type(a) is dict and set(a)=={'task_id','generation','destination_id','incidents','delivery_ids','last_observed_at'}
                and all(type(a[k]) is int and a[k]>0 for k in ('task_id','generation','destination_id'))
                and type(a['incidents']) is dict and set(a['incidents'])==codes
                and all(type(v) is int and v>0 for v in a['incidents'].values()) and len(set(a['incidents'].values()))==len(codes)
                and type(a['delivery_ids']) is list and len(a['delivery_ids'])==len(codes)*(2 if alert_state=='resolved' else 1)
                and len(set(a['delivery_ids']))==len(a['delivery_ids'])
                and all(isinstance(v,str) and canonical_uuid(v)==v for v in a['delivery_ids'])
                and type(a['last_observed_at']) is dict
                and set(a['last_observed_at'])==(codes if alert_state=='unknown' else set()),
                'alert browser observation invalid')
        for value in a['last_observed_at'].values():
            require(isinstance(value,str) and datetime.fromisoformat(value.replace('Z','+00:00')).tzinfo is not None,
                    'alert browser observation time invalid')
        assert_safe(a)
    require((phase == 'cdc_history') == (metric_history is not None), 'history browser binding changed')
    if metric_history is not None:
        require(type(metric_history) is dict and set(metric_history) == {'task_id', 'generation', 'gap_timestamp'}
                and all(type(metric_history[k]) is int and metric_history[k] > 0 for k in ('task_id', 'generation'))
                and isinstance(metric_history['gap_timestamp'], str)
                and datetime.fromisoformat(metric_history['gap_timestamp'].replace('Z', '+00:00')).tzinfo is not None,
                'history browser observation invalid')
    require(phase in {'live', 'recovery', 'revocation', 'owner_unavailable', 'cdc_initial', 'cdc_growth', 'cdc_resumed', 'cdc_history'} | set(CDC_ALERT_BROWSER_PHASES), 'unknown browser phase')
    require((action is not None) == (phase in {'live', 'revocation'}), 'browser action binding changed')
    require((faults is not None) == (phase == 'owner_unavailable'), 'browser Owner fault binding changed')
    require((finish is not None) == (phase == 'live'), 'browser terminal action binding changed')
    execution_ids = [canonical_uuid(value) for value in execution_ids]
    require(len(execution_ids) == {'recovery': 3, 'owner_unavailable': 2}.get(phase, 1)
            and len(set(execution_ids)) == len(execution_ids), 'browser execution scope changed')
    required_checks = {
        'live': ['timeline', 'automatic_committed_progress', 'cursor_and_refresh_match',
                 'same_page_terminal_convergence', 'no_samples'],
        'recovery': ['old_failure', 'recovery_source', 'record_failure_code', 'no_samples'],
        'revocation': ['previously_readable', 'old_content_cleared', 'fresh_monitor_only_denied', 'no_samples'],
        'owner_unavailable': OWNER_OUTAGE_CHECKS,
        **{key: {'open': ['alert_task_generation','opened_rows_match_api','ui_acknowledge_confirmed','opened_delivery_rows_match_api','no_samples'],
                 'unknown': ['alert_task_generation','unknown_rows_match_api','last_observed_preserved','no_recovery_delivery','no_samples'],
                 'resolved': ['alert_task_generation','resolved_rows_match_api','original_incident_ids','resolved_delivery_rows_match_api','no_samples']}[state]
           for key, (_, state) in CDC_ALERT_BROWSER_PHASES.items()},
        'cdc_history': ['task_identity', 'history_api_matches_chart', 'history_backlog_growth_then_zero',
                        'history_fault_gap_not_connected', 'history_tooltips', 'no_samples'],
        **{name: ['task_identity', 'task_source_slot_wal', 'task_capture_delay', 'task_buffer_positions', 'execution_binding', 'no_samples'] for name in ('cdc_initial', 'cdc_growth', 'cdc_resumed')},
    }[phase]
    evidence = Path(os.environ['ADDP_ONLINE_ARTIFACT_DIR']) / f'continuous-browser-{phase}.json'
    evidence.unlink(missing_ok=True)
    with tempfile.TemporaryDirectory(prefix='continuous-browser-', dir=secret) as temporary:
        control = Path(temporary)
        prefix = 'PARENT' if phase == 'revocation' else 'TEST'
        environment = dict(online_browser.browser_env(os.environ, "ADDP_ONLINE_HOSTED", "ADDP_ONLINE_TEST"), ADDP_CONTINUOUS_BROWSER_PHASE=phase,
                           ADDP_CONTINUOUS_BROWSER_EXECUTIONS=json.dumps(execution_ids),
                           ADDP_CONTINUOUS_BROWSER_PRINCIPAL=str(subject['principal_id']),
                           ADDP_CONTINUOUS_BROWSER_CONTROL=str(control),
                           ADDP_CONTINUOUS_BROWSER_USERNAME=os.environ[f'ADDP_ONLINE_{prefix}_USER_USERNAME'],
                           ADDP_CONTINUOUS_BROWSER_PASSWORD=os.environ[f'ADDP_ONLINE_{prefix}_USER_PASSWORD'])
        if cdc_phase:
            environment['ADDP_CONTINUOUS_BROWSER_CDC'] = json.dumps(cdc)
        if metric_history is not None:
            environment['ADDP_CONTINUOUS_BROWSER_HISTORY'] = json.dumps(metric_history)
        if alert_phase:
            environment['ADDP_CONTINUOUS_BROWSER_ALERTS'] = json.dumps(alert_observation)
        marker = {'run_id': run_id, 'phase': phase, 'execution_id': execution_ids[0]}
        # Raw Playwright output may contain login fill arguments; keep it private.
        with (control / 'output.log').open('w') as output:
            process = subprocess.Popen(['npm', 'exec', '--', 'playwright', 'test',
                         '--config=playwright.online.config.js', '--output=' + str(control / 'playwright'),
                         'e2e/online/continuous-execution-events.spec.js'],
                         cwd=ROOT / 'console/frontend', env=environment, stdout=output,
                         stderr=subprocess.STDOUT, start_new_session=True)
            try:
                if action is not None or faults is not None:
                    wait_browser_marker(control, 'ready', marker, process)
                    if faults is not None:
                        fault_proof = observe_browser_owner_outage(control, marker, process, faults)
                    else:
                        action()
                    write_browser_marker(control, 'release', marker)
                if finish is not None:
                    wait_browser_marker(control, 'live_progress_observed', marker, process)
                    finish()
                require(process.wait(timeout=180) == 0, 'continuous browser acceptance failed: ' + phase)
            finally:
                if process.poll() is None:
                    os.killpg(process.pid, signal.SIGTERM)
                    try:
                        process.wait(timeout=5)
                    except subprocess.TimeoutExpired:
                        os.killpg(process.pid, signal.SIGKILL)
                        process.wait(timeout=5)
        require(evidence.is_file(), 'browser report missing')
        result = json.loads(evidence.read_text())
        expected = {'schema_version': 'addp.continuous-execution-browser/v1', 'phase': phase,
                    'run_id': run_id, 'tenant_id': str(subject['tenant_id']),
                    'principal_id': str(subject['principal_id']), 'execution_ids': execution_ids,
                    'checks': required_checks, 'result': 'passed'}
        if alert_phase:
            expected['alert_binding'] = alert_observation
        require(result == expected, 'browser evidence contract changed')
        if faults is not None:
            result = {**result, 'owner_process': fault_proof}
            evidence.write_text(json.dumps(result, sort_keys=True) + '\n')
        return result


def assert_scheduled_scan_origin(client, peer, execution, scan_id, principal):
    require(execution.get('trigger_type') == 'scheduled' and execution.get('trigger_by') == int(principal)
            and execution.get('status') == 'success', 'scheduled execution did not preserve its authorized User')
    scan = client.request('GET', f'/api/v1/meta/executions/{scan_id}', (200,)).payload
    require(scan.get('triggered_by') == int(principal)
            and scan.get('parent_execution_id') == execution['execution_id']
            and scan.get('status') not in {'failed', 'cancelled', 'timeout'},
            'scheduled scan did not inherit the exact producing execution and User')
    assert_safe(scan)
    parent = peer.request('GET', f'{OWNER}/executions/{execution["execution_id"]}', (200,)).payload
    assert_projection(parent, execution['execution_id'])
    hidden = peer.request('GET', f'/api/v1/meta/executions/{scan_id}', (404,)).payload
    require(isinstance(hidden, dict) and 'execution_id' not in hidden, 'scheduled scan leaked to another User')
    return scan.get('status') == 'success'


def scheduled_task_body(name, pg):
    config = task_config('cdc', pg, 1)
    config['runtime'] = {'boundary': 'bounded'}
    config['load'] = {'mode': 'snapshot'}
    config['source']['locator'] = f'addp://engine/{pg}/path/public/continuous_scan_sibling?type=table'
    config['target']['name'] = 'continuous_scheduled_target'
    config['target']['policy'] = {'apply_mode': 'replace'}
    return {'name': name, 'task_type': 'sync', 'enabled': True, 'schedule': '*/15 * * * * *',
            'auto_scan_metadata': True, 'batch_size': 100, 'config': config}


def quiesce_task_for_cleanup(client, task_id, kind, name, current, mutate, outcome):
    require(kind in CDC_TASK_KINDS | {'scheduled', 'kafka', 'kafka-graceful'}, 'unknown cleanup task kind')
    if kind == 'scheduled':
        if current.get('enabled') is True:
            mutate(client, f'{OWNER}/task-definitions/{task_id}/pause')
    elif current.get('desired_state') != 'stopped':
        path = f'{OWNER}/task-definitions/{task_id}/stop'
        if kind in CDC_TASK_KINDS:
            # The formal stop can spend 45 seconds waiting for Worker exit before capture cleanup.
            stop = outcome['cdc_stop'] = {'request_timeout_seconds': CDC_STOP_REQUEST_TIMEOUT}
            started = time.monotonic()
            try:
                actor = API.GatewayClient(client.base_url, client.token, stop['request_timeout_seconds'])
                mutate(actor, path, {'confirmed': True, 'confirmation_text': name})
                stop['http_status'] = 200
            finally:
                stop['elapsed_ms'] = round((time.monotonic() - started) * 1000)
        else:
            mutate(client, path, None)


def failure_diagnostic(phase, error):
    if isinstance(error, KafkaHardDeleteFailure):
        return {'phase': 'kafka_hard_delete', 'reason': 'kafka_hard_delete_' + error.diagnostic['reason']}
    if phase == 'cleanup':
        cause = error.__cause__
        if isinstance(cause, TimeoutError) or isinstance(cause, urllib.error.URLError) and isinstance(cause.reason, TimeoutError):
            return {'phase': phase, 'reason': 'transport_timeout'}
    # Only fixed classifications enter the public receipt, never exception text,
    # response bodies, subprocess output, source values or credentials.
    reasons = {'CDC task generation mismatch': 'cdc_generation_mismatch',
               'CDC task source identity mismatch': 'cdc_source_identity_mismatch',
               'CDC native source identity mismatch': 'cdc_native_source_identity_mismatch',
               'CDC observation Connect identity mismatch': 'cdc_connect_identity_mismatch',
               'CDC native delay identity mismatch': 'cdc_delay_identity_mismatch',
               'CDC native WAL state mismatch': 'cdc_wal_state_mismatch',
               'CDC platform checkpoint shape differs': 'cdc_platform_checkpoint_shape_mismatch',
               'Kafka target apply ledger scope differs': 'kafka_target_ledger_scope_mismatch',
               'Kafka target apply ledger unavailable': 'kafka_target_ledger_unavailable',
               'original physical replication session is missing': 'cdc_grant_no_original_replication_session',
               'source Grant expired before the physical baseline was ready': 'cdc_grant_expired_during_setup',
               'unexpected messages in the owned CDC transaction': 'cdc_broker_unexpected_record_count',
               'CDC receiver restart did not report a skipped initial snapshot for the original connector': 'cdc_broker_restart_notification_mismatch',
               'explicit reauthorization did not resume the original slot with a new session': 'cdc_grant_resume_physical_session_missing',
               'resumed source slot and publication identity differs': 'cdc_grant_resumed_source_identity_mismatch',
               'no successful System source renewal completed in the final Grant window': 'cdc_grant_no_final_system_renewal',
               'successful System renewal did not audit its signed window': 'cdc_source_renewal_audit_missing',
               'source did not keep its original session during the valid lease': 'cdc_source_stopped_before_cutoff',
               'Connect was restarted during the System outage': 'cdc_source_connect_restarted_during_outage',
               'last successful System renewal is outside the live session window': 'cdc_source_renewal_outside_fault_window',
               'signed lease exceeds the 60-second limit or the source Grant is about to expire': 'cdc_source_outage_deadline_invalid',
               'System is unavailable before fault injection': 'cdc_system_unavailable_before_injection',
               'System remained reachable after fault injection': 'cdc_system_reachable_after_injection',
               'the fault affected more than System or a renewal succeeded during the outage': 'cdc_source_outage_observation_mismatch',
               'source did not close on the explicit renewal refusal before its live lease expired': 'cdc_source_explicit_denial_not_closed',
               'post-disconnect transaction appeared before explicit recovery': 'cdc_source_post_disconnect_transaction_leaked',
               'resumable Connect source offset was not persisted before Grant revocation': 'cdc_source_offset_missing_before_revocation',
               'persisted CDC Connect source offset disappeared or regressed before resume': 'cdc_source_offset_lost_before_resume',
               'persisted CDC Connect source offset disappeared or regressed after resume': 'cdc_source_offset_lost_after_resume',
               'exact source Grant revocation receipt missing': 'cdc_source_revocation_receipt_missing',
               'revocation fixture would overlap the existing lease or Grant expiry': 'cdc_source_revocation_overlaps_cutoff',
               'PostgreSQL disconnected before the scheduled cutoff window': 'cdc_source_disconnected_before_cutoff',
               'PostgreSQL disconnect missed the signed source cutoff': 'cdc_grant_disconnect_outside_deadline',
               'unauthorized recovery changed the replication session, position or target': 'cdc_grant_restart_advanced',
               'reauthorization replaced the capture generation': 'cdc_grant_capture_replaced',
               'original CDC generation binding differs': 'cdc_original_generation_mismatch',
               'original target/Transfer position was not caught up with the broker': 'cdc_original_position_not_caught_up',
               'native CDC group identity differs': 'cdc_broker_group_identity_mismatch',
               'native CDC group output shape differs': 'cdc_broker_group_output_mismatch',
               'unexpected CDC group partition assignment': 'cdc_broker_group_assignment_mismatch',
               'native CDC group position or identity differs': 'cdc_broker_group_position_mismatch',
               'native broker did not deliver the exact CDC transaction': 'cdc_broker_transaction_mismatch',
               'CDC hard-exit runtime boundary differs before Stop': 'cdc_hard_exit_pre_stop_mismatch',
               'CDC Stop did not report the exact runtime wait deadline': 'cdc_runtime_stop_deadline_mismatch',
               'CDC Stop did not retain the stopped task': 'cdc_stopped_definition_mismatch',
               'CDC hard-exit runtime boundary differs after Stop': 'cdc_hard_exit_post_stop_mismatch',
               'CDC Stop changed owned capture resources or target rows': 'cdc_retained_resources_mismatch',
               'CDC Stop retained extra source slots or publications': 'cdc_source_capture_inventory_mismatch',
               'CDC stop receipts unavailable': 'cdc_stop_receipts_unavailable',
               'CDC Stop cases do not own distinct physical resources': 'cdc_stop_resource_identities_overlap',
               'CDC Stop cases do not have exactly one active Worker each': 'cdc_stop_initial_workers_mismatch',
               'CDC Stop physical resources were not present before Stop': 'cdc_stop_initial_resources_missing',
               'CDC Stop did not reach the formal terminal state': 'cdc_stop_terminal_state_mismatch',
               'CDC Stop did not record every cleanup operation after the Worker exit': 'cdc_stop_receipt_order_mismatch',
               'CDC Stop removed the wrong physical resources': 'cdc_stop_resource_scope_mismatch',
               'CDC Stop peer marker was not committed': 'cdc_stop_peer_marker_commit_failed',
               'CDC Stop did not preserve the peer execution and both target rowsets': 'cdc_stop_peer_state_mismatch',
               'DLQ control index or checkpoint unavailable': 'dlq_index_or_checkpoint_unavailable',
               'DLQ source record position differs': 'dlq_source_position_mismatch',
               'DLQ control row does not bind the exact execution or its record error': 'dlq_control_binding_mismatch',
               'DLQ physical payload reference or record identity differs': 'dlq_broker_reference_mismatch',
               'DLQ payload envelope does not bind the expected source and execution': 'dlq_envelope_binding_mismatch',
               'DLQ source timestamp or error identity differs': 'dlq_source_timestamp_or_error_mismatch',
               'DLQ payload changed source key, value or header bytes': 'dlq_payload_bytes_mismatch',
               'DLQ invalid source input was not published': 'dlq_invalid_publish_failed',
               'DLQ source record does not match the fixed invalid fixture': 'dlq_invalid_fixture_mismatch',
               'DLQ needs exactly one control row for the invalid input': 'dlq_control_count_mismatch',
               'DLQ control index names an unexpected physical topic or partition': 'dlq_topic_scope_mismatch',
               'DLQ following source input was not published': 'dlq_following_publish_failed',
               'DLQ following record did not match the source fixture': 'dlq_following_fixture_mismatch',
               'DLQ forward progress changed the control or apply identity': 'dlq_forward_progress_identity_mismatch',
               'Gateway DLQ list and detail do not match the safe control view': 'dlq_gateway_projection_mismatch',
               'Gateway DLQ list exposed another task identity': 'dlq_other_task_exposed',
               'Gateway DLQ rejection exposed a control row': 'dlq_scope_rejection_exposed_row',
               'ordinary Stop changed the retained DLQ or its target rows': 'dlq_stop_retention_mismatch',
               'deleted task left DLQ index or changed target rows': 'dlq_delete_cleanup_mismatch',
               'CDC paused backlog did not match the event batch': 'cdc_paused_backlog_mismatch',
               'CDC paused target changed': 'cdc_paused_target_changed',
               'CDC resume task progress mismatch': 'cdc_resume_progress_mismatch',
               'CDC stopped generation retained current observations': 'cdc_stopped_samples_retained',
               'Owner exposed arbitrary metadata': 'owner_metadata_contract_mismatch',
               'Owner exposed invalid initial authorization status facts': 'owner_authorization_status_contract_mismatch',
               'execution reached an unexpected terminal status': 'unexpected_terminal_status',
               'continuous execution did not converge before the deadline': 'convergence_timeout',
               'scan state requires the exact Hosted fixture identities': 'source_catalog_fixture_mismatch',
               'bounded Hosted scan state read unavailable': 'source_catalog_observer_unavailable',
               'Hosted scan state response is invalid': 'source_catalog_observer_response_invalid',
               'automatic target scan changed sibling facts or ancestor scan state': 'source_catalog_scan_scope_changed',
               'physical scan sibling is missing': 'source_catalog_sibling_unavailable',
               'Meta target identity is duplicated': 'source_catalog_identity_duplicated',
               'Meta target identity changed': 'source_catalog_identity_invalid',
               'Worker failure did not identify the rejected target write': 'mysql_target_denial_not_observed',
               'MySQL rows or committed positions changed after approval loss': 'mysql_target_changed_after_denial',
               'native broker did not deliver the exact CDC transaction': 'cdc_transaction_mismatch',
               'continuous task cleanup failed': 'cleanup_incomplete',
               'continuous Hosted acceptance interrupted': 'interrupted'}
    reason = reasons.get(str(error)) if isinstance(error, SuiteError) else None
    if reason is None:
        reason = ('request_or_contract_failed' if isinstance(error, SuiteError) else
                  'subprocess_failed' if isinstance(error, subprocess.SubprocessError) else
                  'io_failed' if isinstance(error, OSError) else 'unexpected_failure')
    return {'phase': phase if phase in PHASES else 'preflight', 'reason': reason}


def cleanup_owned_tasks(client, tasks, mutate, report, checkpoint, *, hard_task=None, graceful=None):
    report['cleanup'] = 'started'
    report['cleanup_tasks'] = []
    checkpoint()
    for task_id, kind, name in reversed(tasks):
        outcome = {'task_id': task_id, 'kind': kind, 'step': 'read_definition', 'result': 'failed'}
        if task_id == hard_task:
            proof = report.get('cdc_hard_exit' if kind == 'cdc' else 'kafka_hard_exit', {})
            verified = proof.get('task_id') == task_id
            outcome.update(step='deployment_destruction', result='retained_for_deployment' if verified else 'failed')
            report['cleanup_tasks'].append(outcome)
            checkpoint()
            continue
        verify_graceful = graceful is not None and task_id == graceful[1]
        try:
            current = client.request('GET', f'{OWNER}/task-definitions/{task_id}', (200,)).payload
            outcome['step'] = 'quiesce'
            quiesce_task_for_cleanup(client, task_id, kind, name, current, mutate, outcome)
            outcome['step'] = 'wait_terminal_history'
            until(lambda: all(item['status'] in TERMINAL for item in history(client, task_id)))
            if verify_graceful:
                tenant, _, execution_id = graceful
                outcome['step'] = 'verify_graceful_exit'
                until(lambda: runtime_cleanup_facts(tenant, task_id, execution_id) ==
                      {'task_present': True, 'sessions': 1, 'open': 0, 'selected': 1, 'selected_open': 0, 'operations': 0})
                require(kafka_dlq_exists(tenant, task_id), 'graceful Kafka DLQ missing before deletion')
            outcome['step'] = 'delete_definition'
            client.request('DELETE', f'{OWNER}/task-definitions/{task_id}', (200,))
            outcome['step'] = 'verify_deleted'
            client.request('GET', f'{OWNER}/task-definitions/{task_id}', (404,))
            if verify_graceful:
                outcome['step'] = 'verify_dlq_absent'
                require(not kafka_dlq_exists(tenant, task_id), 'graceful Kafka DLQ survived deletion')
                report['kafka_graceful_exit'] = {'task_id': task_id, 'execution_id': execution_id,
                    'invocation_stopped': True, 'definition_deleted': True, 'dlq_absent': True}
            outcome.update(step='verified_absent', result='passed')
        except Exception as error:
            outcome['failure'] = failure_diagnostic('cleanup', error)
        report['cleanup_tasks'].append(outcome)
        checkpoint()
    count = sum(item['result'] == 'failed' for item in report['cleanup_tasks'])
    retained = sum(item['result'] == 'retained_for_deployment' for item in report['cleanup_tasks'])
    report.update(cleanup='failed' if count else 'passed', residual_resources=count + retained,
                  expected_deployment_residuals=retained)
    checkpoint()
    return count == 0


def parse_cdc_broker_group(text, group, topic):
    summary = dict(line.split(None, 1) for line in text.splitlines()
                   if line.split() and line.split()[0] in {'GROUP', 'STATE', 'MEMBERS', 'ERROR'} and len(line.split()) > 1)
    require(summary.get('GROUP') == group and not summary.get('ERROR'), 'native CDC group identity differs')
    if summary.get('STATE') != 'Stable' or summary.get('MEMBERS') != '1':
        return None
    header = ('TOPIC PARTITION CURRENT-OFFSET LOG-START-OFFSET LOG-END-OFFSET LAG MEMBER-ID CLIENT-ID HOST').split()
    lines = [line.split() for line in text.splitlines() if line.strip()]
    require(header in lines, 'native CDC group output shape differs')
    rows = lines[lines.index(header) + 1:]
    require(len(rows) == 1 and len(rows[0]) == len(header), 'unexpected CDC group partition assignment')
    name, partition, broker_commit, earliest, latest, _, member, _, _ = rows[0]
    require(name == topic and partition == '0' and broker_commit == '-' and bool(member)
            and earliest.isdecimal() and latest.isdecimal(), 'native CDC group position or identity differs')
    return dict(partition=int(partition), broker_commit=None, earliest=int(earliest), latest=int(latest),
                member_sha256=hashlib.sha256(member.encode()).hexdigest())


def kafka_checkpoint_offset(facts):
    position = facts['position']
    identity = (facts['partition'], facts['type'], facts['version'])
    require(identity == ('0', 'kafka_offset', 'v1') and isinstance(position, dict)
            and (position.get('partition'), position.get('type'), position.get('version')) == identity
            and isinstance(position.get('values'), dict)
            and isinstance(position['values'].get('next_offset'), str)
            and re.fullmatch(r'0|[1-9][0-9]*', position['values']['next_offset']),
            'CDC platform checkpoint shape differs')
    return int(position['values']['next_offset'])


def kafka_target_offset(facts, target_identity):
    result = subprocess.run(['bash', 'business/scripts/online-continuous-fixture.sh',
                             'observe-kafka-target-position', canonical_uuid(facts['apply'])],
                            cwd=ROOT, capture_output=True, text=True, timeout=20)
    require(result.returncode == 0, 'Kafka target apply ledger unavailable')
    row = json.loads(result.stdout)
    require((row['partition'], row['type'], row['version'], row['source_identity'], row['target_identity'])
            == ('0', 'kafka_offset', 'v1', facts['source'], target_identity),
            'Kafka target apply ledger scope differs')
    return row['next_offset']


def infra_broker_command(*arguments, as_transfer=False):
    provider = os.environ['ADDP_INFRA_MESSAGE_PROVIDER']
    identifier = os.environ['ADDP_ONLINE_SELECTED_BROKER_ID']
    require(provider in {'redpanda', 'kafka'} and re.fullmatch(r'[0-9a-f]{64}', identifier),
            'selected Infra broker is unavailable')
    user = 'transfer' if as_transfer else os.environ['INFRA_KAFKA_ADMIN_USERNAME']
    password = os.environ['INFRA_KAFKA_TRANSFER_PASSWORD' if as_transfer else 'INFRA_KAFKA_ADMIN_PASSWORD']
    command = ['docker', 'run', '--rm', '--network', 'addp-network', '--entrypoint', '/usr/bin/rpk',
               os.environ['REDPANDA_IMAGE'], *arguments, '-X', 'brokers=platform-broker:29092',
               '-X', 'user=' + user, '-X', 'pass=' + password,
               '-X', 'sasl.mechanism=SCRAM-SHA-256']
    result = subprocess.run(command, capture_output=True, text=True, timeout=20)
    require(result.returncode == 0, 'selected Infra broker read failed (' + arguments[0] + '/' + arguments[1] + ')')
    return result.stdout


def cdc_broker_partition(topic):
    topics = json.loads(infra_broker_command('topic', 'describe', topic, '--print-partitions', '--format', 'json'))
    require(len(topics) == 1 and len(topics[0]['partitions']) == 1, 'CDC broker topic shape differs')
    return topics[0]['partitions'][0]


def read_cdc_transaction(topic, initial_offset, operations, *, snapshot_skip_connector=None, observe_excess=None):
    latest = cdc_broker_partition(topic)['high_watermark']
    count = latest - initial_offset
    if count < len(operations):
        return None
    limit = len(operations) + int(snapshot_skip_connector is not None)
    excess = count > limit
    require(not excess or observe_excess is not None, 'unexpected messages in the owned CDC transaction')
    # Limit the failure evidence to the first 32 records.
    sample_count = min(count, 32) if excess else count
    raw = infra_broker_command('topic', 'consume', topic, '--partitions', '0', '--offset', str(initial_offset),
                             '--num', str(sample_count), '--format', '%p\\t%o\\t%v\\n')
    events = []
    changes = []
    for index, line in enumerate(raw.splitlines()):
        partition, offset, payload = line.split('\t', 2)
        require((int(partition), int(offset)) == (0, initial_offset + index),
                'native broker did not deliver the exact CDC transaction')
        decoded = json.loads(payload)
        event = {'partition': 0, 'offset': int(offset)}
        if excess:
            # Project only known event kinds. Never include source payloads or keys in failure evidence.
            operation = decoded.get('op') if isinstance(decoded, dict) else None
            notification = decoded.get('type') if isinstance(decoded, dict) else None
            if operation in ('r', 'c', 'u', 'd', 't'):
                event['op'] = operation
            elif (notification in ('STARTED', 'IN_PROGRESS', 'TABLE_SCAN_COMPLETED', 'COMPLETED', 'SKIPPED', 'ABORTED')
                    and decoded.get('aggregate_type') == 'Initial Snapshot'):
                event['snapshot_notification'] = notification
            else:
                event['kind'] = 'unknown'
        elif snapshot_skip_connector is not None and 'op' not in decoded:
            additional = decoded.get('additional_data')
            require(set(decoded) == {'id', 'type', 'aggregate_type', 'additional_data', 'timestamp'}
                    and decoded['type'] == 'SKIPPED' and decoded['aggregate_type'] == 'Initial Snapshot'
                    and isinstance(decoded['id'], str) and decoded['id'].strip()
                    and type(decoded['timestamp']) is int and decoded['timestamp'] >= 0
                    and isinstance(additional, dict) and additional.get('connector_name') == snapshot_skip_connector
                    and set(additional) <= {'connector_name', 'data_collections'}
                    and all(isinstance(value, str) and value.strip() for value in additional.values()),
                    'CDC receiver restart did not report a skipped initial snapshot for the original connector')
            event['snapshot_notification'] = 'SKIPPED'
        else:
            operation = decoded['op']
            record_value = decoded['before'] if operation == 'd' else decoded['after']
            event.update(op=operation, key=record_value['id'])
            changes.append((operation, record_value['id']))
        events.append(event)
    if excess:
        observe_excess({'count': count, 'events': events, 'truncated': len(events) < count})
        raise SuiteError('unexpected messages in the owned CDC transaction')
    require(len(events) == count, 'native broker did not deliver the exact CDC transaction')
    if snapshot_skip_connector is not None and changes == operations[:len(changes)] and len(changes) < len(operations):
        return None  # The skipped notification can precede the remaining business changes.
    require(changes == operations, 'native broker did not deliver the exact CDC transaction')
    return events


def selected_infra_broker_image():
    provider, broker_id = (os.environ[name] for name in ('ADDP_INFRA_MESSAGE_PROVIDER', 'ADDP_ONLINE_SELECTED_BROKER_ID'))
    broker, = json.loads(subprocess.check_output(['docker', 'inspect', broker_id], text=True, timeout=10))
    labels = broker['Config']['Labels']
    require(broker['Id'] == broker_id and broker['State']['Health']['Status'] == 'healthy'
            and labels.get('com.docker.compose.project') == 'addp-infra'
            and labels.get('com.docker.compose.service') == provider
            and labels.get('com.docker.compose.project.working_dir') == str(ROOT)
            and 'platform-broker' in broker['NetworkSettings']['Networks']['addp-network']['Aliases'],
            'refusing an unowned Infra broker')
    return broker['Config']['Image']


def verify_cdc_broker_resume(client, tenant, task_id, engine_id, initial, faults, compare, phase, record):
    require_transfer_fixture(tenant, task_id)
    record(broker_image=selected_infra_broker_image())

    def completed(execution, expected_offset=None):
        facts = cdc_apply_facts(tenant, task_id, engine_id)
        if not facts or facts['active_execution'] != execution or facts['updated_execution'] != execution:
            return None
        offset = kafka_checkpoint_offset(facts)
        if facts['position']['values'].get('initial_snapshot_completed') != 'true':
            return None
        if expected_offset is not None and expected_offset != offset:
            return None
        ledger = kafka_target_offset(facts, 'public.continuous_cdc_target')
        return (facts, offset) if ledger == offset else None

    initial_facts, initial_offset = until(lambda: completed(initial))
    topic, group = initial_facts['topic'], initial_facts['group']
    require(re.fullmatch(r'__addp_cdc\.[A-Za-z0-9_.-]{1,240}', topic)
            and re.fullmatch(r'__addp_cdc_consumer\.[A-Za-z0-9_.-]{1,230}', group)
            and initial_facts['generation'] == 1 and initial_facts['fencing'] > 0
            and initial_offset >= 2, 'original CDC generation binding differs')
    before = until(lambda: parse_cdc_broker_group(infra_broker_command('group', 'describe', group), group, topic))
    require(before['latest'] == initial_offset and 0 <= before['earliest'] < initial_offset,
            'original target/Transfer position was not caught up with the broker')
    record(task_id=task_id, initial_execution=initial, capture_generation=initial_facts['generation'],
           topic_sha256=hashlib.sha256(topic.encode()).hexdigest(), group_sha256=hashlib.sha256(group.encode()).hexdigest(),
           initial={**before, 'platform_next_offset': initial_offset, 'target_next_offset': initial_offset})

    def commit_while_offline():
        require(physical('mutate-cdc'), 'exclusive PostgreSQL mutation failed')
        delivered = until(lambda: read_cdc_transaction(topic, initial_offset, [('u', 1), ('d', 2), ('c', 3)]))
        stopped = cdc_apply_facts(tenant, task_id, engine_id)
        require(stopped and stopped['apply'] == initial_facts['apply']
                and stopped['updated_execution'] == initial and kafka_checkpoint_offset(stopped) == initial_offset
                and kafka_target_offset(stopped, 'public.continuous_cdc_target') == initial_offset
                and physical('verify-cdc-initial'),
                'target or checkpoint advanced without the Worker')
        record(delivered_while_worker_offline=delivered, offline_platform_next_offset=initial_offset,
               offline_target_next_offset=initial_offset)

    phase('worker_recovery')
    process = faults.kill_worker_and_replace(after_exit=commit_while_offline)
    expired = wait_status(client, initial, 'failed')
    require(expired.get('error_details', {}).get('code') == 'lease_expired', 'original CDC execution did not lose its lease')
    old_events = compare(initial, 'failed')
    recovery = until(lambda: next((item for item in history(client, task_id) if item['status'] == 'running'
                                   and item['metadata'].get('recovered_from_execution_id') == initial), None))
    recovered = canonical_uuid(recovery['execution_id'])
    require(recovered != initial and recovery['metadata'].get('recovery_reason') == 'lease_expired',
            'replacement Worker did not recover the original CDC task')
    until(lambda: physical('verify-cdc-mutated'))
    new_facts, final_offset = until(lambda: completed(recovered, initial_offset + 3))
    for field in ('generation', 'topic', 'group', 'apply', 'source', 'connector'):
        require(new_facts[field] == initial_facts[field], 'replacement changed CDC ' + field)
    require(new_facts['owner'] != initial_facts['owner'] and new_facts['fencing'] > initial_facts['fencing'],
            'replacement did not acquire a new fenced ownership')
    after = until(lambda: parse_cdc_broker_group(infra_broker_command('group', 'describe', group), group, topic))
    require(after['latest'] == final_offset and after['member_sha256'] != before['member_sha256'],
            'replacement did not rejoin the exact consumer group and partition')
    require(events(client, f'{OWNER}/executions', initial) == old_events, 'expired execution accepted new events')
    compare(recovered)
    record(recovered_execution=recovered, worker=process,
           final={**after, 'platform_next_offset': final_offset, 'target_next_offset': final_offset},
           same_capture_and_apply_identity=True, new_fenced_owner=True, physical_target_rows_verified=True)
    return recovered, (topic, initial_facts['connector'])


def cdc_source_close_receipt(log_root, instance, tenant, task, generation, revoked_at):
    for path in sorted((log_root / 'transfer' / instance).glob('*.jsonl')):
        with path.open() as source:
            for raw in source:
                if not raw.endswith('\n') or 'CDC source close acknowledged after authorization denial' not in raw:
                    continue
                record = json.loads(raw)
                if (record.get('module_name'), record.get('role'), record.get('instance_id')) != (
                        'transfer', 'backend', instance):
                    continue
                event = json.loads(record['message'])
                if (event.get('msg'), event.get('tenant_id'), event.get('task_id'), event.get('generation')) != (
                        'CDC source close acknowledged after authorization denial', tenant, task, generation):
                    continue
                acknowledged_at = datetime.fromisoformat(event['time'])
                if acknowledged_at >= revoked_at:
                    return datetime.fromisoformat(event['denied_at']), acknowledged_at
    return None


def verify_postgres_source_lease(client, tenant, pg, create, launch, mutate, phase,
                                 grant_source, revoke_sources, report, checkpoint, *, continuous_case):
    system_outage = continuous_case == 'pg-source-system-outage'
    grant_revocation = continuous_case == 'pg-source-grant-revocation'
    expiry = datetime.now(timezone.utc).replace(microsecond=0) + timedelta(seconds=600 if system_outage or grant_revocation else 120)
    grant_source(['continuous_source'], expiry)
    task = create('cdc')
    path = f'{OWNER}/task-definitions/{task}'
    execution = launch(task)
    binding = cdc_capture_binding(tenant, task, pg, 1)
    platform = import_module('scripts.test.execution-retention-readonly-online')
    require_transfer_fixture(tenant, task)
    postgres_id = os.environ['ADDP_ONLINE_SCAN_POSTGRES_ID']

    def positions():
        raw = platform.sql("""BEGIN READ ONLY;
SET LOCAL statement_timeout='3s'; SET LOCAL lock_timeout='1s';
SELECT jsonb_build_object('source',r.source_identity,'apply',t.apply_identity,
 'partition',s.partition,'type',s.position_type,'version',s.position_version,
 'position',s.position,'updated_execution',s.updated_execution_id)
FROM transfer.transfer_tasks t
JOIN transfer.capture_resources r ON r.task_id=t.id AND r.tenant_id=t.tenant_id
JOIN transfer.sync_states s ON s.task_id=t.id AND s.source_identity=r.source_identity
WHERE t.id=:'task'::bigint AND t.tenant_id=:'tenant'::bigint AND t.deleted_at IS NULL
  AND r.generation=1 AND r.topic_name=:'topic' AND s.partition='0';
COMMIT;""", expected_suite=SUITE, postgres_id=postgres_id,
                           variables={'tenant': tenant, 'task': task, 'topic': binding['topic']})
        if not raw:
            return None
        facts = json.loads(raw)
        if facts['position']['values'].get('initial_snapshot_completed') != 'true':
            return None
        offset = kafka_checkpoint_offset(facts)
        if kafka_target_offset(facts, 'public.continuous_cdc_target') != offset:
            return None
        return offset, facts['updated_execution']

    def replication_facts():
        result = subprocess.run(['bash', 'business/scripts/online-continuous-fixture.sh',
                                 'observe-cdc-grant-replication-log', binding['slot'], str(original[0])],
                                cwd=ROOT, capture_output=True, text=True, check=True, timeout=20)
        entries = []
        for line in result.stdout.splitlines():
            stamp, event, pid = line.split()
            entries.append((datetime.fromisoformat(stamp), event, int(pid)))
        return entries

    def last_renewal():
        raw = platform.sql("""BEGIN READ ONLY;
SET LOCAL statement_timeout='3s';
SELECT json_build_object('completed_at', created_at, 'checked_at', details->>'cdc_source_checked_at',
                         'expires_at', details->>'cdc_source_expires_at')
FROM system.audit_logs
WHERE tenant_id=:'tenant'::bigint AND resource_path=:'path'
 AND event_name='http.request.completed' AND http_method='POST' AND http_status=200
ORDER BY id DESC LIMIT 1;
COMMIT;""", expected_suite=SUITE, postgres_id=postgres_id,
            variables={'tenant': tenant, 'path': f'/api/v1/system/runtime/cdc-tasks/{task}/source-lease'})
        if not raw:
            return None
        audit = json.loads(raw)
        require(all(audit.values()), 'successful System renewal did not audit its signed window')
        return {key: datetime.fromisoformat(value) for key, value in audit.items()}

    def system_ready():
        result = subprocess.run(['curl', '-fsS', '--max-time', '2', os.environ['SYSTEM_URL'] + '/health/ready'],
                                capture_output=True, timeout=4)
        return result.returncode == 0

    def connect_started(identifier):
        return subprocess.check_output(['docker', 'inspect', '-f', '{{.State.StartedAt}}', identifier],
                                       text=True, timeout=10).strip()

    until(lambda: physical('verify-cdc-initial'))
    initial = until(positions)
    require(initial[1] == execution and initial[0] >= 2, 'unexpected original committed position')
    mutate(client, path + '/pause')
    wait_status(client, execution, 'cancelled')
    state, original = cdc_source_session(binding)
    require(state == 'active' and any(kind == 'start' and pid == original[0]
                                      for _, kind, pid in replication_facts()),
            'original physical replication session is missing')
    require(cdc_broker_partition(binding['topic'])['high_watermark'] == initial[0],
            'original position is behind the capture topic')
    proof_name = continuous_case.replace('pg-', 'postgres-', 1).replace('-', '_')
    evidence = report[proof_name] = {
        'source_commit': os.environ['GITHUB_SHA'], 'task_id': task, 'generation': 1,
        'initial_execution': execution, 'grant_expires_at': expiry.isoformat(),
        'original_replication_session': original, 'initial_committed_offset': initial[0],
        'initial_target_rows_verified': True,
    }
    checkpoint()
    def elapsed_ms(end, start):
        return round((end - start).total_seconds() * 1000)

    def observe_disconnect(deadline, *, timeout):
        def disconnected():
            state, _ = cdc_source_session(binding)
            require(state != 'binding_absent', 'source slot or publication disappeared at cutoff')
            if state != 'inactive':
                return None
            return next((stamp for stamp, kind, pid in replication_facts()
                         if kind == 'disconnect' and pid == original[0]), None)

        disconnected_at = until(disconnected, timeout=timeout)
        require(disconnected_at <= deadline, 'PostgreSQL disconnect missed the signed source cutoff')
        closed = cdc_source_observation(binding)
        require(closed['slot_count'] == closed['publication_count'] == 1
                and re.fullmatch(r'[0-9A-F]+/[0-9A-F]+', closed['confirmed_flush_lsn'] or ''),
                'capture cutoff did not preserve the source resources and acknowledged WAL position')
        evidence.update(disconnected_at=disconnected_at.isoformat(),
                        disconnect_from_signed_cutoff_ms=elapsed_ms(disconnected_at, deadline),
                        original_slot_retained=True, expired_confirmed_flush_lsn=closed['confirmed_flush_lsn'])
        checkpoint()
        return disconnected_at, closed

    connect = cdc_connect_container()
    previous_start = connect_started(connect)
    controller, controller_state = platform_state('transfer-backend', 'ADDP_ONLINE_CDC_CONTROL_ID')
    require(not controller_state['Paused'], 'Hosted Transfer control process is not available')
    if grant_revocation:
        phase('cdc_grant_revocation')
        source_offsets = evidence['connect_source_offsets'] = {'before_revocation': None}
        checkpoint()
        source_offsets['before_revocation'] = until(
            lambda: cdc_connect_source_offset(connect, binding['connector']),
            timeout_message='resumable Connect source offset was not persisted before Grant revocation',
        )
        checkpoint()
        require(system_ready() and cdc_source_session(binding) == ('active', original),
                'System and the original source session must be active before revocation')
        instance = subprocess.check_output(
            ['docker', 'exec', controller, 'sh', '-ec',
             r'tr "\000" "\n" </proc/1/environ | sed -n "s/^ADDP_PROCESS_INSTANCE_ID=//p"'],
            text=True, timeout=10).strip()
        require(re.fullmatch(r'[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}', instance),
                'Hosted Transfer Backend process identity mismatch')
        log_root = ROOT / (os.environ.get('ADDP_RUNTIME_LOG_ROOT') or 'logs/runtime')
        renewal = until(last_renewal)
        deadline = renewal['expires_at']
        require(deadline - datetime.now(timezone.utc) > timedelta(seconds=30) and expiry > deadline,
                'revocation fixture would overlap the existing lease or Grant expiry')
        evidence.update(signed_checked_at=renewal['checked_at'].isoformat(), signed_cutoff_at=deadline.isoformat())
        checkpoint()
        receipts = revoke_sources()
        require(len(receipts) == 1 and receipts[0].get('revoked_at'), 'exact source Grant revocation receipt missing')
        revoked_at = datetime.fromisoformat(receipts[0]['revoked_at'])
        evidence['grant_revoked_at'] = revoked_at.isoformat()
        checkpoint()

        disconnected_at, closed = observe_disconnect(deadline, timeout=20)

        denied_at, acknowledged_at = until(
            lambda: cdc_source_close_receipt(log_root, instance, tenant, task, 1, revoked_at), timeout=10)
        def denial_audit_stamp():
            return platform.sql("""BEGIN READ ONLY;
SET LOCAL statement_timeout='3s';
SELECT min(created_at) FROM system.audit_logs
WHERE tenant_id=:'tenant'::bigint AND resource_path=:'path' AND created_at >= :'revoked_at'::timestamptz
 AND event_name='http.request.completed' AND http_method='POST' AND http_status=403;
COMMIT;""", expected_suite=SUITE, postgres_id=postgres_id,
            variables={'tenant': tenant, 'path': f'/api/v1/system/runtime/cdc-tasks/{task}/source-lease',
                       'revoked_at': revoked_at.isoformat()})
        denied_audit = until(denial_audit_stamp, timeout=10)
        evidence.update(system_denial_receipt_at=denied_at.isoformat(), receiver_close_acknowledged_at=acknowledged_at.isoformat(),
                        revocation_to_denial_ms=elapsed_ms(denied_at, revoked_at),
                        denial_to_disconnect_ms=elapsed_ms(disconnected_at, denied_at),
                        system_denial_audit_completed_at=denied_audit)
        checkpoint()
        require(bool(denied_audit) and system_ready() and revoked_at <= denied_at <= acknowledged_at < deadline
                and denied_at - timedelta(milliseconds=1) <= disconnected_at < deadline - timedelta(seconds=10)
                and connect_started(connect) == previous_start,
                'source did not close on the explicit renewal refusal before its live lease expired')
        require(physical('mutate-cdc'), 'exclusive PostgreSQL mutation failed')
        evidence['post_disconnect_transaction_written'] = True
        checkpoint()
    else:
        if system_outage:
            phase('cdc_system_outage')
            system, state = platform_state('system-backend', 'ADDP_ONLINE_CDC_SYSTEM_ID')
            require(not state['Paused'] and system_ready(), 'System is unavailable before fault injection')
            previous_renewal = until(last_renewal)

            def new_renewal():
                current = last_renewal()
                return current if current is not None and current['checked_at'] > previous_renewal['checked_at'] else None

            until(new_renewal, timeout=30)
            paused_process = system
        else:
            phase('cdc_grant_expiry')
            # Leave only Connect able to end the live receiver at the earlier Grant expiry.
            remaining = (expiry - datetime.now(timezone.utc)).total_seconds()
            require(remaining > 12, 'source Grant expired before the physical baseline was ready')
            time.sleep(remaining - 12)
            paused_process = controller
        subprocess.run(['docker', 'pause', paused_process], check=True, capture_output=True, timeout=10)
        pause_observed_at = datetime.now(timezone.utc)
        try:
            renewal = last_renewal()
            require(renewal is not None and cdc_source_session(binding) == ('active', original),
                    'original session or successful System renewal is missing at fault injection')
            deadline = renewal['expires_at']
            evidence.update(last_successful_system_renewal_completed_at=renewal['completed_at'].isoformat(),
                            signed_checked_at=renewal['checked_at'].isoformat(), signed_cutoff_at=deadline.isoformat())
            if system_outage:
                evidence['system_pause_observed_at'] = pause_observed_at.isoformat()
            checkpoint()
            require(renewal['checked_at'] <= renewal['completed_at'] <= pause_observed_at < deadline,
                    'last successful System renewal is outside the live session window')
            if system_outage:
                # System caps the lease at 60 seconds from the start of verification and signs the completion time.
                require(timedelta(0) < deadline - renewal['checked_at'] <= timedelta(seconds=60)
                        and expiry > deadline + timedelta(minutes=2),
                        'signed lease exceeds the 60-second limit or the source Grant is about to expire')
                require(not system_ready(), 'System remained reachable after fault injection')
            else:
                require(deadline == expiry, 'System renewal did not shorten the lease to the Grant expiry')

            if system_outage:
                time.sleep(max(0, (deadline - datetime.now(timezone.utc)).total_seconds() - 8))
                require(cdc_source_session(binding) == ('active', original)
                        and not system_ready(), 'source did not keep its original session during the valid lease')
                evidence['original_session_active_during_outage_at'] = datetime.now(timezone.utc).isoformat()
                checkpoint()

            disconnected_at, closed = observe_disconnect(deadline, timeout=20)
            require(deadline - disconnected_at <= timedelta(seconds=2.5),
                    'PostgreSQL disconnected before the scheduled cutoff window')
            if system_outage:
                _, live_controller = platform_state('transfer-backend', 'ADDP_ONLINE_CDC_CONTROL_ID')
                require(not system_ready() and last_renewal() == renewal
                        and platform_state('system-backend', 'ADDP_ONLINE_CDC_SYSTEM_ID')[1]['Paused']
                        and not live_controller['Paused'] and live_controller['StartedAt'] == controller_state['StartedAt']
                        and connect_started(connect) == previous_start,
                        'the fault affected more than System or a renewal succeeded during the outage')
                evidence.update(system_unavailable_at_source_cutoff=True, transfer_and_connect_running=True,
                                disconnect_after_check_ms=elapsed_ms(disconnected_at, renewal['checked_at']))
            else:
                evidence.update(disconnect_from_expiry_ms=elapsed_ms(disconnected_at, deadline),
                                control_frozen_during_expiry=True)
            checkpoint()

            require(physical('mutate-cdc'), 'exclusive PostgreSQL mutation failed')
            if not system_outage:
                phase('cdc_grant_connect_restart')
                subprocess.run(['docker', 'restart', '--time', '10', connect], check=True, capture_output=True, timeout=30)
                current_start = connect_started(connect)
                require(current_start != previous_start and cdc_connect_container() == connect,
                        'owned Connect process did not restart')
                evidence['connect_restarted_at'] = current_start
                checkpoint()

                def receiver_refused():
                    ready = subprocess.run(['docker', 'inspect', '-f', '{{.State.Health.Status}}', connect],
                                           capture_output=True, text=True, check=True, timeout=10)
                    if ready.stdout.strip() != 'healthy':
                        return False
                    logs = subprocess.run(['docker', 'logs', '--since', current_start, connect],
                                          capture_output=True, text=True, check=True, timeout=10)
                    return 'No live authorization for this CDC source' in logs.stdout + logs.stderr
                until(receiver_refused, timeout=150)
        finally:
            subprocess.run(['docker', 'unpause', paused_process], check=True, capture_output=True, timeout=10)

    if system_outage:
        until(system_ready)
        evidence['system_ready_after_outage_at'] = datetime.now(timezone.utc).isoformat()
        # Cross more than two renewal ticks after System becomes available.
        time.sleep(8)
        require(connect_started(connect) == previous_start,
                'Connect was restarted during the System outage')

    require(cdc_source_session(binding) == ('inactive', None)
            and not any(kind == 'start' and stamp >= disconnected_at for stamp, kind, _ in replication_facts())
            and cdc_source_observation(binding)['confirmed_flush_lsn'] == closed['confirmed_flush_lsn']
            and cdc_broker_partition(binding['topic'])['high_watermark'] == initial[0]
            and positions() == initial and physical('verify-cdc-initial'),
            'unauthorized recovery changed the replication session, position or target')
    evidence['unchanged_broker_and_apply_offsets'] = True
    if system_outage:
        evidence['source_start_count_before_explicit_recovery'] = 0
    else:
        if not grant_revocation:
            evidence.update(restart_receiver_denied=True, restart_slot_start_count=0)
        mutate(client, path + '/resume', expected=(403,))
        mutate(client, path + '/cdc-source-authorization', expected=(403,), method='PUT')
        if not grant_revocation:
            revoke_sources()  # A revoke attempt on the expired Grant must return the specific expiry conflict.
        require(cdc_source_session(binding) == ('inactive', None)
                and not any(kind == 'start' and stamp >= disconnected_at for stamp, kind, _ in replication_facts()),
                'denied recovery reconnected to the source')
        if grant_revocation:
            # Cross two background renewal ticks after the post-disconnect transaction.
            time.sleep(7)
            require(cdc_source_session(binding) == ('inactive', None)
                    and not any(kind == 'start' and stamp >= disconnected_at for stamp, kind, _ in replication_facts())
                    and cdc_broker_partition(binding['topic'])['high_watermark'] == initial[0]
                    and positions() == initial and physical('verify-cdc-initial'),
                    'post-disconnect transaction appeared before explicit recovery')
            evidence.update(revoked_grant_denied_resume=True, source_start_count_before_explicit_recovery=0,
                            post_disconnect_transaction_absent_before_recovery=True)
        else:
            evidence['expired_grant_denied_resume'] = True
        grant_source(['continuous_source'])
    checkpoint()

    phase('cdc_grant_reauthorize')
    if grant_revocation:
        before = source_offsets['before_revocation']
        current = source_offsets['before_resume'] = cdc_connect_source_offset(connect, binding['connector'])
        checkpoint()
        require(current is not None and current['offset']['lsn'] >= before['offset']['lsn'],
                'persisted CDC Connect source offset disappeared or regressed before resume')
    mutate(client, path + '/cdc-source-authorization', expected=(204,), method='PUT')
    resumed = launch(task, 'resume', http_timeout=85)
    evidence['resumed_execution'] = resumed
    checkpoint()
    require(resumed != execution and cdc_capture_binding(tenant, task, pg, 1) == binding,
            'reauthorization replaced the capture generation')
    evidence['original_generation_and_slot_resumed'] = True
    if grant_revocation:
        source_offsets['after_resume'] = cdc_connect_source_offset(connect, binding['connector'])
    checkpoint()

    def record_excess(facts):
        evidence['unexpected_broker_records'] = facts
        checkpoint()

    delivered = until(lambda: read_cdc_transaction(binding['topic'], initial[0], [('u', 1), ('d', 2), ('c', 3)],
                                                  snapshot_skip_connector=binding['connector'],
                                                  observe_excess=record_excess if grant_revocation else None))
    final_offset = initial[0] + len(delivered)
    evidence['broker_events'] = delivered
    checkpoint()
    until(lambda: positions() == (final_offset, resumed) and physical('verify-cdc-mutated'))
    state, recovered = cdc_source_session(binding)
    require(state == 'active' and recovered != original
            and any(kind == 'start' and pid == recovered[0] and stamp > disconnected_at
                    for stamp, kind, pid in replication_facts()),
            'explicit reauthorization did not resume the original slot with a new session')
    def advanced_wal():
        observed = cdc_source_observation(binding)
        require(observed is not None and observed['identity_matches'] is True,
                'resumed source slot and publication identity differs')
        lsn = observed['confirmed_flush_lsn']
        before = tuple(int(part, 16) for part in closed['confirmed_flush_lsn'].split('/'))
        return lsn if tuple(int(part, 16) for part in lsn.split('/')) > before else None

    evidence.update(resumed_replication_session=recovered, resumed_committed_offset=final_offset,
                    resumed_target_rows_verified=True)
    if system_outage:
        require(datetime.now(timezone.utc) < expiry, 'original source Grant expired during outage recovery')
        evidence['original_source_grant_remained_valid'] = True
    checkpoint()
    evidence['resumed_confirmed_flush_lsn'] = until(advanced_wal)
    if grant_revocation:
        current = source_offsets['after_replay'] = cdc_connect_source_offset(connect, binding['connector'])
        checkpoint()
        resumed_offset = source_offsets['after_resume']
        require(resumed_offset is not None and current is not None
                and source_offsets['before_resume']['offset']['lsn'] <= resumed_offset['offset']['lsn'] <= current['offset']['lsn'],
                'persisted CDC Connect source offset disappeared or regressed after resume')
    report['checks'].append({
        'pg-source-grant-expiry': 'postgres_source_grant_expiry_restart_denial_and_same_position_resume',
        'pg-source-system-outage': 'postgres_source_system_outage_cutoff_and_same_position_resume',
        'pg-source-grant-revocation': 'postgres_source_grant_revocation_cutoff_and_same_position_resume',
    }[continuous_case])
    checkpoint()


def verify_cdc_hard_exit_stop(client, mutate, tenant, task_id, engine_id, name, broker, initial, recovered):
    topic, connector = broker
    path = f'{OWNER}/task-definitions/{task_id}'
    before = runtime_cleanup_facts(tenant, task_id, initial)
    binding = cdc_capture_binding(tenant, task_id, engine_id, 1)
    tail = cdc_broker_partition(topic)['high_watermark']
    require(before['task_present'] and before['sessions'] >= 2 and before['open'] == 2
            and before['selected'] == before['selected_open'] == 1 and before['operations'] == 0
            and (binding['topic'], binding['connector']) == (topic, connector),
            'CDC hard-exit runtime boundary differs before Stop')

    actor = API.GatewayClient(client.base_url, client.token, CDC_STOP_REQUEST_TIMEOUT)
    started = time.monotonic()
    rejection = mutate(actor, path + '/stop', {'confirmed': True, 'confirmation_text': name}, (500,))
    elapsed_ms = round((time.monotonic() - started) * 1000)
    require(rejection == {'error': 'wait for database CDC target apply runtime to stop: '
                                   f'timed out waiting for continuous runtime of task {task_id} to stop'}
            and 45000 <= elapsed_ms < CDC_STOP_REQUEST_TIMEOUT * 1000,
            'CDC Stop did not report the exact runtime wait deadline')

    current = client.request('GET', path, (200,)).payload
    require(current.get('id') == task_id and current.get('desired_state') == 'stopped',
            'CDC Stop did not retain the stopped task')
    API.assert_tenant(current, tenant, 'hard-exit CDC task')
    wait_status(client, recovered, 'cancelled')
    after = runtime_cleanup_facts(tenant, task_id, initial)
    replacement = runtime_cleanup_facts(tenant, task_id, recovered)
    require(after == {**before, 'open': 1} and replacement == {**after, 'selected_open': 0},
            'CDC hard-exit runtime boundary differs after Stop')
    require(cdc_capture_binding(tenant, task_id, engine_id, 1) == binding
            and cdc_broker_partition(topic)['high_watermark'] == tail and physical('verify-cdc-mutated'),
            'CDC Stop changed owned capture resources or target rows')
    source, _ = cdc_native_observation(binding)
    require(source.get('slot_count') == 1 and source.get('publication_count') == 1,
            'CDC Stop retained extra source slots or publications')
    return {'task_id': task_id, 'initial_execution': initial, 'recovered_execution': recovered,
            'stop_http_status': 500, 'stop_reason': 'runtime_stop_deadline', 'stop_elapsed_ms': elapsed_ms,
            'request_timeout_seconds': CDC_STOP_REQUEST_TIMEOUT, 'before': before, 'after': after,
            'replacement': replacement, 'task_retained': True, 'capture_retained': True,
            'source_slot_count': source['slot_count'], 'source_publication_count': source['publication_count'],
            'target_rows_retained': True, 'no_destructive_cleanup': True}


def cdc_stop_receipts(tenant, task_id, execution_id):
    require_transfer_fixture(tenant, task_id)
    postgres = import_module('scripts.test.execution-retention-readonly-online')
    query = """BEGIN READ ONLY;
SET LOCAL statement_timeout='3s'; SET LOCAL lock_timeout='1s';
SELECT jsonb_build_object('worker_exited_at', s.stopped_at, 'capture_status', r.status,
 'capture_stopped_at', r.stopped_at,
 'operations', COALESCE((SELECT jsonb_agg(jsonb_build_object('kind', o.kind, 'status', o.status,
  'created_at', o.created_at, 'completed_at', o.completed_at,
  'after_worker_exit', s.stopped_at < o.created_at,
  'exact_capture', o.capture_resource_id = r.id) ORDER BY o.kind)
  FROM transfer.cleanup_operations o WHERE o.tenant_id=s.tenant_id AND o.task_id=s.task_id), '[]'::jsonb))
FROM transfer.runtime_sessions s JOIN transfer.capture_resources r
 ON r.tenant_id=s.tenant_id AND r.task_id=s.task_id AND r.generation=1
WHERE s.tenant_id=:'tenant'::bigint AND s.task_id=:'task'::bigint AND s.execution_id=:'execution';
COMMIT;
"""
    try:
        return json.loads(postgres.sql(query, expected_suite=SUITE, postgres_id=os.environ['ADDP_ONLINE_SCAN_POSTGRES_ID'],
                          variables={'tenant': tenant, 'task': task_id, 'execution': canonical_uuid(execution_id)}))
    except (KeyError, OSError, ValueError, RuntimeError, subprocess.SubprocessError):
        raise SuiteError('CDC stop receipts unavailable') from None


def verify_cdc_graceful_stop(client, mutate, compare, tenant, engine, selected, peer):
    ready = {'task_present': True, 'sessions': 1, 'open': 1, 'selected': 1, 'selected_open': 1, 'operations': 0}
    cases = (selected, peer)
    bindings = [cdc_capture_binding(tenant, task['id'], engine, 1, source_table=task['source']) for task in cases]
    require(all(bindings[0][field] != bindings[1][field] for field in bindings[0]),
            'CDC Stop cases do not own distinct physical resources')
    require(all(runtime_cleanup_facts(tenant, task['id'], task['execution']) == ready for task in cases),
            'CDC Stop cases do not have exactly one active Worker each')
    shared_topics = {os.environ[f'KAFKA_CONNECT_{kind}_TOPIC'] for kind in ('CONFIG', 'OFFSET', 'STATUS')}
    require(len(shared_topics) == 3, 'CDC Stop Connect internal topics are not distinct')
    connect = cdc_connect_container()

    def observe():
        raw = subprocess.run(['docker', 'exec', connect, 'curl', '-fsS', '--max-time', '5',
                              'http://127.0.0.1:8083/connectors'], capture_output=True, text=True, check=True, timeout=10)
        connectors = set(json.loads(raw.stdout))
        topics = {row['name']: (row['partitions'], row['replicas'])
                  for row in json.loads(infra_broker_command('topic', 'list', '--internal', '--format', 'json'))}
        observed = []
        for task, binding in zip(cases, bindings):
            source = subprocess.run(['bash', 'business/scripts/online-continuous-fixture.sh', 'observe-cdc-stop-source',
                                     binding['slot'], binding['publication'], task['source']], cwd=ROOT,
                                    check=True, capture_output=True, text=True, timeout=20)
            observed.append({**json.loads(source.stdout), 'connector_present': binding['connector'] in connectors,
                             'topic_present': binding['topic'] in topics})
        return observed, {name: topics[name] for name in sorted(shared_topics & topics.keys())}

    before, shared_before = observe()
    present = dict.fromkeys(('slot_present', 'publication_present', 'bound', 'connector_present', 'topic_present'), True)
    require(before == [present, present] and shared_topics == shared_before.keys(),
            'CDC Stop physical resources were not present before Stop')
    actor = API.GatewayClient(client.base_url, client.token, CDC_STOP_REQUEST_TIMEOUT)
    path = f"{OWNER}/task-definitions/{selected['id']}"
    started = time.monotonic()
    mutate(actor, path + '/stop', {'confirmed': True, 'confirmation_text': selected['name']})
    elapsed_ms = round((time.monotonic() - started) * 1000)
    stopped = client.request('GET', path, (200,)).payload
    API.assert_tenant(stopped, tenant, 'CDC Stop task')
    require(stopped.get('id') == selected['id'] and stopped.get('desired_state') == 'stopped'
            and (stopped.get('capture') or {}).get('status') == 'stopped', 'CDC Stop did not reach the formal terminal state')
    wait_status(client, selected['execution'], 'cancelled')
    compare(selected['execution'], 'cancelled')
    receipts = cdc_stop_receipts(tenant, selected['id'], selected['execution'])
    expected = {'capture_connector', 'capture_source', 'capture_group', 'capture_topic', 'capture_acl'}
    operations = receipts['operations']
    require(receipts['capture_status'] == 'stopped' and receipts['worker_exited_at'] and receipts['capture_stopped_at']
            and len(operations) == len(expected) and {item['kind'] for item in operations} == expected
            and all(item['status'] == 'succeeded' and item['after_worker_exit'] is True
                    and item['exact_capture'] is True and item['completed_at'] for item in operations),
            'CDC Stop did not record every cleanup operation after the Worker exit')
    expected_after = [dict.fromkeys(present, False), present]
    after, shared_after = observe()
    require(after == expected_after and shared_after == shared_before,
            'CDC Stop removed the wrong physical resources')
    require(physical('insert-cdc-peer-marker'), 'CDC Stop peer marker was not committed')
    until(lambda: physical('verify-cdc-peer-marker'))
    require(physical('verify-cdc-initial') and runtime_cleanup_facts(tenant, peer['id'], peer['execution']) == ready
            and cdc_capture_binding(tenant, peer['id'], engine, 1, source_table=peer['source']) == bindings[1],
            'CDC Stop did not preserve the peer execution and both target rowsets')
    wait_status(client, peer['execution'], 'running')
    compare(peer['execution'])
    return {'stop_http_status': 200, 'stop_elapsed_ms': elapsed_ms, 'stopped_execution_status': 'cancelled',
            'worker_exit_and_cleanup': receipts, 'connect_shared_topics': shared_after,
            'stopped': {'task_id': selected['id'], 'execution_id': selected['execution'],
                        'before': before[0], 'after': after[0]},
            'peer': {'task_id': peer['id'], 'execution_id': peer['execution'], 'before': before[1], 'after': after[1],
                     'running_after_marker': True, 'marker_target_rows_verified': True},
            'capture_identity_sha256': [
                {key: hashlib.sha256(value.encode()).hexdigest() for key, value in binding.items()} for binding in bindings],
            'stopped_target_rows_retained': True}


def kafka_dlq_state(tenant, task_id):
    require_transfer_fixture(tenant, task_id)
    platform = import_module('scripts.test.execution-retention-readonly-online')
    query = """BEGIN READ ONLY;
SET LOCAL statement_timeout='3s'; SET LOCAL lock_timeout='1s';
SELECT jsonb_build_object(
 'checkpoint', (SELECT jsonb_build_object('apply', t.apply_identity, 'source', s.source_identity,
  'partition', s.partition, 'type', s.position_type, 'version', s.position_version,
  'position', s.position, 'updated_execution', s.updated_execution_id)
  FROM transfer.transfer_tasks t JOIN transfer.sync_states s ON s.task_id=t.id
  WHERE t.id=:'task'::bigint AND t.tenant_id=:'tenant'::bigint AND t.deleted_at IS NULL AND s.partition='0'),
 'letters', COALESCE((SELECT jsonb_agg(jsonb_build_object(
  'identity', d.identity, 'apply', d.apply_identity, 'source', d.source_identity,
  'source_topic', d.source_topic, 'source_partition', d.source_partition, 'source_offset', d.source_offset,
  'source_timestamp', d.source_timestamp, 'payload_topic', d.payload_topic, 'payload_partition', d.payload_partition,
  'payload_offset', d.payload_offset, 'payload_available', d.payload_available, 'error_code', d.error_code,
  'error_category', d.error_category, 'first_execution_id', d.first_execution_id,
  'last_execution_id', d.last_execution_id, 'occurrence_count', d.occurrence_count))
  FROM transfer.dead_letters d WHERE d.tenant_id=:'tenant'::bigint AND d.task_id=:'task'::bigint), '[]'::jsonb));
COMMIT;
"""
    try:
        return json.loads(platform.sql(query, expected_suite=SUITE, postgres_id=os.environ['ADDP_ONLINE_SCAN_POSTGRES_ID'],
                                        variables={'tenant': tenant, 'task': task_id}))
    except (KeyError, OSError, ValueError, RuntimeError, subprocess.SubprocessError):
        raise SuiteError('DLQ control index or checkpoint unavailable') from None


def verify_kafka_dlq_payload(tenant, task_id, execution_id, checkpoint, letter, source, payload):
    schema = 'transfer.dead_letter/v1'
    identity = canonical_uuid(letter['identity'])
    require(checkpoint['apply'] == letter['apply'] and checkpoint['source'] == letter['source']
            and letter['first_execution_id'] == letter['last_execution_id'] == execution_id
            and letter['occurrence_count'] == 1 and letter['payload_available'] is True
            and letter['error_code'] == 'incompatible_field_type' and letter['error_category'] == 'type_conversion',
            'DLQ control row does not bind the exact execution or its record error')
    source_topic, partition, offset = letter['source_topic'], letter['source_partition'], letter['source_offset']
    require((source_topic, partition, offset) == ('continuous_events', '0', 0)
            and (source['topic'], source['partition'], source['offset']) == (source_topic, int(partition), offset),
            'DLQ source record position differs')
    identity_input = uuid.UUID(letter['apply']).bytes
    for field in (letter['source'], partition):
        encoded = field.encode()
        identity_input += struct.pack('>Q', len(encoded)) + encoded
    identity_input += struct.pack('>q', offset)
    computed = str(uuid.UUID(bytes=hashlib.sha1(identity_input, usedforsecurity=False).digest()[:16], version=5))
    require(identity == computed and payload['key'] == identity
            and (payload['topic'], payload['partition'], payload['offset'])
            == (letter['payload_topic'], letter['payload_partition'], letter['payload_offset'])
            and payload['headers'] == [{'key': 'addp-schema', 'value': schema}],
            'DLQ physical payload reference or record identity differs')
    envelope = json.loads(payload['value'])
    expected_source = {'identity': letter['source'], 'topic': source_topic, 'partition': partition, 'offset': offset}
    require(envelope['schema'] == schema and envelope['identity'] == identity
            and (envelope['tenant_id'], envelope['task_id'], envelope['execution_id'], envelope['apply_identity'])
            == (tenant, task_id, execution_id, letter['apply'])
            and {key: envelope['source'].get(key) for key in expected_source} == expected_source,
            'DLQ payload envelope does not bind the expected source and execution')
    stamp = datetime.fromisoformat(letter['source_timestamp'])
    require(datetime.fromisoformat(envelope['source']['timestamp']) == stamp
            and datetime.fromtimestamp(source['timestamp'] / 1000, tz=timezone.utc) == stamp
            and envelope['error']['code'] == letter['error_code'] and envelope['error']['category'] == letter['error_category'],
            'DLQ source timestamp or error identity differs')
    record = envelope['record']
    key = source['key'].encode()
    value = source['value'].encode()
    headers = [(row['key'], row['value'].encode()) for row in source['headers']]
    require(key == base64.b64decode(record['key_base64'], validate=True)
            and value == base64.b64decode(record['value_base64'], validate=True)
            and headers == [(row['key'], base64.b64decode(row['value_base64'], validate=True)) for row in record['headers']],
            'DLQ payload changed source key, value or header bytes')
    return {'identity_sha256': hashlib.sha256(identity.encode()).hexdigest(),
            'record_schema': schema, 'source_partition': int(partition), 'source_offset': offset,
            'payload_partition': payload['partition'], 'payload_offset': payload['offset'],
            'key_sha256': hashlib.sha256(key).hexdigest(), 'value_sha256': hashlib.sha256(value).hexdigest(),
            'value_bytes': len(value), 'headers_sha256': [hashlib.sha256(len(k.encode()).to_bytes(8, 'big') + k.encode() + v).hexdigest()
                                                          for k, v in headers],
            'error_code': letter['error_code'], 'error_category': letter['error_category']}


def verify_kafka_dlq_online(client, foreign, tenant, task_id, other_task_id, execution_id):
    topic = f'__addp_dlq.{tenant}.{task_id}'
    target = 'public.continuous_kafka_graceful_target'

    def committed(offset, target_check):
        def observe():
            state = kafka_dlq_state(tenant, task_id)
            point = state['checkpoint']
            if not point or point['updated_execution'] != execution_id or kafka_checkpoint_offset(point) != offset:
                return None
            ledger = kafka_target_offset(point, target)
            return state if ledger == offset and physical(target_check) else None
        return until(observe)

    def source_record(offset):
        result = subprocess.run(['bash', 'business/scripts/online-continuous-fixture.sh', 'observe-dlq-source', str(offset)],
                                cwd=ROOT, capture_output=True, text=True, timeout=20, check=True)
        return json.loads(result.stdout)

    require(physical('produce-dlq-invalid'), 'DLQ invalid source input was not published')
    invalid = source_record(0)
    require(invalid['key'] == 'fixture-invalid-key' and json.loads(invalid['value']).get('id') == 71
            and len(invalid.get('headers', [])) == 1 and invalid['headers'][0]['key'] == 'fixture',
            'DLQ source record does not match the fixed invalid fixture')
    first = committed(1, 'verify-dlq-target-empty')
    require(len(first['letters']) == 1, 'DLQ needs exactly one control row for the invalid input')
    letter, = first['letters']
    require((letter['payload_topic'], letter['payload_partition']) == (topic, 0)
            and type(letter['payload_offset']) is int and letter['payload_offset'] >= 0,
            'DLQ control index names an unexpected physical topic or partition')
    observed = infra_broker_command('topic', 'consume', topic, '--partitions', '0', '--offset', str(letter['payload_offset']),
                                    '--num', '1', '--format', 'json', as_transfer=True)
    payload = verify_kafka_dlq_payload(tenant, task_id, execution_id, first['checkpoint'], letter, invalid, json.loads(observed))

    require(physical('produce-dlq-valid'), 'DLQ following source input was not published')
    valid = source_record(1)
    require((valid['topic'], valid['partition'], valid['offset'], valid['key']) == ('continuous_events', 0, 1, 'fixture-valid-key')
            and json.loads(valid['value']).get('id') == 72, 'DLQ following record did not match the source fixture')
    last = committed(2, 'verify-dlq-target-valid')
    require(last['letters'] == first['letters'] and (last['checkpoint']['apply'], last['checkpoint']['source'])
            == (letter['apply'], letter['source']), 'DLQ forward progress changed the control or apply identity')

    identity = letter['identity']
    path = f'{OWNER}/task-definitions/{task_id}/dead-letters'
    other = f'{OWNER}/task-definitions/{other_task_id}/dead-letters'
    page = client.request('GET', path, (200,)).payload
    detail_view = client.request('GET', path + '/' + identity, (200,)).payload
    projected = {key: letter[key] for key in ('identity', 'first_execution_id', 'last_execution_id', 'source_topic',
        'source_partition', 'source_offset', 'error_code', 'error_category', 'payload_available', 'occurrence_count')}
    require(page == {'data': [detail_view], 'total': 1, 'page': 1, 'page_size': 20, 'total_pages': 1}
            and set(detail_view) == projected.keys() | {'source_timestamp', 'first_observed_at', 'last_observed_at', 'error_message'}
            and {key: detail_view[key] for key in projected} == projected
            and datetime.fromisoformat(detail_view['source_timestamp']) == datetime.fromisoformat(letter['source_timestamp']),
            'Gateway DLQ list and detail do not match the safe control view')
    assert_safe(detail_view)
    require(bool(detail_view['error_message']) and topic not in json.dumps(detail_view)
            and invalid['key'] not in json.dumps(detail_view), 'Gateway DLQ view exposed private payload facts')
    other_page = client.request('GET', other, (200,)).payload
    require(other_page['total'] == 0 and other_page['data'] == [], 'Gateway DLQ list exposed another task identity')
    for actor, hidden in ((client, other + '/' + identity), (foreign, path), (foreign, path + '/' + identity)):
        rejected = actor.request('GET', hidden, (404,)).payload
        assert_safe(rejected)
        require('identity' not in rejected and 'data' not in rejected and identity not in json.dumps(rejected),
                'Gateway DLQ rejection exposed a control row')

    return {'task_id': task_id, 'other_task_id': other_task_id, 'execution_id': execution_id, **payload,
            'transfer_next_offsets': [1, 2], 'target_next_offsets': [1, 2], 'invalid_absent_from_target': True,
            'following_record_written': True, 'safe_gateway_list_and_detail': True,
            'other_task_list_empty_and_detail_denied': True, 'foreign_list_and_detail_denied': True}


class TransferTopicGrants(REGISTRATION.ExactRecordGrants):
    # Always observe Transfer admission independently of Manager preview.
    read_check_path = '/api/v1/system/engine-access/read-checks/transfer-topic'


def scan_topics(grants, mutate, engine):
    scan = mutate(grants.authorizer, '/api/v1/meta/scan/run/manual',
                  {'engine_id': engine, 'scan_depth': 'deep', 'trigger_type': 'manual', 'force': True}, (201,))
    scan_id = canonical_uuid(scan.get('execution_id'))

    def ready():
        item = grants.authorizer.request('GET', f'/api/v1/meta/executions/{scan_id}', (200,)).payload
        require(item.get('triggered_by') == int(grants.operator), 'Kafka source scan lost its preparing User')
        require(item.get('status') not in {'failed', 'cancelled', 'timeout'}, 'Kafka topic scan failed')
        return item.get('status') == 'success'

    until(ready)
    return scan_id


def prepare_topic_source(grants, mutate, engine):
    scan_topics(grants, mutate, engine)
    grants.grant(engine, None, 'continuous_events', 'topic', namespace_term='service')


def kafka_preview(client, locator, count, *, future=False):
    query = urllib.parse.urlencode({'locator': locator, 'page': 1, 'page_size': 20})
    response = client.request('GET', '/api/v1/manager/preview?' + query, (200,) if count else (403,))
    if not count:
        require('data' not in response.payload and 'rows' not in response.payload, 'denied Kafka preview returned content')
        return response.status
    data = response.payload['data']
    rows = data['rows']
    require(data.get('preview_kind') == 'event_stream_topic' and len(rows) == count, 'Kafka sample size or kind differs')
    for offset, row in enumerate(sorted(rows, key=lambda row: row['offset'])):
        label = 'future' if future else str(offset + 1)
        require(row['partition'] == '0' and row['offset'] == offset and
                row['value'] == {'id': 9 if future else offset + 1, 'label': 'business-value-sentinel-' + label},
                'Kafka message identity or value differs')
    return response.status


def kafka_grant_position(tenant, task_id, execution, count):
    point = kafka_dlq_state(tenant, task_id)['checkpoint']
    if not point or point['updated_execution'] != execution or kafka_checkpoint_offset(point) != count:
        return None
    if kafka_target_offset(point, 'public.continuous_kafka_target') != count or not physical(f'verify-grant-{count}'):
        return None
    return point


def check_kafka_rule(grants, engine, rule=None):
    page = grants.authorizer.request('GET', f'/api/v1/system/engines/{engine}/access_grants', (200,)).payload
    count = int(rule is not None)
    require(page['total'] == len(page['data']) == count, 'Kafka fixture has unexpected Grant count')
    if rule:
        row, = page['data']
        require(row.get('grant_count') == 1 and row.get('request_id') == rule['request_id']
                and row.get('catalog_path') == rule['target'] and row.get('action') == 'read'
                and row.get('recipient_type') == 'user' and row.get('recipient_id') == grants.recipient
                and row.get('node_recursive') is rule.get('node_recursive'), 'Kafka rule differs')


def verify_kafka_grants(grants, engine, pg, tenant, create, launch, mutate, report, checkpoint):
    client = grants.consumer
    evidence = report['kafka_grants'] = {'rounds': [], 'scan_ids': []}
    base = f'/api/v1/system/engines/{engine}/access_grants'
    primary = grants.target(engine, None, 'continuous_events', 'topic', 'service')
    future = grants.target(engine, None, 'future.events', 'topic', 'service')
    root = dict(primary, segments=primary['segments'][:1])
    locators = {}

    def discover(names):
        rows = client.request('GET', f'/api/v1/meta/engines/{engine}/items', (200,), response_type=list).payload
        require(sorted(row['full_name'] for row in rows) == sorted(names), 'Kafka visible topics differ')
        for row in rows:
            name = row['full_name']
            item = API.require_positive_int(row, 'id')
            locator = f'addp://engine/{engine}/path/{name}?type=topic&item_id={item}'
            require(row['item_type'] == 'topic' and locators.setdefault(name, locator) == locator,
                    'Kafka topic identity changed')

    def issue_engine():
        check_kafka_rule(grants, engine)
        deadline = datetime.now(timezone.utc).replace(microsecond=0) + timedelta(seconds=90)
        entry = dict(request_id=str(uuid.uuid4()), target=root, node_recursive=True, expires_at=deadline.isoformat())
        evidence['rounds'].append(entry)
        checkpoint()
        body = dict(request_id=entry['request_id'], catalog_path=root, action='read', node_recursive=True,
                    recipient_type='user', recipient_id=grants.recipient, expiry_mode='at_time',
                    expires_at=entry['expires_at'], reason='Disposable Kafka engine read acceptance')
        receipt = mutate(grants.authorizer, base, body, (201,))
        require(all(receipt.get(k) == v for k, v in body.items() if k not in ('expires_at', 'reason'))
                and datetime.fromisoformat(receipt['expires_at'].replace('Z', '+00:00')) == deadline
                and receipt.get('engine_id') == str(engine) and receipt.get('operator_principal_id') == grants.operator
                and receipt.get('approval_mode') == 'independent' and receipt.get('node_recursive') is True
                and not any(receipt.get(k) for k in ('item_fingerprint', 'boundary_hash', 'revocation')),
                'Kafka engine Grant receipt differs')
        entry['confirmed'] = True
        check_kafka_rule(grants, engine, entry)
        return deadline

    def replay_body(end, name):
        return {'ranges': [{'partition': '0', 'start_offset': 0, 'end_offset': end}],
                'target': {'parent_locator': f'addp://engine/{pg}/path/public?type=schema', 'name': name}}

    def close_exact(row, response, visibility):
        if visibility is None:
            require(response.status == 200 and response.payload.get('revoked_request_ids') == [row['request_id']]
                    and response.payload.get('request_id') == row['request_id'], 'Kafka exact revocation differs')

    check_kafka_rule(grants, engine)
    evidence['scan_ids'].append(scan_topics(grants, mutate, engine))
    require(physical('produce-grant-1'), 'Kafka initial publish failed')
    grants.grant(engine, None, 'continuous_events', 'topic', namespace_term='service')
    task_id = create('kafka')
    evidence['task_id'] = task_id
    task_path = f'{OWNER}/task-definitions/{task_id}'
    previous = None
    for count in (1, 2):
        if count == 1:
            entry = dict(grants.pending[0])
            evidence['rounds'].append(entry)
            check_kafka_rule(grants, engine, entry)
            discover(['continuous_events'])
        else:
            deadline = issue_engine()
            entry = evidence['rounds'][-1]
            require(physical('produce-grant-future'), 'Kafka new topic publish failed')
            evidence['scan_ids'].append(scan_topics(grants, mutate, engine))
            discover(['continuous_events', 'future.events'])
            grants.observe(primary, True)
            grants.observe(future, True)
            entry['new_topic_http'] = kafka_preview(client, locators['future.events'], 1, future=True)
            check_kafka_rule(grants, engine, entry)
        entry['preview_http'] = kafka_preview(client, locators['continuous_events'], count)
        execution = entry['execution_id'] = launch(task_id, 'start' if count == 1 else 'resume')
        point = until(lambda: kafka_grant_position(tenant, task_id, execution, count))
        if previous:
            until(lambda: detail(client, execution)['records_written'] == 1,
                  timeout_message='Kafka resume lost committed position')
            require(previous['apply'] == point['apply'] and previous['source'] == point['source']
                    and previous['updated_execution'] != execution, 'Kafka resume lost original identity')
        entry.update(next_offset=count, target_rows=count, task_id=task_id)
        result = mutate(client, task_path + '/replay', replay_body(count, f'continuous_replay_{count}'), (202,))
        replay = entry['replay_execution_id'] = canonical_uuid(result['execution_id'])
        report['executions'].append(replay)
        checkpoint()
        replay_result = wait_status(client, replay, 'success')
        require(replay_result.get('records_read') == count and replay_result.get('records_written') == count,
                'Kafka replay did not process the requested range')
        require(physical(f'verify-grant-replay-{count}') and
                kafka_grant_position(tenant, task_id, execution, count) == point, 'Kafka replay changed main position or rows')
        require(detail(client, execution)['status'] == 'running', 'Kafka execution stopped before Grant loss')
        entry['replayed_rows'] = count
        checkpoint()
        if count == 1:
            grants.cleanup(on_revocation=close_exact)
            entry['close_http'] = 200
        else:
            require(datetime.now(timezone.utc) < deadline, 'Kafka expiry preceded the running baseline')
            until(lambda: datetime.now(timezone.utc) >= deadline)
        require(physical(f'produce-grant-{count + 1}'), 'Kafka denial marker failed')
        failure = wait_status(client, execution, 'failed')
        require(failure.get('error_details', {}).get('code') == 'transfer_topic_read_denied'
                and client.request('GET', task_path, (200,)).payload['desired_state'] == 'paused',
                'Kafka Worker did not pause on current read denial')
        if count == 2:
            reply = mutate(grants.authorizer, f"{base}/{entry['request_id']}/revoke",
                           {'reason': 'Verify natural Kafka expiry'}, (409,))
            require(reply.get('error_code') == 'engine_access_grant_expired', 'Kafka Grant did not expire naturally')
            entry['close_http'] = 409
            grants.observe(future, False)
        check_kafka_rule(grants, engine)
        grants.observe(primary, False)
        discover([])
        entry['denied_previews'] = {name: kafka_preview(client, locator, 0) for name, locator in locators.items()}
        before = {item['execution_id'] for item in history(client, task_id)}
        for action, body in [('start', None), ('resume', None), ('replay', replay_body(count, f'denied_replay_{count}'))]:
            mutate(client, task_path + '/' + action, body, (403,))
        require({item['execution_id'] for item in history(client, task_id)} == before
                and kafka_grant_position(tenant, task_id, execution, count) == point,
                'Kafka denial created work or advanced a checkpoint')
        entry.update(denial_code='transfer_topic_read_denied', paused=True, admission_denied=['start', 'resume', 'replay'],
                     frozen_next_offset=count)
        previous = point
        checkpoint()
    report['checks'].append('kafka_exact_revocation_and_engine_expiry')


def cleanup_kafka_engine(grants, engine, evidence):
    for entry in evidence.get('rounds', []):
        if entry.get('node_recursive') and 'close_http' not in entry:
            reply = grants.authorizer.request('POST',
                f"/api/v1/system/engines/{engine}/access_grants/{entry['request_id']}/revoke",
                (200, 404, 409), {'reason': 'Cleanup disposable Kafka acceptance'})
            require((reply.status == 200 and reply.payload.get('revoked_request_ids') == [entry['request_id']])
                    or (reply.status == 409 and reply.payload.get('error_code') == 'engine_access_grant_expired')
                    or (reply.status == 404 and not entry.get('confirmed')), 'Kafka engine cleanup not confirmed')
            entry['cleanup_http'] = reply.status
    check_kafka_rule(grants, engine)
    evidence['active_grants'] = 0


def run_suite(client, denied, foreign, peer, reader, admin, login, tenant, run_id, pg, kafka, report, checkpoint, faults, *, preparer):
    report.update(schema_version='addp.online-suite/v1', suite=SUITE, run_id=run_id, tenant_id=str(tenant),
                  result='failed', checks=[], resources=[], executions=[], cleanup='not_started',
                  history_cleanup='pending_deployment_destruction', uncertain_mutation=False)
    tasks = []
    scenario_failed = False
    continuous_case = os.environ.get('ADDP_ONLINE_CONTINUOUS_CASE', 'full')
    hard_task = None
    graceful = None
    topic_grants = None
    source_grants = []

    def grant_source(names, expires_at=None):
        def remember(engine, request_id, path):
            source_grants.append((engine, request_id, path, expires_at))
        REGISTRATION.initialize_exact_record_read_grants(
            preparer, client, tenant, [(pg, 'schema', 'public', name) for name in names],
            scan_preparation=True, cdc_target_approval=True, observe_manager_read=False,
            catalog_items=lambda path: client.request('GET', path, (200,), response_type=list).payload,
            on_pending=remember, expires_at=expires_at)

    def revoke_sources():
        receipts = []
        for engine, request_id, _, deadline in list(source_grants):
            expired = deadline is not None and datetime.now(timezone.utc) >= deadline
            expected = (409,) if expired else (200, 404)
            receipt = mutate(preparer, f'/api/v1/system/engines/{engine}/access_grants/{request_id}/revoke',
                             {'reason': 'Disposable CDC source authorization acceptance'}, expected)
            if expired:
                require(receipt.get('error_code') == 'engine_access_grant_expired',
                        'timed source Grant cleanup did not confirm natural expiry')
            source_grants[:] = [entry for entry in source_grants if entry[1] != request_id]
            receipts.append(receipt)
        return receipts

    def phase(name):
        require(name in PHASES, 'invalid continuous acceptance phase')
        report['phase'] = name
        checkpoint()

    def mutate(actor, path, body=None, expected=(200,), *, method='POST'):
        report['uncertain_mutation'] = True
        checkpoint()
        response = actor.request(method, path, expected, body).payload
        report['uncertain_mutation'] = False
        checkpoint()
        return response

    def create(kind):
        name = f'online-{run_id}-{kind}'
        result = mutate(client, f'{OWNER}/task-definitions',
                        {'name': name, 'task_type': 'sync', 'enabled': False, 'auto_scan_metadata': kind != 'kafka-graceful',
                         'batch_size': 1000 if kind in CDC_TASK_KINDS else 100, 'config': task_config(kind, pg, kafka)}, (201,))
        task_id = API.require_positive_int(result, 'id')
        API.assert_tenant(result, tenant, 'continuous task')
        tasks.append((task_id, kind, name))
        report['resources'].append(f'{OWNER}/task-definitions/{task_id}')
        checkpoint()
        if kind in CDC_TASK_KINDS:
            source = 'continuous_scan_sibling' if kind == 'cdc-peer' else 'continuous_source'
            if not any(path['segments'][-1]['name'] == source for _, _, path, _ in source_grants):
                grant_source([source])
            approve_cdc_target(preparer, tenant, task_id, pg, task_config(kind, pg, kafka)['target']['name'])
        return task_id

    def launch(task_id, action='start', *, http_timeout=None):
        actor = client if http_timeout is None else API.GatewayClient(client.base_url, client.token, http_timeout)
        result = mutate(actor, f'{OWNER}/task-definitions/{task_id}/{action}')
        if action == 'resume':
            result = result.get('execution', {})
        execution_id = canonical_uuid(result.get('execution_id'))
        assert_projection(result, execution_id)
        report['executions'].append(execution_id)
        checkpoint()
        wait_status(client, execution_id, 'running')
        return execution_id

    def compare(execution_id, terminal=None):
        owner = events(client, f'{OWNER}/executions', execution_id)
        generic = events(client, MONITOR, execution_id)
        lifecycle_events(owner, terminal)
        require(owner == generic, 'Owner and Monitor event facts differ')
        projected = client.request('GET', f'{MONITOR}/{execution_id}', (200,)).payload
        assert_projection(projected, execution_id, monitor=True, tenant=tenant)
        assert_safe(client.request('GET', f'{OWNER}/executions/{execution_id}/progress', (200,)).payload)
        return owner

    try:
        phase('source_scan')
        # Scan physical PostgreSQL facts through Meta; no fabricated catalog/task/runtime rows.
        preparing_principal, _ = REGISTRATION.source_grant_participants(preparer, client, tenant, scan_preparation=True, cdc_target_approval=True)
        scan = mutate(preparer, '/api/v1/meta/scan/run/manual',
                      {'engine_id': pg, 'scan_depth': 'deep', 'trigger_type': 'manual', 'force': True}, (201,))
        formal_source_scan_id = canonical_uuid(scan.get('execution_id'))
        def scanned():
            item = preparer.request('GET', f'/api/v1/meta/executions/{formal_source_scan_id}', (200,)).payload
            require(item.get('triggered_by') == int(preparing_principal), 'source scan lost its preparing User')
            require(item.get('status') not in {'failed', 'cancelled', 'timeout'}, 'physical source metadata scan failed')
            return item.get('status') == 'success'
        until(scanned)
        if continuous_case == 'kafka-topic-grants':
            phase('kafka_initial')
            report['target_scan_id'] = formal_source_scan_id
            def pending(rows):
                report['pending_topic_grants'] = list(rows)
                checkpoint()
            topic_grants = TransferTopicGrants(preparer, client, tenant, action='read', on_change=pending,
                                               scan_preparation=True, cdc_target_approval=True)
            verify_kafka_grants(topic_grants, kafka, pg, tenant, create, launch, mutate, report, checkpoint)
            phase('cleanup')
            return
        for actor in (client, peer):
            actor.request('GET', f'/api/v1/meta/executions/{formal_source_scan_id}', (404,))
        report['source_scan_preparation'] = {'execution_id': formal_source_scan_id,
            'principal_id': preparing_principal, 'consumer_read_denied': True, 'peer_read_denied': True}
        report['checks'].append('formal_source_catalog_scan')
        if continuous_case == 'mysql-target':
            phase('cdc_initial')
            grant_source(['continuous_source'])
            mysql_target_lifecycle(client, peer, preparer, tenant, run_id, pg, tasks, mutate, launch, report, checkpoint,
                                   revoke_sources, lambda expires_at=None: grant_source(['continuous_source'], expires_at), create)
            phase('cleanup')
            return
        if continuous_case in {'pg-source-grant-expiry', 'pg-source-system-outage', 'pg-source-grant-revocation'}:
            phase('cdc_initial')
            verify_postgres_source_lease(client, tenant, pg, create, launch, mutate, phase, grant_source,
                                         revoke_sources, report, checkpoint,
                                         continuous_case=continuous_case)
            phase('cleanup')
            return
        phase('source_catalog')
        report['source_catalog_baseline'] = {}
        catalog, boundary = read_scan_catalog(pg, tenant, evidence=report['source_catalog_baseline'])
        API.wait_meta_scan_tick([boundary['sibling'], *boundary['ancestors']])
        require(all(f'continuous_{kind}_target' not in catalog for kind in ('kafka', 'cdc')),
                'automatic scan requires a target absent from the baseline catalog')
        report['precise_scan_scope'] = {'sibling_item_id': boundary['sibling']['id'],
            'ancestor_nodes_verified': len(boundary['ancestors']), 'scans': [], 'target_only_verified': False}
        def target_scan(kind, fields={'id', 'label'}):
            return wait_target_scan(pg, tenant, f'continuous_{kind}_target', fields, boundary)
        if continuous_case in {'full', 'infra-broker-dlq'}:
            topic_grants = TransferTopicGrants(preparer, client, tenant, action='read',
                                               scan_preparation=True, cdc_target_approval=True)
            prepare_topic_source(topic_grants, mutate, kafka)
        if continuous_case == 'infra-broker-dlq':
            report['infra_broker_dlq'] = {'provider': os.environ['ADDP_INFRA_MESSAGE_PROVIDER'],
                                          'source_commit': os.environ['GITHUB_SHA'],
                                          'broker_image': selected_infra_broker_image()}
            phase('kafka_initial')
            task_id = create('kafka-graceful')
            other_task_id = create('kafka')
            execution = launch(task_id)
            phase('kafka_record_failure')
            report['infra_broker_dlq'].update(verify_kafka_dlq_online(
                client, foreign, tenant, task_id, other_task_id, execution))
            compare(execution)
            report['checks'].append('real_dlq_exact_payload_safe_projection_and_contiguous_progress')
            phase('kafka_graceful')
            mutate(client, f'{OWNER}/task-definitions/{task_id}/stop')
            wait_status(client, execution, 'cancelled')
            compare(execution, 'cancelled')
            require(len(kafka_dlq_state(tenant, task_id)['letters']) == 1 and kafka_dlq_exists(tenant, task_id)
                    and physical('verify-dlq-target-valid'),
                    'ordinary Stop changed the retained DLQ or its target rows')
            report['infra_broker_dlq']['retained_after_stop'] = True
            graceful = (tenant, task_id, execution)
            phase('cleanup')
            return
        if continuous_case == 'infra-broker-graceful-stop':
            phase('cdc_initial')
            cases = []
            for kind, source, initial_probe in (('cdc', 'continuous_source', 'verify-cdc-initial'),
                                                 ('cdc-peer', 'continuous_scan_sibling', 'verify-cdc-peer-initial')):
                task_id = create(kind)
                execution = launch(task_id, http_timeout=60)
                until(lambda: physical(initial_probe))
                cases.append({'id': task_id, 'execution': execution, 'source': source, 'name': tasks[-1][2]})
            report['infra_broker_cdc'] = {'provider': os.environ['ADDP_INFRA_MESSAGE_PROVIDER'],
                                          'source_commit': os.environ['GITHUB_SHA'],
                                          'broker_image': selected_infra_broker_image()}
            phase('cdc_stop')
            report['cdc_graceful_stop'] = verify_cdc_graceful_stop(client, mutate, compare, tenant, pg, *cases)
            report['checks'].append('cdc_graceful_worker_exit_precedes_owned_capture_cleanup_and_peer_keeps_syncing')
            phase('cleanup')
            return
        if continuous_case == 'infra-broker-providers':
            phase('cdc_initial')
            task_id = create('cdc')
            initial = launch(task_id)
            until(lambda: physical('verify-cdc-initial'))
            def record_broker(**facts):
                report.setdefault('infra_broker_cdc', {'provider': os.environ['ADDP_INFRA_MESSAGE_PROVIDER'],
                                                       'source_commit': os.environ['GITHUB_SHA']}).update(facts)
                checkpoint()
            recovered, broker_binding = verify_cdc_broker_resume(
                client, tenant, task_id, pg, initial, faults, compare, phase, record_broker)
            report['executions'].append(recovered)
            report['checks'].append('selected_infra_broker_cdc_native_submission_retained_offset_recovery')
            phase('cdc_stop')
            hard_task = task_id
            report['cdc_hard_exit'] = verify_cdc_hard_exit_stop(
                client, mutate, tenant, task_id, pg, tasks[-1][2], broker_binding, initial, recovered)
            report['checks'].append('cdc_unconfirmed_original_invocation_blocks_capture_cleanup')
            phase('cleanup')
            return
        phase('kafka_initial')
        kafka_task = create('kafka')
        initial = launch(kafka_task)
        require(physical('produce-initial'), 'business Kafka input failed')
        until(lambda: physical('verify-kafka-initial'))
        until(lambda: any(e['kind'] == 'progress' and e['counters'].get('records_written', 0) >= 2
                          for e in events(client, f'{OWNER}/executions', initial)))
        lifecycle_events(events(client, f'{OWNER}/executions', initial))
        kafka_scan = target_scan('kafka')
        report['precise_scan_scope']['scans'].append({'phase': 'kafka_initial_prepare', **kafka_scan})
        report['checks'].append('kafka_physical_initial_commit_and_events')
        phase('kafka_visibility')
        invisible(denied, initial, 403, 404)
        invisible(foreign, initial, 404, 404)
        report['hidden_monitor_totals'] = {'monitor_only': hidden_monitor_total(denied),
                                           'foreign_tenant': hidden_monitor_total(foreign)}
        report['checks'].append('monitor_list_and_total_hide_inaccessible_executions')
        denied.request('GET', f'{OWNER}/task-definitions/{kafka_task}/executions', (403,))
        hidden = foreign.request('GET', f'{OWNER}/executions?task_id={kafka_task}', (200,)).payload
        require(hidden.get('total') == 0 and hidden.get('data') == [], 'foreign history total leaked')
        for actor in (peer, reader):
            assert_projection(actor.request('GET', f'{MONITOR}/{initial}', (200,)).payload, initial, monitor=True, tenant=tenant)
            lifecycle_events(events(actor, f'{OWNER}/executions', initial))
        report['checks'].append('owner_permissions_foreign_tenant_and_peer_history')

        def browser_progress():
            def publish():
                require(physical('produce-after-recovery'), 'browser committed progress fixture failed')
                until(lambda: physical('verify-kafka-recovered'))
                until(lambda: any(e['kind'] == 'progress' and e['counters'].get('records_written', 0) == 4
                                  for e in events(client, f'{OWNER}/executions', initial)))

            pagination = {}
            observed = events(client, MONITOR, initial, after_first=publish, evidence=pagination)
            require(pagination['page_count'] >= 2 and pagination['last_cursor'] > pagination['first_cursor'],
                    'live pagination did not advance after a real Worker commit')
            require(observed == compare(initial), 'live pagination differs from settled Owner and Monitor facts')
            report['live_event_pagination'] = pagination
            report['checks'].append('live_monitor_cursor_matches_settled_owner_events')
            checkpoint()

        def browser_finish():
            nonlocal hard_task
            phase('worker_recovery')
            hard_task = kafka_task
            report['worker_fault'] = faults.kill_worker_and_replace()
            checkpoint()

        phase('kafka_browser')
        report['browser_live'] = run_browser('live', [initial], report['consumer_identity'],
                                             run_id, faults.secret, browser_progress, finish=browser_finish)
        expired = wait_status(client, initial, 'failed')
        require(expired.get('error_details', {}).get('code') == 'lease_expired' and
                client.request('GET', f'{MONITOR}/{initial}', (200,)).payload.get('error_details', {}).get('category') == 'coordinator_lost', 'lease failure lost its stable cause')
        frozen = compare(initial, 'failed')
        def recovered():
            return next((item for item in history(client, kafka_task)
                         if item['metadata'].get('recovered_from_execution_id') == initial
                         and item['status'] == 'running'), None)
        recovery = until(recovered)
        recovery_id = canonical_uuid(recovery['execution_id'])
        require(recovery_id != initial and recovery['metadata'].get('recovery_reason') == 'lease_expired',
                'recovery must create a new execution UUID with a stable reason')
        report['executions'].append(recovery_id)
        require(physical('produce-after-recovery'), 'Kafka recovery input failed')
        until(lambda: physical('verify-kafka-recovered'))
        until(lambda: any(e['kind'] == 'progress' and e['counters'].get('records_written', 0) > 0
                          for e in events(client, f'{OWNER}/executions', recovery_id)))
        require(events(client, f'{OWNER}/executions', initial) == frozen, 'old execution accepted events after recovery')
        require(target_scan('kafka') == kafka_scan, 'Worker recovery repeated the initial target scan')
        report['checks'].append('real_worker_sigkill_lease_expiry_new_uuid_committed_resume')
        phase('kafka_record_failure')
        mutate(client, f'{OWNER}/task-definitions/{kafka_task}/pause')
        wait_status(client, recovery_id, 'cancelled')
        compare(recovery_id, 'cancelled')
        resumed = launch(kafka_task, 'resume')
        require(resumed not in {initial, recovery_id}, 'manual resume reused an execution identity')
        # Supply a valid update to witness committed progress in this new execution, then a bad record.
        require(physical('produce-after-recovery'), 'Kafka resumed input failed')
        until(lambda: any(e['kind'] == 'progress' and e['counters'].get('records_written', 0) > 0
                          for e in events(client, f'{OWNER}/executions', resumed)))
        require(physical('produce-invalid'), 'Kafka invalid-record fixture failed')
        failed = wait_status(client, resumed, 'failed')
        mutate(client, f'{OWNER}/task-definitions/{kafka_task}/stop')
        compare(resumed, 'failed')
        require(failed.get('error_details', {}).get('category') in {'execution_failed', 'invalid_input'},
                'record failure lost its safe cause category')
        require(failed.get('error_details', {}).get('code') == 'missing_source_key'
                and client.request('GET', f'{MONITOR}/{resumed}', (200,)).payload.get('error_details', {}).get('code') == 'missing_source_key',
                'record failure lost its stable code in Owner or Monitor')
        require(target_scan('kafka') == kafka_scan, 'manual resume or ordinary events repeated the initial target scan')
        report['checks'].append('kafka_pause_resume_and_record_failure_without_samples')
        report['browser_recovery'] = run_browser('recovery', [initial, recovery_id, resumed],
                                                 report['consumer_identity'], run_id, faults.secret)
        # A hung owner must not cause Monitor to release previously readable facts.
        def owner_unavailable():
            response = client.request('GET', f'{MONITOR}/{initial}', (502, 503))
            assert_safe(response.payload)
            require('execution_id' not in response.payload, 'unavailable Owner leaked an execution')
        phase('owner_unavailable')
        faults.stop_owner_during(owner_unavailable)
        compare(initial, 'failed')
        report['checks'].append('owner_unavailable_fail_closed')
        phase('reader_revocation')
        def revoke_reader():
            report['cursor_revocation'] = revoke(reader, admin, login, tenant, initial, mutate)
            checkpoint()
        report['browser_revocation'] = run_browser('revocation', [initial], report['reader_identity'],
            run_id, faults.secret, revoke_reader)
        report['checks'].append('revoked_token_and_fresh_monitor_only_reader_denied')
        report['checks'].append('real_event_pages_saved_cursor_and_revoked_list_total')
        phase('kafka_hard_delete')
        report['kafka_hard_exit'] = verify_kafka_hard_delete(client, tenant, kafka_task, initial)
        report['checks'].append('hard_exit_delete_refused_without_dlq_dispatch')

        phase('kafka_graceful')
        graceful_task = create('kafka-graceful')
        graceful_execution = launch(graceful_task)
        until(lambda: kafka_dlq_exists(tenant, graceful_task))
        until(lambda: any(event['kind'] == 'progress' and event['counters'].get('records_written', 0) > 0
                          for event in events(client, f'{OWNER}/executions', graceful_execution)))
        mutate(client, f'{OWNER}/task-definitions/{graceful_task}/stop')
        wait_status(client, graceful_execution, 'cancelled')
        graceful = (tenant, graceful_task, graceful_execution)

        phase('cdc_initial')
        cdc_task = create('cdc')
        cdc = launch(cdc_task)
        until(lambda: physical('verify-cdc-initial'))
        cdc_scan = target_scan('cdc')
        report['precise_scan_scope']['scans'].append({'phase': 'cdc_snapshot_completed', **cdc_scan})
        phase('cdc_owner_outage')
        report['browser_owner_unavailable'] = run_browser('owner_unavailable', [initial, cdc],
            report['consumer_identity'], run_id, faults.secret, faults=faults)
        compare(initial, 'failed')
        require(detail(client, cdc).get('status') == 'running', 'Owner outage stopped the continuous execution')
        compare(cdc)
        report['checks'].append('real_owner_outage_browser_clears_and_recovers_without_grant_cache')
        original_cdc = cdc
        def observe_cdc_page(browser_phase, sample):
            context = {key: sample[key] for key in ('task_id', 'generation', 'desired_state')}
            context.update(engine_id=pg, **{key: sample['buffer'][key] for key in ('committed_offset', 'latest_offset', 'lag_offsets')})
            return run_browser(browser_phase, [sample['execution_id']], report['consumer_identity'], run_id, faults.secret, cdc=context)
        cdc, report['cdc_task_monitoring'] = verify_cdc_task_monitoring(
            client, cdc_task, tenant, pg, original_cdc, launch, mutate, phase, observe_cdc_page)
        compare(original_cdc, 'cancelled')
        until(lambda: any(e['kind'] == 'progress' and e['counters'].get('records_written', 0) >= 3
                          for e in events(client, f'{OWNER}/executions', cdc)))
        report['checks'].append('cdc_task_slot_wal_delay_and_paused_backlog_resume')
        report['checks'].append('cdc_task_monitoring_browser_initial_pause_resume')
        require(target_scan('cdc') == cdc_scan, 'ordinary CDC events repeated the initial target scan')
        require(target_scan('kafka') == kafka_scan, 'CDC scans changed the Kafka sibling target')
        require(physical('alter-cdc'), 'CDC additive schema fixture failed')
        blocked = wait_status(client, cdc, 'failed')
        require(blocked.get('error_details', {}).get('code') == 'schema_change_blocked', 'CDC schema drift did not block')
        compare(cdc, 'failed')
        read_unchanged_scan_catalog(pg, tenant, boundary)
        API.wait_meta_scan_tick([cdc_scan])
        initiating_user = report['consumer_identity']['principal_id']
        approving_user = report['peer_identity']['principal_id']
        phase('cdc_approval')
        path, approval, scan_id = apply_cdc_schema_approval(peer, cdc_task, cdc, mutate, initiator=client,
            initial_scan_id=formal_source_scan_id, initial_reader=preparer, initial_principal=preparing_principal,
            initiator_id=initiating_user, approver_id=approving_user)
        migrated = target_scan('cdc', {'id', 'label', 'scan_extra'})
        require(migrated['scanned_at'] != cdc_scan['scanned_at'], 'approval reused old target metadata')
        report['precise_scan_scope']['scans'].append({'phase': 'cdc_schema_approval',
            'metadata_scan_execution_id': scan_id, **migrated})
        API.wait_meta_scan_tick([migrated])
        repeated = mutate(client, path + '/approve', approval)
        require(repeated.get('metadata_scan_attempt') == 1 and repeated.get('metadata_scan_execution_id') == scan_id,
                'repeated approval submitted another scan')
        require(assert_schema_scan_origin(client, peer, scan_id, approving_user).get('status') == 'success',
                'repeated approval changed the completed scan')
        report['schema_approval_ownership'] = {'initiator_principal_id': initiating_user,
            'approver_principal_id': approving_user, 'original_execution_id': cdc,
            'initial_scan_execution_id': formal_source_scan_id, 'approval_scan_execution_id': scan_id,
            'bidirectional_read_isolation_verified': True, 'original_execution_actor_preserved': True,
            'repeat_by_initiator_preserves_approver': True}
        report['checks'].append('cdc_distinct_approver_scan_origin_and_bidirectional_read_isolation')
        phase('cdc_resume')
        approve_cdc_target(preparer, tenant, cdc_task, pg, 'continuous_cdc_target')
        client.request('PUT', f'{OWNER}/task-definitions/{cdc_task}/cdc-source-authorization', (204,))
        cdc_resumed = launch(cdc_task, 'resume')
        require(cdc_resumed != cdc and detail(client, cdc_resumed).get('trigger_by') == int(initiating_user),
                'schema approval resume reused execution identity or changed its User')
        until(lambda: physical('verify-cdc-altered'))
        until(lambda: any(e['kind'] == 'progress' and e['counters'].get('records_written', 0) > 0
                          for e in events(client, f'{OWNER}/executions', cdc_resumed)))
        require(target_scan('cdc', {'id', 'label', 'scan_extra'}) == migrated,
                'CDC resume or repeated approval repeated metadata scanning')
        require(target_scan('kafka') == kafka_scan, 'approval scan changed the Kafka sibling target')
        report['checks'].append('cdc_additive_approval_target_scan_and_committed_resume')
        report['precise_scan_scope']['target_only_verified'] = True
        report['checks'].append('initial_scans_preserve_sibling_and_ancestors')
        name = next(name for task, kind, name in tasks if task == cdc_task)
        def observe_alert_page(browser_phase, execution_id, binding):
            if CDC_ALERT_BROWSER_PHASES[browser_phase][1] == 'open':
                report['uncertain_mutation'] = True
                checkpoint()
            receipt = run_browser(browser_phase, [execution_id], report['consumer_identity'], run_id,
                                  faults.secret, alert_observation=binding)
            if CDC_ALERT_BROWSER_PHASES[browser_phase][1] == 'open':
                report['uncertain_mutation'] = False
                checkpoint()
            return receipt
        phase('cdc_risk')
        cdc_paused = verify_cdc_risk_closure(client, tenant, cdc_task, pg, cdc_resumed, name, run_id,
                                            mutate, create, launch, report, checkpoint, faults.rebuild_monitor, observe_alert_page)
        report['cdc_task_metric_history'] = verify_cdc_metric_history(client, cdc_task, report['cdc_risk_closure']['generation'])
        report['checks'].append('cdc_task_metric_history_safe_generation_backlog_growth_recovery_wal_delay')
        report['browser_cdc_history'] = run_browser('cdc_history', [cdc_paused], report['consumer_identity'], run_id, faults.secret,
            metric_history={'task_id': cdc_task, 'generation': report['cdc_risk_closure']['generation'],
                            'gap_timestamp': report['cdc_risk_closure']['performance']['history_gap']['timestamp']})
        report['checks'].append('cdc_history_chart_real_growth_zero_and_fault_gap')
        report['checks'].append('cdc_performance_warning_trigger_missing_hold_recovery_signed_delivery')
        report['checks'].append('cdc_pretrigger_pause_empty_lifecycle_and_complete_resumed_windows')
        report['checks'].append('cdc_evaluator_rebuilt_while_paused_then_complete_new_windows_and_delivery')
        report['checks'].append('cdc_tenant_alert_pages_open_ack_unknown_resolve_and_delivery_match_api')
        report['checks'].append('cdc_capture_failure_tenant_alert_pages_ack_unknown_recovery_and_delivery_match_api')
        report['checks'].append('cdc_recovery_loss_tenant_alert_pages_ack_unknown_confirmed_close_and_delivery_match_api')
        report['checks'].append('cdc_optional_backlog_300s_pause_missing_hold_60s_recovery_signed_delivery')
        report['checks'].append('cdc_loss_alert_trigger_unknown_ack_close_signed_delivery_and_task_rebuild')
        phase('cdc_stop')
        wait_status(client, cdc_paused, 'cancelled')
        compare(cdc_paused, 'cancelled')
        require(physical('verify-clean'), 'CDC capture resources survived confirmed stop')
        stopped_capture = client.request('GET', f'{OWNER}/task-definitions/{cdc_task}', (200,)).payload.get('capture') or {}
        require(stopped_capture.get('status') == 'stopped' and all(field in stopped_capture and stopped_capture[field] is None
                for field in ('postgresql_observation', 'delay_observation', 'buffer_observation')),
                'CDC stopped generation retained current observations')
        report['cdc_task_monitoring']['stopped_current_samples_cleared'] = True
        report['checks'].append('cdc_snapshot_update_delete_insert_safe_events_and_confirmed_cleanup')
        # The existing Transfer deployment also runs its bounded worker. Exercise
        # a real owner timer, then pause before the next tick while this run drains.
        require('continuous_scheduled_target' not in read_unchanged_scan_catalog(pg, tenant, boundary),
                'scheduled target must be absent from the baseline catalog')
        phase('scheduled_create')
        name = f'online-{run_id}-scheduled'
        definition = mutate(client, f'{OWNER}/task-definitions', scheduled_task_body(name, pg), (201,))
        task_id = API.require_positive_int(definition, 'id')
        tasks.append((task_id, 'scheduled', name))
        report['resources'].append(f'{OWNER}/task-definitions/{task_id}')
        checkpoint()
        require(definition.get('enabled') is True and definition.get('next_run_at'), 'schedule was not armed')
        def scheduled_run():
            runs = history(client, task_id)
            require(len(runs) <= 1, 'scheduled task created duplicate initial executions')
            return runs[0] if runs else None
        phase('scheduled_admission')
        pending = until(scheduled_run)
        scheduled_id = canonical_uuid(pending.get('execution_id'))
        report['executions'].append(scheduled_id)
        checkpoint()
        phase('scheduled_pause')
        mutate(client, f'{OWNER}/task-definitions/{task_id}/pause')
        phase('scheduled_completion')
        execution = wait_status(client, scheduled_id, 'success')
        scan_feedback = execution.get('metadata', {}).get('metadata_scan', {})
        require(scan_feedback.get('status') == 'submitted', 'scheduled write did not submit its target scan')
        scheduled_scan_id = canonical_uuid(scan_feedback.get('execution_id'))
        scheduled_basic_id = canonical_uuid(scan_feedback.get('basic_execution_id'))
        require(scheduled_basic_id not in {scheduled_id, scheduled_scan_id}, 'scheduled scan stages reused an execution identity')
        phase('scheduled_scan')
        until(lambda: assert_scheduled_scan_origin(client, peer, execution, scheduled_scan_id, initiating_user))
        require(assert_scheduled_scan_origin(client, peer, execution, scheduled_basic_id, initiating_user),
                'scheduled deep completed without its basic identification')
        phase('scheduled_result')
        precise = wait_target_scan(pg, tenant, 'continuous_scheduled_target', {'id', 'label'}, boundary)
        require(physical('verify-scheduled'), 'scheduled transfer did not commit the expected physical rowset')
        paused = client.request('GET', f'{OWNER}/task-definitions/{task_id}', (200,)).payload
        require(paused.get('enabled') is False and not paused.get('next_run_at'), 'pause left the schedule armed')
        read_unchanged_scan_catalog(pg, tenant, boundary)
        require(target_scan('cdc', {'id', 'label', 'scan_extra'}) == migrated
                and target_scan('kafka') == kafka_scan, 'scheduled scan changed existing continuous targets')
        report['precise_scan_scope']['scans'].append({'phase': 'bounded_scheduled',
            'metadata_scan_execution_id': scheduled_scan_id, **precise})
        report['scheduled_scan_ownership'] = {'execution_id': scheduled_id, 'scan_execution_id': scheduled_scan_id,
            'basic_scan_execution_id': scheduled_basic_id, 'basic_and_deep_distinct_and_completed': True,
            'principal_id': initiating_user, 'trigger_type': 'scheduled', 'parent_and_user_verified': True,
            'parent_read_verified': True, 'peer_read_denied': True, 'physical_rowset_verified': True, 'schedule_paused': True}
        report['checks'].append('bounded_owner_schedule_current_subject_precise_scan_and_read_isolation')

    except Exception as error:
        scenario_failed = True
        if isinstance(error, KafkaHardDeleteFailure):
            report['kafka_hard_exit_diagnostic'] = error.diagnostic
        report['failure'] = {**failure_diagnostic(report['phase'], error),
                             'uncertain_mutation': report['uncertain_mutation']}
        checkpoint()
        raise
    else:
        phase('cleanup')
    finally:
        previously_uncertain = report['uncertain_mutation']
        if continuous_case in {'infra-broker-graceful-stop', 'infra-broker-dlq'} and scenario_failed:
            # Preserve the failed observation without reissuing Stop; the outer runner destroys the owned instance.
            report.update(cleanup='failed', cleanup_tasks=[], residual_resources=len(tasks))
            checkpoint()
            clean = False
        else:
            clean = cleanup_owned_tasks(client, tasks, mutate, report, checkpoint, hard_task=hard_task, graceful=graceful)
        try:
            try:
                revoke_sources()
            finally:
                if topic_grants is not None:
                    topic_grants.cleanup()
                    if continuous_case == 'kafka-topic-grants':
                        cleanup_kafka_engine(topic_grants, kafka, report['kafka_grants'])
        except Exception:
            report.update(cleanup='failed')
            checkpoint()
            if not scenario_failed:
                raise
        report['uncertain_mutation'] |= previously_uncertain
        if not clean and not scenario_failed:
            report['failure'] = failure_diagnostic('cleanup', SuiteError('continuous task cleanup failed'))
            checkpoint()
            raise SuiteError('continuous task cleanup failed')
        if continuous_case != 'full' and clean and not scenario_failed:
            require(not report['uncertain_mutation'], 'an uncertain mutation cannot pass')
            if continuous_case == 'kafka-topic-grants':
                require(kafka_dlq_state(tenant, report['kafka_grants']['task_id']) == {'checkpoint': None, 'letters': []}
                        and physical('verify-grant-2'), 'deleted task retained offsets or changed target rows')
                report['kafka_grants']['deleted_checkpoint_absent'] = True
            if continuous_case == 'infra-broker-dlq':
                require(kafka_dlq_state(tenant, task_id) == {'checkpoint': None, 'letters': []}
                        and physical('verify-dlq-target-valid'), 'deleted task left DLQ index or changed target rows')
                report['infra_broker_dlq']['deleted_index_and_topic_target_retained'] = True
                report['checks'].append('ordinary_stop_retains_dlq_then_delete_cleans_only_owned_state')
            report['result'] = 'passed'
            checkpoint()
    phase('deleted_history')
    compare(initial, 'failed')
    graceful_execution = graceful[2]
    compare(graceful_execution, 'cancelled')
    for execution_id in (initial, graceful_execution):
        assert_projection(peer.request('GET', f'{MONITOR}/{execution_id}', (200,)).payload,
                          execution_id, monitor=True, tenant=tenant)
        invisible(denied, execution_id, 403, 404)
    report['kafka_graceful_exit']['authorized_history_readable'] = True
    report['checks'].append('deleted_definition_history_retained_with_owner_permissions')
    require(not report['uncertain_mutation'], 'an uncertain mutation cannot pass')
    report['result'] = 'passed'
    checkpoint()


def main():
    report, evidence = {}, None
    def checkpoint():
        if evidence is not None:
            temporary = evidence.with_suffix('.tmp')
            temporary.write_text(json.dumps(report, sort_keys=True) + '\n')
            temporary.replace(evidence)
    def interrupted(signum, frame):
        raise SuiteError('continuous Hosted acceptance interrupted')
    try:
        faults = FAULTS.HostedFaults()  # Local/shared deployments fail before any network or mutation.
        require(os.environ.get('ADDP_ONLINE_TEST') == '1', 'standard Online entrypoint required')
        tenant = int(os.environ['ADDP_ONLINE_TEST_TENANT_ID'])
        case = os.environ.get('ADDP_ONLINE_CONTINUOUS_CASE', 'full')
        require(case in {'full', 'kafka-topic-grants', 'infra-broker-providers', 'infra-broker-graceful-stop', 'infra-broker-dlq', 'mysql-target', 'pg-source-grant-expiry', 'pg-source-system-outage', 'pg-source-grant-revocation'},
                'unknown continuous acceptance case')
        needs_business_kafka = case in {'full', 'infra-broker-dlq', 'kafka-topic-grants'}
        pg = int(os.environ['ADDP_ONLINE_CONTINUOUS_PG_ENGINE_ID'])
        kafka = int(os.environ['ADDP_ONLINE_CONTINUOUS_KAFKA_ENGINE_ID']) if needs_business_kafka else None
        require(tenant > 1 and pg > 0 and (not needs_business_kafka or kafka > 0 and pg != kafka),
                'dedicated Tenant and Engines required')
        run_id = os.environ['ADDP_ONLINE_TEST_RUN_ID']
        require(re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_.-]{0,63}', run_id), 'invalid Run ID')
        directory = Path(os.environ['ADDP_ONLINE_ARTIFACT_DIR']).resolve()
        require(directory.is_absolute() and not directory.is_relative_to(ROOT) and
                directory != faults.secret and not directory.is_relative_to(faults.secret), 'evidence must be outside checkout/secrets')
        evidence = directory / (SUITE + '.json')
        timeout = float(os.environ.get('ADDP_ONLINE_TEST_HTTP_TIMEOUT_SECONDS', '10'))
        require(math.isfinite(timeout) and 5 < timeout <= 30, 'HTTP timeout must cover Owner authorization timeout')
        gateway = os.environ['GATEWAY_URL']
        names = ['TEST', 'READ', 'FOREIGN', 'PEER', 'PARENT', 'ADMIN']
        tokens = [os.environ[f'ADDP_ONLINE_{name}_USER_ACCESS_TOKEN'] for name in names]
        require(all(tokens) and len(set(tokens)) == len(tokens), 'six distinct fixture User tokens required')
        client, denied, foreign, peer, reader, admin = [API.GatewayClient(gateway, token, timeout) for token in tokens]
        preparation_token = os.environ['ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN']
        require(bool(preparation_token) and preparation_token not in tokens, 'a distinct preparing User token is required')
        preparer = API.GatewayClient(gateway, preparation_token, timeout)
        identities = []
        consumer_permissions = KAFKA_PERMISSIONS if case == 'kafka-topic-grants' else REQUIRED
        for name, actor, permissions in [('consumer', client, consumer_permissions), ('monitor_only', denied, {'monitor.execution.read'}),
                                         ('peer', peer, {'monitor.execution.read', 'transfer.task.read',
                                                         'transfer.task.update', 'transfer.task.execute', 'meta.scan_task.read'}),
                                         ('reader', reader, {'monitor.execution.read', 'transfer.task.read'})]:
            summary, binding = identity(actor, tenant, permissions)
            identities.append(binding[0])
            report[name + '_identity'] = summary
        foreign_context = foreign.request('GET', AUTH, (200,)).payload
        foreign_tenant = int(foreign_context.get('context', {}).get('tenant_id', '0'))
        require(foreign_tenant > 1 and foreign_tenant != tenant, 'foreign fixture Tenant must differ')
        report['foreign_identity'], binding = identity(foreign, foreign_tenant, {'monitor.execution.read', 'transfer.task.read'})
        identities.append(binding[0])
        require(len(set(identities)) == 5, 'fixture business Users must be distinct')
        for signum in (signal.SIGINT, signal.SIGTERM, signal.SIGALRM):
            signal.signal(signum, interrupted)
        signal.alarm(1650)
        faults.wait_protection_ready(tenant)
        report['protection_projection_ready'] = True
        run_suite(client, denied, foreign, peer, reader, admin, API.GatewayClient(gateway, '', timeout),
                  tenant, run_id, pg, kafka, report, checkpoint, faults, preparer=preparer)
    except Exception as error:
        report['result'] = 'failed'
        report.setdefault('failure', failure_diagnostic(report.get('phase', 'preflight'), error))
        failure = report['failure']
        print('Continuous Hosted suite failed: ' + failure['phase'] + '/' + failure['reason'], file=sys.stderr)
        return 1
    finally:
        signal.alarm(0)
        checkpoint()
    print(json.dumps(report, sort_keys=True))
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
