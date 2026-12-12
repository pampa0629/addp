"""Approved Hosted raster suites: bounded read-only persistence evidence.

Business requests remain ordinary User requests. This observer never supplies
credentials to them and never substitutes SQL for API authorization or Meta.
"""
from __future__ import annotations

import hashlib
import importlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))
BASE = importlib.import_module('scripts.test.execution-retention-readonly-online')
SuiteError = importlib.import_module('scripts.test.manager-internal-artifact-lineage-online').SuiteError
SUITES = {'raster-cut-fill-persistence': 'cut-fill-lineage', 'raster-tpi-persistence': 'tpi-lineage', 'raster-tri-persistence': 'tri-lineage', 'raster-roughness-persistence': 'roughness-lineage', 'raster-surface-area-persistence': 'surface-area-lineage', 'raster-twi-persistence': 'twi-lineage', 'raster-spi-persistence': 'spi-lineage', 'raster-sieve-persistence': 'sieve-lineage', 'raster-focal-percentile-persistence': 'percentile-lineage', 'raster-focal-variety-persistence': 'variety-lineage', 'raster-focal-circle-persistence': 'circle-lineage', 'raster-focal-circle-orthogonal-persistence': 'circle-orthogonal-lineage', 'raster-focal-circle-weighted-persistence': 'circle-weighted-lineage', 'raster-boundary-clean-two-rounds-persistence': 'boundary-two-rounds-lineage', 'raster-region-group-persistence': 'region-lineage', 'raster-focal-weighted-mean-persistence': 'weighted_mean-lineage', 'raster-focal-weighted-stddev-persistence': 'weighted_stddev-lineage', 'raster-focal-weighted-sum-persistence': 'weighted_sum-lineage', 'raster-proximity-rectangular-persistence': 'proximity_rectangular-lineage', 'raster-proximity-orthogonal-persistence': 'proximity_orthogonal-lineage', 'raster-sieve-protected-persistence': 'sieve-protected-lineage', 'raster-sieve-area-persistence': 'sieve-area-lineage', 'raster-zonal-percentile-persistence': 'zonal-percentile-lineage',
    'raster-zonal-percentiles-persistence': 'zonal-percentiles-lineage', 'raster-zonal-class-frequency-persistence': 'zonal-class-frequency-lineage', 'raster-zonal-weighted-persistence': 'zonal-weighted-lineage', 'raster-zonal-weighted-stddev-persistence': 'zonal-weighted-stddev-lineage', 'vector-zonal-percentile-persistence': 'vector-zonal-percentile-lineage',
    'vector-zonal-percentiles-persistence': 'vector-zonal-percentiles-lineage', 'raster-sample-points-persistence': 'raster-sample-points-lineage', 'raster-sample-points-bilinear-persistence': 'raster-sample-points-bilinear-lineage', 'vector-zonal-class-frequency-persistence': 'vector-zonal-class-frequency-lineage', 'raster-sample-lines-persistence': 'raster-sample-lines-lineage', 'raster-elevation-profile-persistence': 'raster-elevation-profile-lineage',
    'raster-line-of-sight-persistence': 'line-of-sight-lineage',
    'raster-statistics-percentile-workflow': 'statistics-percentile-workflow-lineage',
    'raster-statistics-percentiles-workflow': 'statistics-percentiles-workflow-lineage',
    'raster-viewshed-persistence': 'viewshed-lineage',
    'raster-flow-length-d8-persistence': 'flow-length-d8-lineage',
    'raster-stream-shreve-d8-persistence': 'stream-shreve-d8-lineage',
    'raster-flow-accumulation-weighted-d8-persistence': 'flow-accumulation-weighted-d8-lineage',
    'raster-flow-accumulation-area-d8-persistence': 'flow-accumulation-area-d8-lineage',
    'raster-stream-to-vector-d8-persistence': 'stream-to-vector-d8-lineage',
    'raster-snap-pour-points-persistence': 'snap-pour-points-lineage',
    'raster-stream-link-d8-persistence': 'stream-link-d8-lineage',
    'raster-subcatchments-d8-persistence': 'subcatchments-d8-lineage',
    'raster-watershed-d8-persistence': 'watershed-d8-lineage',
    'raster-hand-d8-persistence': 'hand-d8-lineage',
    'raster-distance-to-stream-d8-persistence': 'distance-to-stream-d8-lineage',
    'raster-slope-orthogonal-persistence': 'slope-orthogonal-lineage',
    'raster-aspect-orthogonal-persistence': 'aspect-orthogonal-lineage',
    'raster-hillshade-orthogonal-persistence': 'hillshade-orthogonal-lineage',
    'raster-sight-orthogonal-persistence': 'sight-orthogonal-lineage',
    'raster-disk-pressure': 'disk-pressure-lineage',
    'raster-interpolate-idw-persistence': 'raster-interpolate-idw-lineage',
    'raster-interpolate-idw-min-points-persistence': 'raster-interpolate-idw-min-points-lineage',
    'raster-interpolate-idw-max-points-persistence': 'raster-interpolate-idw-max-points-lineage',
    'raster-interpolate-idw-power-persistence': 'raster-interpolate-idw-power-lineage',
    'raster-point-density-persistence': 'raster-point-density-lineage',
    'raster-line-density-persistence': 'raster-line-density-lineage',
    'raster-line-density-weighted-persistence': 'raster-line-density-weighted-lineage',
    'raster-line-kernel-density-persistence': 'raster-line-kernel-density-lineage',
    'raster-point-kernel-density-persistence': 'raster-point-kernel-density-lineage',
    'raster-point-density-weighted-persistence': 'raster-point-density-weighted-lineage',
    'raster-focal-percentiles-persistence': 'raster-focal-percentiles-lineage', 'raster-focal-square-seven-persistence': 'raster-focal-square-seven-lineage', 'vector-zonal-weighted-persistence': 'vector-zonal-weighted-lineage', 'vector-zonal-weighted-stddev-persistence': 'vector-zonal-weighted-stddev-lineage', 'vector-zonal-area-weighted-persistence': 'vector-zonal-area-weighted-lineage', 'vector-zonal-area-weighted-stddev-persistence': 'vector-zonal-area-weighted-stddev-lineage'}
