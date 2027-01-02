"""Shared Infra/Business discovery and admission tests; no real Docker daemon."""
import asyncio
import copy
import http.server
import signal
import stat
import threading
import importlib.util
import io
import json
from pathlib import Path
import subprocess
import tempfile
import os
import re
import sys
import time
import unittest
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location('deployments', ROOT / 'scripts/utils/deployment-inventory.py')
inventory = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(inventory)
CID = 'a' * 64


class BusinessTrinoDeploymentTest(unittest.TestCase):
    def test_source_preflight_compares_current_registrations_and_approvals(self):
        spec = importlib.util.spec_from_file_location("trino_config", ROOT / "business/trino/config.py")
        config = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(config)
        sources = [
            {"catalog": "pg_source", "engine_id": 2, "engine_type": "postgresql", "version": 779,
             "host": "localhost", "port": 5432, "database": "business", "user": "registered",
             "jdbc_host": "host.docker.internal", "jdbc_user": "reader"},
            {"catalog": "mysql_source", "engine_id": 3, "engine_type": "mysql", "version": 248,
             "host": "127.0.0.1", "port": 3306, "database": "business", "user": "registered",
             "jdbc_host": "host.docker.internal", "jdbc_user": "reader"},
            {"catalog": "ch_source", "engine_id": 13, "engine_type": "clickhouse", "version": 4,
             "host": "clickhouse", "port": 9000, "database": "default", "user": "registered",
             "jdbc_host": "clickhouse", "jdbc_user": "reader", "jdbc_port": 8123,
             "server_uuid": "cb9ef261-3d80-4beb-87bd-4a245589d684"},
            {"catalog": "dor", "engine_id": 41, "engine_type": "doris", "version": 1,
             "host": "primary", "port": 9030, "database": "business", "user": "owner",
             "replica": {"engine_id": 43, "version": 2, "host": "sealed", "port": 9030, "user": "reader"}},
        ]
        coordinator = {"endpoint": "https://localhost:8443", "certificate_sha256": CID}
        for failure, expected in (
            ("", ""),
            ("version", "pg_source（来源引擎 2）：来源绑定过期，批准版本 779，当前连接版本 787"),
            ("missing", "当前登记缺少有效连接版本"),
            ("replica_version", "dor（来源引擎 43）：来源绑定过期"),
            ("association", "dor（来源引擎 43）：当前登记的连接身份与批准来源不一致"),
            ("target_version", "Trino 当前登记缺少有效版本"),
            ("target_missing", "Trino 当前登记缺少有效连接版本"),
            ("target_changed", "找不到当前 Trino 连接版本的部署批准"),
            ("database", "pg_source（来源引擎 2）：当前登记的连接身份与批准来源不一致"),
            ("bytes", "Business 和 Develop 的 Trino 来源清单字节不一致"),
            ("certificate", "Business 和 Develop 的 Trino 协调器批准不一致"),
        ):
            with self.subTest(failure=failure), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                business = root / "business"
                business.mkdir()
                approval_root = root / "develop"
                approval = approval_root / "coordinators/1/42/1"
                approval.mkdir(parents=True)
                files = [business / "sources.json", approval / "sources.json",
                         business / "coordinator.json", approval / "coordinator.json"]
                for path, contents in zip(files, (sources, sources, coordinator, coordinator)):
                    path.write_text(json.dumps(contents))
                if failure == "bytes":
                    files[1].write_text(json.dumps(sources, indent=2))
                if failure == "certificate":
                    files[3].write_text(json.dumps({**coordinator, "certificate_sha256": "b" * 64}))
                before = [path.read_bytes() for path in files]
                rows = {42: {"id": 42, "engine_type": "trino", "version": 2, "connection_version": 1, "lifecycle_state": "active",
                             "connection_info": {"host": "localhost", "port": 8443, "protocol": "https"}}}
                for source in sources:
                    rows[source["engine_id"]] = {
                        "id": source["engine_id"], "engine_type": source["engine_type"],
                        "version": source["version"] + 8, "connection_version": source["version"], "lifecycle_state": "active",
                        "connection_info": {key: source[key] for key in ("host", "database", "user")},
                    }
                rows[43] = dict(id=43, engine_type="doris", lifecycle_state="active",
                                connection_version=3 if failure == "replica_version" else 2,
                                doris_source_id=0 if failure == "association" else 41,
                                connection_info=dict(host="sealed", user="reader", database="business"))
                if failure == "target_version":
                    del rows[42]["version"]
                if failure == "target_missing":
                    del rows[42]["connection_version"]
                if failure == "target_changed":
                    rows[42]["connection_version"] = 2
                if failure in ("version", "database"):
                    rows[2]["connection_version"] = 787
                if failure == "missing":
                    del rows[2]["connection_version"]
                if failure == "database":
                    rows[2]["connection_info"]["database"] = "private_database_name"
                client = SimpleNamespace(get_engine=AsyncMock(side_effect=rows.__getitem__))
                with patch.object(config, "check_catalogs") as jdbc_check:
                    check = config.compare_registration(business, approval_root, "localhost", 8443, 1, 42, client)
                    if expected:
                        with self.assertRaisesRegex(config.PreflightError, expected) as error:
                            asyncio.run(check)
                        self.assertNotIn("private_database_name", str(error.exception))
                    else:
                        self.assertEqual(asyncio.run(check), 4)
                    rejected_early = failure in ("bytes", "certificate") or failure.startswith("target_")
                    self.assertEqual(jdbc_check.call_count, 0 if rejected_early else 1)
                    self.assertEqual([call.args[0] for call in client.get_engine.await_args_list],
                                     [42] if rejected_early else [42, 2, 3, 13, 41, 43])
                self.assertEqual([path.read_bytes() for path in files], before)

    def test_profile_publishes_only_approval_port_and_mounts_private_configuration_read_only(self):
        args = ['docker', 'compose', '--env-file', 'business/.env.example', '-f', 'business/docker-compose.yml']
        env = {**os.environ, 'COMPOSE_PROFILES': '', 'ADDP_TRINO_HTTPS_PORT': '18443'}
        default = subprocess.check_output(args + ['config', '--services'], cwd=ROOT, env=env, text=True)
        self.assertNotIn('trino', default.splitlines())
        model = json.loads(subprocess.check_output(
            args + ['--profile', 'trino', 'config', '--format', 'json'], cwd=ROOT, env=env))
        service = model['services']['trino']
        self.assertEqual(service['container_name'], 'business-trino')
        self.assertEqual([(p['host_ip'], p['published'], p['target']) for p in service['ports']],
                         [('127.0.0.1', '18443', 8443)])
        self.assertEqual({v['target'] for v in service['volumes']}, {
            '/etc/addp-trino/sources.json', '/etc/trino/catalog', '/etc/trino/config.properties',
            '/etc/trino/access-control.properties', '/etc/trino/readonly.properties',
            '/proof/coordinator.p12', '/proof/client-ca.crt',
        })
        self.assertTrue(all(v['type'] == 'bind' and v['read_only'] and not v.get('bind', {}).get('create_host_path', False)
                            for v in service['volumes']))

    def test_restart_checks_approval_before_invoking_docker(self):
        with tempfile.TemporaryDirectory() as directory:
            case = Path(directory)
            # Use the production scripts with isolated configuration and a Docker command sentinel.
            scripts = case / 'scripts'
            scripts.mkdir()
            for name in ('restart.sh', 'trino.sh', 'ports.sh'):
                (scripts / name).write_bytes((ROOT / 'business/scripts' / name).read_bytes())
            (case / 'docker').write_text('#!/bin/sh\ntouch "$DOCKER_MARKER"\n')
            (case / 'docker').chmod(0o700)
            (case / 'trino').mkdir()
            (case / 'trino/config.py').write_bytes((ROOT / 'business/trino/config.py').read_bytes())
            config = case / 'configuration'
            config.mkdir(mode=0o700)
            (config / 'catalog').mkdir()
            for name in ('config.properties', 'access-control.properties', 'readonly.properties',
                         'coordinator.p12', 'client-ca.crt'):
                (config / name).touch()
            (config / 'sources.json').write_text('[{}]')
            marker = case / 'docker-called'
            env = {**os.environ, 'PATH': f'{case}:{os.environ["PATH"]}', 'TRINO_CONFIG_DIR': str(config),
                   'DOCKER_MARKER': str(marker)}
            for endpoint in ('http://127.0.0.1:18443', 'https://0.0.0.0:18443', 'https://localhost:443',
                             'https://127.0.0.1:65536'):
                with self.subTest(endpoint=endpoint):
                    (config / 'coordinator.json').write_text(json.dumps(
                        {'endpoint': endpoint, 'certificate_sha256': CID}))
                    result = subprocess.run(['bash', str(scripts / 'restart.sh'), '-trino'],
                                            env=env, capture_output=True, text=True)
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn('Trino 配置校验失败', result.stderr)
                    self.assertFalse(marker.exists())


class BusinessRestartPolicyTest(unittest.TestCase):
    def test_optional_profiles_use_their_deployment_restart_policy(self):
        command = ['docker', 'compose', '--env-file', 'business/.env.example',
                   '-f', 'business/docker-compose.yml', '--profile', '*', 'config', '--format', 'json']
        services = json.loads(subprocess.check_output(command, cwd=ROOT))['services']
        for name in ('polaris', 'polaris-db', 'starrocks', 'gaussdb'):
            with self.subTest(service=name):
                self.assertEqual(services[name]['restart'], 'unless-stopped')
                self.assertIn('healthcheck', services[name])
        for name in ('polaris-bootstrap', 'hdfs-samples', 'trino', 'highgo', 'kingbase', 'dameng'):
            with self.subTest(service=name):
                self.assertEqual(services[name]['restart'], 'no')
        for name in ('polaris', 'polaris-db', 'polaris-bootstrap'):
            self.assertEqual(services[name]['profiles'], ['polaris'])
        self.assertEqual(services['polaris-bootstrap']['depends_on']['polaris-db']['condition'],
                         'service_healthy')
        self.assertEqual(services['polaris']['depends_on']['polaris-bootstrap']['condition'],
                         'service_completed_successfully')


