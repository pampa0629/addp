#!/usr/bin/env python3
"""Manual formal-identity Trace acceptance on a disposable local deployment.

This entry never dispatches Online/Hosted, touches personal lifecycle state, or
runs a capacity model. Product images and Compose contracts remain authoritative.
"""
from __future__ import annotations

import base64
from contextlib import ExitStack, contextmanager, nullcontext
import copy
import hashlib
import importlib
import importlib.util
import json
import math
import os
from pathlib import Path
import platform
import re
import resource
import secrets
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time
import uuid
import urllib.parse

ROOT = Path(__file__).resolve().parents[2]
_credentials_spec = importlib.util.spec_from_file_location('trace_credentials', Path(__file__).with_name('trace-deployment-fixture.py'))
CREDENTIALS = importlib.util.module_from_spec(_credentials_spec)
_credentials_spec.loader.exec_module(CREDENTIALS)
LABEL = 'com.addp.execution-trace-local'
BACKENDS = ('system-backend', 'gateway', 'security-backend', 'develop-backend', 'orchestrator-backend', 'monitor-backend')
FRONTENDS = ('console', 'system-frontend', 'monitor-frontend', 'develop-frontend', 'nginx')
TRACE = ('minio', 'runtime-log-store-init', 'loki', 'runtime-log-api', 'trace-store-init', 'tempo', 'trace-query', 'alloy')
# All concurrently running services, browser and the sampling helper fit 8 CPU/12 GiB.
LIMITS = {name: (.25, 512) for name in BACKENDS} | {name: (.025, 32) for name in FRONTENDS} | {
    'system-backend': (.5, 768), 'postgres': (.5, 768), 'business-postgres': (.25, 256), 'redis': (.1, 128),
    'minio': (.5, 512), 'runtime-log-store-init': (.1, 128), 'loki': (.5, 512), 'runtime-log-api': (.1, 64),
    'trace-store-init': (.1, 128), 'tempo': (2, 2048), 'trace-query': (.25, 128), 'alloy': (1, 1024)}
OWN_INPUTS = (
    'Makefile', 'nginx/nginx.conf', 'scripts/ci/check-online-ci-registration.py', 'scripts/ci/check-execution-trace-local-registration_test.py',
    'scripts/test/trace-deployment-fixture.py',
    'scripts/test/monitor-traces-local-gate.py', 'scripts/test/monitor-traces-local-gate_test.py',
    'scripts/test/monitor-traces-local-online.py', 'scripts/test/monitor-traces-local-online_test.py',
    'scripts/test/monitor-traces-gate.sh', 'scripts/test/hosted-platform-database.sh', 'scripts/infra/platform-database.sh',
    'scripts/infra/init-postgresql.sql', 'scripts/infra/Dockerfile.minio', 'common/httptrace/execution.go', 'common/httptrace/execution_test.go',
    'common/httptrace/tracetest/runtime.go', 'develop/backend/internal/repository/execution_repository.go',
    'develop/backend/internal/repository/execution_trace.go', 'develop/backend/internal/repository/execution_trace_test.go',
    'develop/backend/internal/service/execution_trace.go', 'develop/backend/internal/service/execution_trace_test.go',
    'orchestrator/backend/internal/service/execution_advance.go', 'orchestrator/backend/internal/service/execution_ownership.go',
    'orchestrator/backend/internal/service/execution_service.go', 'orchestrator/backend/internal/service/execution_trace.go',
    'orchestrator/backend/internal/service/execution_trace_test.go', 'system/backend/go.mod', 'system/backend/go.sum', 'system/backend/cmd/online-test-fixture/main.go',
    'system/backend/cmd/online-test-fixture/execution_trace_local.go', 'system/backend/cmd/online-test-fixture/execution_trace_local_test.go',
    'console/frontend/e2e/online/execution-trace-local.spec.js', 'console/frontend/e2e/online/execution-trace-local-support.mjs',
    'console/frontend/e2e/online/local-identity-support.mjs', 'console/frontend/e2e/http-quality-page-support.mjs', 'monitor/frontend/src/components/ExecutionTraceStages.vue',
    'monitor/backend/internal/api/execution_trace_handler.go', 'monitor/backend/internal/service/execution_trace_read.go',
    'monitor/backend/internal/service/execution_trace_stages.go', 'monitor/backend/internal/tracequery/execution_stage.go',
    'console/frontend/tests/online/executionTraceLocalBrowser.test.js',
    'console/frontend/e2e/online/execution-navigation-local-support.mjs',
    'scripts/test/execution-navigation-local_test.mjs',
    'console/frontend/e2e/online/transfer-browser-support.js',
    'console/frontend/e2e/execution-result-navigation.spec.js',
    'develop/frontend/src/views/TaskManagement.vue',
    'develop/frontend/src/views/ExecutionDetail.vue',
    'develop/frontend/src/utils/executionDetailRouteState.js',
    'develop/frontend/src/utils/queryWorkbench.mjs',
    'develop/frontend/src/router/index.js',
    'develop/frontend/package.json',
    'develop/frontend/package-lock.json',
    'develop/frontend/Dockerfile',
    'develop/frontend/nginx.conf',
    'develop/frontend/vite.config.js',
    'develop/frontend/index.html',
    'develop/frontend/src/api/execution.js',
    'develop/frontend/src/components/QueryResult.vue',
    'common-frontend/basic/src/components/TabularResultRenderer.vue',
    'common-frontend/basic/src/components/MonitorExecutionsButton.vue',
    'common-frontend/basic/src/utils/taskOwnerUrl.js',
    'console/frontend/src/router/index.js',
    'console/frontend/src/views/Portal.vue',
    'monitor/frontend/src/views/ExecutionList.vue',
    'develop/backend/internal/service/execution_policy_service.go',
    'develop/backend/internal/service/navigation_fixture_preflight_test.go',
)
MAX_SECONDS = 3600
VOLUME_STOP = 4 * 1024**3
SAMPLER_CPU = .25
VOLUME_SCAN_ENTERED = 'ADDP_VOLUME_SCAN_V1_ENTERED'
VOLUME_SCAN_RETURNED = 'ADDP_VOLUME_SCAN_V1_RETURNED'
VOLUME_SCAN_COMMAND = (
    "printf '%s\\n' " + VOLUME_SCAN_ENTERED + "; "
    "du -sk /space/* | awk '{s+=$1} END {print s*1024}'; "
    "printf '%s\\n' " + VOLUME_SCAN_RETURNED)


def volume_measurement_checkpoints(raw, *, over_limit=False):
    """Closed observations from one command; absent output never proves non-execution."""
    summary = {'fragment_status': 'unavailable', 'measurement_entered': 'unavailable',
               'pipeline_returned': 'unavailable', 'examined_bytes': 0}
    if raw is None:
        return summary
    summary['examined_bytes'] = min(len(raw), 4096)
    if over_limit or len(raw) > 4096:
        summary['fragment_status'] = 'over_limit'
        return summary
    # Count complete fixed lines only. A cut-off marker is not an observation.
    lines = raw.splitlines(keepends=True)
    entered = [i for i, line in enumerate(lines) if line == (VOLUME_SCAN_ENTERED+'\n').encode()]
    returned = [i for i, line in enumerate(lines) if line == (VOLUME_SCAN_RETURNED+'\n').encode()]
    malformed = any(line.startswith(b'ADDP_VOLUME_SCAN_') and line.endswith(b'\n') and
                    line not in ((VOLUME_SCAN_ENTERED+'\n').encode(), (VOLUME_SCAN_RETURNED+'\n').encode())
                    for line in lines)
    if malformed or len(entered) > 1 or len(returned) > 1 or (returned and (not entered or returned[0] < entered[0])):
        summary['fragment_status'] = 'invalid'
        return summary
    summary.update(fragment_status='complete' if entered and returned else 'partial',
                   measurement_entered='observed' if entered else 'not_observed',
                   pipeline_returned='observed' if returned else 'not_observed')
    return summary


def volume_path_disappearance(raw, run_id, roles):
    """Bind only exact du paths to the mount order of this sampler."""
    lines = raw.split(b'\n')
    if lines[0] != VOLUME_SCAN_ENTERED.encode() or lines[-2:] != [VOLUME_SCAN_RETURNED.encode(), b'']:
        return {'status': 'unknown', 'reason': 'invalid_frame'}
    diagnostics = [line for line in lines[1:-2]
                   if not re.fullmatch(rb'\d+(?:\.\d+)?(?:[eE][+]?[0-9]+)?', line)]
    if not diagnostics:
        return None
    if len(diagnostics) > 16:
        return {'status': 'unknown', 'reason': 'diagnostic_limit'}
    paths = {}
    for line in diagnostics:
        match = re.fullmatch(rb"du: (?:(?:cannot access|can't stat) '([^']+)'|([^']+)): No such file or directory", line)
        if not match:
            return {'status': 'unknown', 'reason': 'unrecognized_diagnostic'}
        path = match[1] or match[2]
        slot = re.fullmatch(rb'/space/(0|[1-9][0-9]{0,3})(/[^\x00-\x1f\x7f]*)?', path)
        if (not slot or re.search(rb'["\\]', path) or
                (slot[2] and any(part in (b'', b'.', b'..') for part in slot[2][1:].split(b'/')))):
            return {'status': 'unknown', 'reason': 'invalid_path'}
        index = int(slot[1])
        if index >= len(roles):
            return {'status': 'unknown', 'reason': 'unowned_slot'}
        paths[path] = (index, bool(slot[2]))
    counts = {}
    for index, descendant in paths.values():
        count = counts.setdefault(index, [0, 0])
        count[int(descendant)] += 1
    return {'status': 'attributed', 'slots': [[i, roles[i], *counts[i]] for i in sorted(counts)],
            'object_set_sha256': hashlib.sha256(run_id.encode()+b'\0'+b'\0'.join(sorted(paths))).hexdigest()}


class GateError(RuntimeError):
    """Only fixed, non-secret diagnostics cross the private evidence boundary."""


def require(condition, code):
    if not condition:
        raise GateError(code)


@contextmanager
def capture_volume_checkpoints(args, run_id, output, timing, sampling, *, volume_roles=(), deadline=None):
    enabled = sampling and list(args) == ['docker', 'exec', run_id+'-space', '/bin/sh', '-ec', VOLUME_SCAN_COMMAND]
    try:
        yield
    finally:
        if enabled:
            began = time.monotonic_ns()
            unavailable = {'fragment_status': 'unavailable', 'measurement_entered': 'unavailable',
                           'pipeline_returned': 'unavailable', 'examined_bytes': 0}
            try:
                size = os.fstat(output.fileno()).st_size
                output.seek(0)
                raw = output.read(min(size, 4096))
                summary = volume_measurement_checkpoints(raw, over_limit=size > 4096)
                if volume_roles:
                    status = summary['fragment_status']
                    attribution = {'status': 'unknown', 'reason': status}
                    if deadline is not None and time.monotonic() >= deadline:
                        attribution['reason'] = 'deadline'
                    elif status == 'complete' and len(raw) == size:
                        try:
                            attribution = volume_path_disappearance(raw, run_id, volume_roles)
                        except Exception:
                            attribution = {'status': 'unknown', 'reason': 'unavailable'}
                        if deadline is not None and time.monotonic() >= deadline:
                            attribution = {'status': 'unknown', 'reason': 'deadline'}
                    elif status == 'complete':
                        attribution['reason'] = 'truncated'
                    if attribution is not None:
                        summary['path_disappearance'] = attribution
                    if len(json.dumps(summary, separators=(',', ':')).encode()) > 512:
                        summary['path_disappearance'] = {'status': 'unknown', 'reason': 'summary_limit'}
                require(len(json.dumps(summary, separators=(',', ':')).encode()) <= 512,
                        'volume_checkpoint_summary_limit')
            except Exception:
                # Diagnostics must not replace the command's first failure.
                summary = unavailable
                if volume_roles:
                    summary['path_disappearance'] = {'status': 'unknown', 'reason': 'unavailable'}
            timing['volume_measurement_checkpoints'] = summary
            timing['checkpoint_processing_seconds'] = round((time.monotonic_ns()-began)/1e9, 6)


def owned_container_list_args(run_id, label, *, compile_details=False):
    selector = ['--filter', f'label={label}={run_id}']
    if compile_details:
        fields = '{{.ID}}\t{{.Names}}\t{{.State}}\t{{.Label "' + label + '.role"}}'
        return ['container', 'ls', '-a', *selector, '--no-trunc', '--format', fields]
    return ['container', 'ls', '-a', '-q', *selector]


def docker_request_signature(method, path, query):
    canonical = json.dumps({'method': method, 'path': path, 'query': query}, sort_keys=True, separators=(',', ':'))
    return hashlib.sha256(canonical.encode()).hexdigest()


def compile_resume_request_identity(container_id):
    if not re.fullmatch('[a-f0-9]{64}', container_id):
        return None
    return {'operation': 'resume_owned_compile_container', 'method': 'POST',
            'api_family': '/containers/{id}/unpause',
            'request_signature_sha256': docker_request_signature('POST', f'/containers/{container_id}/unpause', {})}


def owned_list_identity(args, run_id, label=LABEL):
    """Semantic API signature for the only owned list route, never raw argv."""
    for kind, path in (('container', '/containers/json'), ('volume', '/volumes')):
        expected = ['docker', *owned_container_list_args(run_id, label)] if kind == 'container' else [
            'docker', kind, 'ls', '-q', '--filter', f'label={label}={run_id}']
        compile_list = kind == 'container' and list(args) == [
            'docker', *owned_container_list_args(run_id, label, compile_details=True)]
        if list(args) == expected or compile_list:
            query = {'filters': {'label': [f'{label}={run_id}']}}
            if kind == 'container':
                query['all'] = True
            return {'operation': 'list_owned_containers' if kind == 'container' else 'list_owned_volumes',
                    'method': 'GET', 'api_family': path,
                    'request_signature_sha256': docker_request_signature('GET', path, query)}
    return None


class CommandEvidence:
    """Bounded owned-list journal; sample commands share these same records."""
    def __init__(self, limit=4096, *, label=LABEL):
        self.label = label
        self.limit = limit
        self.records = []
        self.active = set()
        self.sequence = 0
        self.lock = threading.Lock()

    def begin(self, args, run_id, phase):
        identity = owned_list_identity(args, run_id, self.label)
        with self.lock:
            if identity:
                signature = identity['request_signature_sha256']
                require(signature not in self.active, 'owned_list_command_overlap')
                # Cleanup has four normal list calls; reserve eight, not an
                # unbounded bypass of the failure that stopped the workload.
                require(len(self.records) < self.limit + (8 if phase == 'cleanup' else 0), 'command_evidence_limit')
                self.active.add(signature)
            self.sequence += 1
            record = {'command_id': self.sequence, 'run_id': run_id,
                      'phase': phase if re.fullmatch('[a-z0-9_]{1,80}', phase) else 'unclassified',
                      'pid': None, 'record_complete': False}
            if identity:
                record.update(identity)
                self.records.append(record)
            return record

    def finish(self, record):
        with self.lock:
            record['record_complete'] = True
            if 'request_signature_sha256' in record:
                self.active.remove(record['request_signature_sha256'])

    def snapshot(self):
        with self.lock:
            # Even a worker that failed to stop must not erase the error report.
            # An unfinished record stays explicitly incomplete, never successful.
            return copy.deepcopy(self.records)


def host_clock_anchor():
    before = time.monotonic_ns()
    wall = time.time_ns()
    return {'monotonic_before_ns': before, 'wall_utc_ns': wall, 'monotonic_after_ns': time.monotonic_ns()}


def require_apiproxy_clock_semantics(proof, desktop_version):
    # This validates a source-audited proof, not the existence of log lines.
    # There is deliberately no environment flag or "timestamps look close" path.
    require(isinstance(proof, dict) and proof.get('desktop_version') == desktop_version and
            proof.get('component') == 'apiproxy' and proof.get('timestamp_origin') == 'request_event' and
            proof.get('events_within_request_lifetime') is True and
            isinstance(proof.get('source_url'), str) and proof['source_url'].startswith('https://') and
            isinstance(proof.get('source_sha256'), str) and re.fullmatch('[a-f0-9]{64}', proof['source_sha256']),
            'apiproxy_clock_semantics_unconfirmed')


def apiproxy_clock_interval(host_started, host_finished, proxy_started, proxy_finished):
    require(all(type(v) is int for v in (host_started, host_finished, proxy_started, proxy_finished)) and
            host_started <= host_finished and proxy_started <= proxy_finished, 'clock_event_order_invalid')
    interval = (host_started-proxy_started, host_finished-proxy_finished)
    require(interval[0] <= interval[1], 'clock_interval_empty')
    return interval


def apiproxy_clock_envelope(before, after):
    require(all(len(v) == 2 and all(type(n) is int for n in v) and v[0] <= v[1] for v in (before, after)),
            'clock_interval_invalid')
    require(max(before[0], after[0]) <= min(before[1], after[1]), 'clock_intervals_inconsistent')
    envelope = min(before[0], after[0]), max(before[1], after[1])
    require(envelope[1]-envelope[0] <= 50_000_000, 'clock_uncertainty_exceeded')
    return envelope


def validate_clock_anchors(anchors):
    previous = None
    for began, wall, finished in anchors:
        require(all(type(n) is int for n in (began, wall, finished)) and began <= finished, 'clock_anchor_invalid')
        current = wall-finished, wall-began
        if previous:
            require(max(previous[0], current[0])-min(previous[1], current[1]) <= 50_000_000, 'clock_wall_jump')
        previous = current


def pair_apiproxy_events(events):
    pending, pairs = {}, []
    seen = set()
    for event in sorted(events, key=lambda row: row['timestamp_ns']):
        signature, stamp = event['request_signature_sha256'], event['timestamp_ns']
        require(type(stamp) is int and re.fullmatch('[a-f0-9]{64}', signature), 'api_event_invalid')
        key = signature, stamp, event['direction']
        require(key not in seen, 'duplicate_api_event')
        seen.add(key)
        if event['direction'] == '>>':
            require(signature not in pending, 'overlapping_api_events_without_request_id')
            pending[signature] = stamp
        else:
            require(event['direction'] == '<<' and signature in pending, 'api_event_without_begin')
            pairs.append({'request_signature_sha256': signature, 'started_ns': pending.pop(signature), 'finished_ns': stamp})
    require(not pending, 'api_event_without_end')
    return pairs


def apiproxy_pair_fits(command, pair, offset):
    return (pair['request_signature_sha256'] == command['request_signature_sha256'] and
            max(offset[0], command['entered_monotonic_ns']-pair['started_ns']) <=
            min(offset[1], command['decision_monotonic_ns']-pair['finished_ns']))


def attribute_apiproxy_requests(commands, pairs, offset):
    require(offset[0] <= offset[1] and offset[1]-offset[0] <= 50_000_000, 'clock_uncertainty_exceeded')
    result, used = {}, set()
    for command in sorted(commands, key=lambda row: row['entered_monotonic_ns']):
        require(command['result'] == 'passed' and command['command_id'] not in result, 'command_not_correlatable')
        candidates = [i for i, pair in enumerate(pairs) if apiproxy_pair_fits(command, pair, offset)]
        require(len(candidates) == 1, 'api_request_missing_or_ambiguous')
        require(candidates[0] not in used, 'api_request_reused')
        result[command['command_id']] = candidates[0]
        used.add(candidates[0])
    require(len(used) == len(pairs), 'unassigned_owned_api_request')
    return result