RECEIPT = 'raster-lineage-owner.json'
FIELDS = {'schema_version', 'inputs', 'outputs', 'operations'}
EXECUTION_INVENTORY_LIMITS = {
    'raster-flow-length-d8-persistence': 25,
    'raster-line-of-sight-persistence': 52,
    'raster-proximity-rectangular-persistence': 58,
    'raster-proximity-orthogonal-persistence': 68,
    'raster-interpolate-idw-max-points-persistence': 62,
    'raster-interpolate-idw-min-points-persistence': 52,
    'raster-interpolate-idw-persistence': 48,
    'raster-interpolate-idw-power-persistence': 90,
    'raster-line-density-persistence': 44,
    'raster-line-density-weighted-persistence': 46,
    'raster-line-kernel-density-persistence': 62,
    'raster-point-density-persistence': 36,
    'raster-point-density-weighted-persistence': 68,
    'raster-point-kernel-density-persistence': 44,
    'raster-focal-percentile-persistence': 36,
    'raster-focal-percentiles-persistence': 48,
    'raster-focal-weighted-mean-persistence': 56,
    'raster-focal-weighted-stddev-persistence': 56,
    'raster-focal-weighted-sum-persistence': 56,
    'raster-focal-variety-persistence': 36,
    'raster-region-group-persistence': 38,
    'raster-boundary-clean-two-rounds-persistence': 28,
    'raster-sieve-persistence': 26,
    'raster-sieve-protected-persistence': 42,
    'raster-sieve-area-persistence': 58,
    'raster-focal-circle-persistence': 86,
    'raster-focal-circle-orthogonal-persistence': 93,
    'raster-focal-square-seven-persistence': 68,
    'raster-sample-points-persistence': 42,
    'raster-sample-points-bilinear-persistence': 48,
    'raster-sample-lines-persistence': 54,
    'raster-elevation-profile-persistence': 52,
    'raster-zonal-class-frequency-persistence': 68,
    'raster-zonal-percentile-persistence': 54,
    'vector-zonal-percentile-persistence': 42,
    'raster-zonal-percentiles-persistence': 66,
    'vector-zonal-percentiles-persistence': 62,
    'raster-zonal-weighted-stddev-persistence': 80,
    'raster-zonal-weighted-persistence': 78,
    'vector-zonal-area-weighted-stddev-persistence': 66,
    'vector-zonal-area-weighted-persistence': 58,
    'vector-zonal-weighted-stddev-persistence': 84,
    'vector-zonal-weighted-persistence': 80,
    'vector-zonal-class-frequency-persistence': 56,
}


