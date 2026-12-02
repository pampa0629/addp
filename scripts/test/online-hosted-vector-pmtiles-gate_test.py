import importlib
import os
from pathlib import Path
import shutil
import subprocess
import unittest

support = importlib.import_module('scripts.test.online-hosted-opengauss-gate_test')
SCRIPT = Path(__file__).with_name('online-hosted-vector-pmtiles-gate.sh')


class HostedPMTilesGateTest(unittest.TestCase):
    def test_online_browser_spec_parses_with_the_existing_node_toolchain(self):
        spec = SCRIPT.resolve().parents[2] / 'console/frontend/e2e/online/vector-pmtiles-workflow.spec.js'
        result = subprocess.run(['node', '--check', str(spec)], capture_output=True, text=True, timeout=30)
        self.assertEqual(result.returncode, 0, result.stderr)

    def setUp(self):
        self.host = support.OnlineHostedOpenGaussGateTest()
        self.host.setUp()
        self.addCleanup(self.host.tearDown)
        self.host.prepare_run_fixture()
        self.host._executable('lsof', '''#!/usr/bin/env bash
            [[ "$2" == "-iTCP:${ADDP_TEST_OCCUPIED_TILE_PORT:-}" ]]
        ''')
        self.host._write_repository_script('scripts/infra/up.sh', '''
            #!/usr/bin/env bash
            [[ -n "${MANAGER_SEARCH_REDIS_PASSWORD:-}" && "$MANAGER_SEARCH_REDIS_PASSWORD" != "${REDIS_PASSWORD:-}" ]] || exit 1
            echo infra-up >> "$ADDP_TEST_GATE_TRACE"
        ''')
        shutil.copy2(SCRIPT, self.host.repository / 'scripts/test/online-hosted-vector-pmtiles-gate.sh')
        self.host._write_repository_script('scripts/infra/traces.yml', '    image: nginx:fixture\n')
        self.host._write_repository_script('nginx/nginx.conf', (SCRIPT.resolve().parents[2] / 'nginx/nginx.conf').read_text())
        self.host._write_repository_script('business/scripts/online-vector-pmtiles-fixture.py', '''
            #!/usr/bin/env python3
            import os, sys
            from pathlib import Path
            action = sys.argv[1]
            if action == 'seed':
                assert os.environ['ADDP_ONLINE_PMTILES_RUNTIME_IMAGE'] == 'localhost:5001/addp-geopython-workflow-engine:pmtiles-online'
            with open(os.environ['ADDP_TEST_GATE_TRACE'], 'a') as stream: stream.write('pmtiles-fixture:' + action + '\\n')
            if action == 'start':
                for role in ('source', 'target'):
                    Path(os.environ['ADDP_ONLINE_SECRET_DIR'], 'pmtiles-' + role + '-engine.json').write_text('{}')
            if os.environ.get('ADDP_TEST_FAIL_ACTION') == action: sys.exit(1)
        ''')
        self.host._write_repository_script('scripts/test/online-engine-registration.py', '''
            import argparse
            parser = argparse.ArgumentParser()
            parser.add_argument('--descriptor'); parser.add_argument('--output')
            args = parser.parse_args()
            from pathlib import Path
            value = {'pmtiles-source-engine.json': 11, 'pmtiles-target-engine.json': 12}[Path(args.descriptor).name]
            with open(args.output, 'w') as stream: stream.write(f'export ADDP_ONLINE_CONSUMER_ENGINE_ID={value}\\n')
        ''')
        fixture = importlib.import_module('scripts.test.online-hosted-hdfs-gate_test')
        fixture.install_spark_container_fixture(self.host, '${ONLINE_SUITE_INPUT}', 'addp-pmtiles-online-runtime')
        go = self.host.bin / 'go'
        go.write_text(go.read_text().replace('previous=', '''
            echo "identity:$*" >> "$ADDP_TEST_GATE_TRACE"
            [ "${ADDP_TEST_IDENTITY_FAIL:-0}" != 1 ] || exit 1
            previous=''', 1))
        docker = self.host.bin / 'docker'
        content = docker.read_text().replace('["python","api_server.py"]', '["sh","container_entrypoint.sh"]')
        content = content.replace('case "$1 $2" in', '[ "${ADDP_TEST_MIRROR_FAIL:-0}" != 1 ] || [ "$1" != pull ] || exit 1\ncase "$1 $2" in')
        content = content.replace("*Config.Cmd*) echo", "*Config.Cmd*) [ \"${ADDP_TEST_BAD_ENTRY:-0}\" != 1 ] || { echo '[\"python\",\"other.py\"]'; exit 0; }; echo")
        content = content.replace("*) echo sha256:runtime-image", "*) [ \"${ADDP_TEST_BAD_IMAGE:-0}\" != 1 ] || { echo sha256:foreign-image; exit 0; }; echo sha256:runtime-image")
        docker.write_text(content)
        self.host._write_repository_script('.env.example', 'GEOPYTHON_WORKFLOW_PORT=8099\n')
        self.host._executable('make', '''
            #!/usr/bin/env bash
            echo "make:$*" >> "$ADDP_TEST_GATE_TRACE"
            if [ "$1" = build-images ]; then
              [ "${ADDP_TEST_BUILD_FAIL:-0}" != 1 ] || exit 1
              touch "${ADDP_TEST_GATE_TRACE}.image"
              exit 0
            fi
            [ -z "${ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN:-}" ]
            [ -z "${POSTGRES_PASSWORD:-}" ]
            [ "$ADDP_ONLINE_TEST_TIMEOUT_SECONDS" = 1740 ] || exit 1
            [ "${SECURITY_URL:-}" = http://127.0.0.1:8194 ] || exit 1
            [ "$ADDP_PUBLISHED_SERVICE_ORIGIN" = https://127.0.0.1:18446 ] || exit 1
            [ -s "$NODE_EXTRA_CA_CERTS" ] || exit 1
            if [ "${ADDP_ONLINE_PMTILES_CASE:-workflow}" = service-lifecycle ]; then
              [ -z "${ADDP_ONLINE_PMTILES_SOURCE_ENGINE_ID:-}" ] || exit 1
            else
              [ "$ADDP_ONLINE_PMTILES_SOURCE_ENGINE_ID" = 11 ] || exit 1
            fi
            [ "$ADDP_ONLINE_PMTILES_TARGET_ENGINE_ID" = 12 ]
            echo "make:$*" >> "$ADDP_TEST_GATE_TRACE"
            [ "${ADDP_TEST_SUITE_FAIL:-0}" != 1 ]
        ''')
        for command in ('curl', 'npm'):
            self.host._executable(command, '#!/usr/bin/env bash\nexit 0\n')
        with (self.host.repository / '.gitignore').open('a') as stream: stream.write('\n__pycache__/\n')
        subprocess.run(['git', 'add', '.'], cwd=self.host.repository, check=True)
        subprocess.run(['git', 'commit', '-qm', 'fixture'], cwd=self.host.repository, check=True)

    def run_gate(self, check=False, **overrides):
        env = dict(os.environ, PATH=f'{self.host.bin}:{os.environ["PATH"]}', GITHUB_ACTIONS='true',
                   GITHUB_RUN_ID='123', GITHUB_RUN_ATTEMPT='1', RUNNER_OS='Linux', RUNNER_TEMP=str(self.host.root),
                   ADDP_ONLINE_HOST='1', ADDP_ONLINE_HOSTED='1', ONLINE_SUITE_INPUT='vector-pmtiles-workflow',
                   ADDP_ONLINE_ARTIFACT_DIR=str(self.host.artifacts), ADDP_ONLINE_SECRET_DIR=str(self.host.secrets),
                   ADDP_TEST_GATE_TRACE=str(self.host.trace), ADDP_TEST_BACKGROUND_PIDS=str(self.host.background_pids),
                   POSTGRES_PASSWORD='private-database-marker')
        env.update(overrides)
        return subprocess.run(['bash', 'scripts/test/online-hosted-vector-pmtiles-gate.sh'] + (['--check-only'] if check else []),
                              cwd=self.host.repository, env=env, text=True, capture_output=True, timeout=60)

    def test_admission_rejects_personal_or_occupied_environment_without_mutation(self):
        for changes in ({'RUNNER_OS': 'macOS'}, {'GITHUB_ACTIONS': 'false'},
                        {'ADDP_TEST_PREEXIST_CONTAINER': 'addp-pmtiles-source'},
                        {'ADDP_TEST_PREEXIST_CONTAINER': 'addp-pmtiles-target'},
                        {'ADDP_TEST_PREEXIST_CONTAINER': 'addp-pmtiles-nginx'}, {'ONLINE_SUITE_INPUT': 'other'}):
            result = self.run_gate(check=True, **changes)
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse(self.host.trace.exists())

    def test_occupied_tile_port_stops_before_business_setup(self):
        for port in ('8046', '18046', '18446'):
            with self.subTest(port=port):
                result = self.run_gate(ADDP_TEST_OCCUPIED_TILE_PORT=port)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(f'PMTiles gateway port {port} is already in use', result.stderr)
                self.assertFalse(self.host.trace.exists())

    def test_readiness_is_read_only(self):
        result = self.run_gate(check=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(self.host.trace.exists())
        self.assertFalse(self.host.secrets.exists())

    def test_service_case_seeds_only_the_published_archive(self):
        result = self.run_gate(ONLINE_SUITE_INPUT='vector-pmtiles-service-lifecycle')
        self.assertEqual(result.returncode, 0, result.stderr)
        trace = self.host.trace.read_text().splitlines()
        self.assertIn('pmtiles-fixture:seed-service', trace)
        self.assertNotIn('pmtiles-fixture:seed', trace)

    def test_startup_registers_distinct_engines_and_removes_credentials_before_business_scene(self):
        result = self.run_gate()
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        trace = self.host.trace.read_text()
        for step in ('pmtiles-fixture:start', 'pmtiles-fixture:seed', 'start:-develop', 'start:-manager', 'start:-monitor', 'start:-security', 'start:-service',
                     'make:build-images IMAGE_BUILD_ARGS=--services geopython-workflow-engine --tag pmtiles-online --verify --jobs 1',
                     'docker-run:addp-pmtiles-online-runtime', 'make:test-online ONLINE_SUITE=vector-pmtiles-workflow',
                     'application-stop', 'pmtiles-fixture:stop', 'docker-rm:addp-pmtiles-registry', 'infra-down'):
            self.assertIn(step, trace)
        self.assertNotIn('start:-geopython-workflow', trace)
        self.assertIn('start:-security', trace)
        self.assertLess(trace.index('start:-security'), trace.index('start:-develop'))
        self.assertIn('--wait-protection-owners develop,manager,service', trace)
        self.assertLess(trace.index('identity:'), trace.index('make:test-online'))
        self.assertIn('docker-rm:addp-pmtiles-online-runtime', trace)
        self.assertLess(trace.index('application-stop'), trace.index('pmtiles-fixture:stop'))
        self.assertFalse(self.host.secrets.exists())
        self.assertIn('cleanup=passed', (self.host.artifacts / 'summary.txt').read_text())
        evidence = result.stdout + ''.join(path.read_text() for path in self.host.artifacts.rglob('*') if path.is_file())
        self.assertNotIn('private-database-marker', evidence)
        self.assertNotIn('provisioner-token', evidence)

    def test_preflight_requires_security_with_the_same_build_identity(self):
        gate = importlib.import_module('scripts.test.online-gate')
        self.assertIn(('security', 'SECURITY_URL'), gate.SUITES['vector-pmtiles-workflow'].services)
        self.assertIn(('service', 'SERVICE_URL'), gate.SUITES['vector-pmtiles-workflow'].services)

    def test_protection_readiness_failure_prevents_business_and_still_cleans(self):
        result = self.run_gate(ADDP_TEST_IDENTITY_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        self.assertIn('--wait-protection-owners develop,manager,service', trace)
        self.assertNotIn('make:test-online', trace)
        for step in ('application-stop', 'pmtiles-fixture:stop', 'infra-down'):
            self.assertIn(step, trace)
        self.assertFalse(self.host.secrets.exists())

    def test_security_startup_failure_stops_before_workflows_and_cleans(self):
        self.host._write_repository_script('scripts/dev/start.sh', '''
            #!/usr/bin/env bash
            echo "start:$*" >> "$ADDP_TEST_GATE_TRACE"
            [ "$1" != -security ]
        ''')
        subprocess.run(['git', 'add', '.'], cwd=self.host.repository, check=True)
        subprocess.run(['git', 'commit', '-qm', 'security failure fixture'], cwd=self.host.repository, check=True)
        result = self.run_gate()
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        self.assertIn('start:-security', trace)
        self.assertNotIn('start:-develop', trace)
        self.assertNotIn('pmtiles-fixture:seed', trace)
        self.assertNotIn('make:test-online', trace)
        for step in ('application-stop', 'pmtiles-fixture:stop', 'infra-down'):
            self.assertIn(step, trace)
        self.assertFalse(self.host.secrets.exists())

    def test_business_failure_still_cleans_application_business_registry_infra_and_secrets(self):
        result = self.run_gate(ADDP_TEST_SUITE_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        for step in ('application-stop', 'pmtiles-fixture:stop', 'docker-rm:addp-pmtiles-registry', 'infra-down'):
            self.assertIn(step, trace)
        self.assertFalse(self.host.secrets.exists())
        self.assertIn('result=failed', (self.host.artifacts / 'summary.txt').read_text())

    def test_seed_failure_cleans_partial_deployment(self):
        result = self.run_gate(ADDP_TEST_FAIL_ACTION='seed')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('infra-down', self.host.trace.read_text())
        self.assertFalse(self.host.secrets.exists())

    def test_mirror_failure_cleans_without_starting_infra(self):
        result = self.run_gate(ADDP_TEST_MIRROR_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        self.assertNotIn('infra-up', trace)
        self.assertIn('docker-rm:addp-pmtiles-registry', trace)
        self.assertFalse(self.host.secrets.exists())

    def test_cleanup_failure_invalidates_successful_business_scene(self):
        result = self.run_gate(ADDP_TEST_FAIL_ACTION='stop')
        self.assertNotEqual(result.returncode, 0)
        summary = (self.host.artifacts / 'summary.txt').read_text()
        self.assertIn('result=failed', summary)
        self.assertIn('cleanup=failed', summary)
        self.assertIn('infra-down', self.host.trace.read_text())
        self.assertFalse(self.host.secrets.exists())

    def test_product_build_failure_cleans_and_does_not_seed(self):
        result = self.run_gate(ADDP_TEST_BUILD_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        self.assertNotIn('pmtiles-fixture:seed', trace)
        self.assertIn('application-stop', trace)
        self.assertIn('infra-down', trace)


    def test_product_failures_stop_before_seed_and_clean_owned_runtime(self):
        for failure in ('ADDP_TEST_RUNTIME_FAIL', 'ADDP_TEST_BAD_ENTRY', 'ADDP_TEST_BAD_IMAGE'):
            with self.subTest(failure=failure):
                result = self.run_gate(**{failure: '1'})
                self.assertNotEqual(result.returncode, 0)
                trace = self.host.trace.read_text()
                self.assertNotIn('pmtiles-fixture:seed', trace)
                self.assertIn('infra-down', trace)
                self.assertFalse(self.host.secrets.exists())
                self.host.trace.unlink()
                shutil.rmtree(self.host.artifacts)

    def test_product_cleanup_failure_is_not_a_pass(self):
        result = self.run_gate(ADDP_TEST_RUNTIME_CLEANUP_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('cleanup=failed', (self.host.artifacts / 'summary.txt').read_text())

if __name__ == '__main__': unittest.main()