class BusinessPolarisStartupTest(unittest.TestCase):
    def setUp(self):
        workspace = tempfile.TemporaryDirectory()
        self.addCleanup(workspace.cleanup)
        self.root = Path(workspace.name)
        scripts = self.root / 'scripts'
        scripts.mkdir()
        for name in ('start.sh', 'polaris.sh'):
            (scripts / name).write_bytes((ROOT / 'business/scripts' / name).read_bytes())
        (scripts / 'ports.sh').write_text("""
addp_business_resolve_ports() { :; }
addp_business_save_actual_ports() { :; }
addp_business_ensure_network() { :; }
addp_business_use_network_override() { :; }
addp_business_network_override() { echo unused; }
""")
        for command, body in {
            'python3': 'exit 0',
            'sleep': 'exit 0',
            'curl': 'echo minio >> calls; exit "$MINIO_RESULT"',
            'docker': """
case "$1" in
    ps) echo Up ;;
    exec) echo t ;;
    compose) echo "$*" >> calls; exit "$POLARIS_RESULT" ;;
    *) exit 1 ;;
esac
""",
        }.items():
            path = self.root / command
            path.write_text('#!/bin/sh\n' + body)
            path.chmod(0o700)

    def start(self, config, *args, minio=0, polaris=0):
        (self.root / '.env').write_text(config)
        calls = self.root / 'calls'
        calls.write_text('')
        env = dict(PATH=f'{self.root}:{os.environ["PATH"]}', MINIO_RESULT=str(minio),
                   POLARIS_RESULT=str(polaris))
        result = subprocess.run(['bash', str(self.root / 'scripts/start.sh'), *args],
                                capture_output=True, text=True, env=env)
        return result, calls.read_text().splitlines()

    credentials = ('POLARIS_DB_PASSWORD=test\nPOLARIS_BOOTSTRAP_SECRET=test\n'
                   'POLARIS_STORAGE_ACCESS_KEY=test\nPOLARIS_STORAGE_SECRET_KEY=test\n')

    def test_polaris_requires_explicit_selection_even_with_credentials(self):
        for config, args in [('', []), (self.credentials, []), (self.credentials, ['-minio']),
                             (self.credentials, ['-postgres', '-minio'])]:
            with self.subTest(config=config, args=args):
                result, calls = self.start(config, *args)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(calls, ['minio'])
        result, calls = self.start(self.credentials, '-polaris')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(len(calls), 1)
        self.assertIn('--profile polaris up -d --wait --wait-timeout 150 polaris', calls[0])
        for args in (['-polaris', '-all'], ['-minio', '-polaris']):
            result, calls = self.start(self.credentials, *args)
            self.assertNotEqual(result.returncode, 0)
            self.assertEqual(calls, [])

    def test_startup_failures_are_visible(self):
        result, calls = self.start('', '-polaris')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('POLARIS_DB_PASSWORD', result.stderr)
        self.assertEqual(calls, [])
        result, calls = self.start(self.credentials, minio=1)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(set(calls), {'minio'})
        result, calls = self.start(self.credentials, '-polaris', polaris=7)
        self.assertEqual(result.returncode, 7)
        self.assertNotIn('Polaris REST Catalog:', result.stdout)