def require(ok, message):
    if not ok:
        raise SuiteError(message)


def boundary(env):
    require(all(env.get(k) == os.environ.get(k) for k in ('ONLINE_SUITE','ADDP_ONLINE_TEST_RUN_ID','ADDP_ONLINE_ARTIFACT_DIR','ADDP_ONLINE_SECRET_DIR','GITHUB_RUN_ID','GITHUB_RUN_ATTEMPT')), 'observer environment differs from its actual Hosted process')
    secret = BASE.HOSTED.deployment_secret()
    suite = env.get('ONLINE_SUITE')
    require(suite in SUITES and env.get('ADDP_ONLINE_TEST') == '1'
            and not env.get('ADDP_ONLINE_OWNER_MANAGED') and not env.get('ADDP_EXECUTION_TRACE_LOCAL'),
            'observer only owns approved Hosted raster suites')
    run = env.get('ADDP_ONLINE_TEST_RUN_ID', '')
    prefix = suite.removesuffix('-persistence')
    if suite not in (
        'raster-focal-percentiles-persistence', 'raster-focal-square-seven-persistence', 'raster-sample-points-persistence',
        'raster-sample-points-bilinear-persistence', 'raster-sample-lines-persistence', 'raster-elevation-profile-persistence',
        'raster-interpolate-idw-persistence', 'raster-interpolate-idw-min-points-persistence',
        'raster-interpolate-idw-max-points-persistence', 'raster-interpolate-idw-power-persistence',
        'raster-point-density-persistence', 'raster-point-kernel-density-persistence',
        'raster-point-density-weighted-persistence', 'raster-line-density-persistence',
        'raster-line-kernel-density-persistence', 'raster-line-density-weighted-persistence',
    ):
        prefix = prefix.removeprefix('raster-')
    suffix = env.get('GITHUB_RUN_ID', '') + '-' + env.get('GITHUB_RUN_ATTEMPT', '')
    require(run == prefix + '-' + suffix and re.fullmatch(r'[0-9]+-[0-9]+', suffix), 'observer Run ID differs')
    artifacts = Path(env['ADDP_ONLINE_ARTIFACT_DIR']).resolve(strict=True)
    require(not artifacts.is_relative_to(ROOT) and not artifacts.is_relative_to(secret)
            and not secret.is_relative_to(artifacts), 'observer private/evidence boundaries overlap')
    return secret, suite, run


def inspect():
    try:
        result = subprocess.run(['docker', 'inspect', 'addp-postgres'], check=True,
                                capture_output=True, text=True, timeout=10)
        value, = json.loads(result.stdout)
        return value
    except Exception:
        raise SuiteError('owned PostgreSQL inspection unavailable') from None


def prepare():
    secret, suite, run = boundary(os.environ)
    container = inspect()
    user = BASE.validate_container(container, container.get('Id'), os.environ)
    require(re.fullmatch('[0-9a-f]{64}', container['Id']) and container['State'].get('StartedAt'),
            'observer needs an exact live container identity')
    value = {'schema': 'addp.raster-lineage-owner/v1', 'suite': suite, 'run_id': run,
             'container_id': container['Id'], 'started_at': container['State']['StartedAt'],
             'postgres_user': user}
    path = secret / RECEIPT
    descriptor = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(descriptor, 'w') as stream:
        json.dump(value, stream, sort_keys=True)


def read_current(env, identifier, tenant, principal, workflow):
    return _read_execution(env, identifier, tenant, principal, workflow, 'success')['facts']