def classify_archived_apiproxy(commands, events, command_id, *, log_contiguous, desktop_version,
                               coarse_offset_ns=None, clock_proof=None, clock_anchors=(), probe_bounds=()):
    """Classify normalized archive records without changing the run report or reading live state."""
    try:
        require(log_contiguous is True, 'api_log_coverage_unconfirmed')
        require(0 < len(commands) <= 4104 and len(events) <= 8208, 'api_archive_limit')
        require(type(command_id) is int, 'command_not_correlatable')
        by_id = {}
        for command in commands:
            require(isinstance(command, dict), 'command_not_correlatable')
            number = command.get('command_id')
            start = command.get('entered_monotonic_ns')
            end = command.get('decision_monotonic_ns')
            signature = command.get('request_signature_sha256')
            require(type(number) is int and number not in by_id and command.get('record_complete') is True and
                    isinstance(command.get('run_id'), str) and bool(command['run_id']) and
                    command.get('method') == 'GET' and command.get('api_family') in ('/containers/json', '/volumes') and
                    isinstance(signature, str) and re.fullmatch('[a-f0-9]{64}', signature) and
                    type(start) is int and type(end) is int and start < end, 'command_not_correlatable')
            by_id[number] = command
        target = by_id.get(command_id)
        require(target and target.get('result') == 'passed' and
                all(row['run_id'] == target['run_id'] for row in commands), 'command_not_correlatable')
        for event in events:
            require(isinstance(event, dict), 'api_event_invalid')
            signature = event.get('request_signature_sha256')
            require(type(event.get('timestamp_ns')) is int and event.get('direction') in ('>>', '<<') and
                    isinstance(signature, str) and re.fullmatch('[a-f0-9]{64}', signature), 'api_event_invalid')
        pairs = pair_apiproxy_events(events)
        require(all(p['started_ns'] < p['finished_ns'] for p in pairs), 'clock_event_order_invalid')
        if clock_proof is not None or clock_anchors or probe_bounds:
            require_apiproxy_clock_semantics(clock_proof, desktop_version)
        if clock_anchors or probe_bounds:
            require(len(clock_anchors) == len(probe_bounds) == 2 and
                    all(isinstance(anchor, (list, tuple)) and len(anchor) == 3 for anchor in clock_anchors) and
                    all(isinstance(probe, (list, tuple)) and len(probe) == 4 for probe in probe_bounds),
                    'api_calibration_missing')
            validate_clock_anchors(clock_anchors)
            before, after = probe_bounds
            offset = apiproxy_clock_envelope(apiproxy_clock_interval(*before), apiproxy_clock_interval(*after))
            first = min(row['entered_monotonic_ns'] for row in commands)
            last = max(row['decision_monotonic_ns'] for row in commands)
            require(clock_anchors[0][2] <= first <= last <= clock_anchors[1][0] and
                    before[1] <= first <= last <= after[0] and
                    all(before[3] <= p['started_ns'] < p['finished_ns'] <= after[2] for p in pairs),
                    'api_calibration_unbracketed')
            pair = pairs[attribute_apiproxy_requests(commands, pairs, offset)[command_id]]
            status = 'reliable_match'
        else:
            require(type(coarse_offset_ns) is int, 'api_coarse_alignment_missing')
            offset = (coarse_offset_ns, coarse_offset_ns)
            candidates = [pair for pair in pairs if apiproxy_pair_fits(target, pair, offset)]
            require(len(candidates) == 1, 'api_request_missing_or_ambiguous')
            pair = candidates[0]
            require(not any(apiproxy_pair_fits(row, pair, offset)
                            for row in commands if row['command_id'] != command_id), 'api_request_reused')
            status = 'unique_candidate'
        return {'status': status, 'command_id': command_id,
                'proxy_log_span_ns': pair['finished_ns'] - pair['started_ns']}
    except GateError as error:
        return {'status': 'indeterminate', 'reason': str(error)}


HOST_CLI_BUFFER_LIMIT = 16 * 1024**2
HOST_CLI_OUTPUT_LIMIT = 5 * 1024**2


def readonly_docker_endpoint(environment, docker_home):
    """Resolve the same CLI context without spending an extra Docker invocation."""
    def read(path):
        require(path.is_file() and path.stat().st_size <= 65536, 'host_cli_context_file_invalid')
        with path.open('rb') as stream:
            raw = stream.read(65537)
        require(len(raw) <= 65536, 'host_cli_context_file_invalid')
        result = json.loads(raw)
        require(isinstance(result, dict), 'host_cli_context_file_invalid')
        return result
    def context(name):
        if name is None:
            config = docker_home/'config.json'
            name = read(config).get('currentContext', 'default') if config.exists() else 'default'
        require(isinstance(name, str) and bool(name), 'host_cli_context_file_invalid')
        if name == 'default':
            return 'unix:///var/run/docker.sock'
        key = hashlib.sha256(name.encode()).hexdigest()
        metadata = read(docker_home/'contexts/meta'/key/'meta.json')
        require(metadata.get('Name') == name, 'host_cli_context_identity_mismatch')
        return metadata.get('Endpoints', {}).get('docker', {}).get('Host')
    return effective_docker_endpoint(environment, context)


def host_cli_usage():
    parent = resource.getrusage(resource.RUSAGE_SELF)
    children = resource.getrusage(resource.RUSAGE_CHILDREN)
    # getrusage RSS is bytes on Darwin, KiB on Linux. This is a cumulative
    # high-water mark, not a per-command RSS delta or a sum of simultaneous RSS.
    require(sys.platform in ('darwin', 'linux'), 'host_cli_platform_unsupported')
    scale = 1 if sys.platform == 'darwin' else 1024
    return {'parent_user_seconds': parent.ru_utime, 'parent_system_seconds': parent.ru_stime,
            'children_user_seconds': children.ru_utime, 'children_system_seconds': children.ru_stime,
            'parent_rss_high_water_bytes': int(parent.ru_maxrss)*scale,
            'children_rss_high_water_bytes': int(children.ru_maxrss)*scale}


def require_no_child_processes():
    try:
        os.waitpid(-1, os.WNOHANG)
    except ChildProcessError:
        return
    raise GateError('host_cli_extra_child')


def host_cli_cpu_delta(before, after, role):
    result = {}
    for mode in ('user', 'system'):
        key = role+'_'+mode+'_seconds'
        require(all(type(n) in (int, float) and math.isfinite(n) for n in (before[key], after[key])) and
                0 <= before[key] <= after[key], 'host_cli_cpu_counter_invalid')
        result[mode] = after[key]-before[key]
    return result


def check_host_cli_usage(origin, usage, report):
    parent = host_cli_cpu_delta(origin, usage, 'parent')
    children = host_cli_cpu_delta(origin, usage, 'children')
    peak = report.setdefault('resource_peak', {})
    total = sum(parent.values())+sum(children.values())
    peak['total_cpu_seconds'] = max(peak.get('total_cpu_seconds', 0), total)
    for key in ('parent_rss_high_water_bytes', 'children_rss_high_water_bytes'):
        require(type(usage[key]) is int and usage[key] >= 0, 'host_cli_rss_invalid')
        peak[key] = max(peak.get(key, 0), usage[key])
    require(total < 30, 'host_cli_cpu_limit')
    require(max(usage['parent_rss_high_water_bytes'], usage['children_rss_high_water_bytes']) < 256*1024**2,
            'host_cli_rss_limit')


def check_host_cli_buffers(life, report):
    seen = set()
    def size(value):
        if id(value) in seen:
            return 0
        seen.add(id(value))
        amount = sys.getsizeof(value)
        if isinstance(value, dict):
            amount += sum(size(k)+size(v) for k, v in value.items())
        elif isinstance(value, (list, tuple)):
            amount += sum(size(v) for v in value)
        return amount
    # Reserve bounded config decode and command output/decoding buffers, while
    # measuring the live report/environment graph and JSON serialization space.
    buffers = size((report, life.env))+1024**2+3*65536
    require(buffers <= HOST_CLI_BUFFER_LIMIT, 'host_cli_buffer_limit')
    raw = json.dumps(report, separators=(',', ':')).encode()
    require(len(raw) <= HOST_CLI_OUTPUT_LIMIT, 'host_cli_output_limit')
    buffers += 2*len(raw)
    require(buffers <= HOST_CLI_BUFFER_LIMIT, 'host_cli_buffer_limit')
    peak = report.setdefault('resource_peak', {})
    peak['application_buffer_accounted_bytes'] = max(peak.get('application_buffer_accounted_bytes', 0), buffers)


def run_host_cli_comparison(life, report, window_started_ns, usage_origin):
    """One serial, empty-selector host measurement; never starts a deployment.

    The outside driver owns an exclusive attempt receipt and private-file cleanup.
    No VM logs, calibration, resource monitor, sibling subprocesses, or retries.
    """
    report.update(measurement_result='failed', groups=[], commands=life.command_evidence.records)
    require(life.thread is None and life.sample_thread_id is None and threading.active_count() == 1 and
            not life.command_evidence.records, 'host_cli_independent_process_required')
    life.phase = 'host_cli_readonly'
    request_deadline = window_started_ns+118*10**9
    last_start = None

    def check(deadline=request_deadline):
        require(time.monotonic_ns() < request_deadline, 'host_cli_request_deadline_exceeded')
        require(time.monotonic_ns() < deadline, 'host_cli_group_deadline_exceeded')
        check_host_cli_usage(usage_origin, host_cli_usage(), report)
        check_host_cli_buffers(life, report)

    try:
        check()
        for index in range(20):
            group = {'index': index+1, 'started_monotonic_ns': time.monotonic_ns(), 'result': 'failed', 'command_ids': []}
            report['groups'].append(group)
            group_deadline = min(group['started_monotonic_ns']+4*10**9, request_deadline)
            try:
                for kind in ('container', 'volume'):
                    check(group_deadline)
                    if last_start is not None:
                        target = last_start+10**9
                        while time.monotonic_ns() < target:
                            check(group_deadline)
                            time.sleep(min(.05, max(0, (min(target, group_deadline)-time.monotonic_ns())/1e9)))
                    require_no_child_processes()
                    before = host_cli_usage()
                    count = len(life.command_evidence.records)
                    require(count < 40, 'host_cli_command_limit')
                    check(group_deadline)
                    try:
                        objects = life.owned(kind, timeout=(group_deadline-time.monotonic_ns())/1e9, output_limit=65536)
                    finally:
                        after = host_cli_usage()
                        require_no_child_processes()
                        require(len(life.command_evidence.records) == count+1, 'host_cli_command_record_missing')
                        record = life.command_evidence.records[-1]
                        delta = host_cli_cpu_delta(before, after, 'children')
                        record.update(child_user_cpu_seconds=delta['user'], child_system_cpu_seconds=delta['system'],
                                      children_rss_high_water_bytes=after['children_rss_high_water_bytes'])
                        group['command_ids'].append(record['command_id'])
                        last_start = record['spawn_started_monotonic_ns']
                        check_host_cli_usage(usage_origin, after, report)
                    require(not objects, 'host_cli_unexpected_objects')
                    check(group_deadline)
            finally:
                group['finished_monotonic_ns'] = time.monotonic_ns()
                group['duration_seconds'] = (group['finished_monotonic_ns']-group['started_monotonic_ns'])/1e9
            require(group['duration_seconds'] < 4, 'host_cli_group_deadline_exceeded')
            group['result'] = 'passed'
        starts = [r['spawn_started_monotonic_ns'] for r in report['commands']]
        require(len(report['groups']) == 20 and len(starts) == 40 and
                all(b-a >= 10**9 for a, b in zip(starts, starts[1:])) and
                all(r['result'] == 'passed' and r['record_complete'] for r in report['commands']),
                'host_cli_samples_incomplete')
        check()
        report['measurement_result'] = 'passed'
    except BaseException:
        report['measurement_result'] = 'failed'
        raise


def diagnostic_markers(raw):
    return [marker for marker in ('permission denied','operation not permitted','chown','setgid','setuid','cannot load certificate',
        'is a directory','failed parsing config','unknown flag','read-only file system','no such file or directory',
        'failed to solve','failed to resolve','failed to authorize','certificate signed','no space left',
        'context canceled','connection refused','proxyconnect','tls handshake','unexpected eof',
        'not found','unsupported','traceback','syntaxerror','keyerror','no builder','timeout','timed out',
        'exec format','cannot connect','not accessible','binary not found','error response from daemon',
        'failed to initialize database','failed to ensure export session store','does not exist','sqlstate',
        'psql:','connection to server','server closed the connection unexpectedly','database system is starting up',
        'authentication failed','resource temporarily unavailable','too many open files','exec failed',
        'protection readiness','protection initialization',
        'failed to compute cache key','failed to calculate checksum','content digest',
        'failed to fetch anonymous token','unexpected status from head request',
        'failed to read dockerfile','error exporting','failed to export','failed to copy',
        '初始化失败','监听绑定失败','配置无效') if marker.encode() in raw.lower()]



class BuildProgress:
    """Bounded state from contiguous bytes already captured by one product command."""
    CHUNK=32768
    LIMIT=8*1024**2

    def __init__(self):
        self.scanned_bytes=0
        self.pending=b''
        self.steps={}
        self.status='complete'
        self.cpu_seconds=0.0
        self.observation_seconds=0.0
        self.started_ns=None
        self.finished_ns=None

    def reject(self, status):
        self.status=status
        self.pending=b''

    @staticmethod
    def stage(command):
        if re.match(r'run apt-get(?:\s|$)',command):return 'apt'
        if re.match(r'run (?:python -m )?pip install(?:\s|$)',command):
            if re.search(r'(?:^|\s)--no-deps(?:\s|$)',command) and re.search(r'(?:^|\s)/tmp/common-python(?:\s|$)',command):return 'common_package'
            return 'python_dependency'
        if re.match(r'run (?:python -m pip check|python -c)(?:\s|$)',command):return 'verification'
        if re.match(r'run grep -v ',command) and re.search(r'&& pip install(?:\s|$)',command):return 'python_dependency'
        return 'other'

    def line(self, raw, observed):
        text=raw.decode(errors='replace').lower()
        framed=re.match(r'#([0-9]+) \[',text)
        if framed and (len(framed[1])>5 or '\r' in text or '\ufffd' in text):
            self.reject('invalid');return
        title=re.fullmatch(r'#([0-9]{1,5}) \[[^\]\n]+\] (.+)',text)
        if framed and not title:self.reject('invalid');return
        if title:
            number,command=title.groups()
            if number in self.steps:self.reject('invalid');return
            if len(self.steps)>=64:self.reject('over_budget');return
            self.steps[number]={'stage':self.stage(command),'state':'running',
                                'first_observed_monotonic_ns':observed,'last_observed_monotonic_ns':observed}
            return
        end=re.match(r'#([0-9]{1,5}) (done(?:\s|$)|cached(?:\s|$)|error:|canceled(?:\s|$))',text)
        if end:
            if end[1] not in self.steps:self.reject('invalid');return
            step=self.steps[end[1]]
            if step['state']!='running':self.reject('invalid');return
            step['state']=end[2].strip().rstrip(':')
            step['last_observed_monotonic_ns']=observed
        else:
            body=re.match(r'#([0-9]{1,5}) ',text)
            if body and body[1] in self.steps:self.steps[body[1]]['last_observed_monotonic_ns']=observed

    def poll(self, output):
        if self.status!='complete':return
        began=time.monotonic();cpu=time.thread_time()
        try:
            if self.cpu_seconds>=1:self.reject('over_budget');return
            size=os.fstat(output.fileno()).st_size
            if size<self.scanned_bytes:self.reject('invalid');return
            if self.scanned_bytes>=self.LIMIT:
                if size>self.scanned_bytes:self.reject('over_budget')
                return
            raw=os.pread(output.fileno(),min(self.CHUNK,self.LIMIT-self.scanned_bytes),self.scanned_bytes)
            self.scanned_bytes+=len(raw)
            observed=time.monotonic_ns()
            if self.started_ns is None:self.started_ns=observed
            self.finished_ns=observed
            # Keep only one bounded partial line, never retain the raw body.
            for piece in raw.splitlines(keepends=True):
                self.pending+=piece
                if len(self.pending)>4096:self.reject('over_budget');break
                if self.pending.endswith(b'\n'):
                    line=self.pending[:-1].removesuffix(b'\r');self.pending=b''
                    self.line(line,observed)
                    if self.status!='complete':break
            if self.scanned_bytes==self.LIMIT and size>self.scanned_bytes:self.reject('over_budget')
        except Exception:
            self.reject('unavailable')
        finally:
            self.cpu_seconds+=max(0,time.thread_time()-cpu)
            self.observation_seconds+=max(0,time.monotonic()-began)
            if self.cpu_seconds>=1:self.reject('over_budget')

    def snapshot(self, output, *, final_read=True):
        # Deadline evidence may read one final chunk. Cancellation evidence
        # freezes only the prefix already observed by the original wait loop.
        began=time.monotonic();cpu=time.thread_time()
        prior_cpu=self.cpu_seconds;prior_wall=self.observation_seconds
        if final_read:
            self.poll(output)
        if self.status=='complete':
            try:
                size=os.fstat(output.fileno()).st_size
                if size<self.scanned_bytes:self.reject('invalid')
                elif size>self.scanned_bytes:self.reject('unread')
                elif self.pending:self.reject('truncated')
            except Exception:self.reject('unavailable')
        progress={'status':self.status if self.status!='complete' else 'unavailable','stage':'unknown'}
        if self.status=='complete':
            active=[x for x in self.steps.values() if x['state']=='running' or (final_read and x['state']=='canceled')]
            if len(active)>1:progress={'status':'ambiguous','stage':'unknown'}
            elif active and (final_read or active[0]['stage']!='other'):progress={'status':'unique',**active[0]}
        result={'status':self.status,'progress':progress,'scanned_bytes':self.scanned_bytes,
                'steps_observed':len(self.steps),'parser_cpu_seconds':round(self.cpu_seconds,6),
                'observation_seconds':round(self.observation_seconds,6),
                'observed_started_monotonic_ns':self.started_ns,'observed_finished_monotonic_ns':self.finished_ns}
        if len(json.dumps(result,separators=(',',':')).encode())>4096:
            self.reject('over_budget');result.update(status=self.status,progress={'status':self.status,'stage':'unknown'},steps_observed=0)
        # Include final framing and serialization, without counting poll twice.
        self.cpu_seconds=prior_cpu+max(0,time.thread_time()-cpu)
        self.observation_seconds=prior_wall+max(0,time.monotonic()-began)
        if self.cpu_seconds>=1:
            self.reject('over_budget');result.update(status=self.status,progress={'status':self.status,'stage':'unknown'})
        result.update(parser_cpu_seconds=round(self.cpu_seconds,6),observation_seconds=round(self.observation_seconds,6))
        return result


