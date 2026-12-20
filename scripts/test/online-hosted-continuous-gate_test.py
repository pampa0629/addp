from importlib import import_module
import json
import os
import re
from pathlib import Path
import shutil
import socket
import socketserver
import struct
import subprocess
import threading
import unittest

SUPPORT = import_module('scripts.test.online-hosted-opengauss-gate_test')
SCRIPT = Path(__file__).with_name('online-hosted-continuous-gate.sh')


class HostedContinuousGateTest(unittest.TestCase):
    def setUp(self):
        self.host = SUPPORT.OnlineHostedOpenGaussGateTest()
        self.host.setUp()
        self.host.prepare_run_fixture()
        docker = self.host.bin / 'docker'
        docker.write_text(docker.read_text().replace(
            'if [ "$1 $2" = "compose version" ]; then',
            'if [ "$1 $2" = "inspect --format" ]; then printf "%064d\\n" 1; exit; fi\n'
            'if [ "$1 $2" = "compose version" ]; then'))
        shutil.copy2(SCRIPT, self.host.repository / 'scripts/test' / SCRIPT.name)
        self.host._write_repository_script('business/scripts/online-continuous-fixture.sh', '''
            #!/usr/bin/env bash
            echo "continuous-fixture:$1" >> "$ADDP_TEST_GATE_TRACE"
            if [ "$1" = start ]; then
              printf '{}\\n' > "$ADDP_ONLINE_SECRET_DIR/continuous-pg.json"
              printf '{}\\n' > "$ADDP_ONLINE_SECRET_DIR/continuous-kafka.json"
            fi
            [ "${ADDP_TEST_FIXTURE_FAIL:-}" != "$1" ]
        ''')
        self.host._write_repository_script('scripts/test/online-engine-registration.py', '''
            import os,sys
            from pathlib import Path
            def load_descriptor(path):
                if os.environ.get('ADDP_TEST_DESCRIPTOR_FAIL') == '1': raise ValueError('bad descriptor')
            def main():
                name=Path(sys.argv[2]).name
                with open(os.environ['ADDP_TEST_GATE_TRACE'],'a') as trace: trace.write('engine-register:'+name+'\\n')
                if os.environ.get('ADDP_TEST_REGISTRATION_FAIL') == name: raise SystemExit(1)
                assert os.environ['ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN'] == 'provisioner-token'
                engine=17 if name=='continuous-pg.json' else 18
                Path(sys.argv[-1]).write_text(f'export ADDP_ONLINE_CONSUMER_ENGINE_ID={engine}\\n')
            if __name__ == '__main__': main()
        ''')
        self.host._executable('npm', '''
            #!/usr/bin/env bash
            echo "npm:$*" >> "$ADDP_TEST_GATE_TRACE"
            exit 0
        ''')
        self.host._executable('go', '''
            #!/usr/bin/env bash
            previous=
            for argument in "$@"; do
              if [ "$previous" = --output ]; then
                cat > "$argument" <<'EOF'
            export ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN=provisioner-token
            export ADDP_ONLINE_TEST_TENANT_ID=2
            export ADDP_ONLINE_TEST_USER_ACCESS_TOKEN=consumer-token
            export ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN=preparing-token
            EOF
                exit 0
              fi
              previous=$argument
            done
            exit 2
        ''')
        self.host._executable('make', '''
            #!/usr/bin/env bash
            echo "make:$*" >> "$ADDP_TEST_GATE_TRACE"
            [ "$ADDP_ONLINE_CONTINUOUS_PG_ENGINE_ID" = 17 ] &&
              [ "$ADDP_ONLINE_DLQ_REDPANDA_ID" = "$(printf '%064d' 1)" ] &&
              [ "$ADDP_ONLINE_SCAN_POSTGRES_ID" = "$(printf '%064d' 1)" ] &&
              [ "$ADDP_ONLINE_CONTINUOUS_KAFKA_ENGINE_ID" = 18 ] &&
              [ "$ADDP_ONLINE_TEST_TIMEOUT_SECONDS" = 1700 ] &&
              [ "$TRANSFER_CONTINUOUS_LEASE_DURATION" = 8s ] &&
              [ "$MONITOR_WEBHOOK_ALLOW_PRIVATE_NETWORKS" = true ] &&
              [ "$TRANSFER_CONTINUOUS_HEARTBEAT_INTERVAL" = 2s ] &&
              [ "$ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN" = preparing-token ] &&
              [ -z "${ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN:-}" ] || exit 1
            [ "${ADDP_TEST_SUITE_FAIL:-0}" != 1 ]
        ''')
        # Pin the actual shell for fake commands; PATH lookup through env is unnecessary.
        for command in self.host.bin.iterdir():
            text = command.read_text()
            command.write_text(text.replace('#!/usr/bin/env bash', '#!/bin/bash', 1))
        subprocess.run(['git', 'add', '.'], cwd=self.host.repository, check=True)
        subprocess.run(['git', 'commit', '-qm', 'continuous fixture'], cwd=self.host.repository, check=True)

    def tearDown(self):
        self.host.tearDown()

    def gate(self, **overrides):
        environment = {**os.environ, 'PATH': f'{self.host.bin}:{os.environ["PATH"]}',
                       'GITHUB_ACTIONS': 'true', 'RUNNER_OS': 'Linux', 'RUNNER_TEMP': str(self.host.root),
                       'ADDP_ONLINE_HOST': '1', 'ADDP_ONLINE_HOSTED': '1', 'ONLINE_SUITE_INPUT': 'transfer-continuous-events',
                       'ADDP_ONLINE_ARTIFACT_DIR': str(self.host.artifacts), 'ADDP_ONLINE_SECRET_DIR': str(self.host.secrets),
                       'ADDP_TEST_GATE_TRACE': str(self.host.trace), 'ADDP_TEST_BACKGROUND_PIDS': str(self.host.background_pids),
                       **overrides}
        return subprocess.run(['bash', 'scripts/test/' + SCRIPT.name], cwd=self.host.repository,
                              env=environment, capture_output=True, text=True, timeout=45)

    def test_broker_matrix_reuses_the_dispatch_case_input_within_github_limit(self):
        workflow = (SCRIPT.parents[2] / ".github/workflows/online-t4-gates.yml").read_text()
        dispatch_inputs = workflow.split("    inputs:\n", 1)[1].split("\npermissions:", 1)[0]
        keys = re.findall(r"(?m)^      ([A-Za-z0-9_]+):", dispatch_inputs)
        self.assertLessEqual(len(keys), 25)
        self.assertIn("native_case", keys)
        continuous = workflow.split('  continuous-hosted-t4:', 1)[1].split('\n  redis-hosted-t4:', 1)[0]
        selected = """contains(fromJSON('["infra-broker-providers","infra-broker-graceful-stop","infra-broker-dlq"]'), inputs.native_case)"""
        self.assertEqual(continuous.count(selected), 3)
        self.assertIn(selected + """ && '["redpanda","kafka"]' || '["redpanda"]'""", continuous)

    def test_inflight_reuses_only_the_dedicated_mysql_deployment(self):
        script = SCRIPT.read_text()
        setup = script[script.index('continuous_case='):script.index('compose_continuous()')]
        for case, profile, enabled in [('cdc-target-inflight', 'mysql-target', 1), ('mysql-target', 'mysql-target', 0),
                                       ('full', 'full', 0), ('pg-source-system-outage', 'pg-source-system-outage', 0)]:
            result = subprocess.check_output(['bash', '-euc', 'HOSTED_FIXTURE_CONTAINERS=()\n' + setup +
                    'echo "$ADDP_ONLINE_CONTINUOUS_CASE $ADDP_ONLINE_CDC_INFLIGHT"'],
                    env=dict(os.environ, ADDP_ONLINE_CONTINUOUS_CASE=case, GITHUB_RUN_ID='1', GITHUB_RUN_ATTEMPT='1',
                             SCRIPT_DIR='/scripts', ROOT_DIR='/repo'), text=True)
            self.assertEqual(result.strip(), f'{profile} {enabled}')

    def test_formal_start_identity_two_engines_gate_truth_and_cleanup(self):
        result = self.gate()
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        trace = self.host.trace.read_text()
        for fragment in ['start:-security', 'start:-transfer', 'start:-monitor', 'engine-register:continuous-pg.json',
                         'engine-register:continuous-kafka.json', 'make:test-online ONLINE_SUITE=transfer-continuous-events',
                         'continuous-fixture:verify-clean', 'application-stop', 'continuous-fixture:stop', 'infra-down']:
            self.assertIn(fragment, trace)
        self.assertLess(trace.index('start:-security'), trace.index('start:-transfer'))
        self.assertIn('cleanup=passed', (self.host.artifacts / 'summary.txt').read_text())
        self.assertFalse(self.host.secrets.exists())
        self.assertIn('playwright install --with-deps chromium', SCRIPT.read_text())
        self.assertIn("docker inspect --format '{{.Id}}' addp-kafka-connect", SCRIPT.read_text())
        self.assertIn('export ADDP_ONLINE_CDC_CONNECT_ID', SCRIPT.read_text())
        self.assertIn('playwright install --with-deps chromium', trace)

    def test_kafka_topic_case_starts_manager_without_browser_or_broker_matrix(self):
        result = self.gate(ADDP_ONLINE_CONTINUOUS_CASE='kafka-topic-grants')
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        trace = self.host.trace.read_text()
        for step in ('start:-manager', 'start:-monitor', 'engine-register:continuous-kafka.json',
                     'make:test-online ONLINE_SUITE=transfer-continuous-events', 'continuous-fixture:verify-clean',
                     'application-stop', 'continuous-fixture:stop', 'infra-down'):
            self.assertIn(step, trace)
        self.assertNotIn('playwright install', trace)
        self.assertFalse(self.host.secrets.exists())

    def test_mysql_worker_fixture_uses_owned_postgres_mapping(self):
        setup = SCRIPT.read_text().split('export ADDP_ONLINE_SCAN_POSTGRES_ID\n', 1)[1].split(
            '\nfi\n', 1)[0] + '\nfi\n'
        for mapping in ('127.0.0.1:24017', ''):
            with self.subTest(mapping=mapping):
                result = subprocess.run(['bash', '-euc', """
source scripts/infra/ports.sh
docker() {
  [[ "$*" == "port $ADDP_ONLINE_SCAN_POSTGRES_ID 5432/tcp" ]] || exit 1
  echo "$MAPPING"
}
""" + setup + """bash -uc 'echo "$POSTGRES_HOST:$POSTGRES_PORT"'"""],
                    cwd=SCRIPT.resolve().parents[2],
                    env={**os.environ, 'continuous_case': 'mysql-target', 'MAPPING': mapping,
                         'ADDP_ONLINE_SCAN_POSTGRES_ID': 'a' * 64, 'POSTGRES_HOST': 'localhost',
                         'POSTGRES_PORT': '15432'}, capture_output=True, text=True, timeout=5)
                if mapping:
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertEqual(result.stdout.strip(), mapping)
                else:
                    self.assertNotEqual(result.returncode, 0)

    def test_broker_case_requires_the_exact_retention_receipt_before_deployment_destruction(self):
        postflight = SCRIPT.read_text().split('run_logged make test-online "ONLINE_SUITE=$ONLINE_SUITE"\n', 1)[1]
        receipt_path = self.host.artifacts / 'transfer-continuous-events.json'
        self.host.artifacts.mkdir(exist_ok=True)
        source = 'a' * 40
        valid = {'result': 'passed', 'cleanup': 'passed', 'uncertain_mutation': False,
                 'infra_broker_cdc': {'provider': 'kafka', 'source_commit': source},
                 'cdc_hard_exit': {'task_id': 7, 'no_destructive_cleanup': True, 'capture_retained': True,
                                   'source_slot_count': 1, 'source_publication_count': 1},
                 'expected_deployment_residuals': 1, 'residual_resources': 1,
                 'cleanup_tasks': [{'kind': 'cdc', 'result': 'retained_for_deployment',
                                    'step': 'deployment_destruction', 'task_id': 7}]}
        for altered in ({}, {'uncertain_mutation': True}, {'residual_resources': 2},
                        {'infra_broker_cdc': {'provider': 'redpanda', 'source_commit': source}},
                        {'cleanup_tasks': [{**valid['cleanup_tasks'][0], 'task_id': 8}]},
                        {'cdc_hard_exit': {**valid['cdc_hard_exit'], 'source_slot_count': 2}},
                        {'cdc_hard_exit': {**valid['cdc_hard_exit'], 'source_publication_count': None}},
                        {'cdc_hard_exit': {**valid['cdc_hard_exit'], 'capture_retained': False}}):
            with self.subTest(altered=altered):
                receipt_path.write_text(json.dumps({**valid, **altered}))
                result = subprocess.run(['bash', '-euc', 'run_logged() { "$@"; }\n' + postflight],
                    env={**os.environ, 'continuous_case': 'infra-broker-providers', 'selected': 'kafka',
                         'GITHUB_SHA': source, 'ADDP_ONLINE_ARTIFACT_DIR': str(self.host.artifacts)},
                    capture_output=True, text=True, timeout=10)
                self.assertEqual(result.returncode, int(bool(altered)), result.stdout + result.stderr)

    def test_compose_registry_recovers_from_reset_before_build(self):
        script = SCRIPT.read_text()
        probe = script[script.index('\n', script.index('  run_logged docker run -d --name addp-cdc-image-registry')):
                       script.index('  services=(system-backend')]
        requests = []

        class Registry(socketserver.StreamRequestHandler):
            def handle(self):
                requests.append(self.rfile.readline().split()[:2])
                while self.rfile.readline().strip():
                    pass
                if len(requests) == 1:
                    self.connection.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack('ii', 1, 0))
                    self.rfile.close()
                    self.connection.close()
                    return
                self.wfile.write(b'HTTP/1.1 200 OK\r\nContent-Length: 2\r\n\r\n{}')

        with socketserver.TCPServer(('127.0.0.1', 0), Registry) as server:
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            try:
                local = probe.replace('127.0.0.1:5001', f'127.0.0.1:{server.server_address[1]}')
                result = subprocess.run(['bash', '-euc', local + '\necho ready'],
                                        env={'PATH': os.environ['PATH'], 'NO_PROXY': '*', 'HOME': str(self.host.root)},
                                        capture_output=True, text=True, timeout=10)
            finally:
                server.shutdown()
                thread.join()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(requests, [[b'GET', b'/v2/']] * 2)
        self.assertEqual(result.stdout.strip(), 'ready')

    def test_compose_publishes_selected_routes_before_dependent_services(self):
        script = SCRIPT.read_text()
        startup = script[script.index('  run_logged compose_continuous up'):script.index('  for service in system-backend')]
        compose_files = script[script.index('  platform_args=()'):script.index('  stop_online_application()')]
        services = next(line for line in script.splitlines() if line.startswith('  services=('))
        modules = ['system', 'security', 'gateway', 'meta', 'monitor', 'transfer']
        for case, fail_publish in [('pg-source-grant-expiry', False), ('mysql-target', False), ('mysql-target', True)]:
            with self.subTest(case=case, fail_publish=fail_publish):
                result = subprocess.run(['bash', '-euc', """
ROOT_DIR=/repo SCRIPT_DIR=/repo/scripts/test
compose_continuous() { [[ "$*" == "ps -q worker-system-link" ]] && echo fixture; }
platform_files=(/repo/docker-compose.yml /repo/scripts/test/docker-compose.continuous-t4.yml /repo/scripts/prod/connect-platform.yml)
run_logged() {
    printf '%s\n' "$*"
    if [[ "$1" = python3 && "$*" != *--provision* ]]; then return "$FAIL_PUBLISH"; fi
}
""" + services + '\n' + compose_files + startup], env={**os.environ, 'continuous_case': case, 'FAIL_PUBLISH': str(int(fail_publish))},
                                        capture_output=True, text=True, timeout=10)
                calls = result.stdout.splitlines()
                self.assertEqual(result.returncode, int(fail_publish), result.stderr)
                self.assertEqual(calls[0], 'compose_continuous up -d --no-deps --wait system-backend')
                self.assertEqual(calls[1].split()[-7:], ['--provision', *modules])
                self.assertEqual(calls[2].split()[-6:], modules)
                self.assertIn('scripts/prod/publish-module-declarations.py', calls[2])
                self.assertIn('--compose-file /repo/scripts/prod/connect-platform.yml', calls[2])
                self.assertEqual(calls[3:] == [], fail_publish)
                if not fail_publish:
                    self.assertTrue(any(c.endswith(' transfer-continuous-worker') for c in calls[3:]))
                    link = 'compose_continuous up -d --no-deps --wait worker-system-link'
                    self.assertEqual(link in calls, case == 'mysql-target')
                    if case == 'mysql-target':
                        self.assertEqual(calls[3], link)

    def test_suite_failure_still_destroys_owned_application_business_and_infra(self):
        result = self.gate(ADDP_TEST_SUITE_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        self.assertIn('application-stop', trace)
        self.assertIn('continuous-fixture:stop', trace)
        self.assertIn('infra-down', trace)
        self.assertFalse(self.host.secrets.exists())

    def test_second_engine_registration_failure_does_not_start_acceptance(self):
        result = self.gate(ADDP_TEST_REGISTRATION_FAIL='continuous-kafka.json')
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        self.assertNotIn('make:test-online', trace)
        self.assertIn('continuous-fixture:stop', trace)
        self.assertFalse(self.host.secrets.exists())

    def test_invalid_descriptor_fails_before_application_build_and_cleans_fixture(self):
        result = self.gate(ADDP_TEST_DESCRIPTOR_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        self.assertNotIn('start:-transfer', trace)
        self.assertNotIn('make:test-online', trace)
        self.assertIn('continuous-fixture:stop', trace)
        self.assertIn('infra-down', trace)
        self.assertFalse(self.host.secrets.exists())

    def test_local_profile_refused_before_infra_start(self):
        result = self.gate(GITHUB_ACTIONS='false')
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(self.host.trace.exists())


if __name__ == '__main__':
    unittest.main()