def read_failed_execution(env, identifier, tenant, principal, workflow, *, expected_message=None):
    require(env.get('ONLINE_SUITE') in EXECUTION_INVENTORY_LIMITS,
            'failed execution observation requires an approved Hosted suite')
    if expected_message is not None:
        require(env.get('ONLINE_SUITE') in ('raster-flow-length-d8-persistence', 'raster-sample-points-persistence',
                                         'raster-sample-points-bilinear-persistence', 'raster-sample-lines-persistence', 'raster-elevation-profile-persistence',
                                         'vector-zonal-percentile-persistence',
                                         'vector-zonal-percentiles-persistence',
                                         'vector-zonal-weighted-persistence',
                                         'vector-zonal-weighted-stddev-persistence',
                                         'vector-zonal-area-weighted-stddev-persistence',
                                         'vector-zonal-area-weighted-persistence',
                                         'raster-interpolate-idw-persistence',
                                         'raster-interpolate-idw-min-points-persistence',
                                         'raster-interpolate-idw-max-points-persistence',
                                         'raster-interpolate-idw-power-persistence',
                                         'raster-point-density-persistence',
                                         'raster-point-density-weighted-persistence',
                                         'raster-point-kernel-density-persistence',
                                         'raster-line-density-persistence',
                                         'raster-line-density-weighted-persistence',
                                         'raster-line-kernel-density-persistence',
                                         'vector-zonal-class-frequency-persistence')
                and isinstance(expected_message, str) and 0 < len(expected_message.encode()) <= 512,
                'localized failure comparison requires a scoped raster or zonal fixture')
    evidence = _read_execution(env, identifier, tenant, principal, workflow, 'failed', expected_message)
    facts = evidence.pop('facts')
    require(facts is None or (isinstance(facts, dict) and set(facts) <= FIELDS
                              and not facts.get('outputs') and not facts.get('operations')),
            'failed execution published private output lineage')
    return evidence


def _owned_execution_observer(env):
    secret, suite, run = boundary(env)
    path = secret / RECEIPT
    require(not path.is_symlink() and path.is_file() and path.stat().st_uid == os.getuid()
            and path.stat().st_mode & 0o777 == 0o600, 'observer owner receipt is not private')
    owner = json.loads(path.read_text())
    require(set(owner) == {'schema', 'suite', 'run_id', 'container_id', 'started_at', 'postgres_user'}
            and owner['schema'] == 'addp.raster-lineage-owner/v1' and owner['suite'] == suite
            and owner['run_id'] == run, 'observer receipt differs from current run')
    container = inspect()
    values = dict(v.split('=', 1) for v in container.get('Config', {}).get('Env', []) if '=' in v)
    user = BASE.validate_container(container, owner['container_id'], values)
    require(user == owner['postgres_user'] and container['State']['StartedAt'] == owner['started_at'],
            'observer container restarted or changed')
    return owner