def record_build_before_resource_cancel(life, observer, output, timing, deadline, error):
    failure = getattr(life, 'resource_failure', None)
    if not isinstance(error, GateError) or not failure or str(error) != life.failure:
        return
    frozen = time.monotonic_ns()
    summary = {'status': 'unavailable', 'progress': {'status': 'unavailable', 'stage': 'unknown'}}
    try:
        sample_start = round(failure['sample_started_monotonic'] * 1e9)
        sample_end = round(failure['sample_finished_monotonic'] * 1e9)
        if (failure.get('error_code') != str(error) or failure.get('phase') != timing['phase'] or
                not timing['spawn_finished_monotonic_ns'] <= sample_start <= sample_end <= frozen):
            summary['status'] = summary['progress']['status'] = 'unattributed'
        elif time.monotonic() >= deadline:
            summary['status'] = summary['progress']['status'] = 'deadline'
        else:
            summary = observer.snapshot(output, final_read=False)
            if time.monotonic() >= deadline:
                summary = {'status': 'deadline', 'progress': {'status': 'deadline', 'stage': 'unknown'}}
    except Exception:
        summary = {'status': 'unavailable', 'progress': {'status': 'unavailable', 'stage': 'unknown'}}
    life.last_failure = {
        'termination': 'resource_guard', 'public_build': summary,
        'build_command': {key: timing[key] for key in ('run_id', 'phase', 'command_id', 'spawn_finished_monotonic_ns')},
        'frozen_monotonic_ns': frozen, 'diagnostic_seconds': round((time.monotonic_ns()-frozen)/1e9, 6),
    }


@contextmanager
def observe_product_build(life, args, output, sampling):
    service=life.phase.removeprefix('product_image_').replace('_','-')
    eligible=(not sampling and life.phase.startswith('product_image_') and service in life.product_services and
              args==['make','build-images','IMAGE_BUILD_ARGS=--verify --jobs 1 --services '+service+
                     ' --registry localhost:5001 --tag '+life.run_id])
    observer=BuildProgress() if eligible else None
    try:
        yield observer
    except GateError as error:
        if observer is not None and str(error)=='command_deadline_exceeded':
            began=time.monotonic()
            try:summary=observer.snapshot(output)
            except Exception:summary={'status':'unavailable','progress':{'status':'unavailable','stage':'unknown'}}
            life.last_failure={'termination':'deadline','public_build':summary,
                               'diagnostic_seconds':round(time.monotonic()-began,6)}
        raise


def public_build_failure_diagnostic(raw, proxy_provenance=None):
    """One bounded public BuildKit parser; never export arbitrary output or endpoints."""
    proxies={}
    proxy_provenance=proxy_provenance if isinstance(proxy_provenance,dict) else {}
    for role,source in (('buildkit','docker_info'),('run_build_args','docker_info'),('host_cli','host_environment')):
        item=(proxy_provenance or {}).get(role)
        valid=(isinstance(item,dict) and set(item)=={'source','http','https'} and item['source']==source and
               all(item[k] in ('none','loopback','desktop_internal') for k in ('http','https')) and
               (role!='host_cli' or 'desktop_internal' not in (item['http'],item['https'])))
        proxies[role]={'status':'observed',**item} if valid else {'status':'unavailable'}
    unknown_transport={'operation':'unknown','operation_status':'unavailable',
                       'endpoint':'unknown','endpoint_status':'unavailable','endpoint_candidates':[]}
    value={'status':'complete',
           'limits_exceeded':[], 'reasons':['unclassified'],'steps':[], 'inputs':[],
           'dockerfile_lines':[], 'http_statuses':[], 'process_exit_codes':[],
           'apt':{'status':'unavailable','phase':'unknown','error_kinds':[], 'signature_kinds':[], 'http_statuses':[], 'sources':[],
                  'transport':dict(unknown_transport),'prerequisite_kinds':[], 'error_sequence':[]},
           'base':{'status':'unavailable','kind':None,'resolved_digest':None}, 'proxy_provenance':proxies}
    def over_budget(reason):
        return {**value,'status':'over_budget','limits_exceeded':[reason], 'reasons':['unclassified'],
                'steps':[], 'inputs':[], 'dockerfile_lines':[], 'http_statuses':[], 'process_exit_codes':[],
                'apt':{'status':'unavailable','phase':'unknown','error_kinds':[], 'signature_kinds':[], 'http_statuses':[], 'sources':[],
                       'transport':dict(unknown_transport),'prerequisite_kinds':[], 'error_sequence':[]},
                'base':{'status':'unavailable','kind':None,'resolved_digest':None}}
    if len(raw)>131072:return over_budget('input_bytes')
    text=raw.decode(errors='replace').lower()
    errors='\n'.join(line for line in text.splitlines() if 'error:' in line or 'failed to solve:' in line)
    frames='\n'.join(line.strip() for line in text.splitlines() if line.lstrip().startswith('> '))
    value['reasons']=[name for name,pattern in (
        ('context_input_missing',r'failed to calculate checksum[^\n]*not found'),
        ('content_digest_missing',r'content digest sha256:[a-f0-9]{64}[^\n]*not found'),
        ('base_metadata_resolution',r'failed to resolve source metadata'),
        ('registry_authorization',r'failed to authorize|failed to fetch anonymous token'),
        ('registry_http_status',r'unexpected status from'),
        ('dockerfile_process_exit',r'did not complete successfully: exit code:'),
        ('export_failed',r'failed to export'),
    ) if re.search(pattern,errors)] or ['unclassified']
    value['steps']=[name for name,pattern in (
        ('base_metadata',r'load metadata for'),('dockerfile',r'load build definition'),('context',r'load build context'),
        ('copy',r'\] copy '),('package_install',r'\] run .*apt-get'),('run',r'\] run '),
        ('export',r'exporting to (?:image|docker image format)|failed to export'),
    ) if re.search(pattern,frames+'\n'+errors)]
    value['inputs']=sorted('dist/release-linux-arm64/'+name.removesuffix('-backend') for name in BACKENDS+('runtime-log',)
                          if 'dist/release-linux-arm64/'+name.removesuffix('-backend') in errors)
    value['dockerfile_lines']=sorted({int(n) for n in re.findall(r'(?m)^\s*(?:[^\s]+/)?dockerfile(?:\.prebuilt)?:([1-9][0-9]{0,4})\s*$',text)})
    value['http_statuses']=sorted({int(n) for n in re.findall(r'unexpected status[^\n]*?:\s+([45][0-9]{2})(?:\s|$)',errors)})
    value['process_exit_codes']=sorted({int(n) for n in re.findall(r'did not complete successfully: exit code:\s*([0-9]{1,3})(?:\D|$)',errors) if int(n)<=255})
    base_kinds={'python:'+version:'python_'+version.replace('.','_').replace('-','_')
                for version in ('3.11-slim','3.12-slim','3.11-slim-bookworm','3.12-slim-bookworm')}
    base_kinds['debian-slim:bookworm']='debian_bookworm_slim'
    bases={(base_kinds[reference],digest) for reference,digest in re.findall(
        r'(?m)^#[0-9]+ \[[^\]\n]+\] from localhost:5001/([^\s@]+)@sha256:([a-f0-9]{64})(?:\s|$)',text)
        if reference in base_kinds}
    if len(bases)==1:
        kind,digest=next(iter(bases));value['base']={'status':'resolved','kind':kind,'resolved_digest':'sha256:'+digest}
    elif bases:value['base']['status']='ambiguous'
    failed=set(re.findall(r'(?m)^#([0-9]+) error:',text))
    apt_steps=set(re.findall(r'(?m)^#([0-9]+) \[[^\]\n]+\] run .*\bapt-get(?:\s|$)',text))
    if len(failed)==1 and failed<=apt_steps:
        step=next(iter(failed))
        # Preserve indentation after the timestamp. Only explicitly owned error
        # records can introduce continuations; progress/other output closes them.
        prerequisite_patterns=(
            ('temporary_config_failed',r"^(?:couldn't create temporary file [^\n]+ for passing config to apt-key|couldn't create tempfile names for passing config to apt-key)(?:[.!]|\s|$)"),
            ('temporary_keyring_failed',r'^could not create temporary gpg home directory(?:\s|$)'),
            ('signature_split_failed',r"^(?:splitting up [^\n]+ into data and signature failed|splitting of clearsigned file [^\n]+ failed as it doesn't contain all expected parts)(?:[.!]|\s|$)"),
            ('verifier_execution_failed',r"^(?:could not execute 'apt-key' to verify signature|unknown error executing apt-key)(?:[.!]|\s|$)"),
            ('signed_file_invalid',r"^signed file (?:isn't|is not) valid\b"),
            ('hash_mismatch',r'^hash sum mismatch(?:\s|$)'),
            ('size_mismatch',r'^size mismatch(?:\s|$)'))
        def prerequisites(line):
            message=re.sub(r'^[ew]:\s*','',line.strip())
            message=re.sub(r'^gpg error: .*?:\s+','',message)
            return [kind for kind,pattern in prerequisite_patterns if re.search(pattern,message)]
        scoped=[];error_records=[];in_error=False
        error_start=(r"^(?:e:|w:|err:[0-9]+\b|dpkg(?:-deb)?:|failed to fetch|could not|timed out|temporary failure|"
                     r"couldn't connect|failed to connect|unable to connect|error (?:while )?(?:reading|receiving)\b|"
                     r'failed to (?:read|receive)\b)')
        continuation_start=(r'^(?:[45][0-9]{2}\b|(?:the following )?signatures\b|no_pubkey\b|expkeysig\b|badsig\b|'
                            r'at least one invalid signature was encountered\b|clearsigned file\b|(?:the )?repository\b)')
        for raw_line in text.splitlines():
            match=re.match(r'^#'+step+r'[ \t]+(?:[0-9]+(?:\.[0-9]+)?[ \t])?(.*)$',raw_line)
            if not match:
                in_error=False;continue
            line=match[1];stripped=line.strip()
            if not stripped or re.match(r'^(?:\[|error:)',stripped):
                in_error=False;continue
            scoped.append(line)
            if re.match(r'^(?:get:|hit:|ign:)',stripped):
                in_error=False;continue
            if re.match(error_start,stripped) or (line[:1] not in (' ','\t') and prerequisites(line)):
                kind=('fetch' if stripped.startswith('err:') else 'warning' if stripped.startswith('w:') else
                      'continuation' if in_error and line[:1] in (' ','\t') and not stripped.startswith('e:') else 'error')
                error_records.append((line,kind));in_error=True
            elif in_error and line[:1] in (' ','\t') and (re.match(continuation_start,stripped) or prerequisites(line)):
                error_records.append((line,'continuation'))
            else:
                in_error=False
        if len(error_records)>16:return over_budget('apt_error_records')
        scoped='\n'.join(scoped);error_lines='\n'.join(line for line,kind in error_records)
        phases=set()
        if re.search(r'(?:failed to fetch|err:[0-9]+)[^\n]*https?://\S*/dists/',error_lines):phases.add('index_download')
        if re.search(r'failed to fetch[^\n]*https?://\S*\.deb(?:\s|$)',error_lines):phases.add('deb_download')
        if re.search(r'dpkg(?:-deb)?:.*error|sub-process .*dpkg.*error',error_lines):phases.add('dpkg')
        signature_patterns=(
            ('missing_key',r'(?:^|\n)\s*(?:[ew]:\s*)?no_pubkey\b|\bpublic key is not available:\s*no_pubkey\b'),
            ('expired_key',r'(?:^|\n)\s*(?:[ew]:\s*)?expkeysig\b|\bthe following signatures were invalid:\s*expkeysig\b'),
            ('bad_signature',r'(?:^|\n)\s*(?:[ew]:\s*)?badsig\b|\bthe following signatures were invalid:\s*badsig\b|\bat least one invalid signature was encountered\b'),
            ('unsigned_repository',r"(?:^|\n)\s*(?:[ew]:\s*)?(?:the )?repository [^\n]+ is not signed\b"),
            ('invalid_clearsigned',r"(?:^|\n)\s*(?:[ew]:\s*)?clearsigned file (?:isn't|is not) valid\b"))
        verification_pattern=r"\bthe following signatures (?:couldn't|could not) be verified\b|(?:^|\n)\s*(?:[ew]:\s*)?signatures (?:couldn't|could not) be verified\b"
        def signatures(line):
            specific=[kind for kind,pattern in signature_patterns if re.search(pattern,line)]
            return specific or (['verification_failed'] if re.search(verification_pattern,line) else [])
        signature_kinds=signatures(error_lines)
        patterns=(('dns',r'temporary failure resolving|could not resolve|name or service not known'),
                  ('timeout',r'timed out|connection timeout|i/o timeout'),
                  ('connection',r'connection failed|could not connect|failed to connect|connection refused'),
                  ('tls',r'could not handshake|certificate verification|certificate verify failed|certificate is not trusted'),
                  ('signature',None),
                  ('package_missing',r'unable to locate package|has no installation candidate'),
                  ('download',r'failed to fetch|index files failed to download|unable to fetch some archives'),
                  ('dpkg',r'dpkg(?:-deb)?:.*error|sub-process .*dpkg.*error'),
                  ('lock',r'could not get lock|unable to acquire[^\n]*lock'),('no_space',r'no space left on device'))
        kinds=[kind for kind,pattern in patterns if (bool(signature_kinds) if kind=='signature' else re.search(pattern,error_lines))]
        http_pattern=r'\b([45][0-9]{2}) (?:bad request|unauthorized|forbidden|not found|proxy authentication required|request timeout|too many requests|internal server error|bad gateway|service unavailable|gateway timeout)\b'
        statuses=sorted({int(n)for n in re.findall(http_pattern,error_lines)})
        if statuses:kinds.append('http')
        sequence=[];prerequisite_kinds=set()
        for line,kind in error_records:
            prior=prerequisites(line);prerequisite_kinds.update(prior)
            signed=signatures(line)
            signals=prior+signed+[name for name,pattern in patterns if (bool(signed) if name=='signature' else re.search(pattern,line))]
            observed_statuses=sorted({int(n) for n in re.findall(http_pattern,line)})
            if observed_statuses:signals.append('http')
            sequence.append({'kind':kind,'signals':list(dict.fromkeys(signals)) or ['unclassified'],
                             'http_statuses':observed_statuses})
        sources=set()
        suites={'bullseye','bullseye-updates','bullseye-security','bookworm','bookworm-updates','bookworm-security','trixie','trixie-updates','trixie-security'}
        for url in re.findall(r'https?://[^\s]+',scoped):
            try:
                parsed=urllib.parse.urlsplit(url);port=parsed.port
            except ValueError:continue
            if parsed.hostname not in ('deb.debian.org','security.debian.org') or parsed.username or parsed.password or parsed.query or parsed.fragment or port not in (None,80,443):continue
            match=re.match(r'^/(debian(?:-security)?)/(?:dists/([^/\s]+)(?:/|$)|pool/)',parsed.path)
            if not match:continue
            suite=match[2] if match[2] in suites else 'unknown'
            sources.add((parsed.scheme,'debian_security'if match[1]=='debian-security'else'debian',suite))
        # Classify only explicit error wording. A fetch URL or [IP: ...] is
        # never evidence of the endpoint on which a connection/read failed.
        operations=set();endpoints=set()
        def endpoint_kind(target):
            if any(ord(c)<=32 or ord(c)==127 for c in target):return 'unknown'
            try:
                endpoint=urllib.parse.urlsplit(target if '://' in target else 'http://'+target)
                port=endpoint.port
            except ValueError:return 'unknown'
            if (endpoint.scheme not in ('http','https') or endpoint.username is not None or endpoint.password is not None or
                endpoint.query or endpoint.fragment or endpoint.netloc.endswith(':') or endpoint.path not in ('','/') or
                (port is not None and not 0<port<=65535)):
                return 'unknown'
            if endpoint.hostname=='http.docker.internal':return 'desktop_proxy'
            if endpoint.hostname in ('deb.debian.org','security.debian.org'):return 'official_debian'
            return 'unknown'
        connect=r"\b(?:could not|couldn't|failed to|unable to) connect\b(?: to ([^\s(),;]+))?"
        body_read=(r'\b(?:error (?:while )?(?:reading|receiving)|failed to (?:read|receive)|'
                   r'timed out (?:while )?(?:reading|receiving)) (?:the )?(?:response )?body\b(?: from ([^\s(),;]+))?')
        for line,kind in error_records:
            line=line.strip()
            for operation,pattern in (('connect',connect),('body_read',body_read)):
                for match in re.finditer(pattern,line):
                    operations.add(operation)
                    if match[1]:endpoints.add(endpoint_kind(match[1]))
        transport=dict(unknown_transport)
        transport['endpoint_candidates']=sorted(endpoints)
        for field,candidates in (('operation',operations),('endpoint',endpoints)):
            if len(candidates)>1:transport[field+'_status']='ambiguous'
            elif candidates and candidates!={'unknown'}:
                transport[field]=next(iter(candidates));transport[field+'_status']='explicit'
        value['apt']={'status':'parsed','phase':next(iter(phases))if len(phases)==1 else'unknown','error_kinds':kinds or ['other'],
                      'signature_kinds':signature_kinds,
                      'http_statuses':statuses,'sources':[{'scheme':scheme,'repository':repository,'suite':suite}for scheme,repository,suite in sorted(sources)],
                      'transport':transport, 'prerequisite_kinds':[kind for kind,pattern in prerequisite_patterns if kind in prerequisite_kinds],
                      'error_sequence':sequence}
        if len(sources)>8 or len(statuses)>8:return over_budget('apt_collections')
    elif failed & apt_steps:value['apt']['status']='ambiguous'
    if any(len(value[k])>8 for k in ('dockerfile_lines','http_statuses','process_exit_codes')):return over_budget('build_collections')
    if len(json.dumps(value,separators=(',',':')).encode())>4096:return over_budget('structured_bytes')
    return value


def minio_product_contract(source):
    pattern = (r'git clone --depth 1 --branch (?P<release>\S+) '
        r'https://github\.com/minio/(?P<name>minio|mc)\.git (?P=name) &&\s*\\\s*'
        r'test "\$\(git -C (?P=name) rev-parse HEAD\)" = (?P<commit>[0-9a-f]{40})\b')
    rows = [match.groupdict() for match in re.finditer(pattern,source)]
    require(len(rows)==2 and {row['name'] for row in rows}=={'minio','mc'},'minio_product_recipe_invalid')
    require(all(re.fullmatch(r'RELEASE\.\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}Z',row['release']) for row in rows),
            'minio_product_recipe_invalid')
    return {row['name']:{'release':row['release'],'source_commit':row['commit']} for row in rows}


def verify_minio_product(life):
    expected=minio_product_contract((life.checkout/'scripts/infra/Dockerfile.minio').read_text())
    tag='addp-minio:'+expected['minio']['release']
    metadata=json.loads(life.docker('image','inspect',tag,'--format',
        '{"id":{{json .Id}},"architecture":{{json .Architecture}},"os":{{json .Os}}}'))
    image_id=metadata.get('id','')
    require(re.fullmatch(r'sha256:[0-9a-f]{64}',image_id) and metadata.get('architecture')=='arm64' and
            metadata.get('os')=='linux','minio_product_image_identity_invalid')
    proof={'image_id':image_id,'platform':'linux/arm64','components':{}}
    for name in ('minio','mc'):
        output=life.docker('run','--pull','never','--name',life.run_id+'-verify-'+name,
            '--label',f'{LABEL}={life.run_id}','--label',LABEL+'.role=oneshot',
            '--cpus','.25','--memory','256m','--network','none','--read-only',
            '--tmpfs','/data:rw,noexec,nosuid,size=1m','--tmpfs','/tmp:rw,noexec,nosuid,size=16m',
            '--entrypoint','/usr/local/bin/'+name,image_id,'--version',timeout=30)
        rows=re.findall(r'^'+name+r' version (\S+) \(commit-id=([0-9a-f]{40})\)\r?$',output,re.M)
        require(len(rows)==1 and rows[0]==(expected[name]['release'],expected[name]['source_commit']),
                'minio_product_'+name+'_version_mismatch')
        proof['components'][name]={**expected[name],'version_output_sha256':hashlib.sha256(output.encode()).hexdigest()}
    life.minio_image=image_id
    life.minio_provenance=proof