class BusinessPostgresReadinessTest(unittest.TestCase):
    def test_initialization_socket_does_not_release_startup_barrier(self):
        source = (ROOT / 'business/scripts/start.sh').read_text()
        start = source.index('if [ "$ENABLE_PG" = true ]; then\n    PG_READY=false')
        end = source.index('if [ "$ENABLE_ORACLE" = true ]; then\n    ORACLE_READY=false', start)
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            script = r'''set -eu
ENABLE_PG=true
GREEN= RED= NC=
sleep() { :; }
docker() {
  echo "$*" >> "$PROBES"
  case "$*" in
    *"-h 127.0.0.1"*) [ "$(wc -l < "$PROBES")" -ge 3 ] ;;
    *) return 0 ;;
  esac
}
''' + source[start:end]
            result = subprocess.run(['bash', '-c', script], env=dict(os.environ, PROBES=str(root/'probes')), capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(len((root/'probes').read_text().splitlines()), 3)

    def test_healthcheck_rejects_socket_only_temporary_server(self):
        model = json.loads(subprocess.check_output(['docker', 'compose', '--env-file', 'business/.env.example', '-f', 'business/docker-compose.yml', 'config', '--format', 'json'], cwd=ROOT))
        command = model['services']['postgres']['healthcheck']['test']
        self.assertEqual(command[0], 'CMD-SHELL')
        script = 'pg_isready() { case "$*" in *"-h 127.0.0.1"*) return 1;; *) return 0;; esac; }; '+command[1]
        result = subprocess.run(['bash', '-c', script], capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)


class BusinessEngineReadinessTest(unittest.TestCase):
    def test_selected_engine_probe_controls_startup_result(self):
        source = (ROOT / 'business/scripts/start.sh').read_text()
        ready = source[source.index('# 6. 等待服务就绪'):source.index('# 7. 验证 PostGIS')]
        flags = set(re.findall(r'\$ENABLE_([A-Z0-9_]+)', ready))
        for flag, label, attempts in (('CLICKHOUSE', 'ClickHouse', 30), ('MONGODB', 'MongoDB', 30),
                                      ('NEO4J', 'Neo4j', 60)):
            for succeeds_on in (2, attempts + 1):
                with self.subTest(engine=label, succeeds_on=succeeds_on):
                    # Run the production readiness section without containers or real sleeps.
                    script = """
set -e
GREEN= RED= YELLOW= NC= NEO4J_HTTP_PORT_VAL=7474
count=0
sleep() { :; }
probe() { count=$((count + 1)); [ "$count" -eq "$SUCCEEDS_ON" ]; }
docker() { probe; }
curl() { probe; }
""" + ready + '\nprintf "completed %s" "$count"'
                    env = {**os.environ, **{'ENABLE_' + engine: str(engine == flag).lower() for engine in flags},
                           'SUCCEEDS_ON': str(succeeds_on)}
                    result = subprocess.run(['bash', '-c', script], env=env, capture_output=True, text=True)
                    if succeeds_on <= attempts:
                        self.assertEqual(result.returncode, 0, result.stderr)
                        self.assertIn('completed 2', result.stdout)
                    else:
                        self.assertNotEqual(result.returncode, 0)
                        self.assertIn(label, result.stderr)
                        self.assertNotIn('completed', result.stdout)

    def test_oracle_initializes_cdc_before_seeding_once(self):
        source = (ROOT / 'business/scripts/start.sh').read_text()
        ready = source[source.index('# 6. 等待服务就绪'):source.index('# 7. 验证 PostGIS')]
        flags = set(re.findall(r'\$ENABLE_([A-Z0-9_]+)', ready))
        script = """
set -e
GREEN= RED= YELLOW= NC=
docker() { echo healthy; }
bash() { echo "called ${1##*/}"; }
""" + ready
        env = {**os.environ, **{'ENABLE_' + flag: str(flag == 'ORACLE').lower() for flag in flags}}
        result = subprocess.run(['bash', '-c', script], env=env, capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(re.findall(r'^called (.*)$', result.stdout, re.M), ['init-cdc.sh', 'test-data.sh'])


class StartupResultsTest(unittest.TestCase):
    @staticmethod
    def install_publisher(case):
        # The launcher execs Python directly, so stub only the publisher it runs.
        publisher = case / 'scripts/prod/publish-module-declarations.py'
        publisher.parent.mkdir(parents=True)
        publisher.write_text('''import sys
with open("publisher-calls", "a") as calls:
    print(*sys.argv, file=calls)
''')

    def test_every_selected_backend_reaches_the_health_barrier(self):
        source = (ROOT / 'scripts/dev/start.sh').read_text()
        launch = source[source.index('BACKEND_STARTS=()'):source.index('# Phase 3:')]
        modules = sorted(set(name.lower() for name in re.findall(
            r'^  if \[ "\$START_([A-Z_]+)_BACKEND" = true \]; then', launch, re.M)))
        self.assertIn('standard', modules)
        phase = source[source.index('# Phase 3:'):source.index('# 父进程从已通过健康检查')]
        system = source[source.index('# 2. 启动 System Backend'):source.index('# 3. 并行启动所有后端服务')]
        helpers = source[source.index('report_backend_startup_failure()'):source.index('# 编译 Server 二进制')]
        worker_jobs = launch[launch.index('  # 每个模块独立等待自己的 Backend'):launch.index('  end_start_listener_batch', launch.index('  # 每个模块独立等待自己的 Backend'))]
        worker_helper = source[source.index('start_module_workers() ('):source.index('require_started_backends()')]
        ports = {module: str(21000 + index) for index, module in enumerate(['system', *modules])}
        cases = [('all-ready', modules, '', 'ready', False),
                 ('with-workers', ['meta', 'transfer', 'quality', 'security'], '', 'ready', False),
                 ('failed-worker-owner', ['quality', 'security'], 'security', 'failed', False),
                 ('none-selected', [], '', 'ready', False),
                 ('parallel-failure', ['monitor', 'standard'], 'standard', 'failed', False),
                 ('transient-standard', ['standard'], 'standard', 'transient', False),
                 ('transient-standard-delayed', ['standard'], 'standard', 'transient', False),
                 ('manager-live-ready', ['manager'], '', 'ready', True),
                 ('manager-live-failed', ['manager'], 'manager', 'failed', True)]
        cases += [(module + '-failed', [module], module, 'failed', False) for module in ['system', *modules]]
        with tempfile.TemporaryDirectory() as directory:
            for name, selected, failed, mode, live in cases:
                with self.subTest(case=name):
                    case = Path(directory) / name
                    (case / '.dev-pids').mkdir(parents=True)
                    (case / '.dev-pids/system.pid').write_text(str(os.getpid()))
                    (case / 'system').mkdir()
                    (case / 'system/module-declaration.json').touch()
                    if selected == ['system']:
                        self.install_publisher(case)
                    script = '''
set -eu
RED= GREEN= YELLOW= NC=
MAX_WAIT=2
# 模拟时钟只由探针和 sleep 推进，不叠加 Bash 的真实经过时间。
unset SECONDS
SECONDS=0
HEALTH_CHECK_PIDS=()
TRANSFER_WORKERS=()
META_WORKER_UNITS=(meta-worker-1) QUALITY_WORKER_UNITS=(quality-worker-1)
TRANSFER_BOUNDED_WORKER_UNITS=(transfer-bounded-worker-1)
require_started_process() { kill -0 "$2"; }
EXACT_PROCESS=false
check_service_running() { return 1; }
sleep() { SECONDS=$((SECONDS + 1)); }
curl() {
  local url argument
  for argument in "$@"; do url="$argument"; done
  printf '%s\\n' "$url" >> "$CASE_ROOT/requests"
  case "$url" in
    "http://localhost:$FAIL_PORT/health/"*)
      if [ "$CURL_MODE" = transient ]; then
        [ ! -f "$CASE_ROOT/attempt" ] || return 0
        touch "$CASE_ROOT/attempt"
        if [ "$DELAY_FIRST_PROBE" = true ]; then /bin/sleep 1.1; fi
      fi
      return 1 ;;
    *) return 0 ;;
  esac
}
''' + helpers + worker_helper + '''
report_backend_startup_failure() {
  printf '%s|%s\\n' "$1" "$2" >> "$CASE_ROOT/failures"
}
''' + (system if selected == ['system'] else worker_jobs + phase) + '\ntouch "$CASE_ROOT/completed"\n'
                    environment = dict(os.environ, CASE_ROOT=str(case), FAIL_PORT=ports.get(failed, '0'),
                                       CURL_MODE=mode, WAIT_LIVE=str(live).lower(),
                                       DELAY_FIRST_PROBE=str(name == 'transient-standard-delayed').lower())
                    for family in ['META', 'QUALITY', 'SECURITY', 'TRANSFER_BOUNDED', 'TRANSFER_CONTINUOUS']:
                        enabled = name in ('with-workers', 'failed-worker-owner') and family.split('_')[0].lower() in selected
                        environment['START_' + family + '_WORKER'] = str(enabled and family != 'TRANSFER_CONTINUOUS').lower()
                    for module in ['system', *modules]:
                        environment.update({
                            'START_' + module.upper() + '_BACKEND': str(module in selected).lower(),
                            module.upper() + '_BACKEND_PORT': ports[module],
                            module.upper() + '_PID': str(os.getpid()),
                        })
                    result = subprocess.run(['bash', '-ec', script], cwd=case, env=environment,
                                            capture_output=True, text=True, timeout=5)
                    self.assertEqual(result.returncode, int(bool(failed) and mode == 'failed'),
                                     result.stdout + result.stderr)
                    self.assertEqual((case / 'completed').exists(), result.returncode == 0)
                    if selected == ['system']:
                        self.assertEqual((case / 'publisher-calls').read_text().splitlines(), [
                            'scripts/prod/publish-module-declarations.py --prepare system',
                        ])
                    requests = (case / 'requests').read_text().splitlines() if (case / 'requests').exists() else []
                    expected = {'http://localhost:' + ports[module] + '/health/' + ('live' if live else 'ready')
                                for module in selected}
                    self.assertEqual(set(requests), expected)
                    for endpoint in expected:
                        self.assertEqual(requests.count(endpoint), 2 if ':' + ports.get(failed, '0') + '/' in endpoint else 1,
                                         result.stdout + result.stderr)
                    failures = (case / 'failures').read_text().splitlines() if (case / 'failures').exists() else []
                    self.assertEqual(failures, [failed + '|readiness_timeout'] if failed and mode == 'failed' and not live else [])

    def readiness_helpers(self):
        source = (ROOT / 'scripts/dev/start.sh').read_text()
        return source[source.index('report_backend_startup_failure()'):source.index('# 编译 Server 二进制')]

    def test_ready_probe_cannot_hang_past_the_existing_wait_budget(self):
        received, release = threading.Event(), threading.Event()
        class HeldResponse(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                received.set()
                release.wait(8)
                try:
                    self.send_response(200); self.end_headers()
                except OSError:
                    pass
            def log_message(self, *args):
                pass
        server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), HeldResponse)
        server.daemon_threads = True
        thread = threading.Thread(target=server.serve_forever, daemon=True); thread.start()
        script = ('set -eu\nRED= NC= MAX_WAIT=2\n' + self.readiness_helpers() +
                  '\nreport_backend_startup_failure(){ printf "%s|%s\\n" "$1" "$2"; }\n'
                  'wait_backend_ready standard "$$" ' + str(server.server_port) + ' "Standard Backend"\n')
        environment = dict(os.environ, NO_PROXY='localhost,127.0.0.1', no_proxy='localhost,127.0.0.1')
        process = subprocess.Popen(['bash', '-ec', script], env=environment, stdout=subprocess.PIPE,
                                   stderr=subprocess.PIPE, text=True, start_new_session=True)
        started = time.monotonic()
        try:
            try:
                out, err = process.communicate(timeout=5)
            except subprocess.TimeoutExpired:
                os.killpg(process.pid, signal.SIGKILL)
                process.communicate(timeout=3)
                self.fail('a held HTTP response bypassed MAX_WAIT=2')
            self.assertTrue(received.is_set(), 'real curl must reach the owned HTTP fixture')
            self.assertEqual(process.returncode, 1, out+err)
            self.assertIn('standard|readiness_timeout', out)
            self.assertIn('Standard Backend 等待就绪超时', out)
            self.assertLess(time.monotonic()-started, 5)
        finally:
            release.set(); server.shutdown(); server.server_close(); thread.join(timeout=2)
            if process.poll() is None:
                os.killpg(process.pid, signal.SIGKILL); process.communicate(timeout=3)

    def test_probe_request_and_sleep_share_one_deadline_and_preserve_the_optional_cap(self):
        for cap, expected in [('', ['5', '2']), (' 1', ['1', '1'])]:
            with tempfile.TemporaryDirectory() as directory, self.subTest(cap=cap):
                trace = Path(directory) / 'requests'
                script = r'''
set -eu
RED= NC= MAX_WAIT=5
unset SECONDS
SECONDS=0
sleep() { SECONDS=$((SECONDS + 1)); }
curl() {
  local limit=missing previous= arg
  for arg in "$@"; do
    [ "$previous" != --max-time ] || limit="$arg"
    previous="$arg"
  done
  printf '%s\n' "$limit" >> "$TRACE"
  SECONDS=$((SECONDS + 2))
  return 1
}
''' + self.readiness_helpers() + '\nreport_backend_startup_failure(){ :; }\nwait_backend_ready standard "$$" 1 "Standard Backend"'+cap+'\n'
                result = subprocess.run(['bash', '-ec', script], env=dict(os.environ, TRACE=str(trace)), capture_output=True, text=True, timeout=5)
                self.assertEqual(result.returncode, 1, result.stdout+result.stderr)
                self.assertEqual(trace.read_text().splitlines(), expected)

    def test_response_after_deadline_is_not_counted_as_ready(self):
        script = ('set -eu\nRED= NC= MAX_WAIT=2\nunset SECONDS\nSECONDS=0\ncurl(){ SECONDS=$((SECONDS + 3)); return 0; }\n' +
                  self.readiness_helpers() + '\nreport_backend_startup_failure(){ printf "%s\\n" "$2"; }\n'
                  'wait_backend_ready standard "$$" 1 "Standard Backend"\n')
        result = subprocess.run(['bash', '-ec', script], capture_output=True, text=True, timeout=5)
        self.assertEqual(result.returncode, 1, result.stdout+result.stderr)
        self.assertIn('readiness_timeout', result.stdout)

    def test_reused_system_initializes_the_same_budget_before_checking_readiness(self):
        source = (ROOT / 'scripts/dev/start.sh').read_text()
        system_at = source.index('# 2. 启动 System Backend')
        prefix = source[:system_at]
        match = list(re.finditer(r'^MAX_WAIT=60$', prefix, re.M))
        self.assertTrue(match, 'the shared Backend budget must be initialized before either System launch branch')
        block = source[system_at:source.index('# 3. 并行启动所有后端服务')]
        self.assertNotIn('MAX_WAIT=', block, 'reusing System must not depend on the new-process branch')
        with tempfile.TemporaryDirectory() as directory:
            case = Path(directory); (case / '.dev-pids').mkdir()
            (case / '.dev-pids/system.pid').write_text(str(os.getpid()))
            (case / 'system').mkdir()
            (case / 'system/module-declaration.json').write_text('{"module_name":"system"}')
            self.install_publisher(case)
            script = ('set -eu\nRED= GREEN= YELLOW= NC=\nSTART_SYSTEM_BACKEND=true\nEXACT_PROCESS=false\n'
                      'check_service_running(){ return 1; }\ncurl(){ printf "%s\\n" "$*" >> requests; return 0; }\n' +
                      self.readiness_helpers() + '\n' + match[-1].group() + '\n' + block)
            environment = dict(os.environ); environment.pop('MAX_WAIT', None)
            result = subprocess.run(['bash', '-ec', script], cwd=case, env=environment, capture_output=True, text=True, timeout=5)
            self.assertEqual(result.returncode, 0, result.stdout+result.stderr)
            self.assertIn('--connect-timeout 60 --max-time 60', (case / 'requests').read_text())
            self.assertEqual((case / 'publisher-calls').read_text().splitlines(), [
                'scripts/prod/publish-module-declarations.py --prepare system',
                'scripts/prod/publish-module-declarations.py --provision system',
                'scripts/prod/publish-module-declarations.py system',
            ])
            self.assertIn('System Backend 就绪', result.stdout)

    def test_readiness_failure_message_matches_the_recorded_process_state(self):
        start = (ROOT / 'scripts/dev/start.sh').read_text()
        checks = start[start.index('report_backend_startup_failure()'):start.index('# 编译 Server 二进制')]
        with tempfile.TemporaryDirectory() as directory:
            process = subprocess.Popen([sys.executable, '-c', 'import time; time.sleep(30)'])
            try:
                for reason, message in [('readiness_timeout', '等待就绪超时'),
                                        ('process_exited', '启动进程退出')]:
                    with self.subTest(reason=reason):
                        if reason == 'process_exited':
                            process.terminate()
                            process.wait(timeout=5)
                        attempt = inventory.publish_startup_result(directory, modules=['catalog'])
                        result = subprocess.run(['bash', '-ec', checks + """
report_backend_readiness_failure catalog "$TARGET_PID" "Catalog Backend"
"""], env=dict(os.environ, ROOT_DIR=str(ROOT), BACKEND_STARTUP_ATTEMPT=attempt,
                               TARGET_PID=str(process.pid), ADDP_DEPLOYMENT_DISCOVERY_DIR=directory),
                            capture_output=True, text=True, timeout=5)
                        self.assertEqual(result.returncode, 0, result.stderr)
                        self.assertIn('Catalog Backend ' + message, result.stdout)
                        document = json.loads((Path(directory) / inventory.STARTUP_RESULTS).read_text())
                        self.assertEqual(document['modules']['catalog']['reason'], reason)
            finally:
                if process.poll() is None:
                    process.terminate()
                    process.wait(timeout=5)

    def test_standard_deployment_entry_only_selects_native_backends(self):
        with tempfile.TemporaryDirectory() as directory:
            script = [sys.executable, str(ROOT / 'scripts/utils/deployment-inventory.py')]
            result = subprocess.run(script + ['service-expectations', '--state', 'running', '--observe-startup',
                                              '--units', 'meta-backend', 'agent-backend', 'meta-worker-1',
                                              '--directory', directory], check=True, text=True, capture_output=True)
            attempt = result.stdout.strip()
            self.assertRegex(attempt, r'^[0-9a-f]{32}$')
            start = (ROOT / 'scripts/dev/start.sh').read_text()
            checks = start[start.index('report_backend_startup_failure()'):start.index('# 编译 Worker 二进制')]
            result = subprocess.run(['bash', '-ec', checks + """
addp_go_build_is_current() { return 1; }
addp_atomic_go_build() { return 1; }
build_service meta meta/backend
"""], env=dict(os.environ, ROOT_DIR=str(ROOT), BACKEND_STARTUP_ATTEMPT=attempt,
               ADDP_DEPLOYMENT_DISCOVERY_DIR=directory), capture_output=True, text=True)
            self.assertEqual(result.returncode, 1)
            self.assertIn('编译失败: meta', result.stdout)
            document = json.loads((Path(directory) / inventory.STARTUP_RESULTS).read_text())
            self.assertEqual(set(document['modules']), {'meta'})
            self.assertEqual(document['modules']['meta']['reason'], 'build_failed')

    def test_local_retry_fences_previous_failure_and_preserves_other_modules(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / inventory.STARTUP_RESULTS
            first = inventory.publish_startup_result(directory, modules=['meta', 'transfer'])
            for module in ('meta', 'transfer'):
                inventory.publish_startup_result(directory, attempt=first, module=module, reason='readiness_timeout')
            inventory.publish_startup_result(directory, attempt=first, module='transfer', reason='process_exited')
            second = inventory.publish_startup_result(directory, modules=['meta'])
            self.assertNotEqual(first, second)
            inventory.publish_startup_result(directory, attempt=first, module='meta', reason='build_failed')
            inventory.publish_startup_result(directory, attempt=second, module='quality', reason='build_failed')
            rows = json.loads(path.read_text())['modules']
            self.assertEqual(set(rows['meta']), {'attempt', 'started_at'})
            self.assertEqual(rows['transfer']['reason'], 'process_exited')
            self.assertNotIn('quality', rows)
            self.assertEqual(path.stat().st_mode & 0o777, 0o600)
            inventory.publish_startup_result(directory, clear=True)
            inventory.publish_startup_result(directory, attempt=first, module='transfer', reason='process_exited')
            self.assertEqual(json.loads(path.read_text())['modules'], {})


class Source:
    def __init__(self):
        self.info = {'id': 'daemon-identity', 'os_type': 'linux', 'operating_system': 'Docker Desktop'}
        self.endpoint = 'unix:///Users/example/.docker/run/docker.sock'
        self.container = {'id': CID, 'running': True, 'status': 'running',
                          'started_at': '2026-10-18T12:30:00.123456789Z', 'restart_count': 0,
                          'project': 'business', 'service': 'postgres',
                          'working_dir': str(ROOT / 'business'), 'oneoff': 'False',
                          'ports': {'5432/tcp': [{'HostIp': '127.0.0.1', 'HostPort': '15433'}]}}
        self.ids, self.commands, self.after = CID, [], None

    def __call__(self, *args):
        self.commands.append(args)
        if args == ('context', 'show'):
            return 'desktop-linux'
        if args[:2] == ('context', 'inspect'):
            return json.dumps(self.endpoint)
        assert args[:2] == ('--context', 'desktop-linux'), args
        if args[2] == 'info':
            return json.dumps(self.info)
        if args[2] == 'ps':
            if 'label=com.docker.compose.project='+inventory.metrics_project.PROJECT in args:
                return ''
            return self.ids
        if args[2] == 'inspect':
            value = copy.deepcopy(self.container)
            if self.after:
                self.after(self)
            return json.dumps(value)
        raise AssertionError('Unexpected/mutating Docker command: ' + args[2])


class MetricsSource(Source):
    def __init__(self):
        super().__init__()
        self.metrics = {}
        for name, cid in [('business-postgres-metrics', 'b'*64), ('business-postgres-metrics-web', 'c'*64)]:
            self.metrics[cid] = dict(self.container, id=cid, service=name,
                project=inventory.metrics_project.PROJECT, owner=str(ROOT), scope='business',
                database_id=CID, database_started_at=self.container['started_at'],
                network_mode='container:'+'b'*64 if name.endswith('-web') else 'fixture-database',
                ports={} if name.endswith('-web') else {'9399/tcp': None, '9443/tcp': [{'HostIp': '127.0.0.1', 'HostPort': '19443'}]})

    def __call__(self, *args):
        if len(args) > 2 and args[2] == 'ps' and any('label=com.docker.compose.service='+name in args for name in ('business-postgres-metrics','business-postgres-metrics-web')):
            self.commands.append(args)
            return '\n'.join(self.metrics)
        if len(args) > 2 and args[2] == 'inspect' and args[-1] in self.metrics:
            self.commands.append(args)
            return json.dumps(self.metrics[args[-1]])
        return super().__call__(*args)


class RedisMetricsSource(Source):
    def __init__(self,scope='business'):
        super().__init__()
        self.container.update(service='redis',project=inventory.SCOPES[scope][0],working_dir=str(inventory.SCOPES[scope][1]),networks={'private':{'NetworkID':'e'*64}})
        self.container['ports']={'6379/tcp':[{'HostIp':'127.0.0.1','HostPort':'16379'}]}
        self.project=inventory.metrics_project.PROJECT
        self.metrics=dict(self.container,id='b'*64,project=self.project,service=scope+'-redis-metrics',owner=str(ROOT),scope=scope,database_id=CID,database_started_at=self.container['started_at'],ports={'9443/tcp':[{'HostIp':'127.0.0.1','HostPort':'19443'}]})
        self.source_ids='b'*64
        self.selected_service=self.metrics['service']
    def __call__(self,*args):
        if len(args)>2 and args[2]=='ps' and self.project in ' '.join(args) and 'label=com.docker.compose.service='+self.selected_service in args:
            self.commands.append(args);return self.source_ids
        if len(args)>2 and args[2]=='inspect' and args[-1]=='b'*64:
            self.commands.append(args);return json.dumps(self.metrics)
        return super().__call__(*args)


class MinIOMetricsSource(RedisMetricsSource):
    def __init__(self, scope='business'):
        super().__init__(scope)
        self.container.update(service='minio', ports={'9000/tcp':[{'HostIp':'127.0.0.1','HostPort':'19000'}], '9001/tcp':[{'HostIp':'127.0.0.1','HostPort':'19001'}]})
        self.project = inventory.minio_metrics_project(scope)
        self.metrics.update(project=self.project, service=scope+'-minio-metrics')
        self.selected_service=self.metrics['service']
        self.metrics['networks'] = copy.deepcopy(self.metrics['networks'])
        self.container['networks']['unrelated'] = {'NetworkID':'f'*64}
        self.network = {'id':'e'*64,'name':'private','driver':'bridge','project':inventory.SCOPES[scope][0],'network':{'infra':'addp-network','business':'business-network'}[scope]}
    def __call__(self,*args):
        if len(args)>3 and args[2:4]==('network','inspect'):
            self.commands.append(args);return json.dumps(self.network)
        return super().__call__(*args)


class DockerReaderTests(unittest.TestCase):

    def test_refresh_failure_never_echoes_raw_source_or_partial_output(self):
        with patch.object(inventory.sys, 'argv', ['deployment-inventory.py', 'refresh', '--scope', 'infra']), \
                patch.object(inventory, 'publish', side_effect=ValueError('credential-sentinel')), \
                patch.object(inventory.sys, 'stdout', new_callable=io.StringIO) as out, \
                patch.object(inventory.sys, 'stderr', new_callable=io.StringIO) as err:
            self.assertEqual(inventory.main(), 1)
        self.assertEqual(out.getvalue(), '')
        self.assertNotIn('credential-sentinel', err.getvalue())

    def test_docker_failures_timeout_and_size_are_bounded_and_redacted(self):
        for failure in (subprocess.CalledProcessError(1, 'docker', output=b'password-secret'),
                        subprocess.TimeoutExpired('docker', 10), FileNotFoundError()):
            with patch.object(inventory.subprocess, 'Popen', side_effect=failure):
                with self.assertRaises(inventory.InventoryError) as error:
                    inventory.DockerReader()('info')
                expected = 'docker_timeout' if isinstance(failure, subprocess.TimeoutExpired) else 'docker_query_failed'
                self.assertEqual(error.exception.cause, expected)
                self.assertNotIn('password-secret', str(error.exception))
        with patch.object(inventory.subprocess, 'Popen') as popen:
            process=popen.return_value.__enter__.return_value
            process.returncode=0
            process.communicate.return_value=(b'x'*(64*1024+1),None)
            with self.assertRaises(ValueError):
                inventory.DockerReader()('info')

    def test_docker_communication_keeps_original_deadline_and_reaps_on_timeout(self):
        with patch.object(inventory.subprocess, 'Popen') as popen, \
                patch.object(inventory.time,'monotonic',side_effect=range(0,40,4)):
            process=popen.return_value.__enter__.return_value
            process.communicate.side_effect=subprocess.TimeoutExpired('docker',.05)
            process.poll.return_value=None
            with self.assertRaises(ValueError):
                inventory.DockerReader()('info')
        popen.assert_called_once()
        process.kill.assert_called_once()
        process.wait.assert_called_once()
        self.assertLessEqual(process.communicate.call_count,3)
        self.assertTrue(all(call.kwargs['timeout']<=.05 for call in process.communicate.call_args_list))



class DiscoveryTests(unittest.TestCase):
    def test_cdc_sources_bind_current_infra_container_and_private_network(self):
        def fixture(kind):
            source = MinIOMetricsSource('infra')
            source.container['service'] = kind
            source.metrics['service'] = 'infra-'+kind+'-metrics'
            source.selected_service = source.metrics['service']
            return source
        for kind in ('redpanda', 'kafka-connect'):
            source = fixture(kind)
            result = self.discover(source, 'infra')
            self.assertEqual(result['cdc_metrics'][kind]['state'], 'available')
            self.assertEqual(result['cdc_metrics'][kind]['container_id'], CID)
            for field, value in [('database_id','f'*64), ('database_started_at','2020-01-01T00:00:00Z'), ('owner','foreign')]:
                source = fixture(kind); source.metrics[field] = value
                self.assertEqual(self.discover(source, 'infra')['cdc_metrics'][kind], {'state':'unavailable'})
            source = fixture(kind); source.network['project'] = 'foreign'
            self.assertEqual(self.discover(source, 'infra')['cdc_metrics'][kind], {'state':'unavailable'})
            source = fixture(kind); source.source_ids = ''
            self.assertEqual(self.discover(source, 'infra')['cdc_metrics'][kind], {'state':'not_deployed'})
        self.assertEqual(self.discover(MinIOMetricsSource(), 'business')['cdc_metrics'], {})

    def source(self, scope='business'):
        source = Source()
        source.container['project'], root = inventory.SCOPES[scope]
        source.container['working_dir'] = str(root)
        return source

    def discover(self, source=None, scope='business'):
        return inventory.discover(scope, env={}, reader=source or self.source(scope), system='Darwin')

    def test_metrics_are_bound_to_exact_database_without_secret_reads(self):
        source = MetricsSource()
        value = self.discover(source)
        metrics = value['postgresql_metrics']
        self.assertEqual(metrics, {'state': 'available', 'endpoint': 'https://127.0.0.1:19443/metrics',
                                  'container_id': CID, 'started_at': source.container['started_at']})
        self.assertNotIn('.Config.Env', inventory.METRICS_CONTAINER)
        self.assertNotIn('.Mounts', inventory.METRICS_CONTAINER)
        self.assertEqual(self.discover()['postgresql_metrics'], {'state': 'not_deployed'})

    def test_invalid_optional_metrics_preserve_core_discovery(self):
        for key, value in [('owner', '/foreign'), ('scope', 'infra'), ('database_id', 'd'*64),
                           ('database_started_at', '2026-10-18T00:00:00Z'), ('running', False),
                           ('network_mode', 'container:'+'d'*64)]:
            source = MetricsSource()
            source.metrics['c'*64][key] = value
            result = self.discover(source)
            self.assertEqual(result['state'], 'available')
            self.assertEqual(len(result['services']), 1)
            self.assertEqual(result['postgresql_metrics'], {'state': 'unavailable'}, key)
        for address in ['0.0.0.0', '8.8.8.8', 'fe80::1', '::ffff:127.0.0.1']:
            source = MetricsSource()
            source.metrics['b'*64]['ports']['9443/tcp'][0]['HostIp'] = address
            self.assertEqual(self.discover(source)['postgresql_metrics'], {'state': 'unavailable'})
        source = MetricsSource()
        del source.metrics['c'*64]
        self.assertEqual(self.discover(source)['postgresql_metrics'], {'state': 'unavailable'})

    def test_minio_exact_source_and_owned_network_with_multinetwork_database(self):
        for scope in ('infra', 'business'):
            source = MinIOMetricsSource(scope)
            result = self.discover(source, scope=scope)
            self.assertEqual(result['minio_metrics'], {'state':'available','endpoint':'https://127.0.0.1:19443/metrics','container_id':CID,'started_at':source.container['started_at']})
            self.assertEqual(result['redis_metrics'], {'state':'not_deployed'})
            self.assertFalse(any('Config.Env' in ' '.join(command) or command[2] not in ('info','ps','inspect','network') for command in source.commands if command[:2]==('--context','desktop-linux')))
        for field, value in [('owner','foreign'),('scope','infra'),('database_id','d'*64),('database_started_at','2026-01-01T00:00:00Z'),('running',False),('service','redis-metrics'),('networks',{'foreign':{'NetworkID':'f'*64}}),('ports',{'9443/tcp':[{'HostIp':'0.0.0.0','HostPort':'19443'}]})]:
            source=MinIOMetricsSource();source.metrics[field]=value
            result=self.discover(source)
            self.assertEqual(result['state'],'available')
            self.assertEqual(result['minio_metrics'],{'state':'unavailable'},field)
        for field, value in [('id','f'*64),('driver','host'),('project','foreign'),('network','foreign'),('name','foreign')]:
            source=MinIOMetricsSource();source.network[field]=value
            self.assertEqual(self.discover(source)['minio_metrics'],{'state':'unavailable'},field)
        source=MinIOMetricsSource();source.source_ids+='\n'+'c'*64
        self.assertEqual(self.discover(source)['minio_metrics'],{'state':'unavailable'})
        source.source_ids=''
        self.assertEqual(self.discover(source)['minio_metrics'],{'state':'not_deployed'})

    def test_redis_source_requires_exact_scope_database_network_and_publication(self):
        for scope in inventory.SCOPES:
            source=RedisMetricsSource(scope)
            value=self.discover(source,scope)
            self.assertEqual(value['redis_metrics'],{'state':'available','endpoint':'https://127.0.0.1:19443/metrics','container_id':CID,'started_at':source.container['started_at']})
            self.assertEqual(value['postgresql_metrics'],{'state':'not_deployed'})
        for key,value in [('owner','foreign'),('scope','infra'),('database_id','d'*64),('database_started_at','2026-01-01T00:00:00Z'),('running',False),('service','postgres-metrics'),('networks',{'foreign':{'NetworkID':'f'*64}}),('ports',{'9443/tcp':[{'HostIp':'0.0.0.0','HostPort':'19443'}]})]:
            source=RedisMetricsSource();source.metrics[key]=value
            result=self.discover(source)
            self.assertEqual(result['state'],'available');self.assertEqual(result['redis_metrics'],{'state':'unavailable'},key)
        source=RedisMetricsSource();source.source_ids+='\n'+'c'*64
        self.assertEqual(self.discover(source)['redis_metrics'],{'state':'unavailable'})
        source=RedisMetricsSource();source.source_ids=''
        self.assertEqual(self.discover(source)['redis_metrics'],{'state':'not_deployed'})
        self.assertNotIn('.Config.Env',inventory.REDIS_METRICS_CONTAINER)
        self.assertNotIn('.Mounts',inventory.REDIS_METRICS_CONTAINER)

    def test_both_scopes_use_actual_runtime_and_project(self):
        for scope in inventory.SCOPES:
            with self.subTest(scope=scope):
                source = self.source(scope)
                value = self.discover(source, scope)
                self.assertEqual(value['schema'], 'addp.deployment-discovery/v2')
                self.assertEqual(value['scope'], scope)
                self.assertEqual(value['state'], 'available')
                self.assertEqual(value['source']['project'], inventory.SCOPES[scope][0])
                self.assertEqual(value['source']['runtime'], 'desktop_linux_vm')
                self.assertEqual(value['services'][0]['engine_type'], 'postgresql')
                self.assertEqual(value['services'][0]['containers'][0]['published_ports'][0]['port'], 15433)
                encoded = json.dumps(value)
                for forbidden in ('password', 'working_dir', '"tenant_id"', '"node_id"', '"engine_id"', str(ROOT)):
                    self.assertNotIn(forbidden, encoded)
                self.assertEqual({args[2] for args in source.commands if args[0] == '--context'}, {'info', 'ps', 'inspect'})
                self.assertNotIn('.Config.Env', inventory.CONTAINER)

    def test_native_linux_ipv6_and_unsupported_runtime(self):
        source = self.source('infra')
        source.info['operating_system'] = 'Ubuntu 24.04 LTS'
        source.container['ports'] = {'5432/tcp': [{'HostIp': '::1', 'HostPort': '25432'}]}
        value = inventory.discover('infra', env={}, reader=source, system='Linux')
        self.assertEqual(value['source']['runtime'], 'linux_docker')
        self.assertEqual(value['services'][0]['containers'][0]['published_ports'][0]['address'], '::1')
        for system in ('Windows', 'Linux'):
            with self.subTest(system=system), self.assertRaises(ValueError):
                inventory.discover('infra', env={}, reader=self.source('infra'), system=system)

    def test_successful_empty_discovery_is_not_failure(self):
        source = self.source()
        source.ids = ''
        value = self.discover(source)
        self.assertEqual(value['state'], 'available')
        self.assertEqual(value['services'], [])

    def test_stopped_or_created_services_remain_source_facts(self):
        for state in ('exited', 'created', 'dead'):
            source = self.source()
            source.container.update(status=state, running=False, started_at='0001-01-01T00:00:00Z', ports={})
            container = self.discover(source)['services'][0]['containers'][0]
            self.assertEqual(container['status'], state)
            self.assertEqual(container['started_at'], '')
            self.assertEqual(container['published_ports'], [])

    def test_unknown_service_is_unclassified_not_guessed_from_container(self):
        source = self.source()
        source.container['service'] = 'unadapted-component'
        value = self.discover(source)['services'][0]
        self.assertEqual(value['engine_type'], 'unclassified')
        self.assertEqual(value['service'], 'unadapted-component')

    def test_business_engine_members_keep_their_compose_identity(self):
        for service, engine in (
            ('ftp', 'ftp'), ('rustfs', 'rustfs'), ('starrocks', 'starrocks'),
            ('spark-master', 'spark'), ('spark-worker-1', 'spark'), ('spark-worker-2', 'spark'),
            ('hdfs-namenode', 'hdfs'), ('hdfs-datanode', 'hdfs'), ('hdfs-samples', 'unclassified'),
            ('tidb-pd', 'tidb'), ('tidb-tikv', 'tidb'),
        ):
            with self.subTest(service=service):
                source = self.source()
                source.container['service'] = service
                value = self.discover(source)['services'][0]
                self.assertEqual((value['service'], value['engine_type']), (service, engine))

    def test_wrong_scope_foreign_workdir_and_oneoff_reject_entire_snapshot(self):
        for key, value in (('project', 'addp-infra'), ('working_dir', '/different/workspace'), ('oneoff', 'True')):
            source = self.source()
            source.container[key] = value
            with self.subTest(key=key), self.assertRaises(ValueError):
                self.discover(source)

    def test_source_changes_reject_without_partial_snapshot(self):
        source = self.source()
        source.after = lambda s: s.container.update(restart_count=1)
        with self.assertRaises(ValueError):
            self.discover(source)

    def test_invalid_scope_and_remote_docker_never_discover(self):
        source = self.source()
        with self.assertRaises(ValueError):
            self.discover(source, 'outside')
        self.assertEqual(source.commands, [])
        source.endpoint = 'ssh://different-host'
        with self.assertRaises(ValueError):
            self.discover(source)
        self.assertEqual(len(source.commands), 2)

    def test_environment_overrides_fail_before_docker(self):
        for key in ('DOCKER_HOST', 'DOCKER_TLS_VERIFY', 'DOCKER_CERT_PATH'):
            source = self.source()
            with self.subTest(key=key), self.assertRaises(ValueError):
                inventory.discover('infra', env={key: 'credential-sentinel'}, reader=source)
            self.assertEqual(source.commands, [])

    def test_runtime_and_id_bounds(self):
        for ids in ('not-an-id', CID+'\n'+CID, '\n'.join(f'{i:064x}' for i in range(129))):
            source = self.source()
            source.ids = ids
            with self.subTest(ids=ids[:10]), self.assertRaises(ValueError):
                self.discover(source)
        source = self.source()
        source.container['started_at'] = 'credential-sentinel'
        with self.assertRaises(ValueError):
            self.discover(source)

    def test_all_published_ports_are_projected_without_protocol_guessing(self):
        source = self.source()
        source.container['ports'].update({'9000/tcp': None, '9001/udp': [{'HostIp': '::1', 'HostPort': '19001'}]})
        value = self.discover(source)['services'][0]['containers'][0]['published_ports']
        self.assertEqual(len(value), 2)
        self.assertEqual(value[1], {'address': '::1', 'port': 19001, 'container_port': 9001, 'protocol': 'udp'})

    def test_multiple_services_and_replicas_are_sorted_without_collapsing_instances(self):
        class MultipleSource(Source):
            def __call__(self, *args):
                if len(args) > 2 and args[2] == 'inspect':
                    self.commands.append(args)
                    return '\n'.join(json.dumps(dict(self.container, id=cid,
                        service='redis' if cid == 'c'*64 else 'postgres')) for cid in args[7:])
                return super().__call__(*args)
        source = MultipleSource()
        source.ids = '\n'.join(letter*64 for letter in ('c', 'b', 'a'))
        values = self.discover(source)['services']
        self.assertEqual([s['service'] for s in values], ['postgres', 'redis'])
        self.assertEqual([c['container_id'] for c in values[0]['containers']], ['a'*64, 'b'*64])
        self.assertEqual(len(values[1]['containers']), 1)

        self.assertEqual([args[7:] for args in source.commands if args[2:3] == ('inspect',)],
                         [tuple(ch*64 for ch in 'abc')]*2)

    def test_batched_inspect_binds_every_reply_on_both_passes(self):
        class Batch(Source):
            def __init__(self, corrupt):
                super().__init__()
                self.ids = '\n'.join(f'{i:064x}' for i in range(1, 11))
                self.corrupt = corrupt
                self.sizes = []

            def __call__(self, *args):
                if args[2:3] != ('inspect',):
                    return super().__call__(*args)
                ids = args[7:]
                self.sizes.append(len(ids))
                if len(self.sizes) == 4:
                    ids = self.corrupt(ids)
                return '\n'.join(json.dumps(dict(self.container, id=cid)) for cid in ids)

        source = Batch(lambda ids: ids)
        self.assertEqual(len(self.discover(source)['services'][0]['containers']), 10)
        self.assertEqual(source.sizes, [8, 2, 8, 2])
        for corrupt in (lambda ids: ids[:-1], lambda ids: ids + ids[:1],
                        lambda ids: ids[::-1], lambda ids: ids[:1]*2):
            with self.assertRaises(ValueError):
                self.discover(Batch(corrupt))

    def test_publication_is_private_and_scope_isolation_is_preserved(self):
        with tempfile.TemporaryDirectory() as tmp:
            directory = Path(tmp)/'discovery'
            for scope in inventory.SCOPES:
                inventory.publish(scope, directory, env={}, reader=self.source(scope), system='Darwin')
            first = (directory/'infra.json').read_bytes()
            value = self.source()
            value.container['restart_count'] = 8
            inventory.publish('business', directory, env={}, reader=value, system='Darwin')
            self.assertEqual((directory/'infra.json').read_bytes(), first)
            self.assertEqual(json.loads((directory/'business.json').read_text())['services'][0]['containers'][0]['restart_count'], 8)
            self.assertEqual(directory.stat().st_mode & 0o777, 0o700)
            self.assertEqual((directory/'business.json').stat().st_mode & 0o777, 0o600)
            self.assertEqual(list(directory.glob('.*')), [])

    def test_foreign_postgres_fixture_is_diagnosed_without_disclosing_it(self):
        with tempfile.TemporaryDirectory() as tmp:
            directory = Path(tmp) / 'discovery'

            def publish(source):
                return inventory.publish('infra', directory, env={}, reader=source, system='Darwin')

            source = self.source('infra')
            # Reproduce a complete deployment and one extra test container in
            # the last inspect batch. Only the project filter separates them.
            containers = {f'{i:064x}': dict(source.container, id=f'{i:064x}', service=f'service-{i}')
                          for i in range(18)}
            containers[CID] = dict(source.container, working_dir='/tmp/credential-sentinel', oneoff='')

            def reader(*args):
                if args[2:3] == ('ps',) and 'label=com.docker.compose.project=addp-infra' in args:
                    return '\n'.join(cid for cid, row in containers.items() if row['project'] == 'addp-infra')
                if args[2:3] == ('inspect',):
                    return '\n'.join(json.dumps(containers[cid]) for cid in args[7:])
                return source(*args)

            with self.assertRaisesRegex(inventory.InventoryError, 'workspace_mismatch'):
                publish(reader)
            rejected = json.loads((directory/'infra.json').read_text())
            self.assertEqual((rejected['reason'], rejected['services']), ('source_unavailable', []))
            evidence = directory/'infra-last-failure.json'
            self.assertEqual(json.loads(evidence.read_text()),
                             {'observed_at': rejected['observed_at'], 'cause': 'workspace_mismatch'})
            self.assertEqual(evidence.stat().st_mode & 0o777, 0o600)
            containers[CID]['project'] = 'addp-dev-platform-postgres-123'
            recovered = publish(reader)
            self.assertEqual((recovered['state'], len(recovered['services'])), ('available', 18))
            self.assertEqual(json.loads(evidence.read_text())['cause'], 'workspace_mismatch')
            unstable = self.source('infra')
            unstable.after = lambda s: s.container.update(restart_count=1)
            with self.assertRaisesRegex(inventory.InventoryError, 'source_changed'):
                publish(unstable)
            self.assertEqual(json.loads(evidence.read_text())['cause'], 'source_changed')

    def test_failed_refresh_replaces_old_success_with_redacted_failure(self):
        with tempfile.TemporaryDirectory() as tmp:
            directory = Path(tmp)/'discovery'
            inventory.publish('business', directory, env={}, reader=self.source(), system='Darwin')
            source = self.source()
            source.container['ports']['bad-credential-sentinel'] = []
            with self.assertRaises(ValueError):
                inventory.publish('business', directory, env={}, reader=source, system='Darwin')
            value = json.loads((directory/'business.json').read_text())
            self.assertEqual(value['state'], 'unavailable')
            self.assertEqual(value['services'], [])
            self.assertNotIn('source', value)
            self.assertNotIn('credential-sentinel', json.dumps(value))

    def test_atomic_replacement_failure_preserves_previous_file_and_removes_temporary(self):
        with tempfile.TemporaryDirectory() as tmp:
            directory = Path(tmp)/'discovery'
            inventory.publish('business', directory, env={}, reader=self.source(), system='Darwin')
            previous = (directory/'business.json').read_bytes()
            with patch.object(inventory.os, 'replace', side_effect=OSError('simulated IO failure')):
                with self.assertRaises(OSError):
                    inventory.publish('business', directory, env={}, reader=self.source(), system='Darwin')
            self.assertEqual((directory/'business.json').read_bytes(), previous)
            self.assertEqual(list(directory.glob('.*')), [])

    def test_symlinks_shared_permissions_and_nonregular_lock_are_rejected(self):
        with tempfile.TemporaryDirectory() as tmp:
            directory = Path(tmp)/'discovery'
            directory.mkdir(mode=0o700)
            alias = Path(tmp)/'alias'
            alias.symlink_to(directory)
            with self.assertRaises(ValueError):
                inventory.publish('business', alias, env={}, reader=self.source(), system='Darwin')
            directory.chmod(0o755)
            with self.assertRaises(ValueError):
                inventory.publish('business', directory, env={}, reader=self.source(), system='Darwin')
            directory.chmod(0o700)
            victim = Path(tmp)/'victim'
            victim.write_text('unchanged')
            (directory/'business.json').symlink_to(victim)
            with self.assertRaises(ValueError):
                inventory.publish('business', directory, env={}, reader=self.source(), system='Darwin')
            self.assertEqual(victim.read_text(), 'unchanged')
            (directory/'business.json').unlink()
            (directory/'business.lock').unlink()
            os.mkfifo(directory/'business.lock', 0o600)
            with self.assertRaises(ValueError):
                inventory.publish('business', directory, env={}, reader=self.source(), system='Darwin')

    def test_cli_refresh_has_no_source_output(self):
        with patch.object(inventory.sys, 'argv', ['deployment-inventory.py', 'refresh', '--scope', 'infra']), \
                patch.object(inventory, 'publish', return_value={'private': 'not-for-stdout'}) as publish, \
                patch.object(inventory.sys, 'stdout', new_callable=io.StringIO) as output:
            self.assertEqual(inventory.main(), 0)
            self.assertEqual(publish.call_args.args[0], 'infra')
            self.assertEqual(output.getvalue(), '')

    def test_empty_directory_environment_uses_private_workspace_default(self):
        with patch.dict(os.environ, {'ADDP_DEPLOYMENT_DISCOVERY_DIR': ''}), \
                patch.object(inventory.sys, 'argv', ['deployment-inventory.py', 'refresh', '--scope', 'infra']), \
                patch.object(inventory, 'publish') as publish:
            self.assertEqual(inventory.main(), 0)
            self.assertEqual(publish.call_args.args[1], str(ROOT/'.dev-state/deployment-discovery'))

    def test_lock_contention_is_bounded_without_changing_previous_snapshot(self):
        with tempfile.TemporaryDirectory() as tmp:
            directory = Path(tmp)/'discovery'
            inventory.publish('business', directory, env={}, reader=self.source(), system='Darwin')
            previous = (directory/'business.json').read_bytes()
            with patch.object(inventory.fcntl, 'flock', side_effect=BlockingIOError), \
                    patch.object(inventory.time, 'monotonic', side_effect=[0, 6]):
                with self.assertRaises(ValueError):
                    inventory.publish('business', directory, env={}, reader=self.source(), system='Darwin')
            self.assertEqual((directory/'business.json').read_bytes(), previous)


class ObserverLifecycleTests(unittest.TestCase):
    def test_proc_read_rejects_oversized_non_utf8_and_symlink_sources(self):
        target=self.root/'proc-fixture'
        real_open=inventory.os.open
        with patch.object(inventory.os,'open',side_effect=lambda path,flags:real_open(target,flags)):
            target.write_text('safe')
            self.assertEqual(inventory.observer_proc_text(123,'state'),'safe')
            for content in (b'x'*8193,b'\xff'):
                target.write_bytes(content)
                self.assertIsNone(inventory.observer_proc_text(123,'state'))
            target.unlink()
            victim=self.root/'private-sentinel'
            victim.write_text('private-sentinel')
            target.symlink_to(victim)
            self.assertIsNone(inventory.observer_proc_text(123,'state'))

    def test_exit_diagnostic_redacts_proc_text_and_uses_only_fixed_fields(self):
        files = {
            'state': '123 (private-command ) --observer-token private-sentinel) S 1 2 3',
            'wait': 'private-sentinel-wait',
            'signals': 'Name: private-sentinel\nSigPnd:\t0000000000004000\nShdPnd:\t0000000000000000\nSigBlk:\t0000000000004000\nSigIgn:\t0000000000000000\nSigCgt:\t0000000000004000\n',
            'children': '1234 5678\n',
        }
        with patch.object(inventory.platform, 'system', return_value='Linux'), \
                patch.object(inventory, 'observer_proc_text', side_effect=lambda pid, name: files[name]):
            result=inventory.observer_exit_diagnostic({'pid':123}, 'owned')
        self.assertEqual(result, {'last_identity':'owned', 'proc_state':'S', 'wait':'other',
                                 'term_pending':True,'term_blocked':True,'term_ignored':False,'term_caught':True,'children':2})
        self.assertNotIn('private-sentinel', json.dumps(result))
        self.assertNotIn('1234', json.dumps(result))

    def test_exit_diagnostic_known_wait_and_malformed_sources(self):
        for channel in ['do_wait','wait_for_vfork_done','pipe_read','futex_wait_queue','io_schedule']:
            with patch.object(inventory.platform, 'system', return_value='Linux'), \
                    patch.object(inventory,'observer_proc_text',side_effect=lambda pid,name:channel if name=='wait' else None):
                result=inventory.observer_exit_diagnostic({'pid':123},'foreign')
            self.assertEqual(result['wait'],channel)
            self.assertEqual(result['proc_state'],'unknown')
            self.assertEqual(result['term_blocked'],'unknown')
            self.assertEqual(result['children'],'unknown')
        with patch.object(inventory.platform,'system',return_value='Darwin'):
            self.assertEqual(inventory.observer_exit_diagnostic({'pid':123},'owned'),{'last_identity':'owned','proc_state':'unavailable'})

    def test_exit_diagnostic_does_not_turn_failed_cleanup_into_success(self):
        record={'pid':2147483647}
        with patch.object(inventory,'observer_state',return_value='owned'), \
                patch.object(inventory.os,'kill') as kill,patch.object(inventory.time,'sleep'), \
                patch.object(inventory,'observer_exit_diagnostic',return_value={'last_identity':'owned','proc_state':'S','wait':'do_wait'}):
            with self.assertRaisesRegex(ValueError,'尚未退出.*do_wait'):
                inventory.terminate_observer(record)
        kill.assert_called_once_with(record['pid'],inventory.signal.SIGTERM)

    def test_signal_exit_waits_through_transient_foreign_observation_without_another_signal(self):
        record = {'pid': 2147483647}
        with patch.object(inventory, 'observer_state', side_effect=['owned', 'foreign', 'absent']), \
                patch.object(inventory.os, 'kill') as kill, patch.object(inventory.time, 'sleep'):
            inventory.terminate_observer(record)
        kill.assert_called_once_with(record['pid'], inventory.signal.SIGTERM)

    def test_disappearance_before_signal_is_rechecked_before_cleanup(self):
        record = {'pid': 2147483647}
        with patch.object(inventory, 'observer_state', side_effect=['owned', 'absent']), \
                patch.object(inventory.os, 'kill', side_effect=ProcessLookupError) as kill:
            inventory.terminate_observer(record)
        kill.assert_called_once_with(record['pid'], inventory.signal.SIGTERM)

    def test_persistent_foreign_observation_after_signal_retains_runtime_record(self):
        inventory.private_directory(self.directory)
        record = {'pid': 2147483647, 'token': 'a'*32, 'script': str(Path(inventory.__file__).resolve()),
                  'directory': str(self.directory.resolve()), 'configuration': 'b'*64}
        inventory.write_document(self.directory, 'observer.json', record)
        states = iter(['owned'] + ['foreign']*100)
        try:
            with patch.object(inventory, 'observer_state', side_effect=lambda _: next(states)), \
                    patch.object(inventory.os, 'kill') as kill, patch.object(inventory.time, 'sleep'):
                with self.assertRaisesRegex(ValueError, '尚未退出'):
                    inventory.stop_observer(self.directory)
            kill.assert_called_once_with(record['pid'], inventory.signal.SIGTERM)
            self.assertEqual(inventory.observer_record(self.directory.resolve()), record)
        finally:
            (self.directory/'observer.json').unlink(missing_ok=True)

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix='addp-discovery-observer-')
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.directory = self.root/'snapshots'
        self.bin = self.root/'bin'
        self.bin.mkdir()
        docker = self.bin/'docker'
        # Reuse an installed executable: macOS may defer first execution of
        # newly written shebang files independently of observer readiness.
        docker.symlink_to('/usr/bin/false' if Path('/usr/bin/false').exists() else '/bin/false')
        self.environment = dict(os.environ, PATH=str(self.bin)+os.pathsep+os.environ['PATH'])
        self.addCleanup(self.stop)

    def stop(self):
        inventory.stop_observer(self.directory)

    def test_start_is_idempotent_and_stop_clears_only_owned_process(self):
        with patch.dict(os.environ, self.environment, clear=True):
            inventory.start_observer(self.directory)
            record = inventory.observer_record(self.directory.resolve())
            self.assertEqual(inventory.observer_state(record), 'owned')
            inventory.start_observer(self.directory)
            self.assertEqual(inventory.observer_record(self.directory.resolve()), record)
            deadline = time.monotonic()+3
            while not (self.directory/'business.json').exists() and time.monotonic()<deadline:
                time.sleep(0.02)
            self.assertEqual(json.loads((self.directory/'business.json').read_text())['state'], 'unavailable')
            inventory.stop_observer(self.directory)
            self.assertEqual(inventory.observer_state(record), 'absent')
            self.assertFalse((self.directory/'observer.json').exists())
            self.assertFalse((self.directory/'observer-ready.json').exists())
            for scope in inventory.SCOPES:
                self.assertEqual(json.loads((self.directory/(scope+'.json')).read_text())['state'], 'unavailable')

    def test_observer_does_not_inherit_application_credentials_or_lifecycle_lock(self):
        real_popen = subprocess.Popen
        processes = []
        def launch(*args, **kwargs):
            if 'watch' in args[0]:
                processes.append(kwargs['env'])
            return real_popen(*args, **kwargs)
        with patch.dict(os.environ, dict(self.environment, POSTGRES_PASSWORD='private-sentinel', SYSTEM_SERVICE_CLIENT_SECRET='private-sentinel', ADDP_DEV_LIFECYCLE_LOCK_OWNER='private-sentinel'), clear=True), \
                patch.object(inventory.subprocess, 'Popen', side_effect=launch):
            inventory.start_observer(self.directory)
        self.assertEqual(len(processes), 1)
        self.assertNotIn('private-sentinel', json.dumps(processes[0]))
        self.assertEqual(processes[0]['PATH'], self.environment['PATH'])

    def test_stop_interrupts_inflight_docker_and_reaps_its_child(self):
        marker, release = self.root/'docker-pid', self.root/'release'
        (self.bin/'docker').unlink()
        (self.bin/'docker').write_text(
            '#!'+sys.executable+'\nimport os, time\nfrom pathlib import Path\n'
            f'pid_file = Path({str(marker)!r})\n'
            'pending = pid_file.with_suffix(".tmp")\n'
            'pending.write_text(str(os.getpid()))\n'
            'pending.replace(pid_file)\n'
            f'while not Path({str(release)!r}).exists(): time.sleep(0.02)\n')
        (self.bin/'docker').chmod(0o755)
        with patch.dict(os.environ, self.environment, clear=True):
            inventory.start_observer(self.directory)
        try:
            # The reader permits ten seconds for its Docker command.
            deadline = time.monotonic()+10
            while not marker.exists() and time.monotonic()<deadline:
                time.sleep(0.02)
            self.assertTrue(marker.exists(), 'observer did not enter the Docker read')
            pid = int(marker.read_text())
            inventory.stop_observer(self.directory)
            status = subprocess.run(['ps', '-p', str(pid), '-o', 'stat='], capture_output=True, text=True)
            self.assertTrue(status.returncode == 1 or status.stdout.strip().startswith('Z'),
                            'Docker child survived observer shutdown')
        finally:
            release.touch()
            inventory.stop_observer(self.directory)

    def test_stop_signal_during_popen_finalizer_is_not_lost(self):
        # Signal exceptions raised in a real __del__ are unraisable. Hold the
        # completed Popen finalizer so the controller's one TERM hits that edge.
        marker, received, lost = (self.root/name for name in ('in-finalizer','term-received','unraisable'))
        runner = r"""
import importlib.util, os, signal, subprocess, sys, time
from pathlib import Path
spec=importlib.util.spec_from_file_location('observer',sys.argv[1])
observer=importlib.util.module_from_spec(spec);spec.loader.exec_module(observer)
directory=Path(sys.argv[2]);marker,received,lost=map(Path,sys.argv[3:6])
original=subprocess.Popen.__del__
armed=True
sys.unraisablehook=lambda event: lost.write_text('SystemExit') if event.exc_type is SystemExit else None
def finalizer(process):
    global armed
    if armed:
        armed=False
        handler=signal.getsignal(signal.SIGTERM)
        def receive(signum,frame):
            received.write_text('received')
            handler(signum,frame)
        signal.signal(signal.SIGTERM,receive)
        marker.write_text('ready')
        deadline=time.monotonic()+10
        while not received.exists() and time.monotonic()<deadline:
            time.sleep(.005)
    original(process)
subprocess.Popen.__del__=finalizer
def publish(*_):
    subprocess.run([sys.executable,'-c','pass'],check=True)
observer.publish=publish
observer.publish_container_proofs=lambda *_:None
observer.watch(directory,sys.argv[-1])
"""
        inventory.private_directory(self.directory)
        with patch.dict(os.environ,self.environment,clear=True):
            env=inventory.observer_environment()
            token='f'*32
            process=subprocess.Popen([sys.executable,'-c',runner,str(Path(inventory.__file__).resolve()),
                str(self.directory.resolve()),str(marker),str(received),str(lost),'--observer-token',token],
                env=env,stdin=subprocess.DEVNULL,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
            record={'pid':process.pid,'token':token,'script':str(Path(inventory.__file__).resolve()),
                    'directory':str(self.directory.resolve()),'configuration':inventory.observer_configuration(env)}
            inventory.write_document(self.directory,'observer.json',record)
            try:
                deadline=time.monotonic()+10
                while not marker.exists() and process.poll() is None and time.monotonic()<deadline:
                    time.sleep(.02)
                self.assertTrue(marker.exists(),'observer did not reach the finalizer boundary')
                try:
                    inventory.stop_observer(self.directory)
                except inventory.InventoryError as error:
                    self.fail(str(error)+'; signal_received='+str(received.exists())+'; unraisable='+str(lost.exists()))
                self.assertTrue(received.exists(),'TERM delivery was not observed')
                self.assertFalse(lost.exists(),'TERM became an ignored SystemExit in a finalizer')
                self.assertEqual(process.wait(timeout=3),0)
                self.assertFalse((self.directory/'observer.json').exists())
                self.assertFalse((self.directory/'observer-ready.json').exists())
            finally:
                # This Popen remains unreaped and cannot have its PID reused.
                # On a red result kill only this test child, then verify absence
                # through the real controller before allowing temporary cleanup.
                if process.poll() is None:
                    process.kill()
                process.wait(timeout=3)
                inventory.stop_observer(self.directory)

    def test_observer_exit_does_not_wait_for_snapshot_writers(self):
        inventory.private_directory(self.directory)
        with inventory.private_lock(self.directory, 'infra.lock'), \
                inventory.private_lock(self.directory, 'business.lock'):
            with patch.dict(os.environ, self.environment, clear=True):
                inventory.start_observer(self.directory)
            record = inventory.observer_record(self.directory.resolve())
            inventory.terminate_observer(record)
        self.assertEqual(inventory.observer_state(record), 'absent')
        self.assertTrue((self.directory/'observer.json').exists())
        inventory.stop_observer(self.directory)
        self.assertFalse((self.directory/'observer.json').exists())
        for scope in inventory.SCOPES:
            self.assertEqual(json.loads((self.directory/(scope+'.json')).read_text())['state'], 'unavailable')

    def test_failed_runtime_record_publication_reaps_new_child(self):
        real_popen = subprocess.Popen
        children = []
        def launch(*args, **kwargs):
            child = real_popen(*args, **kwargs)
            children.append(child)
            return child
        with patch.dict(os.environ, self.environment, clear=True), \
                patch.object(inventory.subprocess, 'Popen', side_effect=launch), \
                patch.object(inventory, 'write_document', side_effect=OSError('record publication failed')):
            with self.assertRaises(OSError):
                inventory.start_observer(self.directory)
        self.assertEqual(len(children), 1)
        self.assertIsNotNone(children[0].poll())

    def test_cli_process_inspection_failure_is_redacted(self):
        with patch.object(inventory.sys, 'argv', ['deployment-inventory.py', 'stop', '--directory', str(self.directory)]), \
                patch.object(inventory, 'stop_observer', side_effect=subprocess.TimeoutExpired(['ps','private-sentinel'],3)), \
                patch.object(inventory.sys, 'stderr', new_callable=io.StringIO) as error:
            self.assertEqual(inventory.main(), 1)
            self.assertNotIn('private-sentinel', error.getvalue())

    def test_foreign_pid_is_never_reused_or_stopped(self):
        child = subprocess.Popen([sys.executable, '-c', 'import time; time.sleep(30)'])
        try:
            inventory.private_directory(self.directory)
            inventory.write_document(self.directory, 'observer.json', {'pid':child.pid, 'token':'a'*32,
                'script':str(Path(inventory.__file__).resolve()),'directory':str(self.directory.resolve()),'configuration':'b'*64})
            with self.assertRaises(ValueError):
                inventory.start_observer(self.directory)
            with self.assertRaises(ValueError):
                inventory.stop_observer(self.directory)
            self.assertIsNone(child.poll())
            (self.directory/'observer.json').unlink()
        finally:
            child.terminate()
            child.wait(timeout=5)

    def test_source_environment_change_replaces_owned_observer_but_credentials_do_not(self):
        with patch.dict(os.environ, self.environment, clear=True):
            inventory.start_observer(self.directory)
            first = inventory.observer_record(self.directory.resolve())
            with patch.dict(os.environ, {'POSTGRES_PASSWORD': 'changed-credential'}):
                inventory.start_observer(self.directory)
            self.assertEqual(inventory.observer_record(self.directory.resolve()), first)
            with patch.dict(os.environ, {'DOCKER_CONTEXT': 'explicit-local-context'}):
                inventory.start_observer(self.directory)
                second = inventory.observer_record(self.directory.resolve())
            self.assertNotEqual(first['pid'], second['pid'])
            self.assertEqual(inventory.observer_state(first), 'absent')
            self.assertEqual(inventory.observer_state(second), 'owned')

    def test_replacement_retires_old_ready_before_launching_its_writer(self):
        gate = self.root/'publish-new-ready'
        runner = r'''
import importlib.util,sys,time
from pathlib import Path
spec=importlib.util.spec_from_file_location('observer',sys.argv[1])
observer=importlib.util.module_from_spec(spec)
spec.loader.exec_module(observer)
real_write=observer.write_document
def write(directory,name,value):
    if name=='observer-ready.json':
        deadline=time.monotonic()+3
        while not Path(sys.argv[3]).exists():
            if time.monotonic()>=deadline: raise RuntimeError('ready barrier expired')
            time.sleep(.005)
    real_write(directory,name,value)
observer.write_document=write
observer.watch(Path(sys.argv[2]),sys.argv[-1])
'''
        real_popen, real_open = subprocess.Popen, os.open
        children, obsolete_reads = [], []
        ready = self.directory.resolve()/'observer-ready.json'

        def launch(command, *args, **kwargs):
            if len(command) > 2 and command[1:3] == [str(Path(inventory.__file__).resolve()), 'watch']:
                command = [sys.executable, '-c', runner, command[1], str(self.directory.resolve()),
                           str(gate), '--observer-token', command[-1]]
                child = real_popen(command, *args, **kwargs)
                children.append(child)
                return child
            return real_popen(command, *args, **kwargs)

        def opened(path, flags, *args, **kwargs):
            try:
                fd = real_open(path, flags, *args, **kwargs)
            except FileNotFoundError:
                if Path(path) == ready and children:
                    gate.touch()
                raise
            if Path(path) == ready and children and not gate.exists():
                before = os.fstat(fd)
                gate.touch()
                deadline = time.monotonic()+3
                while ready.stat().st_ino == before.st_ino:
                    if time.monotonic() >= deadline:
                        os.close(fd)
                        raise AssertionError('new observer did not publish its ready record')
                    time.sleep(.005)
                after = os.fstat(fd)
                self.assertTrue(stat.S_ISREG(after.st_mode))
                self.assertEqual(after.st_uid, os.getuid())
                self.assertEqual(stat.S_IMODE(after.st_mode), 0o600)
                self.assertLessEqual(after.st_size, 4096)
                self.assertEqual(after.st_nlink, 0)
                obsolete_reads.append(after.st_nlink)
            return fd

        with patch.dict(os.environ, self.environment, clear=True):
            inventory.start_observer(self.directory)
            first = inventory.observer_record(self.directory.resolve())
            with patch.dict(os.environ, {'DOCKER_CONTEXT': 'explicit-local-context'}), \
                    patch.object(inventory.subprocess, 'Popen', side_effect=launch), \
                    patch.object(inventory.os, 'open', side_effect=opened):
                try:
                    inventory.start_observer(self.directory)
                except inventory.InventoryError as error:
                    self.fail(str(error)+'; opened obsolete ready nlink='+str(obsolete_reads))
            second = inventory.observer_record(self.directory.resolve())
            self.assertEqual(len(children), 1)
            self.assertEqual(obsolete_reads, [])
            self.assertNotEqual(first['token'], second['token'])
            self.assertEqual(inventory.observer_state(first), 'absent')
            self.assertEqual(inventory.observer_state(second), 'owned')
            self.assertEqual(inventory.read_private_document(self.directory, 'observer-ready.json'), {'token': second['token']})

    def test_stale_ready_security_checks_run_before_a_new_child(self):
        inventory.private_directory(self.directory)
        ready, peer = self.directory/'observer-ready.json', self.directory/'peer'
        real_fstat = os.fstat
        for invalid in ('permissions', 'hardlink', 'oversized', 'fifo', 'directory', 'symlink', 'owner'):
            with self.subTest(invalid=invalid):
                inventory.write_document(self.directory, 'observer-ready.json', {'token': 'a'*32})
                if invalid == 'permissions':
                    ready.chmod(0o644)
                elif invalid == 'hardlink':
                    os.link(ready, peer)
                elif invalid == 'oversized':
                    ready.write_bytes(b'x'*4097)
                elif invalid in ('fifo', 'directory', 'symlink'):
                    ready.unlink()
                    if invalid == 'fifo':
                        os.mkfifo(ready, 0o600)
                    elif invalid == 'directory':
                        ready.mkdir(mode=0o700)
                    else:
                        peer.write_text('unchanged')
                        ready.symlink_to(peer)
                identity = ready.stat()
                def checked(fd):
                    info = real_fstat(fd)
                    if invalid == 'owner' and (info.st_dev, info.st_ino) == (identity.st_dev, identity.st_ino):
                        return SimpleNamespace(st_mode=info.st_mode, st_uid=os.getuid()+1,
                                               st_size=info.st_size, st_nlink=info.st_nlink)
                    return info
                try:
                    with patch.object(inventory.subprocess, 'Popen', side_effect=AssertionError('unsafe ready reached child creation')) as launch, \
                            patch.object(inventory.os, 'fstat', side_effect=checked):
                        with self.assertRaises((inventory.InventoryError, OSError)):
                            inventory.start_observer(self.directory)
                        launch.assert_not_called()
                finally:
                    if invalid == 'directory':
                        ready.rmdir()
                    else:
                        ready.unlink()
                    peer.unlink(missing_ok=True)


class SparkStartupTests(unittest.TestCase):
    """Execute the production readiness block without starting any service."""

    def run_readiness(self, state, curl_status=0):
        source = (ROOT / 'business/scripts/start.sh').read_text()
        start = source.index('if [ "$ENABLE_SPARK" = true ]; then\n    echo -e "${YELLOW}等待 Spark')
        end = source.index('\nfi', start) + len('\nfi')
        harness = r'''
set -eu
ENABLE_SPARK=true
SPARK_MASTER_UI=18088
YELLOW= GREEN= RED= NC=
unset SECONDS
SECONDS=0
curl() {
    [[ "$*" == *http://localhost:18088/json/* ]] || return 20
    printf '%s' "$PROBE_RESPONSE"
    return "$PROBE_STATUS"
}
sleep() { SECONDS=$((SECONDS + 90)); }
'''
        return subprocess.run(['bash', '-c', harness + source[start:end]], text=True,
            capture_output=True, timeout=5,
            env=dict(os.environ, PROBE_RESPONSE=state, PROBE_STATUS=str(curl_status)))

    def test_ready_master_with_worker_needs_no_thrift_application(self):
        result = self.run_readiness(json.dumps({'status': 'ALIVE', 'aliveworkers': 1, 'activeapps': []}))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('Spark Master 和 Worker 就绪', result.stdout)

    def test_homepage_or_standby_or_no_workers_never_reports_success(self):
        for state in ('<html>Master</html>', '{}', '[]',
                      '{"status":"ALIVE","aliveworkers":0}',
                      '{"status":"STANDBY","aliveworkers":1}',
                      '{"status":"ALIVE","aliveworkers":true}',
                      '{"status":"ALIVE","aliveworkers":"1"}'):
            with self.subTest(state=state):
                result = self.run_readiness(state)
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertIn('未就绪', result.stderr)
                self.assertNotIn('✓', result.stdout)

    def test_network_failure_is_not_hidden_by_valid_response(self):
        result = self.run_readiness('{"status":"ALIVE","aliveworkers":1}', curl_status=22)
        self.assertNotEqual(result.returncode, 0, result.stdout)
        self.assertIn('未就绪', result.stderr)


if __name__ == '__main__':
    unittest.main()