def read_d8_admission(env, identifier, tenant, principal):
    """Bind each original decision to this run's exact user, target and attempt."""
    require(env.get('ONLINE_SUITE') == 'raster-flow-length-d8-persistence'
            and type(tenant) is int and tenant > 1 and type(principal) is int and principal > 0
            and isinstance(identifier, str) and re.fullmatch(r'[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}', identifier),
            'D8 admission requires the original execution and User')
    owner = _owned_execution_observer(env)
    statement = """BEGIN READ ONLY;
SET LOCAL statement_timeout='3s'; SET LOCAL lock_timeout='3s';
SELECT json_build_object('execution_id', e.execution_id, 'status', e.status,
    'started', e.started_at IS NOT NULL, 'code', e.error_details->>'code',
    'targets', a.develop_file_scope->'targets',
    'publications', (SELECT count(*) FROM system.develop_file_create_approvals c
        JOIN system.develop_file_publications p ON p.approval_id=c.id
        WHERE c.authorization_id=a.id AND p.released_at IS NOT NULL),
    'create_state', (SELECT CASE
        WHEN EXISTS (SELECT 1 FROM system.engine_access_grant_revocations r WHERE r.request_id=g.request_id)
          THEN 'revoked'
        WHEN g.expires_at<=CURRENT_TIMESTAMP THEN 'expired' ELSE 'active' END
        FROM system.develop_file_create_approvals c JOIN system.engine_access_grants g
          ON g.request_id=c.create_grant_request_id
        WHERE c.authorization_id=a.id AND c.target_index=0 AND g.action='create'
          AND g.tenant_id=a.tenant_id AND g.recipient_id=a.actor_principal_id),
    'decisions', (SELECT coalesce(json_agg(json_build_object(
        'index', c.target_index, 'approval_id', c.id, 'grant', c.create_grant_request_id,
        'operator', c.approver_principal_id::text) ORDER BY c.target_index),'[]')
        FROM system.develop_file_create_approvals c WHERE c.authorization_id=a.id))
FROM common.task_executions e JOIN system.execution_authorizations a ON e.execution_authorization_id=a.id
WHERE e.module='develop' AND e.task_type='workflow' AND e.execution_id=:'execution_id'
  AND e.tenant_id=:'tenant_id'::integer AND e.actor_principal_id=:'principal_id'::bigint
  AND e.created_at>=:'started_at'::timestamptz AND a.execution_id::text=e.execution_id
  AND a.tenant_id=e.tenant_id AND a.actor_principal_id=e.actor_principal_id
  AND a.develop_file_scope->>'expected_attempt'='1'
  AND jsonb_array_length(a.develop_file_scope->'targets') BETWEEN 1 AND 2;
COMMIT;
"""
    value = _query(owner, statement, dict(tenant_id=tenant, principal_id=principal, execution_id=identifier))
    require(value.get('execution_id') == identifier, 'D8 execution admission identity differs')
    return value


def check_execution_inventory(env, tenant, expected):
    limit = EXECUTION_INVENTORY_LIMITS.get(env.get('ONLINE_SUITE'))
    require(limit is not None and type(tenant) is int and tenant > 1 and len(expected) <= limit,
            'execution inventory requires an approved Hosted suite and dedicated tenant')
    owner = _owned_execution_observer(env)
    statement = """BEGIN READ ONLY;
SET LOCAL statement_timeout='3s'; SET LOCAL lock_timeout='1s';
SELECT json_build_object('execution_ids', COALESCE(json_agg(execution_id ORDER BY execution_id), '[]'::json))
FROM (SELECT execution_id FROM common.task_executions
 WHERE tenant_id=:'tenant_id'::integer AND module='develop' AND task_type='workflow'
 AND created_at>=:'started_at'::timestamptz ORDER BY execution_id LIMIT :'limit'::integer) AS current_run;
COMMIT;
"""
    result = _query(owner, statement, {'tenant_id': tenant, 'limit': limit + 1})
    unique = set(expected)
    require(len(unique) == len(expected) and result == {'execution_ids': sorted(unique)},
            'entry rejection changed the current Develop execution inventory')