def module(name, root=ROOT):
    import importlib.util
    spec = importlib.util.spec_from_file_location(name.replace('-', '_'), root / 'scripts/test' / (name + '.py'))
    value = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = value
    spec.loader.exec_module(value)
    return value


def safe_environment():
    return {k: v for k, v in os.environ.items() if k in {'PATH', 'HOME', 'TMPDIR', 'DOCKER_HOST', 'DOCKER_CONTEXT'}}


def validate_profile(environment, machine, daemon):
    require(not any(environment.get(k) for k in ('GITHUB_ACTIONS', 'ADDP_ONLINE_HOSTED', 'ADDP_ONLINE_OWNER_MANAGED',
                                                'ADDP_ONLINE_HOST', 'ADDP_ONLINE_LOCAL_SGM')), 'github_or_online_profile_forbidden')
    require(machine in ('arm64', 'aarch64') and daemon in ('arm64', 'aarch64'), 'native_arm64_docker_required')


def effective_docker_endpoint(environment, context_reader):
    # DOCKER_CONTEXT takes precedence over DOCKER_HOST in the Docker CLI.
    if environment.get('DOCKER_CONTEXT'):
        endpoint=context_reader(environment['DOCKER_CONTEXT'])
    elif environment.get('DOCKER_HOST'):
        endpoint=environment['DOCKER_HOST']
    else:
        endpoint=context_reader(None)
    require(isinstance(endpoint,str) and endpoint.startswith('unix://') and endpoint[7:].startswith('/'), 'local_unix_docker_required')
    return endpoint


def daemon_build_proxies(info, *, client=False):
    """Reuse only the local daemon's credential-free public build transport."""
    result = {}
    for field, key in (('HTTPProxy', 'HTTP_PROXY'), ('HTTPSProxy', 'HTTPS_PROXY')):
        value = info.get(field)
        if not value:
            continue
        value = value if '://' in value else 'http://' + value
        parsed = urllib.parse.urlsplit(value)
        hosts = ('localhost', '127.0.0.1', '::1') if client else ('http.docker.internal', 'localhost', '127.0.0.1', '::1')
        require(parsed.scheme in ('http', 'https') and parsed.hostname in hosts and
                not parsed.username and not parsed.password and parsed.path in ('', '/') and
                not parsed.query and not parsed.fragment, 'credential_free_local_daemon_proxy_required')
        result[key] = value
    return result


def build_proxy_facts(proxies,source):
    require(source in ('docker_info','host_environment'),'build_proxy_source_invalid')
    checked=daemon_build_proxies({'HTTPProxy':proxies.get('HTTP_PROXY'),'HTTPSProxy':proxies.get('HTTPS_PROXY')},client=source=='host_environment')
    return {'source':source,**{name:('none'if key not in checked else 'desktop_internal'if urllib.parse.urlsplit(checked[key]).hostname=='http.docker.internal'else'loopback')
                              for name,key in (('http','HTTP_PROXY'),('https','HTTPS_PROXY'))}}


def private_docker_client(life, endpoint):
    directory=life.work/'docker-client'
    directory.mkdir(mode=0o700)
    config={'auths':{},'cliPluginsExtraDirs':[str(Path.home()/'.docker/cli-plugins')]}
    path=directory/'config.json'
    with open(path,'x',opener=lambda p,f:os.open(p,f,0o600)) as stream:
        json.dump(config,stream)
    life.env.pop('DOCKER_CONTEXT',None)
    life.env.update(DOCKER_HOST=endpoint,DOCKER_CONFIG=str(directory))
    return directory


def validate_resources(rows, allowed_exits=(), *, normal_stops=(), label=LABEL):
    cpu = memory = 0
    for row in rows:
        host, state = row['HostConfig'], row['State']
        require(not state.get('OOMKilled'), 'owned_container_oom')
        if state.get('Status') in ('exited', 'dead'):
            # BuildKit's verified normal `buildx stop` exits 1. Only that
            # explicitly stopped, exact owned builder may use this status.
            planned_builder = row.get('Id') in allowed_exits
            require(state.get('ExitCode') == 0 or planned_builder and state.get('Status')=='exited' and state.get('ExitCode')==1, 'owned_container_failed')
            labels=row.get('Config',{}).get('Labels',{}) or {}
            require(row.get('Id') in allowed_exits or row.get('Id') in normal_stops and state.get('ExitCode') == 0 or labels.get('com.docker.compose.service') in ('runtime-log-store-init','trace-store-init') or labels.get(label+'.role')=='oneshot', 'owned_service_exited')
        if not state.get('Running'):
            continue
        quota = host.get('NanoCpus', 0) / 1e9
        if not quota and host.get('CpuQuota', 0) > 0 and host.get('CpuPeriod', 0) > 0:
            quota = host['CpuQuota'] / host['CpuPeriod']
        require(quota > 0 and host.get('Memory', 0) > 0, 'owned_container_without_hard_limits')
        cpu += quota
        memory += host['Memory']
    require(cpu <= 8 + 1e-7 and memory <= 12 * 1024**3, 'aggregate_hard_limit_exceeded')
    return cpu, memory


def isolate(document, run_id, images, *, label=LABEL, limits=LIMITS):
    result = {'name': run_id, 'services': {}, 'networks': {
        'data': {'internal': True, 'labels': {label: run_id}},
        'entry': {'labels': {label: run_id}}}, 'volumes': {}}
    for name, original in document.items():
        service = copy.deepcopy(original)
        require(name in limits and not service.get('privileged') and 'network_mode' not in service, 'unexpected_service_contract')
        service.update(container_name=run_id + '-' + name, image=images.get(name, service.get('image')),
                       restart='no', labels={**service.get('labels', {}), label: run_id},
                       networks={'data': {'aliases': [name]}}, cpus=limits[name][0], mem_limit=f'{limits[name][1]}m')
        require(isinstance(service.get('image'),str) and service['image'], 'every_service_requires_built_image')
        for key in ('build', 'depends_on', 'ports', 'profiles', 'extends'):
            service.pop(key, None)
        mounts = []
        for mount in service.get('volumes', []):
            target = mount['target']
            if target == '/var/log/addp':
                source = 'runtime-logs'
            elif mount['type'] == 'volume':
                source = str(mount['source'])
            else:
                # Only product configuration and this run's private TLS are mounts.
                require(mount.get('read_only') and not target.startswith('/capacity'), 'unexpected_writable_bind')
                mounts.append(mount)
                continue
            result['volumes'][source] = {'labels': {label: run_id}}
            mounts.append({'type': 'volume', 'source': source, 'target': target, 'read_only': mount.get('read_only', False), 'volume':{'nocopy':True}})
        service['volumes'] = mounts
        if name in ('postgres', 'system-backend', 'gateway', 'nginx'):
            service['networks']['entry'] = {}
            port = {'postgres': 5432, 'system-backend': 8180, 'gateway': 8000, 'nginx': 80}[name]
            service['ports'] = [{'target': port, 'host_ip': '127.0.0.1', 'published': '0'}]
        result['services'][name] = service
    return result


class Lifecycle:
    label = LABEL
    run_prefix = 'addp-trace-local-'
    strict_resources = False
    work_seconds = MAX_SECONDS
    planned_stops = frozenset()
    product_services = BACKENDS+FRONTENDS
    compile_services = BACKENDS+('runtime-log',)

    @property
    def sampling_image(self):
        return self.minio_image

    @contextmanager
    def sampling_lease(self, began, *, deadline=None):
        seconds=max(0, min(began+4,deadline)-time.monotonic()) if deadline is not None else (max(0, 4-(time.monotonic()-began)) if self.strict_resources else -1)
        require(self.sample_lock.acquire(timeout=seconds), 'resource_sample_deadline_exceeded')
        try:
            yield
        finally:
            self.sample_lock.release()

    def __init__(self):
        self.run_id = self.run_prefix + uuid.uuid4().hex
        self.uuid = str(uuid.uuid4())
        self.work = Path(tempfile.mkdtemp(prefix=self.run_id + '-')).resolve()
        self.work.chmod(0o700)
        require(not self.work.is_relative_to(ROOT), 'private_work_must_be_external')
        self.started = time.monotonic()
        self.phase = 'admission'
        self.builder = self.run_id
        self.builder_ids = set()
        self.builder_created = False
        self.builder_stopped = False
        self.builder_volumes = set()
        self.tags = []
        self.env = safe_environment()
        self.stop = threading.Event()
        self.failure = None
        self.samples = []
        self.thread = None
        self.sample_lock = threading.Lock()
        self.sampler_volumes = ()
        self.sampler_volume_roles = ()
        self.sampler_started = False
        self.sample_deadline = None
        self.sample_thread_id = None
        self.command_evidence = CommandEvidence(label=self.label)
        self.checkout = self.work / 'source'

    def check(self):
        require(time.monotonic() - self.started < self.work_seconds, "total_deadline_exceeded")
        require(self.failure is None, self.failure or "resource_guard_failed")

    def request_timeout(self, seconds=10):
        self.check()
        return min(seconds, self.work_seconds - (time.monotonic() - self.started))

    def wait(self, seconds):
        deadline = time.monotonic() + seconds
        while time.monotonic() < deadline:
            self.check()
            time.sleep(min(.1, max(0, deadline-time.monotonic())))

    @contextmanager
    def pending_command(self, args, *, env=None, cwd=None, data=None, timeout=600, guarded=True, output_limit=None,
                process_observer=None, timing_receipt=None, step=None):
        entered_ns = time.monotonic_ns()
        began = entered_ns / 1e9
        deadline = began + timeout
        # The product command thread must not inherit the observer's deadline or
        # write into its diagnostics while both threads run concurrently.
        sampling = self.sample_thread_id == threading.get_ident()
        if sampling:
            deadline = min(deadline, self.sample_deadline)
        timing = self.command_evidence.begin(args, self.run_id, self.sample_phase if sampling else self.phase)
        timing.update(dict.fromkeys(('spawn_seconds', 'wait_seconds', 'output_seconds', 'cancel_cleanup_seconds'), 0.0))
        timing.update(dict.fromkeys(('spawn_started_monotonic_ns', 'spawn_finished_monotonic_ns',
            'wait_started_monotonic_ns', 'wait_finished_monotonic_ns', 'exit_observed_monotonic_ns',
            'output_started_monotonic_ns', 'output_finished_monotonic_ns', 'decision_monotonic_ns',
            'cancel_started_monotonic_ns', 'cancel_finished_monotonic_ns'), None))
        timing['entered_monotonic_ns'] = entered_ns
        timing['result'] = 'failed'
        if timing_receipt is not None:
            timing['deadline_monotonic_ns'] = round(deadline * 1e9)
            timing['host_clock_start'] = host_clock_anchor()
        if sampling:
            timing['wait_poll'] = {'calls': 0, 'timeouts': 0,
                'timeout_overrun_total_ns': 0, 'timeout_overrun_max_ns': 0}
            (self.sample_step if step is None else step)['commands'].append(timing)

        def check_deadline():
            now = time.monotonic()
            if guarded:
                require(self.failure is None, self.failure or 'resource_guard_failed')
                require(now - self.started < self.work_seconds, 'total_deadline_exceeded')
            require(now < deadline, 'command_deadline_exceeded')

        try:
            check_deadline()
            with tempfile.TemporaryFile() as output, capture_volume_checkpoints(
                    args, self.run_id, output, timing, sampling,
                    volume_roles=self.sampler_volume_roles if sampling else (), deadline=deadline), \
                    observe_product_build(self,args,output,sampling) as build_progress:
                timing['spawn_started_monotonic_ns'] = time.monotonic_ns()
                try:
                    p = subprocess.Popen(args, cwd=cwd or self.checkout if self.checkout.exists() else ROOT,
                                         env=env or self.env, stdin=subprocess.PIPE if data is not None else subprocess.DEVNULL,
                                         stdout=output, stderr=subprocess.STDOUT, start_new_session=True)
                    timing['pid'] = p.pid
                finally:
                    timing['spawn_finished_monotonic_ns'] = time.monotonic_ns()
                    timing['spawn_seconds'] = round((timing['spawn_finished_monotonic_ns']-timing['spawn_started_monotonic_ns'])/1e9, 6)
                timing['wait_started_monotonic_ns'] = time.monotonic_ns() if step is not None else None
                def finish():
                    check_deadline()
                    if timing['wait_started_monotonic_ns'] is None:
                        timing['wait_started_monotonic_ns'] = time.monotonic_ns()
                    try:
                        if data is not None:
                            p.stdin.write(data.encode() if isinstance(data, str) else data)
                            p.stdin.close()
                        while True:
                            check_deadline()
                            if build_progress is not None:
                                try:build_progress.poll(output)
                                except Exception:build_progress.reject('unavailable')
                                check_deadline()
                            if output_limit is not None:
                                require(os.fstat(output.fileno()).st_size <= output_limit, 'command_output_limit_exceeded')
                            poll_timeout = min(.05, deadline-time.monotonic())
                            if sampling:
                                poll_started_ns = time.monotonic_ns()
                                timing['wait_poll']['calls'] += 1
                            try:
                                p.wait(timeout=poll_timeout)
                                timing['exit_observed_monotonic_ns'] = time.monotonic_ns()
                                break
                            except subprocess.TimeoutExpired:
                                if sampling:
                                    # Host-side call enclosure only, never daemon
                                    # timing or a measurement of scheduler delay.
                                    overrun = max(0, time.monotonic_ns()-poll_started_ns-round(poll_timeout*1e9))
                                    summary = timing['wait_poll']
                                    summary['timeouts'] += 1
                                    summary['timeout_overrun_total_ns'] += overrun
                                    summary['timeout_overrun_max_ns'] = max(summary['timeout_overrun_max_ns'], overrun)
                                continue
                    finally:
                        timing['wait_finished_monotonic_ns'] = time.monotonic_ns()
                        timing['wait_seconds'] = round((timing['wait_finished_monotonic_ns']-timing['wait_started_monotonic_ns'])/1e9, 6)
                    check_deadline()
                    timing['output_started_monotonic_ns'] = time.monotonic_ns()
                    try:
                        output.seek(0)
                        raw = output.read() if output_limit is None else output.read(output_limit+1)
                        require(output_limit is None or len(raw) <= output_limit, 'command_output_limit_exceeded')
                        text = raw.decode(errors='replace')
                    finally:
                        timing['output_finished_monotonic_ns'] = time.monotonic_ns()
                        timing['output_seconds'] = round((timing['output_finished_monotonic_ns']-timing['output_started_monotonic_ns'])/1e9, 6)
                    check_deadline()
                    if p.returncode:
                        # Raw output may carry login/SQL details. Export closed fields only.
                        self.last_failure = {'exit_code': p.returncode, 'output_sha256': hashlib.sha256(raw).hexdigest(),
                                             'diagnostic_markers': diagnostic_markers(raw)}
                        if (self.phase == 'isolated_deployment_credentials' and
                                args == [sys.executable, 'scripts/test/trace-deployment-fixture.py', str(self.work)]):
                            self.last_failure['credentials_preparation'] = CREDENTIALS.diagnostic(raw, failed=True)
                        if self.phase.startswith('product_image_'):
                            self.last_failure['public_build']=public_build_failure_diagnostic(raw,getattr(self,'build_proxy_provenance',None))
                        if args[0] == 'du':
                            diagnostics=[line for line in text.splitlines() if not re.fullmatch(r'\d+\s+.+',line)]
                            self.last_failure['du_missing_file'] = bool(diagnostics) and all(line.startswith('du:') and line.endswith('No such file or directory') for line in diagnostics)
                        raise GateError('command_failed_' + str(p.returncode))
                    check_deadline()
                    timing['decision_monotonic_ns'] = time.monotonic_ns()
                    timing['result'] = 'passed'
                    return text
                try:
                    if process_observer is not None:
                        process_observer(p)
                    yield finish
                finally:
                    if timing['wait_started_monotonic_ns'] is not None and timing['wait_finished_monotonic_ns'] is None:
                        timing['wait_finished_monotonic_ns'] = time.monotonic_ns()
                        timing['wait_seconds'] = round((timing['wait_finished_monotonic_ns']-timing['wait_started_monotonic_ns'])/1e9,6)
                    if p.poll() is None:
                        if guarded and build_progress is not None:
                            record_build_before_resource_cancel(self, build_progress, output, timing, deadline, sys.exc_info()[1])
                        timing['cancel_started_monotonic_ns'] = time.monotonic_ns()
                        try:
                            os.killpg(p.pid, signal.SIGTERM)
                            try:
                                p.wait(timeout=1)
                            except subprocess.TimeoutExpired:
                                os.killpg(p.pid, signal.SIGKILL)
                                p.wait(timeout=1)
                            timing['exit_observed_monotonic_ns'] = time.monotonic_ns()
                        finally:
                            timing['cancel_finished_monotonic_ns'] = time.monotonic_ns()
                            timing['cancel_cleanup_seconds'] = round((timing['cancel_finished_monotonic_ns']-timing['cancel_started_monotonic_ns'])/1e9, 6)
                    elif timing['exit_observed_monotonic_ns'] is None:
                        timing['exit_observed_monotonic_ns'] = time.monotonic_ns()
            check_deadline()
        except BaseException:
            timing['result'] = 'failed'
            raise
        finally:
            if timing['decision_monotonic_ns'] is None:
                timing['decision_monotonic_ns'] = time.monotonic_ns()
            timing['finished_monotonic_ns'] = time.monotonic_ns()
            timing['duration_seconds'] = round((timing['finished_monotonic_ns']-entered_ns)/1e9, 6)
            self.command_evidence.finish(timing)
            if (sampling and self.strict_resources and self.sample_phase == 'product_compile' and
                    self.sample_operation == 'resume_owned_compile_container' and
                    len(args) == 3 and args[:2] == ['docker', 'unpause']):
                timing.update(compile_resume_request_identity(args[2]) or {})
            if timing_receipt is not None:
                timing['host_clock_end'] = host_clock_anchor()
                timing_receipt.update(timing)

    def command(self, args, **kwargs):
        with Lifecycle.pending_command(self, args, **kwargs) as finish:
            return finish()

    def docker(self, *args, **kw):
        # Local images can carry the production container's Compose labels.
        # Direct helpers belong to this run, independently of image provenance.
        if args and args[0] in ('run', 'create'):
            args = (args[0], '--label', 'com.docker.compose.project='+self.run_id,
                    '--label', 'com.docker.compose.service=local-helper', *args[1:])
        if args and args[0]=='run' and self.label+'.role=oneshot' in args:
            require('--rm' not in args,'oneshot_exit_state_must_be_retained')
        return self.command(['docker', *args], **kw)

    def private_json(self, name, value):
        p = self.work / name
        with open(p, 'x', opener=lambda path, flags: os.open(path, flags, 0o600)) as f:
            json.dump(value, f)
        return p

    def owned(self, kind, **kw):
        args = owned_container_list_args(self.run_id, self.label) if kind == 'container' else [
            kind, 'ls', '-q', '--filter', f'label={self.label}={self.run_id}']
        return self.docker(*args, guarded=False, **kw).split()

    def resume_builder(self):
        require(self.builder_stopped and bool(self.builder_ids),'owned_builder_resume_requires_planned_stop')
        self.docker('buildx','inspect',self.builder,'--bootstrap')
        rows=json.loads(self.docker('inspect',*sorted(self.builder_ids)))
        require({row['Id'] for row in rows}==self.builder_ids and all(row['State'].get('Running') and not row['State'].get('OOMKilled') for row in rows),
                'owned_builder_resume_not_healthy')
        with self.sample_lock:
            self.builder_stopped=False
        self.sample()

    def owned_bind_bytes(self, *, timeout):
        output=self.command(['du','-sk',str(self.work)],guarded=False,timeout=timeout)
        return int(output.split()[0])*1024

    @contextmanager
    def parallel_private_measurement(self, enabled, remaining):
        if not enabled:
            yield None
            return
        began = time.monotonic()
        step = {'operation':'measure_private_bindings','commands':[],'result':'failed'}
        self.sample_steps.append(step)
        primary = None
        def observe(process):
            self.private_measurement_process = process
        try:
            with self.pending_command(['du','-sk',str(self.work)],guarded=False,timeout=remaining(),
                    process_observer=observe,step=step) as finish:
                def read():
                    try:
                        result = int(finish().split()[0])*1024
                        remaining()
                        step['result'] = 'passed'
                        return result
                    except BaseException:
                        self.sample_operation = 'measure_private_bindings'
                        raise
                try:
                    yield read
                except BaseException as error:
                    primary = error
                    raise
        except BaseException:
            if primary is not None:
                raise primary
            self.sample_operation = 'measure_private_bindings'
            raise
        finally:
            process = getattr(self,'private_measurement_process',None)
            if process is not None and process.poll() is not None:
                del self.private_measurement_process
            step['duration_seconds'] = round(time.monotonic()-began,6)
            step['processing_seconds'] = round(max(0,step['duration_seconds']-
                sum(c['duration_seconds'] for c in step['commands'])),6)

    def prepare_volume_sampler(self, volumes, *, timeout):
        require(not self.sampler_started, 'volume_sampler_already_started')
        volumes=tuple(sorted(set(volumes)))
        args = ['run', '--pull', 'never', '-d', '--rm', '--name', self.run_id + '-space', '--label', f'{self.label}={self.run_id}',
                '--label', self.label+'.role=sampler', '--cpus', str(SAMPLER_CPU), '--memory', '64m',
                '--network', 'none', '--tmpfs', '/data:rw,noexec,nosuid,size=1m', '--entrypoint', '/bin/sh']
        for i,name in enumerate(volumes):
            args += ['--mount',f'type=volume,source={name},target=/space/{i},readonly']
        args += [self.sampling_image,'-ec','while :; do sleep 3600; done']
        self.docker(*args,guarded=False,timeout=timeout)
        self.sampler_started=True
        self.sampler_volumes=volumes
        product_roles = {
            'postgres_data': 'postgres_data', 'prometheus_data': 'prometheus_data', 'redis_data': 'redis_data',
            'runtime-logs': 'runtime_logs', 'sdk-agent-tls': 'agent_tls', 'sdk-copilot-tls': 'copilot_tls',
        }
        roles_by_name = {self.run_id+'_'+logical: role for logical, role in product_roles.items()}
        roles_by_name.update(dict.fromkeys(self.builder_volumes, 'buildkit_state'))
        self.sampler_volume_roles = tuple(roles_by_name.get(name, 'owned_volume') for name in volumes)

    def sample(self, *, deadline=None):
        waiting = time.monotonic()
        with self.sampling_lease(waiting,deadline=deadline):
            if self.stop.is_set():
                return
            if self.strict_resources and self.samples:
                require(waiting-self.samples[-1]['sample_started_monotonic'] <= 5, 'resource_sample_cadence_exceeded')
            acquired = time.monotonic()
            self.sample_began = waiting if self.strict_resources or deadline is not None else acquired
            self.sample_deadline = min(self.sample_began+4,deadline) if deadline is not None else self.sample_began+4
            self.sample_thread_id = threading.get_ident()
            self.sample_phase = self.phase
            self.sample_steps = []
            self.sample_counts = {'container_count': None, 'volume_count': None}
            self.sample_measured = {}
            self.sample_lock_wait = acquired - waiting
            self.sample_no_retry = self.strict_resources or deadline is not None
            try:
                return self._sample()
            except Exception as error:
                self.resource_failure={'operation':getattr(self,'sample_operation','admission'),
                    'error_code':str(error) if isinstance(error,GateError) else 'resource_sample_failed',
                    'elapsed_seconds':round(time.monotonic()-self.started,2),
                    **self.sample_diagnostics(), 'measured_resources': self.sample_measured,
                    'exception_type':type(error).__name__}
                if hasattr(self,'measurement_failure'):
                    self.resource_failure['measurement'] = self.measurement_failure
                raise
            finally:
                self.sample_thread_id = None
                self.sample_deadline = None
                del self.sample_no_retry

    def sample_diagnostics(self):
        finished = time.monotonic()
        return {'phase': self.sample_phase, 'budget_seconds': 4,
                'sample_duration_seconds': round(finished-self.sample_began, 6),
                'sample_started_monotonic': self.sample_began, 'sample_finished_monotonic': finished,
                'lock_wait_seconds': round(self.sample_lock_wait, 6),
                **self.sample_counts, 'steps': self.sample_steps}

    @contextmanager
    def measure_step(self, operation):
        self.sample_operation = operation
        began = time.monotonic()
        self.sample_step = {'operation': operation, 'commands': [], 'result': 'failed'}
        self.sample_steps.append(self.sample_step)
        try:
            yield
            require(time.monotonic() < self.sample_deadline, 'resource_sample_deadline_exceeded')
            if self.sample_step['result'] != 'retry':
                self.sample_step['result'] = 'passed'
        except BaseException:
            self.sample_step['result'] = 'failed'
            raise
        finally:
            self.sample_step['duration_seconds'] = round(time.monotonic()-began, 6)
            self.sample_step['processing_seconds'] = round(max(0, self.sample_step['duration_seconds'] -
                sum(command['duration_seconds'] for command in self.sample_step['commands'])), 6)

    def stop_builder(self):
        before=json.loads(self.docker('inspect',*sorted(self.builder_ids)))
        require(all(r['State'].get('Running') and not r['State'].get('OOMKilled') for r in before),'builder_not_running_before_stop')
        self.builder_stopped=True
        self.docker('buildx','stop',self.builder)
        rows=json.loads(self.docker('inspect',*sorted(self.builder_ids)))
        self.builder_stop_states=[{'id':r['Id'],'status':r['State'].get('Status'),
            'exit_code':r['State'].get('ExitCode'),'oom':r['State'].get('OOMKilled')} for r in rows]
        validate_resources(rows,self.builder_ids)

    def compile_container_targets(self, output):
        ids = set()
        target = None
        for line in output.splitlines():
            fields = line.split('\t')
            require(len(fields) == 4, 'owned_compile_container_listing_invalid')
            container_id, name, state, role = fields
            require(re.fullmatch('[a-f0-9]{64}', container_id) and container_id not in ids,
                    'owned_compile_container_listing_invalid')
            ids.add(container_id)
            if name == self.run_id + '-compile':
                require(role == 'oneshot' and state in ('running', 'created', 'exited'),
                        'owned_compile_container_identity_invalid')
                require(target is None, 'owned_compile_container_identity_invalid')
                target = (container_id, state)
        return ids, target

    @contextmanager
    def stable_compile_measurement(self, container_id, remaining):
        if container_id is None:
            yield
            return
        full_deadline = self.sample_deadline
        self.sample_deadline = full_deadline - 0.5
        pause_attempted = False
        try:
            with self.measure_step('pause_owned_compile_container'):
                timeout = remaining()
                require(timeout >= 2.25, 'compile_pause_budget_insufficient')
                pause_attempted = True
                self.docker('pause', container_id, guarded=False, timeout=timeout)
            yield
        finally:
            self.sample_deadline = full_deadline
            child = getattr(self,'private_measurement_process',None)
            if pause_attempted and (child is None or child.poll() is not None):
                primary = sys.exc_info()[1]
                operation = self.sample_operation
                command_failure = getattr(self, 'last_failure', None)
                try:
                    with self.measure_step('resume_owned_compile_container'):
                        self.docker('unpause', container_id, guarded=False, timeout=remaining())
                except BaseException:
                    if primary is None:
                        raise
                finally:
                    if primary is not None:
                        self.sample_operation = operation
                        if command_failure is None:
                            self.__dict__.pop('last_failure', None)
                        else:
                            self.last_failure = command_failure

    def sample_owned_lists(self, remaining):
        requests = (
            ('list_owned_containers', owned_container_list_args(self.run_id, self.label,
                compile_details=self.strict_resources and self.sample_phase == 'product_compile')),
            ('list_owned_volumes', ['volume','ls','-q','--filter',f'label={self.label}={self.run_id}']),
        )
        steps=[];reads=[];primary=None
        self.owned_list_processes=[]
        try:
            with ExitStack() as stack:
                try:
                    for operation,args in requests:
                        self.sample_operation=operation
                        step={'operation':operation,'commands':[],'result':'failed'}
                        steps.append(step);self.sample_steps.append(step)
                        timeout=min(remaining(),self.started+self.work_seconds-time.monotonic())
                        require(timeout>0,'total_deadline_exceeded')
                        read=stack.enter_context(self.pending_command(['docker',*args],guarded=False,
                            timeout=timeout,step=step,process_observer=self.owned_list_processes.append))
                        reads.append(read)
                    values=[]
                    for (operation,args),step,read in zip(requests,steps,reads):
                        self.sample_operation=operation
                        values.append(read());remaining();step['result']='passed'
                    return values[0],values[1].split()
                except BaseException as error:
                    primary=(error,self.sample_operation,getattr(self,'last_failure',None))
                    raise
        except BaseException:
            if primary is not None:
                error,operation,failure=primary
                self.sample_operation=operation
                if failure is None:self.__dict__.pop('last_failure',None)
                else:self.last_failure=failure
                raise error
            raise
        finally:
            for step in steps:
                commands=step['commands']
                if commands:
                    if any(command['result']=='failed' for command in commands):step['result']='failed'
                    step['duration_seconds']=round((commands[-1]['finished_monotonic_ns']-
                        commands[0]['entered_monotonic_ns'])/1e9,6)
                    step['processing_seconds']=round(max(0,step['duration_seconds']-
                        sum(command['duration_seconds'] for command in commands)),6)
            self.owned_list_processes=[p for p in self.owned_list_processes if p.poll() is None]

    def _sample(self):
        def remaining():
            value=self.sample_deadline-time.monotonic()
            require(value>0, 'resource_sample_deadline_exceeded')
            return value
        if hasattr(self,'measurement_failure'):del self.measurement_failure
        if self.builder_created and not self.builder_ids:
            with self.measure_step('list_owned_containers'):
                self.builder_ids.update(self.docker('ps','-aq','--filter','name=^buildx_buildkit_'+self.builder+'0$',guarded=False,timeout=remaining()).split())
        listing, volumes = self.sample_owned_lists(remaining)
        with self.measure_step('bind_owned_containers'):
            compile_target = None
            if self.strict_resources and self.sample_phase == 'product_compile':
                ids, compile_target = self.compile_container_targets(listing)
            else:
                ids = set(listing.split())
            ids |= self.builder_ids
            self.sample_counts['container_count'] = len(ids)
            remaining()
        pause_id = compile_target[0] if compile_target and compile_target[1] == 'running' else None
        with self.stable_compile_measurement(pause_id, remaining):
            with self.parallel_private_measurement(pause_id is not None,remaining) as private_read:
                sample = self.measure_owned_resources(ids, volumes, compile_target, remaining, private_read)
        sample.update(elapsed_seconds=round(time.monotonic()-self.started, 2), **self.sample_diagnostics())
        remaining()
        self.samples.append(sample)

    def measure_owned_resources(self, ids, volumes, compile_target, remaining, private_read=None):
        retries={'volume':0,'private':0}
        no_retry=getattr(self,'sample_no_retry',self.strict_resources)
        with self.measure_step('inspect_owned_containers'):
            rows = json.loads(self.docker('inspect', *(['--size'] if self.strict_resources else []), *sorted(ids), guarded=False, timeout=remaining())) if ids else []
            if compile_target is not None:
                compile_id, previous_state = compile_target
                matching = [row for row in rows if row['Id'] == compile_id]
                require(len(matching) == 1, 'owned_compile_container_identity_invalid')
                row = matching[0]
                labels = row.get('Config', {}).get('Labels') or {}
                require(row.get('Name') == '/' + self.run_id + '-compile' and
                        labels.get(self.label) == self.run_id and labels.get(self.label + '.role') == 'oneshot',
                        'owned_compile_container_identity_invalid')
                state = row['State']
                if previous_state == 'running':
                    require(state.get('Paused') is True and state.get('Running') is True,
                            'owned_compile_container_not_paused')
                else:
                    require(state.get('Running') is False and state.get('Status') in ('created', 'exited'),
                            'owned_compile_container_state_changed')
            remaining()
        with self.measure_step('validate_container_states'):
            try:
                cpu, memory = validate_resources(rows, self.builder_ids if self.builder_stopped else (), normal_stops=self.planned_stops, label=self.label)
            except GateError:
                self.failed_container_states=[{'id':r['Id'],'service':(r.get('Config',{}).get('Labels') or {}).get('com.docker.compose.service'),
                    'status':r['State'].get('Status'),'exit_code':r['State'].get('ExitCode'),'oom':r['State'].get('OOMKilled')} for r in rows]
                raise
            remaining()
            self.sample_measured.update(cpu_hard_limit=cpu, memory_hard_limit_bytes=memory)
        with self.measure_step('bind_owned_volumes'):
            if self.builder_ids:
                for row in rows:
                    if row['Id'] in self.builder_ids:
                        builder_volumes = [m['Name'] for m in row.get('Mounts', []) if m['Type'] == 'volume']
                        self.builder_volumes.update(builder_volumes)
                        volumes += builder_volumes
            volumes = tuple(sorted(set(volumes)))
            self.sample_counts['volume_count'] = len(volumes)
        writable = 0
        if self.strict_resources:
            require(all(type(row.get('SizeRw')) is int and row['SizeRw'] >= 0 for row in rows), 'owned_writable_layer_measurement_missing')
            writable = sum(row['SizeRw'] for row in rows)
            self.sample_measured['container_writable_bytes'] = writable
        total = writable
        if volumes:
            # Keep Docker create/start outside repeated du measurements. Rebuild
            # this owned read-only helper only when its exact mount set changes.
            if volumes != self.sampler_volumes:
                with self.measure_step('prepare_volume_sampler'):
                    if self.sampler_started:
                        self.docker('rm','-fv',self.run_id+'-space',guarded=False,timeout=remaining())
                        self.sampler_started = False
                    self.prepare_volume_sampler(volumes,timeout=remaining())
            while True:
                with self.measure_step('measure_owned_volumes'):
                    measured = self.docker('exec',self.run_id+'-space','/bin/sh','-ec',
                        VOLUME_SCAN_COMMAND,guarded=False,timeout=remaining())
                    framed = measured.splitlines()
                    require(measured.endswith('\n') and len(framed) >= 2 and framed[0] == VOLUME_SCAN_ENTERED and framed[-1] == VOLUME_SCAN_RETURNED
                            and framed.count(VOLUME_SCAN_ENTERED) == framed.count(VOLUME_SCAN_RETURNED) == 1,
                            'owned_volume_measurement_invalid')
                    measured = '\n'.join(framed[1:-1])
                    lines=measured.splitlines()
                    if len(lines)==1 and re.fullmatch(r'\d+(?:\.\d+)?(?:[eE][+]?[0-9]+)?',measured):
                        total=writable+int(float(measured));remaining();break
                    self.measurement_failure = {'output_sha256':hashlib.sha256(measured.encode()).hexdigest(),
                        'line_count':len(lines),'du_diagnostic':any(line.startswith('du:') for line in lines)}
                    diagnostics=[line for line in lines if not re.fullmatch(r'\d+(?:\.\d+)?(?:[eE][+]?[0-9]+)?',line)]
                    if diagnostics and all(line.startswith('du:') and line.endswith('No such file or directory') for line in diagnostics):
                        require(not no_retry, 'owned_resource_measurement_failed')
                        self.sample_step['result'] = 'retry'
                        retries['volume']+=1;remaining();continue
                    raise GateError('owned_volume_measurement_invalid') from None
        if private_read is not None:
            total += private_read()
        else:
            while True:
                with self.measure_step('measure_private_bindings'):
                    try:
                        total += self.owned_bind_bytes(timeout=remaining());remaining();break
                    except GateError:
                        if no_retry or not getattr(self,'last_failure',{}).get('du_missing_file'):raise
                        self.sample_step['result'] = 'retry'
                        retries['private']+=1;remaining()
        if hasattr(self,'measurement_failure'):del self.measurement_failure
        if getattr(self,'last_failure',{}).get('du_missing_file'):del self.last_failure
        self.sample_measured['volume_allocated_bytes'] = total
        with self.measure_step('final_validation'):
            require(total < VOLUME_STOP, 'owned_volume_stop_line_reached')
            remaining()
        return {'cpu_hard_limit': cpu, 'memory_hard_limit_bytes': memory,
                'volume_allocated_bytes': total, 'container_writable_bytes': writable, 'complete_scan_retries': retries}

    def monitor(self):
        while not self.stop.is_set():
            began=time.monotonic()
            try:
                self.check()
                self.sample()
            except Exception as error:
                self.failure = str(error) if isinstance(error, GateError) else 'resource_sample_failed'
                if self.failure == 'command_deadline_exceeded':
                    self.failure = 'resource_sample_deadline_exceeded'
                if hasattr(self,'resource_failure'):
                    self.resource_failure['error_code'] = self.failure
                else:
                    self.resource_failure = {'operation':getattr(self,'sample_operation','admission'),
                        'error_code':self.failure,'elapsed_seconds':round(time.monotonic()-self.started,2),
                        'sample_duration_seconds':round(time.monotonic()-began,3), 'exception_type':type(error).__name__}
                return
            self.stop.wait(max(0, 4-time.monotonic()+began))

    def cleanup(self):
        self.stop.set()
        errors = []
        for child in getattr(self,'owned_list_processes',[]):
            try:
                if child.poll() is None:
                    os.killpg(child.pid,signal.SIGKILL)
                    child.wait(timeout=1)
                require(child.poll() is not None,'owned_list_child_not_stopped')
            except (OSError,subprocess.SubprocessError,GateError):
                return ['owned_list_child_not_stopped']
        self.owned_list_processes=[]
        private_child = getattr(self,'private_measurement_process',None)
        if private_child is not None and private_child.poll() is None:
            try:
                os.killpg(private_child.pid,signal.SIGKILL)
                private_child.wait(timeout=1)
                require(private_child.poll() is not None,'private_measurement_child_not_stopped')
            except (OSError,subprocess.SubprocessError,GateError):
                return ['private_measurement_child_not_stopped']
        child=getattr(self,'cache_reclaim_process',None)
        try:child_running=child is not None and child.poll() is None
        except OSError:
            if hasattr(self,'cache_reclaim_receipt'):self.cache_reclaim_receipt['cleanup_child_stopped']=False
            return ['cache_reclaim_child_status_unknown']
        if child_running:
            try:
                try:os.killpg(child.pid,signal.SIGKILL)
                except ProcessLookupError:pass
                child.wait(timeout=1)
            except (OSError,subprocess.TimeoutExpired):
                if hasattr(self,'cache_reclaim_receipt'):self.cache_reclaim_receipt['cleanup_child_stopped']=False
                return ['cache_reclaim_child_not_stopped']
            if child.poll() is None:
                if hasattr(self,'cache_reclaim_receipt'):self.cache_reclaim_receipt['cleanup_child_stopped']=False
                return ['cache_reclaim_child_not_stopped']
        if child is not None and hasattr(self,'cache_reclaim_receipt'):self.cache_reclaim_receipt['cleanup_child_stopped']=True
        if getattr(self,'cache_reclaim_lock_held',False):
            self.sample_lock.release()
            self.cache_reclaim_lock_held=False
        if self.thread:
            self.thread.join(timeout=10 if self.strict_resources else 6)
            if self.thread.is_alive():
                errors.append('resource_guard_not_stopped')
                return errors
        self.phase = 'cleanup'
        # Release read-only mounts before Buildx removes its state volume,
        # including a helper created just before its client timed out.
        try:
            helpers=self.docker('ps','-aq','--filter',f'label={self.label}={self.run_id}',
                '--filter','name=^'+self.run_id+'-space$',guarded=False).split()
            if helpers:self.docker('rm','-fv',*helpers,guarded=False)
            self.sampler_started=False
        except GateError:
            errors.append('volume_sampler')
        try:
            self.docker('buildx', 'rm', '-f', self.builder, guarded=False)
        except GateError:
            # Absence is expected before builder creation; verify below.
            if self.builder_created:
                errors.append('builder')
        try:
            require(not self.docker('ps','-aq','--filter','name=^buildx_buildkit_'+self.builder+'0$',guarded=False).strip(), 'builder_container_residue')
            for volume in self.builder_volumes:
                require(not self.docker('volume','ls','-q','--filter','name=^'+re.escape(volume)+'$',guarded=False).strip(), 'builder_volume_residue')
        except GateError:
            errors.append('builder_residue')
        for kind, operation in [('container', ['rm', '-fv']), ('network', ['rm']), ('volume', ['rm'])]:
            try:
                ids = self.owned(kind)
                if ids:
                    self.docker(kind, *operation, *ids, guarded=False)
                require(not self.owned(kind), kind + '_residue')
            except GateError:
                errors.append(kind)
        for tag in reversed(self.tags):
            try:
                if self.docker('image', 'ls', '-q', tag, guarded=False).strip():
                    self.docker('image', 'rm', tag, guarded=False)
            except GateError:
                errors.append('image_tag')
        try:
            shutil.rmtree(self.work)
            require(not self.work.exists(), 'private_directory_residue')
        except OSError:
            errors.append('private_directory')
        return errors