def _read_execution(env, identifier, tenant, principal, workflow, status, expected_message=None):
    require(type(tenant) is int and tenant > 1 and type(principal) is int and principal > 0
            and isinstance(identifier, str) and re.fullmatch(r'[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}', identifier),
            'observer requires current User/Tenant/execution identities')
    owner = _owned_execution_observer(env)
    require(isinstance(workflow, dict) and len(json.dumps(workflow).encode()) <= 65536, 'workflow evidence exceeds bound')
    # Fixed read-only query; psql quoted variables never become SQL source.
    statement = """BEGIN READ ONLY;
SET LOCAL statement_timeout='3s'; SET LOCAL lock_timeout='1s';
SELECT json_build_object('execution_id',execution_id,'tenant_id',tenant_id,
 'principal_id',actor_principal_id,'triggered_by',triggered_by,'module',module,
 'task_type',task_type,'status',status,
 'workflow_matches',execution_config->'content'->'workflow_definition' = :'workflow'::jsonb,
 'facts',CASE WHEN metadata->'lineage_facts' IS NULL THEN NULL
 WHEN octet_length((metadata->'lineage_facts')::text)<=32768
 THEN metadata->'lineage_facts' ELSE '{"unavailable_or_oversize":true}'::jsonb END)
FROM common.task_executions WHERE execution_id=:'execution_id'
 AND tenant_id=:'tenant_id'::integer AND actor_principal_id=:'principal_id'::bigint
 AND triggered_by=:'principal_id'::integer AND module='develop' AND task_type='workflow'
 AND status=:'status' AND created_at>=:'started_at'::timestamptz LIMIT 1;
COMMIT;
"""
    variables = {'execution_id': identifier, 'tenant_id': tenant, 'principal_id': principal,
                 'status': status, 'workflow': json.dumps(workflow, sort_keys=True)}
    if expected_message is not None:
        # Compare the fixed bilingual expectation in SQL. The stored message
        # never leaves the disposable database, even on a mismatch.
        statement = statement.replace(" 'facts',CASE", " 'message_matches', error_details->>'message' = :'message',\n 'facts',CASE")
        variables['message'] = expected_message
    value = _query(owner, statement, variables)
    if expected_message is not None:
        require(value.pop('message_matches', None) is True, 'stored sample node message differs from its submitted language')
    require(set(value) == {'execution_id', 'tenant_id', 'principal_id', 'triggered_by', 'module',
                           'task_type', 'status', 'workflow_matches', 'facts'}, 'internal evidence envelope differs')
    expected = {'execution_id': identifier, 'tenant_id': tenant, 'principal_id': principal,
                'triggered_by': principal, 'module': 'develop', 'task_type': 'workflow',
                'status': status, 'workflow_matches': True}
    require(all(value.get(k) == v and type(value.get(k)) is type(v) for k, v in expected.items()),
            'internal evidence is not the current workflow/User/Tenant')
    if expected_message is not None:
        value['localized_message_matches'] = True
    return value


def _query(owner, statement, arguments):
    command = ['docker', 'exec', '-i', owner['container_id'], 'psql', '-X', '-qAt',
               '-v', 'ON_ERROR_STOP=1', '-v', 'VERBOSITY=sqlstate', '-U', owner['postgres_user'], '-d', 'addp_online']
    for key, value in {**arguments, 'started_at': owner['started_at']}.items():
        command.extend(['-v', key + '=' + str(value)])
    try:
        result = subprocess.run(command, input=statement, capture_output=True, text=True, timeout=8)
        require(result.returncode == 0 and 0 < len(result.stdout.encode()) <= 40000,
                'bounded internal lineage read unavailable')
        value = json.loads(result.stdout)
        require(isinstance(value, dict), 'bounded internal lineage read was not an object')
        return value
    except Exception:
        raise SuiteError('bounded internal lineage read unavailable') from None


def validate(facts, expected, *, public):
    require(isinstance(facts, dict) and set(facts) == FIELDS and facts['schema_version'] == expected['schema_version'],
            'lineage envelope differs')
    for side in ('inputs', 'outputs'):
        require(isinstance(facts[side], list), 'lineage resources must be arrays')
        refs = {}
        for ref in facts[side]:
            require(isinstance(ref, dict) and isinstance(ref.get('port'), str) and ref['port']
                    and ref['port'] not in refs, 'duplicate or missing lineage port')
            refs[ref['port']] = ref
        require(refs == {r['port']: r for r in expected[side]}, 'role-bound lineage resources differ')
    if public:
        require(facts['operations'] is None, 'public observation must hide internal operations')
        return
    operations = facts['operations']
    require(isinstance(operations, list), 'internal operations must be an array')
    normalized = []
    for raw in operations:
        require(isinstance(raw, dict), 'invalid internal operation')
        op = dict(raw)
        for side in ('input_ports', 'output_ports'):
            ports = op.get(side)
            require(isinstance(ports, list) and all(isinstance(p, str) and p for p in ports)
                    and len(set(ports)) == len(ports), 'duplicate or missing internal operation ports')
            op[side] = sorted(ports)
        normalized.append(op)
    require(normalized == expected['operations'], 'exact internal save/derive operation differs')