def isolated_defaults(life):
    text = life.command(['bash', '-c', 'set -a; source .env.example; env -0'], env=life.env)
    env = dict(item.split('=', 1) for item in text.split('\0') if '=' in item)
    # Do not retain user's shell environment from the shell defaults.
    env.update(life.env)
    for key in env:
        if key.endswith(('_PASSWORD', '_SECRET', '_KEY', '_PEPPER')):
            env[key] = secrets.token_hex(32)
    for key in ('ENCRYPTION_KEY', 'IAM_MFA_ENCRYPTION_KEY', 'OAUTH_USER_CODE_PEPPER'):
        env[key] = base64.b64encode(secrets.token_bytes(32)).decode()
    env.update(ADDP_DATABASE_RUNTIME_USER='platform_runtime', ADDP_DATABASE_RUNTIME_PASSWORD=secrets.token_hex(32))
    return env


def defaults(life):
    env = isolated_defaults(life)
    secret = secrets.token_hex(32)
    env.update(ENV='test', POSTGRES_DB='addp_online', POSTGRES_USER='trace_local', POSTGRES_PASSWORD=secrets.token_hex(24),
               POSTGRES_HOST='127.0.0.1', POSTGRES_PORT='5432', ADDP_EXECUTION_TRACE_LOCAL='1',
               ADDP_EXECUTION_TRACE_RUN_ID=life.uuid, COMPOSE_DISABLE_ENV_FILE='1',
               ADDP_PUBLIC_ORIGIN='http://nginx', ALLOWED_ORIGINS='http://nginx',
               ADDP_HOST_NODE_NAME='execution-trace-local', ADDP_RUNTIME_LOG_ROOT=str(life.work/'unused-logs'),
               ADDP_OBSERVABILITY_LOGS_ENABLED='true', ADDP_OBSERVABILITY_METRICS_ENABLED='false',
               LOKI_TEST_SECRET=secret, LOKI_READ_TOKEN=secret+'-read', LOKI_WRITE_TOKEN=secret+'-write',
               MINIO_ROOT_USER='test-admin', MINIO_ROOT_PASSWORD=secret, LOKI_RETENTION_HOURS='168',
               LOKI_URL='http://runtime-log-api:3100', TEMPO_S3_SECRET_KEY=secrets.token_hex(32),
               ADDP_TRACE_DEPLOYMENT_DIR=str(life.work/'deployment'), LOKI_TEST_SOURCE=str(life.work/'unused-logs'),
               TRACE_T2_WORK=str(life.work),
               ADDP_RUNTIME_LOG_OWNER='0:0', IMAGE_TAG=life.run_id, REGISTRY='localhost:5001',
               NO_PROXY='127.0.0.1,localhost', no_proxy='127.0.0.1,localhost')
    return env


def committed_inputs(life, commit):
    integration={'Makefile':b'test-monitor-traces-local:', 'scripts/ci/check-online-ci-registration.py':b'def validate_local_execution_trace_profile', 'system/backend/cmd/online-test-fixture/main.go':b'return prepareExecutionTraceLocalIdentities(db, cfg, *output)'}
    result={}
    for relative in OWN_INPUTS:
        expected=life.command(['git','show',commit+':'+relative]).encode()
        # Shared integration files can contain another session's uncommitted
        # hunks. The committed source is the only build input; the suite's own
        # new files and private owner paths must match it byte for byte.
        if relative in integration:
            require(integration[relative] in expected, 'committed_local_integration_missing')
        else:
            require((ROOT/relative).read_bytes()==expected, 'commit_all_local_inputs_before_acceptance')
        result[relative]=hashlib.sha256(expected).hexdigest()
    return result


def build(life):
    life.phase = 'source_snapshot'
    commit = life.command(['git', 'rev-parse', 'HEAD']).strip()
    life.input_hashes=committed_inputs(life,commit)
    life.command(['bash','-c','umask 022; exec "$@"','_', 'git', 'clone', '--no-local', '--depth', '1', '--single-branch', '--branch', 'main', ROOT.as_uri(), str(life.checkout)])
    require(life.command(['git', 'rev-parse', 'HEAD']).strip() == commit, 'snapshot_commit_changed')
    env = defaults(life)
    life.env = env
    life.source_commit = commit
    life.phase = 'prebuilt_minio_verification'
    verify_minio_product(life)
    # Reject product configuration errors before the expensive compilation.
    life.deployment_documents=prepare_deployment_documents(life,env)
    verify_telemetry_configuration(life)
    references={name:f'localhost:5001/addp-{name}:{life.run_id}' for name in BACKENDS+FRONTENDS}
    prepare_isolated_configuration(life,env,references)
    prepare_sampling_volumes(life)
    proxies = prepare_builder(life)
    life.phase='initial_resource_sample'
    life.sample()
    life.thread=threading.Thread(target=life.monitor,daemon=True)
    life.thread.start()
    life.phase='isolated_dependencies_start'
    start_dependencies(life.compose,(life.checkout/'scripts/infra/init-postgresql.sql').read_text(),
                       lambda phase:setattr(life,'phase',phase))
    life.dependencies_ready=True
    life.phase='builder_stop_guard_preflight'
    life.stop_builder()
    images=build_products(life,env,proxies)
    life.phase='product_nginx_route_contract'
    verify_nginx_routes(life,images['nginx'])
    return commit,env,images


def prepare_builder(life):
    # All builds use the product Make entry, with a private bounded BuildKit worker.
    life.phase = 'bounded_builder'
    config = life.work/'buildkit.toml'
    config.write_text('[registry."localhost:5001"]\n  http = true\n  insecure = true\n')
    proxies=daemon_build_proxies(json.loads(life.docker('info','--format',
        '{"HTTPProxy":{{json .HTTPProxy}},"HTTPSProxy":{{json .HTTPSProxy}}}')))
    life.build_proxy_provenance={'buildkit':build_proxy_facts(proxies,'docker_info'),
                                 'run_build_args':build_proxy_facts(proxies,'docker_info')}
    proxy_options=[part for key,value in proxies.items() for part in ('--driver-opt','env.'+key+'='+value)]
    life.docker('buildx', 'create', '--name', life.builder, '--driver', 'docker-container', '--driver-opt',
                'network=host,cpu-period=100000,cpu-quota=100000,memory=2g', *proxy_options, '--buildkitd-config', str(config))
    life.builder_created = True
    life.docker('buildx', 'inspect', life.builder, '--bootstrap')
    ids = life.docker('ps', '-aq', '--filter', 'name=^buildx_buildkit_' + life.builder + '0$').split()
    require(len(ids) == 1, 'owned_builder_identity_missing')
    life.builder_ids = set(json.loads(life.docker('inspect', *ids))[0]['Id'] for _ in [0])
    life.phase='volume_sampler_admission'
    rows=json.loads(life.docker('inspect',*sorted(life.builder_ids)))
    life.builder_volumes.update(m['Name'] for row in rows for m in row.get('Mounts',[]) if m['Type']=='volume')
    life.prepare_volume_sampler(life.owned('volume')+sorted(life.builder_volumes),timeout=30)
    return proxies


def reclaim_go_build_cache(life):
    """One owned cache route: fresh full check, then bounded exclusive deletion."""
    target=life.checkout/'.cache/go-build'
    receipt={'target':'owned_go_build_cache','result':'failed','precheck':{'result':'failed'},
             'deletion':{'result':'not_started','attempted':False}}
    life.cache_reclaim_receipt=receipt
    def valid_target():
        require(life.work.is_absolute() and life.work.resolve()==life.work and not life.work.is_relative_to(ROOT) and
            life.checkout==life.work/'source' and target.is_dir() and target.resolve()==target and target.is_relative_to(life.work),
            'go_cache_reclaim_target_invalid')
    def closed_error(error):
        return str(error) if isinstance(error,GateError) and re.fullmatch('[a-z0-9_]+',str(error)) else type(error).__name__
    life.phase='go_cache_precheck'
    began=time.monotonic();precheck=receipt['precheck'];precheck.update(budget_seconds=4,started_monotonic=began)
    try:
        life.check();valid_target()
        life.sample(deadline=began+4)
        require(time.monotonic()<began+4,'resource_sample_deadline_exceeded')
        life.check();precheck['result']='passed'
    except BaseException as error:
        precheck['error_code']=closed_error(error);raise
    finally:
        finished=time.monotonic()
        precheck.update(finished_monotonic=finished,elapsed_seconds=round(finished-began,6))
        if precheck['result']=='passed' and finished>=began+4:
            precheck.update(result='failed',error_code='resource_sample_deadline_exceeded')
            raise GateError('resource_sample_deadline_exceeded')
    life.phase='go_cache_reclaim'
    began=time.monotonic();deadline=began+4;step=receipt['deletion']
    step.update(result='failed',budget_seconds=4,started_monotonic=began,lock_wait_seconds=None,child_stopped=True)
    def remaining():
        seconds=deadline-time.monotonic()
        require(seconds>0,'go_cache_reclaim_deadline_exceeded')
        return seconds
    try:
        life.check()
        require(life.sample_lock.acquire(timeout=remaining()),'go_cache_reclaim_deadline_exceeded')
        life.cache_reclaim_lock_held=True
        step['lock_wait_seconds']=round(time.monotonic()-began,6)
        life.check();valid_target()
        step['attempted']=True
        def observe(child):
            life.cache_reclaim_process=child
            step.update(child_pid=child.pid,child_started_monotonic=time.monotonic())
        life.command([sys.executable,'-I','-c','import shutil,sys; shutil.rmtree(sys.argv[1])',str(target)],
            timeout=remaining(),process_observer=observe)
        remaining();life.check()
        require(not target.exists(),'go_cache_reclaim_residue')
        receipt['result']=step['result']='passed'
    except BaseException as error:
        step['error_code']=closed_error(error);raise
    finally:
        child=getattr(life,'cache_reclaim_process',None)
        try:step['child_stopped']=child is None or child.poll() is not None
        except OSError:step['child_stopped']=False
        if getattr(life,'cache_reclaim_lock_held',False) and step['child_stopped']:
            life.sample_lock.release();life.cache_reclaim_lock_held=False
        finished=time.monotonic()
        step.update(finished_monotonic=finished,elapsed_seconds=round(finished-began,6),
            lock_retained_for_cleanup=bool(getattr(life,'cache_reclaim_lock_held',False)))
        if receipt['result']=='passed' and (finished>=deadline or not step['child_stopped']):
            receipt['result']=step['result']='failed'
            step['error_code']='go_cache_reclaim_deadline_exceeded' if finished>=deadline else 'go_cache_reclaim_child_not_stopped'
            raise GateError(step['error_code'])


COMPILE_START_COMMAND_POINTS = (
    'entered_monotonic_ns', 'deadline_monotonic_ns',
    'spawn_started_monotonic_ns', 'spawn_finished_monotonic_ns',
    'wait_started_monotonic_ns', 'wait_finished_monotonic_ns', 'exit_observed_monotonic_ns',
    'output_started_monotonic_ns', 'output_finished_monotonic_ns', 'decision_monotonic_ns',
    'cancel_started_monotonic_ns', 'cancel_finished_monotonic_ns', 'finished_monotonic_ns')
COMPILE_START_LOCK_POINTS = ('lock_requested_monotonic_ns', 'deadline_monotonic_ns',
    'lock_acquired_monotonic_ns', 'lock_release_started_monotonic_ns', 'lock_released_monotonic_ns')


def compile_start_handoff_receipt(life, handoff, timing, container_id):
    """Project only owned, closed fields; diagnostics never change the first cause."""
    try:
        require(isinstance(life.run_id,str) and re.fullmatch('addp-(?:http|trace)-local-[a-z0-9-]{1,64}',life.run_id),
                'handoff_identity_invalid')
        require(handoff['result'] in ('passed','failed') and type(handoff['command_attempted']) is bool,
                'handoff_result_invalid')
        points = {key:handoff[key] for key in COMPILE_START_LOCK_POINTS}
        require(all(value is None or type(value) is int and value >= 0 for value in points.values()),
                'handoff_points_invalid')
        require(type(points['lock_requested_monotonic_ns']) is int and type(points['deadline_monotonic_ns']) is int,
                'handoff_points_missing')
        if points['lock_acquired_monotonic_ns'] is None:
            require(handoff['result'] == 'failed' and not handoff['command_attempted'] and
                    points['lock_release_started_monotonic_ns'] is None and points['lock_released_monotonic_ns'] is None,
                    'handoff_lock_incomplete')
        else:
            ordered = [points[key] for key in COMPILE_START_LOCK_POINTS if key != 'deadline_monotonic_ns']
            require(all(type(point) is int for point in ordered) and ordered == sorted(ordered),
                    'handoff_lock_incomplete')
        value = {'status':'complete','run_id':life.run_id,'phase':'product_compile',
            'result':handoff['result'],'command_attempted':handoff['command_attempted'],**points,'command':None}
        if handoff['command_attempted']:
            require(re.fullmatch('[a-f0-9]{64}',container_id) and timing.get('run_id') == life.run_id and
                    timing.get('phase') == 'product_compile' and type(timing.get('command_id')) is int and
                    timing['command_id'] > 0 and timing.get('record_complete') is True and
                    timing.get('result') in ('passed','failed'), 'handoff_command_unavailable')
            command_points = {key:timing[key] for key in COMPILE_START_COMMAND_POINTS}
            require(all(point is None or type(point) is int and point >= 0 for point in command_points.values()),
                    'handoff_command_invalid')
            require(all(type(command_points[key]) is int for key in ('entered_monotonic_ns',
                    'deadline_monotonic_ns','decision_monotonic_ns','finished_monotonic_ns')),
                    'handoff_command_incomplete')
            value['command'] = {'command_id':timing['command_id'],'result':timing['result'],
                'record_complete':True,'method':'POST','api_family':'/containers/{id}/start',
                'request_signature_sha256':docker_request_signature('POST',f'/containers/{container_id}/start',{}),
                **command_points}
        if len(json.dumps(value,separators=(',',':')).encode()) > 2048:
            return {'status':'over_budget'}
        return value
    except Exception:
        return {'status':'unavailable'}


def compile_product_binaries(life):
    life.phase = 'product_compile'
    compile_deadline = time.monotonic() + 2200

    def remaining(deadline):
        seconds = deadline - time.monotonic()
        require(seconds > 0, 'command_deadline_exceeded')
        return seconds

    created = life.docker('create', '--name', life.run_id+'-compile', '--label', f'{life.label}={life.run_id}',
        '--label', life.label+'.role=oneshot', '--cpus', '2', '--memory', '3g',
        '--mount', f'type=bind,source={life.checkout},target=/workspace',
        '--mount', f'type=bind,source={life.public_modcache},target=/dependencies,readonly',
        '-e', 'ADDP_BUILD_GOMODCACHE=/dependencies', '-w', '/workspace',
        '-e', 'GOMAXPROCS=2', '-e', 'GOFLAGS=-p=2', 'golang:1.24',
        'make', 'build', 'BUILD_ARGS=--arch arm64 --services '+','.join(life.compile_services),
        timeout=remaining(compile_deadline)).splitlines()
    require(created and re.fullmatch('[a-f0-9]{64}', created[-1]), 'compile_container_id_invalid')
    container_id = created[-1]

    start_began = time.monotonic()
    start_deadline = min(start_began + 4, compile_deadline) if life.strict_resources else compile_deadline
    lease = life.sampling_lease(start_began, deadline=start_deadline) if life.strict_resources else nullcontext()
    timing = {}
    handoff = dict.fromkeys(COMPILE_START_LOCK_POINTS)
    handoff.update(lock_requested_monotonic_ns=round(start_began*1e9),deadline_monotonic_ns=round(start_deadline*1e9),
        result='failed',command_attempted=False)
    try:
        with lease:
            if life.strict_resources:
                handoff['lock_acquired_monotonic_ns'] = time.monotonic_ns()
            try:
                life.check()
                sample_failure = getattr(life, 'resource_failure', None)
                if sample_failure:
                    error = sample_failure['error_code']
                    raise GateError('resource_sample_deadline_exceeded' if error == 'command_deadline_exceeded' else error)
                timeout = remaining(start_deadline)
                handoff['command_attempted'] = True
                life.docker('start', container_id, timeout=timeout,
                    **({'timing_receipt':timing} if life.strict_resources else {}))
                remaining(start_deadline)
                handoff['result'] = 'passed'
            except BaseException:
                life.stop.set()
                raise
            finally:
                if life.strict_resources:
                    handoff['lock_release_started_monotonic_ns'] = time.monotonic_ns()
    finally:
        if handoff['lock_acquired_monotonic_ns'] is not None:
            handoff['lock_released_monotonic_ns'] = time.monotonic_ns()
        if life.strict_resources:
            life.compile_start_handoff = compile_start_handoff_receipt(life,handoff,timing,container_id)

    status = life.docker('wait', container_id, timeout=remaining(compile_deadline), output_limit=32).strip()
    remaining(compile_deadline)
    require(re.fullmatch('0|[1-9][0-9]{0,2}', status) and int(status) <= 255, 'compile_container_exit_invalid')
    if status != '0':
        life.last_failure = {'exit_code':int(status)}
        raise GateError('command_failed_'+status)


def build_products(life,env,proxies,*,compile_only=False):
    docker_path = shutil.which('docker', path=env['PATH'])
    shim = life.work/'tools';shim.mkdir()
    wrapper = shim/'docker'
    wrapper.write_text('#!/usr/bin/env python3\nimport os,sys\na=sys.argv[1:]\n'
       'if a and a[0]=="build":\n'
       ' p=[v for k in ("HTTP_PROXY","HTTPS_PROXY") if os.environ.get("TRACE_LOCAL_"+k) for key in (k,k.lower()) for v in ("--build-arg",key+"="+os.environ["TRACE_LOCAL_"+k])]\n'
       ' a=["buildx","--builder",os.environ["TRACE_LOCAL_BUILDER"],"build","--load",*p,*a[1:]]\n'
       'elif a and a[0]=="run": a=["run","--cpus","1","--memory","2g","--label",os.environ["TRACE_LOCAL_LABEL"],"--label",os.environ["TRACE_LOCAL_ROLE_LABEL"],*[v for v in a[1:] if v!="--rm"]]\n'
       'if a and a[0]=="run":\n'
       ' a=[v+":ro" if v.endswith(":/go/pkg/mod") else v for v in a]\n'
       'os.execv(os.environ["TRACE_LOCAL_DOCKER"],[os.environ["TRACE_LOCAL_DOCKER"],*a])\n')
    wrapper.chmod(0o700)
    life.public_modcache=Path(life.command(['go','env','GOMODCACHE']).strip()).resolve()
    require(life.public_modcache.is_dir() and (life.public_modcache/'cache/download').is_dir(), 'public_readonly_go_cache_required')
    # Registry token exchange occurs in the host Buildx client. A daemon-only
    # proxy hostname is not a host client transport; select the separately
    # validated credential-free loopback proxy instead of inheriting the shell.
    client_proxies=daemon_build_proxies({'HTTPProxy':os.environ.get('HTTP_PROXY') or os.environ.get('http_proxy'),
                                       'HTTPSProxy':os.environ.get('HTTPS_PROXY') or os.environ.get('https_proxy')},client=True)
    life.build_proxy_provenance={**getattr(life,'build_proxy_provenance',{}),
                                 'host_cli':build_proxy_facts(client_proxies,'host_environment')}
    build_env={**env, **client_proxies, 'PATH':str(shim)+os.pathsep+env['PATH'], 'TRACE_LOCAL_DOCKER':docker_path, 'TRACE_LOCAL_BUILDER':life.builder, 'TRACE_LOCAL_LABEL':life.label+'='+life.run_id, 'TRACE_LOCAL_ROLE_LABEL':life.label+'.role=oneshot', 'ADDP_BUILD_GOMODCACHE':str(life.public_modcache), **{'TRACE_LOCAL_'+k:v for k,v in proxies.items()}}
    compile_product_binaries(life)
    if compile_only:
        return {}
    # Product binaries are complete; reclaim only this run's disposable Go
    # object cache before the next bounded build consumes the same disk budget.
    reclaim_go_build_cache(life)
    life.phase='bounded_builder_resume'
    life.resume_builder()
    life.phase='product_images'
    services=life.product_services
    references=[f'localhost:5001/addp-{name}:{life.run_id}' for name in services]
    life.tags.extend(references)
    for service in services:
        life.phase='product_image_'+service.replace('-','_')
        life.command(['make','build-images','IMAGE_BUILD_ARGS=--verify --jobs 1 --services '+service+
                      ' --registry localhost:5001 --tag '+life.run_id],env=build_env,timeout=600)
        # Only this run's cache is pruned, keeping the approved disk stop line
        # meaningful without accumulating independent npm build trees.
        life.docker('buildx','prune','--builder',life.builder,'--all','--force',timeout=60)
    images={name:life.docker('image','inspect',tag,'--format','{{.Id}}').strip() for name,tag in zip(services,references)}
    life.stop_builder()
    life.phase='browser_dependencies'
    version=json.loads((life.checkout/'console/frontend/package-lock.json').read_text())['packages']['node_modules/@playwright/test']['version']
    life.browser_image='mcr.microsoft.com/playwright:v'+version+'-noble'
    life.docker('run','--name',life.run_id+'-browser-prepare','--label',f'{life.label}={life.run_id}',
                '--label',life.label+'.role=oneshot','--cpus','1','--memory','2g',
                '--mount',f'type=bind,source={life.checkout},target=/workspace','-w','/workspace/console/frontend',
                *[part for k,v in proxies.items() for key in (k,k.lower()) for part in ('-e',key+'='+v)],
                life.browser_image,'npm','ci','--no-audit','--no-fund',timeout=300)
    return images


def verify_nginx_routes(life, image):
    """Exercise the product config with private URI echoes, never user APIs."""
    network=life.run_id+'-route-contract'
    echo=life.run_id+'-route-echo'
    entry=life.run_id+'-route-entry'
    root=life.checkout if life.checkout.exists() else ROOT
    configuration=life.work/'route-echo.conf'
    configuration.write_text('events {}\nhttp { server { listen 80; listen 8000; '
        'location = /api/v1/route-contract.csv { default_type text/csv; return 200 "order_id,amount\\n1,120.50\\n"; } '
        'location = /api/v1/manager/exports/42/file { default_type text/csv; return 200 "order_id,amount\\n1,120.50\\n"; } '
        'location / { return 200 "$request_uri"; } } server { listen 8046; return 200 "published:$request_uri"; } }\n')
    life.docker('network','create','--internal','--label',LABEL+'='+life.run_id,network)
    aliases=('console','gateway','system-frontend','manager-frontend','meta-frontend',
             'transfer-frontend','orchestrator-frontend','develop-frontend','monitor-frontend')
    common=['--label',LABEL+'='+life.run_id,'--label',LABEL+'.role=oneshot',
            '--cpus','.1','--memory','64m','--network',network]
    life.docker('run','-d','--name',echo,*common,
        *[part for alias in aliases for part in ('--network-alias',alias)],
        '--mount','type=bind,source='+str(configuration)+',target=/etc/nginx/nginx.conf,readonly',image)
    life.docker('run','-d','--name',entry,*common,
        '--mount','type=bind,source='+str(root/'nginx/nginx.conf')+',target=/etc/nginx/nginx.conf,readonly',image)
    ready=life.docker('exec',entry,'sh','-ec',
        'n=0; while [ "$n" -lt 40 ]; do if wget -qO /tmp/route-ready http://127.0.0.1/route-ready 2>/dev/null; then cat /tmp/route-ready; exit 0; fi; n=$((n+1)); sleep .1; done; exit 1',timeout=15)
    require(ready.strip()=='/route-ready','nginx_console_route_invalid')
    cases=[('/module-ui/'+name+'/nested/page?first=a%20b&second=2','/nested/page?first=a%20b&second=2')
           for name in ('system','manager','meta','transfer','orchestrator','develop')]
    cases += [('/module-ui/system/assets/app.js?version=1','/assets/app.js?version=1'),
              ('/module-ui/manager/plugins/viewer/file.js?version=2','/plugins/viewer/file.js?version=2'),
              ('/module-ui/manager/wasm/reader.wasm?version=3','/wasm/reader.wasm?version=3'),
              ('/module-ui/monitor/assets/app.js?version=4','/assets/app.js?version=4'),
              ('/api/v1/route-contract?version=5','/api/v1/route-contract?version=5')]
    for index,(path,expected) in enumerate(cases):
        life.phase='nginx_route_contract_case_'+str(index)
        actual=life.docker('exec',entry,'wget','-qO-','http://127.0.0.1'+path,timeout=10)
        require(actual.strip()==expected,'nginx_proxy_uri_or_query_changed')
    life.phase='nginx_csv_encoding'
    for path in ('/api/v1/route-contract.csv','/api/v1/manager/exports/42/file'):
        for encoding in ('gzip','identity'):
            response=life.docker('exec',entry,'curl','-fsS','--compressed','-D','-',
                '-H','Accept-Encoding: '+encoding,'http://127.0.0.1'+path,timeout=10)
            headers,_,body=response.replace('\r\n','\n').partition('\n\n')
            require(('content-encoding: gzip' in headers.lower())==(encoding=='gzip') and
                    'content-type: text/csv' in headers.lower() and body.strip()=='order_id,amount\n1,120.50',
                    'nginx_csv_encoding_invalid')
    for path in ('/wms/demo?request=GetCapabilities','/wmts/demo?request=GetCapabilities','/tiles/demo/roads/0/0/0.mvt','/ogc/tiles/demo',
                 '/api/query/demo/query','/api/gquery/demo','/ogc/features/demo/collections',
                 '/api/service/registered/proxy/1/path?key=value'):
        body=life.docker('exec',entry,'wget','-qO-','http://127.0.0.1:8046'+path,timeout=10)
        require(body.strip()=='published:'+path,'nginx_tile_listener_target_changed')
        status=life.docker('exec',entry,'sh','-ec',
            'wget -S -O /dev/null "$1" 2>&1 || true','_','http://127.0.0.1'+path,timeout=10)
        require(re.search(r'HTTP/1\.[01] 404(?: |\r|\n)',status) is not None,'nginx_platform_tile_route_must_return_404')
    management=life.docker('exec',entry,'sh','-ec',
        'wget -S -O /dev/null http://127.0.0.1:8046/api/v1/service/tile/1 2>&1 || true',timeout=10)
    require(re.search(r'HTTP/1\.[01] 404\b',management) is not None,'nginx_published_management_route_must_return_404')
    missing=life.docker('exec',entry,'sh','-ec',
        'wget -S -O /dev/null http://127.0.0.1/module-ui/service/missing 2>&1 || true',timeout=15)
    require(re.search(r'HTTP/1\.[01] 502(?: |\r|\n)',missing) is not None,'nginx_missing_module_must_return_502')
    require(life.docker('exec',entry,'wget','-qO-','http://127.0.0.1/module-ui/system/still-ready',timeout=10).strip()=='/still-ready',
            'nginx_missing_module_disrupted_selected_module')
    life.sample()
    life.docker('kill','--signal=QUIT',entry,echo)
    require(life.docker('wait',entry,echo,timeout=15).split()==['0','0'],'nginx_route_probe_exit_failed')
    life.sample()
    life.nginx_route_assertions={'uri_and_query_cases':len(cases),'missing_module_502':True,'selected_module_remains_readable':True,'published_listener_isolated':True}


def nginx_route_contract():
    """Generic bounded T2 check; does not invoke formal local admission or login."""
    life=Lifecycle();life.started-=MAX_SECONDS-120
    try:
        endpoint=effective_docker_endpoint(os.environ,lambda name: json.loads(life.docker('context','inspect',*([name] if name else [])))[0]['Endpoints']['docker']['Host'])
        private_docker_client(life,endpoint)
        source=(ROOT/'scripts/infra/traces.yml').read_text()
        match=re.search(r'^    image: (nginx:[^\s]+)$',source,re.M)
        require(match is not None,'pinned_nginx_contract_image_missing')
        verify_nginx_routes(life,match.group(1))
        print('Nginx route contract passed: '+json.dumps(life.nginx_route_assertions),flush=True)
    finally:
        errors=life.cleanup()
        require(not errors,'nginx_route_contract_cleanup_failed')
        print('Nginx route contract: zero owned resources',flush=True)


def prepare_sampling_volumes(life):
    life.phase='owned_volume_preparation'
    for logical in sorted(life.deployment_config['volumes']):
        name=life.run_id+'_'+logical
        labels={life.label:life.run_id,'com.docker.compose.project':life.run_id,'com.docker.compose.volume':logical}
        args=[part for key,value in labels.items() for part in ('--label',key+'='+value)]
        require(life.docker('volume','create',*args,name).strip()==name,'owned_volume_preparation_identity_mismatch')
        actual=json.loads(life.docker('volume','inspect',name))[0]
        require(actual.get('Name')==name and all(actual.get('Labels',{}).get(key)==value for key,value in labels.items()),
                'owned_volume_preparation_ownership_mismatch')


def start_dependencies(compose, initialization_sql, progress=lambda phase:None):
    progress('isolated_databases_start')
    compose('up','-d','--wait','--no-build','postgres','business-postgres','redis','minio')
    progress('isolated_platform_database_initialization')
    compose('exec','-T','postgres','sh','-ec',
            'exec psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"',data=initialization_sql)
    for name in ('runtime-log-store-init','trace-store-init'):
        progress('isolated_'+name.replace('-','_'))
        compose('run','--no-deps',name)
    progress('isolated_telemetry_start')
    compose('up','-d','--wait','--no-build','loki','runtime-log-api','tempo','trace-query','alloy')


def prepare_product_databases(life, backends):
    life.phase='isolated_product_database_preparation'
    life.command(['bash','scripts/test/hosted-platform-database.sh',life.run_id,str(life.compose_path),life.label,*backends],
                 timeout=300)


def start_deployment(compose):
    for group in [('system-backend',),('gateway','security-backend','develop-backend','orchestrator-backend','monitor-backend'),FRONTENDS]:
        compose('up','-d','--wait','--no-build',*group)


def verify_telemetry_configuration(life):
    for name in ('loki','trace-query'):
        life.phase='telemetry_configuration_'+name.replace('-','_')
        service=life.deployment_documents[name]
        args=['run','--name',life.run_id+'-validate-'+name,'--label',f'{LABEL}={life.run_id}',
            '--label',LABEL+'.role=oneshot','--cpus','.25','--memory','512m','--network','none',
            '--read-only','--tmpfs','/tmp:size=16m,mode=1777']
        if service.get('user'):args+=['--user',service['user']]
        for capability in service.get('cap_drop',[]):args+=['--cap-drop',capability]
        for mount in service.get('volumes',[]):
            if mount['type']=='bind':args+=['--mount',f'type=bind,source={mount["source"]},target={mount["target"]},readonly']
        for key,value in service.get('environment',{}).items():args+=['-e',key+'='+str(value)]
        if name=='loki':args += [service['image'],*service['command'],'-verify-config=true']
        else:args += ['--add-host','tempo:127.0.0.1','--entrypoint','nginx',service['image'],'-t']
        life.docker(*args,timeout=30)


def prepare_deployment_documents(life, env):
    life.phase='isolated_deployment_credentials'
    (life.work/'unused-logs').mkdir(mode=0o700)
    credentials = life.command([sys.executable,'scripts/test/trace-deployment-fixture.py',str(life.work)])
    life.credentials_preparation = CREDENTIALS.diagnostic(credentials.encode() if isinstance(credentials, str) else b'', failed=False)
    env.update(ADDP_OBSERVABILITY_TRACES_ENABLED='true', MONITOR_TEMPO_URL='https://trace-query:8443',
               MONITOR_TRACE_TLS_DIR=str(life.work/'query-tls'),
               ADDP_TRACE_DEPLOYMENTS=json.dumps([{'module_name':m,'role':'ingress' if m=='gateway' else 'backend',
                  'endpoint':'https://alloy:4318/v1/traces','tls_dir':str(life.work/'source-tls')} for m in
                  ('system','gateway','security','develop','orchestrator','monitor')]))
    life.phase='isolated_deployment_trace_configuration'
    life.command([sys.executable,'scripts/prod/generate-trace-platform.py'],env=env)
    documents={}
    for filename,names in [('docker-compose.infra.yml',('postgres','redis')),('docker-compose.yml',BACKENDS+FRONTENDS),
                           ('scripts/test/docker-compose.monitor-traces-t2.yml',TRACE)]:
        life.phase='isolated_deployment_compose_'+('infra' if filename=='docker-compose.infra.yml' else 'product' if filename=='docker-compose.yml' else 'traces')
        doc=json.loads(life.command(['docker','compose','--env-file','/dev/null','-f',filename,'config','--format','json'],env=env))
        documents.update({name:doc['services'][name] for name in names})
    # The query proxy has no capabilities. Match its private TLS owner like
    # the standard Trace T2, rather than running a capability-less root master.
    documents['trace-query']['user']=str(os.getuid())+':'+str(os.getgid())
    # The same product PostgreSQL image owns the synthetic read-only query source.
    documents['business-postgres']=copy.deepcopy(documents['postgres'])
    documents['business-postgres']['environment'].update(POSTGRES_DB='trace_fixture')
    documents['business-postgres']['volumes'][0]['source']='business-postgres-data'
    documents['postgres']['command']+=['-c','cluster_name=addp-execution-trace-local-'+life.uuid]
    overlay=json.loads((life.work/'deployment/platform-traces.json').read_text())
    for name,row in overlay['services'].items():
        documents[name]['environment'].update(row['environment'])
        documents[name]['volumes']+=row['volumes']
    # Shared runtime source is a fresh named volume, consumed by receiver and Alloy.
    for name in TRACE:
        documents[name]['volumes']=[m for m in documents[name].get('volumes',[]) if not m['target'].startswith('/capacity')]
    documents['alloy']['volumes']=[m for m in documents['alloy']['volumes'] if m['target']!='/var/log/addp']+[
        {'type':'volume','source':'runtime-logs','target':'/var/log/addp','read_only':True}]
    return documents


def prepare_isolated_configuration(life, env, images):
    documents=life.deployment_documents
    for name in ('minio','runtime-log-store-init','trace-store-init'):
        images[name]=life.minio_image
    life.phase='isolated_deployment_projection'
    config=isolate(documents,life.run_id,images)
    # System log reads use the standard product runtime source path, not host logs.
    config['services']['system-backend']['environment'].update(LOKI_URL='http://runtime-log-api:3100',LOKI_READ_TOKEN=env['LOKI_READ_TOKEN'])
    path=life.private_json('compose.json',config)
    life.deployment_config=config
    life.compose_path=path
    life.compose=lambda *args,**kwargs:life.command(['docker','compose','--env-file','/dev/null','-f',str(path),*args],env=env,timeout=300,**kwargs)
    return config


def setup(life, env, images):
    config=life.deployment_config
    for name,image in images.items():config['services'][name]['image']=image
    life.compose_path.write_text(json.dumps(config))
    prepare_product_databases(life, BACKENDS)
    life.phase='isolated_deployment_start'
    start_deployment(life.compose)
    rows=json.loads(life.docker('inspect',*[life.run_id+'-'+name for name in BACKENDS]))
    require(all(row['Image']==images[name] for row,name in zip(rows,BACKENDS)), 'module_image_identity_changed')
    published={}
    for name,port in [('system-backend',8180),('gateway',8000),('nginx',80)]:
        binding=json.loads(life.docker('inspect',life.run_id+'-'+name))[0]['NetworkSettings']['Ports'][str(port)+'/tcp']
        require(len(binding)==1 and binding[0]['HostIp']=='127.0.0.1','loopback_publication_required')
        published[name]='http://127.0.0.1:'+binding[0]['HostPort']
    env.update(SYSTEM_URL=published['system-backend'],GATEWAY_URL=published['gateway'],CONSOLE_URL='http://nginx')
    probe='\n'.join('curl -fsS http://'+name+':'+str(port)+'/health/live; echo' for name,port in
                       [('system-backend',8180),('gateway',8000),('security-backend',8194),
                        ('develop-backend',8185),('orchestrator-backend',8084),('monitor-backend',8100)])
    output=life.docker('run','--name',life.run_id+'-build-probe','--label',f'{LABEL}={life.run_id}',
                      '--label',LABEL+'.role=oneshot','--cpus','.05','--memory','64m',
                      '--network',life.run_id+'_data','--entrypoint','/bin/sh',life.minio_image,'-ec',probe)
    facts=[json.loads(line) for line in output.splitlines() if line.strip()]
    require(len(facts)==len(BACKENDS) and all(row.get('git_commit')==life.source_commit and row.get('status')=='live' for row in facts),
            'module_live_build_commit_mismatch')
    life.module_commits={row['module']:row['git_commit'] for row in facts}
    return config