def closed(value, expected):
    """Archive contract fields only; unknown values, credentials and responses never escape."""
    allowed_values = {str(v) for side in ('inputs', 'outputs') for ref in expected[side] for v in ref.values()}
    allowed_values |= {expected['schema_version'], 'derive', *[op['operator'] for op in expected['operations']]}
    def safe(v):
        if isinstance(v, str) and v not in allowed_values:
            return {'unexpected_string_sha256': hashlib.sha256(v.encode()).hexdigest()}
        return v
    def fields(item, allowed):
        if not isinstance(item, dict):
            return {'invalid_type': type(item).__name__}
        result = {'unrecognized_fields': sorted(set(item) - set(allowed))}
        for k in allowed:
            if k not in item:
                continue
            v = item[k]
            valid = isinstance(v, str) or v is None or (k.endswith('_ports') and isinstance(v, list)
                                                       and all(isinstance(p, str) for p in v))
            result[k] = ([safe(p) for p in v] if isinstance(v, list) else safe(v)) if valid else {'invalid_type': type(v).__name__}
        return result
    if not isinstance(value, dict):
        return {'invalid_type': type(value).__name__}
    result = fields(value, ('schema_version',))
    result['unrecognized_fields'] = sorted(set(value) - FIELDS)
    for side, allowed in [('inputs', ('port', 'locator')), ('outputs', ('port', 'locator', 'write_mode')),
                          ('operations', ('kind', 'operator', 'input_ports', 'output_ports'))]:
        entries = value.get(side)
        result[side] = [fields(v, allowed) for v in entries] if isinstance(entries, list) else {'invalid_type': type(entries).__name__}
    return result


def collect(env, suite, identifier, name, expected, execution, tenant, principal, workflow, reader=read_current):
    require(suite in SUITES and env.get('ONLINE_SUITE') == suite and re.fullmatch(r'[a-z0-9.-]+', name), 'invalid owned lineage case')
    metadata = execution.get('metadata')
    public = metadata.get('lineage_facts') if isinstance(metadata, dict) else None
    internal = None
    error = None
    try:
        internal = reader(env, identifier, tenant, principal, workflow)
    except Exception as failure:
        error = type(failure).__name__
    directory = Path(env['ADDP_ONLINE_ARTIFACT_DIR']) / SUITES[suite]
    require(not directory.is_symlink(), 'lineage archive must not be symlink')
    directory.mkdir(parents=True, exist_ok=True)
    path = directory / (name + '.json')
    value = {'schema_version': 'addp.raster-lineage-evidence/v2', 'case': name, 'execution_id': identifier,
             'tenant_id': tenant, 'principal_id': principal, 'run_id': env['ADDP_ONLINE_TEST_RUN_ID'],
             'evidence_source': 'isolated_postgresql_read_only', 'expected_internal': expected,
             'actual_public': closed(public, expected), 'actual_internal': closed(internal, expected), 'read_error': error}
    with path.open('xb') as stream:
        stream.write((json.dumps(value, ensure_ascii=False, sort_keys=True, indent=2) + '\n').encode())
    receipt = {'path': SUITES[suite] + '/' + path.name, 'size_bytes': path.stat().st_size,
               'sha256': hashlib.sha256(path.read_bytes()).hexdigest()}
    require(error is None, 'internal lineage read failed; closed rejection evidence archived')
    validate(public, expected, public=True)
    validate(internal, expected, public=False)
    return receipt


def verify_archive(env, suite, cases):
    directory = Path(env['ADDP_ONLINE_ARTIFACT_DIR']) / SUITES[suite]
    require(not directory.is_symlink() and directory.is_dir()
            and {p.name for p in directory.iterdir()} == {c['name'] + '.json' for c in cases},
            'lineage archive inventory differs')
    for case in cases:
        proof = case['lineage_evidence']
        path = directory / (case['name'] + '.json')
        require(proof.get('path') == SUITES[suite] + '/' + path.name
                and type(proof.get('size_bytes')) is int and proof['size_bytes'] > 0
                and not path.is_symlink() and path.is_file() and path.stat().st_size == proof['size_bytes']
                and hashlib.sha256(path.read_bytes()).hexdigest() == proof.get('sha256'),
                'frozen lineage evidence changed')


if __name__ == '__main__':
    try:
        require(sys.argv[1:] == ['prepare'], 'observer only exposes the fixed prepare action')
        prepare()
    except Exception:
        print('Raster lineage owner preparation failed', file=sys.stderr)
        raise SystemExit(1)