def summarize_resource_diagnostic(samples):
    """Summarize completed scans only; failed-tick details stay in resource_failure."""
    def distribution(values):
        values = sorted(values)
        return {**{f'p{q}': values[(len(values)*q+99)//100-1] if values else None for q in (50,95,99)},
                'max': max(values, default=None)}
    phases = {}
    for sample in samples:
        phase = sample['phase']
        name = ('compile' if phase=='product_compile' else 'images' if phase.startswith('product_image_') else
                'startup' if phase.startswith('diagnostic_startup_') else
                'idle' if phase=='diagnostic_idle' else 'steady' if phase=='diagnostic_steady' else 'preparation')
        phases.setdefault(name, []).append(sample)
    summary = {'sample_count': len(samples), 'phases': {}}
    starts = sorted(sample['sample_started_monotonic'] for sample in samples)
    summary['max_start_interval_seconds'] = max((b-a for a,b in zip(starts,starts[1:])), default=0)
    summary['max_complete_interval_seconds'] = max((b-a for a,b in zip(sorted(s['sample_finished_monotonic'] for s in samples),
        sorted(s['sample_finished_monotonic'] for s in samples)[1:])), default=0)
    summary['max_sample_seconds'] = max((s['sample_finished_monotonic']-s['sample_started_monotonic'] for s in samples), default=0)
    for name, rows in phases.items():
        operations = {}
        for row in rows:
            for step in row['steps']:
                operations.setdefault(step['operation'], []).append(step)
        summary['phases'][name] = {
            'sample_count':len(rows),
            'sample_seconds':distribution([s['sample_finished_monotonic']-s['sample_started_monotonic'] for s in rows]),
            'lock_wait_seconds':distribution([s['lock_wait_seconds'] for s in rows]),
            'container_count':{'min':min(s['container_count'] for s in rows),'max':max(s['container_count'] for s in rows)},
            'volume_count':{'min':min(s['volume_count'] for s in rows),'max':max(s['volume_count'] for s in rows)},
            'complete_scan_retries':{key:sum(s['complete_scan_retries'][key] for s in rows) for key in ('volume','private')},
            'operations':{operation:{
                'count':len(steps), 'duration_seconds':distribution([s['duration_seconds'] for s in steps]),
                'processing_seconds':distribution([s['processing_seconds'] for s in steps]),
                **{key:distribution([c[key] for s in steps for c in s['commands']])
                   for key in ('spawn_seconds','wait_seconds','output_seconds','cancel_cleanup_seconds')}}
                for operation,steps in operations.items()}}
    return summary


def validate_resource_diagnostic(summary, required_phases):
    require(summary['max_sample_seconds'] < 4, 'diagnostic_sample_deadline_exceeded')
    require(summary['max_start_interval_seconds'] <= 5, 'diagnostic_sample_cadence_exceeded')
    minimums = {'compile':12,'images':12,'idle':25,'steady':65}
    for phase in required_phases:
        require(summary['phases'].get(phase,{}).get('sample_count',0) >= minimums[phase],
                'diagnostic_phase_samples_insufficient')


def run_resource_guard_diagnostic(life, report, window_started):
    """One approved busy-stage round; disposable external driver owns cleanup."""
    command = life.command
    sample = life.sample
    stage_deadline = window_started + 1800
    compose = None
    def bounded_command(args, **kwargs):
        if kwargs.get('guarded',True):
            remaining = min(window_started+2400, stage_deadline)-time.monotonic()
            require(remaining > 0, 'diagnostic_phase_deadline_exceeded')
            kwargs['timeout'] = min(kwargs.get('timeout',600), remaining)
        return command(args, **kwargs)
    life.command = bounded_command
    def checked_sample():
        result = sample()
        starts = sorted(row['sample_started_monotonic'] for row in life.samples)
        require(all(b-a <= 5 for a,b in zip(starts,starts[1:])), 'diagnostic_sample_cadence_exceeded')
        return result
    life.sample = checked_sample
    try:
        commit, env, images = build(life)
        require(time.monotonic() < stage_deadline, 'diagnostic_build_deadline_exceeded')
        report.update(source_commit=commit, input_sha256=life.input_hashes, images=images)
        report['summary'] = summarize_resource_diagnostic(life.samples)
        validate_resource_diagnostic(report['summary'], ('compile','images'))
        stage_deadline = window_started + 2400
        life.phase = 'diagnostic_idle'
        life.wait(120)
        life.sample()
        report['summary'] = summarize_resource_diagnostic(life.samples)
        validate_resource_diagnostic(report['summary'], ('compile','images','idle'))
        compose = life.compose
        groups = [('system-backend',), ('gateway','security-backend','develop-backend','orchestrator-backend','monitor-backend'), FRONTENDS]
        report['startup_checks'] = []
        def checked_compose(*args, **kwargs):
            index = len(report['startup_checks'])//2
            require(index < len(groups) and args == ('up','-d','--wait','--no-build',*groups[index]),
                    'diagnostic_startup_group_mismatch')
            life.phase = 'diagnostic_startup_'+str(index+1)
            life.sample()
            report['startup_checks'].append({'group':index+1,'boundary':'before'})
            result = compose(*args, **kwargs)
            life.sample()
            report['startup_checks'].append({'group':index+1,'boundary':'after'})
            return result
        life.compose = checked_compose
        stage_deadline = min(window_started+2400, time.monotonic()+180)
        setup(life,env,images)
        require(time.monotonic() < stage_deadline, 'diagnostic_startup_deadline_exceeded')
        require(len(report['startup_checks']) == 6, 'diagnostic_startup_checks_incomplete')
        report['module_commits'] = life.module_commits
        stage_deadline = window_started+2400
        life.phase = 'diagnostic_steady'
        life.wait(300)
        life.sample()
        life.check()
        require(time.monotonic() < stage_deadline, 'diagnostic_window_deadline_exceeded')
        report['summary'] = summarize_resource_diagnostic(life.samples)
        validate_resource_diagnostic(report['summary'], ('compile','images','idle','steady'))
    finally:
        life.command = command
        life.sample = sample
        if compose is not None:
            life.compose = compose


def identity(life, env, *, suite="execution-trace-local", prefix="ADDP_EXECUTION_TRACE_"):
    life.phase='formal_identity_preparation'
    # Helper has this run's PG network namespace; localhost never means shared PG.
    identity_env=life.work/'identity.env'
    helper_env={k:v for k,v in env.items() if k not in ('PATH','HOME','TMPDIR','DOCKER_HOST','DOCKER_CONTEXT')}
    helper_env.update(GOWORK='off',GOMAXPROCS='1',GOFLAGS='-p=1',POSTGRES_HOST='127.0.0.1',POSTGRES_PORT='5432',
                      GOCACHE='/private/helper-go-cache',GOPATH='/private/helper-go-path',GOMODCACHE='/dependencies')
    private=life.work/'helper.env';private.write_text('\n'.join(k+'='+v for k,v in helper_env.items())+'\n');private.chmod(0o600)
    life.docker('run','--name',life.run_id+'-identity','--label',f'{life.label}={life.run_id}',
        '--label',life.label+'.role=oneshot','--user',str(os.getuid())+':'+str(os.getgid()),'--cpus','.5','--memory','1g','--network','container:'+life.run_id+'-postgres',
        '--env-file',str(private),'--mount',f'type=bind,source={life.checkout},target=/workspace',
        '--mount',f'type=bind,source={life.public_modcache},target=/dependencies,readonly',
        '--mount',f'type=bind,source={life.work},target=/private','-w','/workspace/system/backend','golang:1.24',
        'go','run','./cmd/online-test-fixture','--suite',suite,'--output','/private/identity.env',timeout=300)
    # The helper emits shell-quoted values; source only that private owned file.
    text=life.command(['bash','-c','set -a; source "$1"; env -0','_',str(identity_env)],env=life.env)
    env.update({k:v for item in text.split('\0') if '=' in item for k,v in [item.split('=',1)] if k.startswith(prefix)})


def prepare_navigation_ledger(life,tenant,config):
    require(set(tenant.get('navigation',{}))=={'engine_id','query_concurrency','query_per_engine_concurrency','backend_instances'},'navigation_input_invalid')
    navigation=tenant['navigation']
    require(type(navigation['engine_id']) is int and navigation['engine_id']>0 and navigation['query_concurrency']==20 and
            navigation['query_per_engine_concurrency']==5 and navigation['backend_instances']==1,'navigation_policy_invalid')
    require([name for name in config['services'] if name.startswith('develop-backend')]==['develop-backend'],'navigation_backend_not_unique')
    policy=(life.checkout/'develop/backend/internal/service/execution_policy_service.go').read_text()
    require(re.search(r'QueryConcurrency:\s*20,\s*QueryPerEngineConcurrency:\s*5,',policy) is not None,'navigation_default_policy_changed')
    binding={'run_id':life.run_id,'tenant_id':tenant['tenant_id'],'user_id':tenant['user_id'],'engine_id':navigation['engine_id']}
    require(all(isinstance(binding[k],str) and re.fullmatch('[1-9][0-9]*',binding[k]) for k in ('tenant_id','user_id')),'navigation_identity_invalid')
    life.navigation_binding=binding
    life.navigation_ledger=life.private_json('navigation-ownership.json',{'schema':'addp.execution-navigation-ownership/v1',**binding,'definitions':[],'executions':[],'reads':0})


def main():
    require(len(sys.argv)==1,'local_entry_has_no_capacity_or_hosted_options')
    remaining=int(os.environ.get('MONITOR_TRACE_LOCAL_REMAINING_SECONDS',str(MAX_SECONDS)))
    require(0<remaining<=MAX_SECONDS,'remaining_budget_cannot_exceed_sixty_minutes')
    life=Lifecycle()
    life.started-=MAX_SECONDS-remaining
    report={'schema':'addp.execution-trace-local/v1','run_id':life.run_id,'result':'failed',
                            'formal_runner_t4':False,'hosted':False,'capacity':False}
    destination=os.environ.get('MONITOR_TRACE_LOCAL_REPORT')
    target=Path(tempfile.gettempdir())/(life.run_id+'-report.json')
    try:
      if destination:
        candidate=Path(destination)
        require(candidate.is_absolute() and not candidate.is_symlink(), 'external_report_required')
        candidate=candidate.resolve()
        require(not candidate.is_relative_to(ROOT) and not candidate.is_relative_to(life.work) and not candidate.exists(), 'external_report_required')
        target=candidate
    except Exception:
        shutil.rmtree(life.work)
        raise
    try:
        endpoint=effective_docker_endpoint(os.environ,lambda name: json.loads(life.docker('context','inspect',*([name] if name else [])))[0]['Endpoints']['docker']['Host'])
        private_docker_client(life,endpoint)
        validate_profile(os.environ,platform.machine(),life.docker('info','--format','{{.Architecture}}').strip())
        commit,env,images=build(life)
        life.source_commit=commit
        report.update(source_commit=commit,images=images,input_sha256=life.input_hashes)
        config=setup(life,env,images)
        report['module_commits']=life.module_commits
        identity(life,env)
        # Shared HTTP helpers must never send local Bearer credentials through
        # a shell-configured public proxy. This process owns only this fixture.
        os.environ['NO_PROXY']=os.environ['no_proxy']='127.0.0.1,localhost'
        business=module('monitor-traces-local-online',life.checkout)
        browser=business.run(life,env,report)
        prepare_navigation_ledger(life,browser['tenant'],config)
        life.phase='real_console_browser'
        browser_failure=target.with_name(target.stem+'-browser-first-failure.json')
        browser_failure.parent.mkdir(parents=True,exist_ok=True)
        with open(browser_failure,'x',opener=lambda path,flags:os.open(path,flags,0o600)):pass
        report['browser_first_failure_file']=browser_failure.name
        browser_path=life.private_json('browser.json',browser['platform'])
        life.private_json('tenant-browser.json',browser['tenant'])
        secret_env=life.work/'browser.env'
        selected={k:v for k,v in env.items() if k.startswith(('ADDP_EXECUTION_TRACE_ADMIN_','ADDP_EXECUTION_TRACE_USER_'))}
        selected.update(ADDP_EXECUTION_TRACE_LOCAL='1',CONSOLE_URL='http://nginx',
                        ADDP_EXECUTION_TRACE_BROWSER_CONFIG_FILE='/private/browser.json',
                        ADDP_EXECUTION_TRACE_BROWSER_REPORT_FILE='/private/browser-report.json',
                        ADDP_EXECUTION_TRACE_BROWSER_FIRST_FAILURE_FILE='/private/browser-first-failure.json',
                        ADDP_EXECUTION_TRACE_TENANT_BROWSER_CONFIG_FILE='/private/tenant-browser.json',
                        ADDP_EXECUTION_NAVIGATION_LEDGER_FILE='/private/navigation-ownership.json',
                        ADDP_ONLINE_ARTIFACT_DIR='/tmp/trace-browser')
        secret_env.write_text('\n'.join(k+'='+v for k,v in selected.items())+'\n');secret_env.chmod(0o600)
        version=json.loads((life.checkout/'console/frontend/package-lock.json').read_text())['packages']['node_modules/@playwright/test']['version']
        browser_image='mcr.microsoft.com/playwright:v'+version+'-noble'
        life.docker('run','--name',life.run_id+'-browser','--label',f'{LABEL}={life.run_id}',
            '--label',LABEL+'.role=oneshot','--cpus','.5','--memory','1g','--network',life.run_id+'_data','--env-file',str(secret_env),
            '--mount',f'type=bind,source={life.checkout},target=/workspace',
            '--mount',f'type=bind,source={life.work},target=/private',
            '--mount',f'type=bind,source={browser_failure},target=/private/browser-first-failure.json',
            '-w','/workspace/console/frontend',browser_image,
            'node','node_modules/@playwright/test/cli.js','test','--config=playwright.online.config.js','execution-trace-local.spec.js','--reporter=line',timeout=300)
        report['browser']=json.loads((life.work/'browser-report.json').read_text())
        require(report['browser'].get('result')=='passed','browser_report_not_passed')
        business.tenant_stage_request_chain(life.local_clients[0],life,report)
        life.sample()
        require(life.failure is None,life.failure or 'resource_guard_failed')
        report['result']='passed'
    except BaseException as error:
        report.update(stage=life.phase,error_code=str(error) if (isinstance(error,GateError) or type(error).__name__=='LocalTraceAssertionFailure') and re.fullmatch('[a-z0-9_]+',str(error)) else type(error).__name__)
        if hasattr(life,'last_failure'):report['command_failure']=life.last_failure
        if hasattr(life,'api_failure'):report['api_failure']=life.api_failure
        if hasattr(life,'bounded_query_failure'):report['bounded_query_failure']=life.bounded_query_failure
        diagnostics=[]
        for state in getattr(life,'failed_container_states',[]):
            remaining=MAX_SECONDS-(time.monotonic()-life.started)
            if remaining<=0:break
            if state.get('service') in TRACE+BACKENDS+FRONTENDS and state['id'] not in life.builder_ids and state.get('status') in ('exited','dead') and state.get('exit_code'):
                try:
                    raw=life.docker('logs','--tail','20',state['id'],guarded=False,timeout=min(1,remaining)).encode()
                    item={'service':state['service'],'output_sha256':hashlib.sha256(raw).hexdigest(),'markers':diagnostic_markers(raw)}
                    diagnostics.append(item)
                    inspected=json.loads(life.docker('inspect',state['id'],guarded=False,timeout=1))[0]
                    item['runtime_user']=inspected['Config'].get('User','')
                    item['data_mounts']=[]
                    for mount in inspected.get('Mounts',[]):
                        if mount['Type']=='volume' and mount.get('Name') in life.sampler_volumes:
                            index=life.sampler_volumes.index(mount['Name'])
                            if mount['Destination']=='/var/log/addp':
                                module_name=state['service'].removesuffix('-backend')
                                captured=life.docker('exec',life.run_id+'-space','sh','-ec',
                                    'find /space/'+str(index)+'/'+module_name+' -type f -name "*.jsonl" -exec tail -n 8 {} + | tail -c 65536',
                                    guarded=False,timeout=1).encode()
                                item['runtime_log_diagnostics']={'output_sha256':hashlib.sha256(captured).hexdigest(),'markers':diagnostic_markers(captured)}
                            value=life.docker('exec',life.run_id+'-space','stat','-c','%u %g %a','/space/'+str(index),guarded=False,timeout=1).strip()
                            if re.fullmatch(r'[0-9]+ [0-9]+ [0-7]+',value):
                                uid,gid,mode=value.split();item['data_mounts'].append({'target':mount['Destination'],'uid':int(uid),'gid':int(gid),'mode':mode,'writable':mount.get('RW')})
                except GateError:pass
        if diagnostics:report['failed_service_diagnostics']=diagnostics
    finally:
        # Formal API cleanup is attempted after success and failure. A failure
        # stays visible even when the owned disposable deployment is removed.
        if hasattr(life,'local_clients'):
            try:
                business.finish(life,env,report)
            except Exception:
                report['formal_cleanup']={'result':'failed','error_code':'formal_cleanup_incomplete'}
                report['result']='failed'
        if hasattr(life,'credentials_preparation'):report['credentials_preparation']=life.credentials_preparation
        if hasattr(life,'cache_reclaim_receipt'):report['go_cache_reclaim']=life.cache_reclaim_receipt
        if hasattr(life,'compile_start_handoff'):report['compile_start_handoff']=life.compile_start_handoff
        report['resource_samples']=life.samples
        if hasattr(life,'source_commit'):report['source_commit']=life.source_commit
        if hasattr(life,'minio_provenance'):report['minio_product']=life.minio_provenance
        if hasattr(life,'resource_failure'):report['resource_guard_failure']=life.resource_failure
        if hasattr(life,'failed_container_states'):report['failed_container_states']=life.failed_container_states
        if hasattr(life,'builder_stop_states'):report['builder_stop_states']=life.builder_stop_states
        report['dependencies_ready']=getattr(life,'dependencies_ready',False)
        if hasattr(life,'nginx_route_assertions'):report['nginx_routes']=life.nginx_route_assertions
        errors=life.cleanup()
        report['owned_list_commands']=life.command_evidence.snapshot()
        report['cleanup']={'zero_owned_resources':not errors,'failures':errors}
        if errors:report['result']='failed'
        target.parent.mkdir(parents=True,exist_ok=True)
        with open(target,'x',opener=lambda path,flags:os.open(path,flags,0o600)) as f:json.dump(report,f,indent=2)
    print('Local execution Trace: '+report['result']+'; report='+str(target),flush=True)
    return 0 if report['result']=='passed' else 1


def interrupted(signum, frame):
    raise GateError('local_acceptance_interrupted')


if __name__=='__main__':
    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGINT, interrupted)
    raise SystemExit(main())
