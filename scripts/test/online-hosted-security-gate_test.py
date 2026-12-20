import importlib
import os
import shutil
import subprocess
import unittest
from pathlib import Path

SUPPORT = importlib.import_module('scripts.test.online-hosted-opengauss-gate_test')
SCRIPT = Path(__file__).with_name('online-hosted-security-gate.sh')


class HostedSecurityGateTest(unittest.TestCase):
    def setUp(self):
        self.host = SUPPORT.OnlineHostedOpenGaussGateTest()
        self.host.setUp()
        self.addCleanup(self.host.tearDown)
        self.host.prepare_run_fixture()
        (self.host.repository / 'system/backend/go.mod').write_text('module fixture/system\n')
        (self.host.repository / 'go.work.sum').write_text('fixture-checksums\n')
        shutil.copy2(SCRIPT, self.host.repository / 'scripts/test/online-hosted-security-gate.sh')
        shutil.copy2(SCRIPT.with_name('docker-compose.graph-protection-t4.yml'), self.host.repository / 'scripts/test/docker-compose.graph-protection-t4.yml')
        shutil.copy2(SCRIPT.with_name('docker-compose.cleanup-execution-t4.yml'), self.host.repository / 'scripts/test/docker-compose.cleanup-execution-t4.yml')
        self.host._write_repository_script('scripts/test/execution-online-support.py', '''
            import os, sys
            assert sys.argv[1:] == ['resume']
            with open(os.environ['ADDP_TEST_GATE_TRACE'], 'a') as out: out.write('execution-resume\\n')
            sys.exit(int(os.environ.get('ADDP_TEST_RESUME_FAIL', '0')))
        ''')
        self.host._executable('curl', """
            #!/usr/bin/env bash
            exit 0
        """)
        self.host._executable('docker', '''
            #!/usr/bin/env bash
            if [ "$1 $2" = 'compose version' ]; then exit 0; fi
            if [ "$1 $2" = 'container inspect' ]; then
              [ "${ADDP_TEST_EXISTING_CONTAINER:-}" = "$3" ] ||
                { [ -f "${ADDP_TEST_GATE_TRACE}.containers" ] && grep -qx "$3" "${ADDP_TEST_GATE_TRACE}.containers"; }
              exit
            fi
            if [ "$1" = ps ] || [ "$1 $2" = 'network ls' ] || [ "$1 $2" = 'volume ls' ]; then
              if [ -f "${ADDP_TEST_GATE_TRACE}.down" ] && [ "${ADDP_TEST_RESIDUAL:-0}" = 1 ]; then echo owned-residual; fi
              exit 0
            fi
            echo "docker:$*" >> "$ADDP_TEST_GATE_TRACE"
            if [[ "$*" == *'down --remove-orphans --volumes' ]]; then touch "${ADDP_TEST_GATE_TRACE}.down"; fi
            if [[ "$*" == *'config --quiet' ]] && [ "${ADDP_TEST_CONFIG_FAIL:-0}" = 1 ]; then exit 1; fi
            if [ "$1" = run ]; then
              previous=
              for argument in "$@"; do
                if [ "$previous" = --name ]; then echo "$argument" >> "${ADDP_TEST_GATE_TRACE}.containers"; fi
                previous=$argument
              done
            fi
            if [ "$1 $2" = 'rm -fv' ]; then
              shift 2
              for container in "$@"; do
                grep -vx "$container" "${ADDP_TEST_GATE_TRACE}.containers" > "${ADDP_TEST_GATE_TRACE}.remaining" || true
                mv "${ADDP_TEST_GATE_TRACE}.remaining" "${ADDP_TEST_GATE_TRACE}.containers"
              done
            fi
        ''')
        self.host._executable('npm', '''
            #!/usr/bin/env bash
            if [ "$*" = '--prefix console/frontend ci' ]; then echo 'npm-ci' >> "$ADDP_TEST_GATE_TRACE"; exit 0; fi
            [ "$*" = '--prefix console/frontend exec -- playwright install --with-deps chromium' ] || exit 2
            echo "chromium" >> "$ADDP_TEST_GATE_TRACE"
            [ ! -e "${0%/*}/fail-install" ]
        ''')
        self.host._write_repository_script('business/scripts/online-security-owner-fixture.sh', '''
            #!/usr/bin/env bash
            echo "security-fixture:$1" >> "$ADDP_TEST_GATE_TRACE"
            [ "$1" != start ] || [ "${ADDP_TEST_FIXTURE_FAIL:-0}" != 1 ]
        ''')
        self.host._write_repository_script('business/scripts/online-graph-fixture.py', '''
            import os, sys
            with open(os.environ['ADDP_TEST_GATE_TRACE'], 'a') as out: out.write('graph-fixture:' + sys.argv[1] + '\\n')
            sys.exit(1 if sys.argv[1] == 'start' and os.environ.get('ADDP_TEST_FIXTURE_FAIL') == '1' else 0)
        ''')
        self.host._executable('go', '''
            #!/usr/bin/env bash
            if [ "$1 $2" = 'work init' ]; then
              [ "$GOWORK" = "$ADDP_ONLINE_SECRET_DIR/go.work" ] || exit 2
              [ "$GOMODCACHE" = "$PWD/.gomodcache" ] || exit 2
              [ "$3" = "$PWD/system/backend" ] || exit 2
              [ "$(cat "${GOWORK}.sum")" = fixture-checksums ] || exit 2
              [ "${ADDP_TEST_WORKSPACE_FAIL:-0}" != 1 ] || exit 1
              echo workspace > "$GOWORK"
              echo go-workspace >> "$ADDP_TEST_GATE_TRACE"
              exit 0
            fi
            previous=
            for argument in "$@"; do
              if [ "$previous" = --output ]; then
                cat > "$argument" <<'EOF'
            export ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN=engine-token
            export ADDP_ONLINE_FIXTURE_SECURITY_ACCESS_TOKEN=initializer-token
            export ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN=source-initializer-token
            export ADDP_ONLINE_TEST_TENANT_ID=2
            export ADDP_ONLINE_TEST_APPROVER_ACCESS_TOKEN=approver-token
            export ADDP_ONLINE_TEST_USER_ACCESS_TOKEN=consumer-token
            export ADDP_ONLINE_TEST_USER_USERNAME=external-online-consumer
            export ADDP_ONLINE_TEST_USER_PASSWORD=private-password
            export ADDP_ONLINE_GRAPH_PREPARER_ACCESS_TOKEN=graph-preparer
            export ADDP_ONLINE_GRAPH_OUTSIDER_ACCESS_TOKEN=graph-outsider
            export ADDP_ONLINE_GRAPH_SERVICE_FOREIGN_ACCESS_TOKEN=graph-foreign-reader
            export ADDP_ONLINE_GRAPH_SERVICE_FOREIGN_TENANT_ID=3
            EOF
                exit 0
              fi
              previous=$argument
            done
            exit 2
        ''')
        self.host._write_repository_script('scripts/test/online-engine-registration.py', '''
            import argparse, os
            p = argparse.ArgumentParser()
            p.add_argument('--descriptor'); p.add_argument('--output')
            args = p.parse_args()
            assert os.environ['ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN'] == 'engine-token'
            engine = 32 if 'graph-review' in args.descriptor else 31 if 'graph-control' in args.descriptor else 17 if 'postgres' in args.descriptor else 29 if 'mongodb' in args.descriptor else 23
            with open(args.output, 'w') as out:
                out.write(f'export ADDP_ONLINE_CONSUMER_ENGINE_ID={engine}\\n')
        ''')
        self.host._write_repository_script('scripts/test/security-mysql-owner-protection-online.py', '''
            import os, sys
            from pathlib import Path
            assert os.environ["ADDP_ONLINE_TEST_RUN_ID"] == "security-123-1"
            assert sys.argv[1:] in (['--initialize'], ['--cleanup-record-grants'])
            assert os.environ['ADDP_ONLINE_SECURITY_MONGODB_ENGINE_ID'] == '29'
            assert os.environ['ADDP_ONLINE_FIXTURE_SECURITY_ACCESS_TOKEN'] == 'initializer-token'
            assert os.environ['ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN'] == 'source-initializer-token'
            if sys.argv[1:] == ['--cleanup-record-grants']:
                with open(os.environ['ADDP_TEST_GATE_TRACE'], 'a') as out: out.write('metadata-cleanup\\n')
                sys.exit(1 if os.environ.get('ADDP_TEST_METADATA_CLEANUP_FAIL') == '1' else 0)
            Path(os.environ['ADDP_ONLINE_SECRET_DIR'], 'security-record-grants.json').write_text('{}')
            with open(os.environ['ADDP_TEST_GATE_TRACE'], 'a') as out: out.write('initialize\\n')
            sys.exit(1 if os.environ.get('ADDP_TEST_INITIALIZE_FAIL') == '1' else 0)
        ''')
        self.host._write_repository_script('scripts/test/security-plaintext-access-online.py', '''
            import os, sys
            assert sys.argv[1:] == ['--initialize']
            assert os.environ['ADDP_ONLINE_TEST_APPROVER_ACCESS_TOKEN'] == 'approver-token'
            assert os.environ['ADDP_ONLINE_FIXTURE_SECURITY_ACCESS_TOKEN'] == 'initializer-token'
            assert os.environ['ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN'] == 'source-initializer-token'
            with open(os.environ['ADDP_TEST_GATE_TRACE'], 'a') as out: out.write('initialize-plaintext\\n')
            sys.exit(1 if os.environ.get('ADDP_TEST_INITIALIZE_FAIL') == '1' else 0)
        ''')
        self.host._executable('make', '''
            #!/usr/bin/env bash
            set -euo pipefail
            if [ "$1" = build ] || [ "$1" = build-images ]; then
              echo "make:$*" >> "$ADDP_TEST_GATE_TRACE"
              [ "${ADDP_TEST_BUILD_FAIL:-0}" != 1 ]
              exit
            fi
            [ -z "${ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN:-}" ]
            [ -z "${ADDP_ONLINE_FIXTURE_SECURITY_ACCESS_TOKEN:-}" ]
            [ -z "${ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN:-}" ]
            if [ "$ONLINE_SUITE_INPUT" = graph-protection ]; then
              [ "$CONSOLE_URL" = http://127.0.0.1:18080 ]
              case "$ADDP_ONLINE_GRAPH_CASE" in full|endpoint-geometry|endpoint-same-color|execution-lifecycle) ;; *) exit 2 ;; esac
              echo "graph-case:$ADDP_ONLINE_GRAPH_CASE" >> "$ADDP_TEST_GATE_TRACE"
              [ "$ADDP_ONLINE_TEST_ENGINE_ID" = 23 ]
              if [ "$ADDP_ONLINE_GRAPH_ENGINE" = neo4j ]; then
                [ "$ADDP_ONLINE_GRAPH_CONTROL_ENGINE_ID" = 31 ]
                [ "$ADDP_ONLINE_GRAPH_REVIEW_ENGINE_ID" = 32 ]
                [ "$ADDP_ONLINE_GRAPH_SERVICE_FOREIGN_ACCESS_TOKEN" = graph-foreign-reader ]
                [ "$ADDP_ONLINE_GRAPH_SERVICE_FOREIGN_TENANT_ID" = 3 ]
              fi
              [ "$ADDP_ONLINE_GRAPH_PREPARER_ACCESS_TOKEN" = graph-preparer ]
              [ "$ADDP_ONLINE_GRAPH_OUTSIDER_ACCESS_TOKEN" = graph-outsider ]
              echo "make:$*" >> "$ADDP_TEST_GATE_TRACE"
              [ "${ADDP_TEST_SUITE_FAIL:-0}" != 1 ]
              exit
            fi
            if [ "$ONLINE_SUITE_INPUT" = cleanup-execution ]; then
              [ -z "${ADDP_ONLINE_TEST_ENGINE_ID:-}" ]
              echo "make:$*" >> "$ADDP_TEST_GATE_TRACE"
              [ "${ADDP_TEST_SUITE_FAIL:-0}" != 1 ]
              exit
            fi
            [ "$ADDP_ONLINE_TEST_ENGINE_ID" = 17 ]
            [ "$ADDP_ONLINE_WORKBENCH_MYSQL_ENGINE_ID" = 23 ]
            if [ "$ONLINE_SUITE_INPUT" = security-mysql-owner-protection ]; then
              [ "$ADDP_ONLINE_TEST_RUN_ID" = security-123-1 ]
              [ "$ADDP_ONLINE_SECURITY_MONGODB_ENGINE_ID" = 29 ]
              [ "$ADDP_ONLINE_TEST_TIMEOUT_SECONDS" = 2400 ]
            else
              [ -z "${ADDP_ONLINE_SECURITY_MONGODB_ENGINE_ID:-}" ]
              [ "$ADDP_ONLINE_TEST_TIMEOUT_SECONDS" = 900 ]
            fi
            [ "$ADDP_ONLINE_TEST_USER_ACCESS_TOKEN" = consumer-token ]
            [ "$ADDP_ONLINE_TEST_USER_USERNAME" = external-online-consumer ]
            [ "$ADDP_ONLINE_TEST_USER_PASSWORD" = private-password ]
            [ -f "$GOWORK" ]
            [ "$GOMODCACHE" = "$PWD/.gomodcache" ]
            echo "make:$*" >> "$ADDP_TEST_GATE_TRACE"
            [ "${ADDP_TEST_SUITE_FAIL:-0}" != 1 ]
        ''')
        subprocess.run(['git', 'add', '.'], cwd=self.host.repository, check=True)
        subprocess.run(['git', 'commit', '-qm', 'test fixture'], cwd=self.host.repository, check=True)

    def run_gate(self, check=False, **overrides):
        env = dict(os.environ, PATH=f'{self.host.bin}:{os.environ["PATH"]}', GITHUB_ACTIONS='true', RUNNER_OS='Linux',
                   RUNNER_TEMP=str(self.host.root), GITHUB_RUN_ID='123', GITHUB_RUN_ATTEMPT='1', ADDP_ONLINE_HOST='1', ADDP_ONLINE_HOSTED='1',
                   ONLINE_SUITE_INPUT='security-mysql-owner-protection', ADDP_ONLINE_ARTIFACT_DIR=str(self.host.artifacts),
                   ADDP_ONLINE_SECRET_DIR=str(self.host.secrets), ADDP_TEST_GATE_TRACE=str(self.host.trace),
                   ADDP_TEST_BACKGROUND_PIDS=str(self.host.background_pids))
        self.host.fail_install(overrides.pop('ADDP_TEST_BROWSER_PREPARE_FAIL', '0') == '1')
        env.update(overrides)
        return subprocess.run(['bash', 'scripts/test/online-hosted-security-gate.sh'] + (['--check-only'] if check else []),
                              cwd=self.host.repository, env=env, capture_output=True, text=True, timeout=60)

    def test_admission_and_readiness_never_mutate_services(self):
        for values in ({'GITHUB_ACTIONS': 'false'}, {'RUNNER_OS': 'macOS'}, {'ADDP_ONLINE_HOSTED': '0'},
                       {'ONLINE_SUITE_INPUT': 'compose-public-origin'}):
            with self.subTest(values=values):
                result = self.run_gate(check=True, **values)
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse(self.host.trace.exists())
        result = self.run_gate(check=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(self.host.trace.exists())
        self.assertFalse(self.host.secrets.exists())

    def test_execution_graph_starts_peer_and_recovers_before_destruction(self):
        result = self.run_gate(ONLINE_SUITE_INPUT='graph-protection', ADDP_ONLINE_GRAPH_ENGINE='falkordb',
                               ADDP_ONLINE_GRAPH_CASE='execution-lifecycle')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        trace = self.host.trace.read_text()
        self.assertLess(trace.index('monitor-backend prepare-database'), trace.index('up -d --no-deps --wait monitor-backend'))
        for owner in ('standard', 'model', 'asset', 'quality'):
            self.assertNotIn(f'{owner}-backend prepare-database', trace)
        self.assertEqual(trace.count('graph-backend prepare-database'), 1)
        base_start = trace.index('up -d --no-deps --wait graph-backend\n')
        self.assertLess(trace.index('graph-backend prepare-database'), base_start)
        self.assertLess(base_start, trace.index('up -d --no-deps --wait graph-backend-peer'))
        self.assertIn('graph-case:execution-lifecycle', trace)
        self.assertLess(trace.index('execution-resume'), trace.index('down --remove-orphans --volumes'))
        self.assertIn('control_recovery=passed', (self.host.artifacts / 'execution-recovery.txt').read_text())
        self.assertFalse(self.host.secrets.exists())

    def test_cleanup_execution_starts_exact_ten_owners_without_peer(self):
        result = self.run_gate(ONLINE_SUITE_INPUT='cleanup-execution')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        trace = self.host.trace.read_text()
        self.assertLess(trace.index('monitor-backend prepare-database'), trace.index('up -d --no-deps --wait monitor-backend'))
        for owner in ('standard', 'model', 'asset', 'quality'):
            self.assertLess(trace.index(f'{owner}-backend prepare-database'), trace.index(f'up -d --no-deps --wait {owner}-backend'))
        for owner in ('meta','manager','transfer','develop','service','quality','graph','asset','model','standard'):
            self.assertEqual(trace.count('up -d --no-deps --wait ' + owner + '-backend'), 1)
        self.assertNotIn('up -d --no-deps --wait graph-backend-peer', trace)
        self.assertNotIn('security-fixture:', trace)
        self.assertNotIn('graph-fixture:', trace)
        self.assertIn('make:test-online ONLINE_SUITE=cleanup-execution', trace)
        self.assertIn(',console,system-frontend,nginx', trace)
        self.assertIn('up -d --no-deps --wait system-frontend', trace)
        self.assertIn('up -d --no-deps --wait nginx', trace)
        self.assertIn('chromium', trace)
        self.assertIn('docker:rm -fv registry', trace)
        self.assertLess(trace.index('execution-resume'), trace.index('down --remove-orphans --volumes'))
        self.assertIn('infra_cleanup=zero_residuals', (self.host.artifacts / 'summary.txt').read_text())

    def test_execution_recovery_scenario_and_residual_failures_still_destroy_and_fail(self):
        for flag in ('ADDP_TEST_RESUME_FAIL', 'ADDP_TEST_SUITE_FAIL', 'ADDP_TEST_RESIDUAL'):
            with self.subTest(flag=flag):
                result = self.run_gate(ONLINE_SUITE_INPUT='cleanup-execution', **{flag:'1'})
                self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                trace = self.host.trace.read_text()
                self.assertIn('execution-resume', trace)
                self.assertIn('down --remove-orphans --volumes', trace)
                self.assertIn('infra-down', trace)
                self.assertFalse(self.host.secrets.exists())
                self.assertIn('result=failed', (self.host.artifacts / 'summary.txt').read_text())
                for suffix in ('', '.down', '.containers'):
                    self.host.trace.with_name(self.host.trace.name + suffix).unlink(missing_ok=True)

    def test_graph_case_rejects_invalid_scope_before_any_host_operation(self):
        for case in ('', 'all', 'review', ' endpoint-geometry'):
            with self.subTest(case=case):
                result = self.run_gate(check=True, ONLINE_SUITE_INPUT='graph-protection', ADDP_ONLINE_GRAPH_ENGINE='falkordb', ADDP_ONLINE_GRAPH_CASE=case)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn('Unsupported Graph acceptance case', result.stderr)
                self.assertFalse(self.host.trace.exists())
                self.assertFalse(self.host.secrets.exists())

    def test_graph_endpoint_case_reaches_only_the_existing_isolated_owner_dispatcher(self):
        result = self.run_gate(ONLINE_SUITE_INPUT='graph-protection', ADDP_ONLINE_GRAPH_ENGINE='neo4j', ADDP_ONLINE_GRAPH_CASE='endpoint-geometry')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        trace = self.host.trace.read_text()
        self.assertIn('graph-case:endpoint-geometry', trace)
        self.assertIn('make:test-online ONLINE_SUITE=graph-protection', trace)
        self.assertIn('graph-fixture:stop', trace)
        self.assertNotIn('security-fixture:', trace)

    def test_graph_same_color_case_reaches_only_its_isolated_owner_and_cleans(self):
        result=self.run_gate(ONLINE_SUITE_INPUT='graph-protection',ADDP_ONLINE_GRAPH_ENGINE='neo4j',ADDP_ONLINE_GRAPH_CASE='endpoint-same-color')
        self.assertEqual(result.returncode,0,result.stdout+result.stderr)
        trace=self.host.trace.read_text()
        self.assertIn('graph-case:endpoint-same-color',trace)
        self.assertIn('make:test-online ONLINE_SUITE=graph-protection',trace)
        self.assertIn('graph-fixture:stop',trace)
        self.assertNotIn('security-fixture:',trace)

    def test_graph_profile_uses_only_its_synthetic_fixture_and_always_cleans(self):
        result = self.run_gate(ONLINE_SUITE_INPUT='graph-protection', ADDP_ONLINE_GRAPH_ENGINE='falkordb')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        trace = self.host.trace.read_text()
        self.assertIn('graph-fixture:start', trace)
        self.assertIn('graph-fixture:stop', trace)
        self.assertIn('make:test-online ONLINE_SUITE=graph-protection', trace)
        self.assertNotIn('security-fixture:', trace)
        self.assertNotIn('initialize', trace)
        self.assertIn('chromium', trace)
        self.assertLess(trace.index('chromium'), trace.index('make:test-online'))
        self.assertNotIn('start:', trace)
        self.assertIn('make:build BUILD_ARGS=--arch amd64 --services system-backend,gateway,meta-backend,meta-worker', trace)
        self.assertIn(',console,graph-frontend,develop-frontend,service-frontend,nginx', trace)
        self.assertIn('up -d --no-deps --wait service-frontend', trace)
        self.assertNotIn('--network-alias service-frontend', trace)
        self.assertIn('npm-ci', trace)
        self.assertIn('up -d --no-deps --wait graph-review-extractor', trace)
        self.assertIn('docker:exec graph-frontend sh -ec', trace)
        self.assertIn('docker:rm -fv addp-graph-online-upstreams', trace)
        self.assertIn('docker:rm -fv registry', trace)
        self.assertEqual(Path(str(self.host.trace) + '.containers').read_text(), '')
        self.assertLess(trace.index('down --remove-orphans --volumes'), trace.index('graph-fixture:stop'))

    def test_graph_neo4j_lifecycle_registers_independent_control_and_cleans_up(self):
        result = self.run_gate(ONLINE_SUITE_INPUT='graph-protection', ADDP_ONLINE_GRAPH_ENGINE='neo4j')
        self.assertEqual(result.returncode, 0, result.stderr)
        trace = self.host.trace.read_text()
        self.assertIn('graph-fixture:start', trace)
        self.assertIn('graph-fixture:stop', trace)
        self.assertIn('make:test-online ONLINE_SUITE=graph-protection', trace)

    def test_graph_rejects_missing_engine_before_host_operations(self):
        result = self.run_gate(ONLINE_SUITE_INPUT='graph-protection', ADDP_ONLINE_GRAPH_ENGINE='')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('requires ADDP_ONLINE_GRAPH_ENGINE', result.stderr)

    def test_graph_profile_failure_keeps_lifecycle_cleanup(self):
        result = self.run_gate(ONLINE_SUITE_INPUT='graph-protection', ADDP_ONLINE_GRAPH_ENGINE='falkordb', ADDP_TEST_SUITE_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('graph-fixture:stop', self.host.trace.read_text())

    def test_graph_build_failure_never_starts_app_or_browser_and_still_cleans(self):
        result = self.run_gate(ONLINE_SUITE_INPUT='graph-protection', ADDP_ONLINE_GRAPH_ENGINE='falkordb', ADDP_TEST_BUILD_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        self.assertNotIn('chromium', trace)
        self.assertNotIn('make:test-online', trace)
        self.assertNotIn('up -d --no-deps', trace)
        self.assertIn('down --remove-orphans --volumes', trace)
        self.assertIn('graph-fixture:stop', trace)

    def test_graph_refuses_preexisting_product_containers_before_mutation(self):
        for name in ('addp-graph-online-review-extractor', 'addp-graph-online-neo4j-review', 'addp-graph-online-neo4j', 'addp-graph-online-neo4j-control', 'registry', 'graph-frontend', 'develop-frontend', 'service-frontend', 'system-backend', 'addp-nginx'):
            with self.subTest(name=name):
                self.host.trace.unlink(missing_ok=True)
                result = self.run_gate(check=True, ONLINE_SUITE_INPUT='graph-protection', ADDP_ONLINE_GRAPH_ENGINE='falkordb', ADDP_TEST_EXISTING_CONTAINER=name)
                self.assertNotEqual(result.returncode, 0)
                trace = self.host.trace.read_text() if self.host.trace.exists() else ''
                self.assertNotIn('infra-up', trace)
                self.assertNotIn('up -d', trace)

    def test_graph_invalid_compose_stops_before_infra_and_builds(self):
        result = self.run_gate(ONLINE_SUITE_INPUT='graph-protection', ADDP_ONLINE_GRAPH_ENGINE='falkordb', ADDP_TEST_CONFIG_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        self.assertIn('config --quiet', trace)
        self.assertNotIn('infra-up', trace)
        self.assertNotIn('make:build', trace)

    def test_separate_engine_ids_and_preparation_tokens_do_not_leak_into_owner_suite(self):
        result = self.run_gate()
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        trace = self.host.trace.read_text()
        for target in ('-meta', '-security', '-manager', '-develop', '-service', '-transfer', '-graph', '-monitor'):
            self.assertIn('start:' + target, trace)
        self.assertIn('initialize', trace)
        self.assertLess(trace.index('go-workspace'), trace.index('start:-meta'))
        for owner in ('service', 'graph'):
            self.assertLess(trace.index(f'install:addp-{owner}:prepare-database'), trace.index('start:-meta'))
        self.assertLess(trace.index('install:addp-monitor:prepare-database'), trace.index('start:-monitor'))
        self.assertFalse((self.host.repository / 'go.work').exists())
        self.assertIn('chromium', trace)
        self.assertIn('make:test-online ONLINE_SUITE=security-mysql-owner-protection', trace)
        self.assertLess(trace.index('initialize'), trace.index('make:'))
        self.assertLess(trace.index('chromium'), trace.index('make:'))
        self.assertLess(trace.index('make:test-online'), trace.index('metadata-cleanup'))
        self.assertLess(trace.index('metadata-cleanup'), trace.index('application-stop'))
        self.assertLess(trace.index('application-stop'), trace.index('security-fixture:stop'))
        self.assertFalse(self.host.secrets.exists())
        self.assertIn('cleanup=passed', (self.host.artifacts / 'summary.txt').read_text())

    def test_metadata_cleanup_runs_after_initialization_or_suite_failure_and_failure_still_stops(self):
        for fault in ("ADDP_TEST_INITIALIZE_FAIL", "ADDP_TEST_SUITE_FAIL", "ADDP_TEST_METADATA_CLEANUP_FAIL"):
            with self.subTest(fault=fault):
                self.host.trace.unlink(missing_ok=True)
                result = self.run_gate(**{fault: "1"})
                self.assertNotEqual(result.returncode, 0)
                trace = self.host.trace.read_text()
                self.assertIn("metadata-cleanup", trace)
                self.assertLess(trace.index("metadata-cleanup"), trace.index("application-stop"))
                self.assertIn("security-fixture:stop", trace)
                self.assertFalse(self.host.secrets.exists())
                summary = (self.host.artifacts / "summary.txt").read_text()
                self.assertIn("result=failed", summary)
                self.assertIn("cleanup=" + ("failed" if fault == "ADDP_TEST_METADATA_CLEANUP_FAIL" else "passed"), summary)

    def test_system_has_independent_meta_fact_credentials_before_any_application_start(self):
        self.host._write_repository_script('scripts/dev/start.sh', '''
            #!/usr/bin/env bash
            set -euo pipefail
            [[ "${SYSTEM_SERVICE_CLIENT_SECRET:-}" =~ ^[a-f0-9]{64}$ ]] || exit 2
            for credential in META_SERVICE_CLIENT_SECRET SECURITY_SERVICE_CLIENT_SECRET; do
              [ "$SYSTEM_SERVICE_CLIENT_SECRET" != "${!credential:-}" ] || exit 2
            done
            echo "start:$*" >> "$ADDP_TEST_GATE_TRACE"
        ''')
        subprocess.run(['git', 'add', 'scripts/dev/start.sh'], cwd=self.host.repository, check=True)
        subprocess.run(['git', 'commit', '-qm', 'verify independent System credential'], cwd=self.host.repository, check=True)
        for suite in ('security-mysql-owner-protection', 'security-plaintext-access'):
            with self.subTest(suite=suite):
                self.host.trace.unlink(missing_ok=True)
                result = self.run_gate(ONLINE_SUITE_INPUT=suite)
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                trace = self.host.trace.read_text()
                self.assertIn('start:-meta', trace)
                self.assertIn('make:test-online ONLINE_SUITE=' + suite, trace)
                self.assertFalse(self.host.secrets.exists())
                self.assertIn('cleanup=passed', (self.host.artifacts / 'summary.txt').read_text())

    def test_plaintext_suite_reuses_hosted_lifecycle_with_two_users_and_browser_setup(self):
        result = self.run_gate(ONLINE_SUITE_INPUT='security-plaintext-access')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        trace = self.host.trace.read_text()
        self.assertIn('initialize-plaintext', trace)
        self.assertIn('make:test-online ONLINE_SUITE=security-plaintext-access', trace)
        self.assertIn('chromium', trace)
        self.assertLess(trace.index('initialize-plaintext'), trace.index('make:'))
        self.assertFalse(self.host.secrets.exists())
        self.assertIn('cleanup=passed', (self.host.artifacts / 'summary.txt').read_text())

    def test_plaintext_initialization_failure_cleans_up_before_scenario(self):
        result = self.run_gate(ONLINE_SUITE_INPUT='security-plaintext-access', ADDP_TEST_INITIALIZE_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        self.assertNotIn('make:', trace)
        self.assertIn('application-stop', trace)
        self.assertIn('security-fixture:stop', trace)
        self.assertIn('infra-down', trace)
        self.assertFalse(self.host.secrets.exists())

    def test_failures_destroy_owned_resources(self):
        for key in ('ADDP_TEST_FIXTURE_FAIL', 'ADDP_TEST_BROWSER_PREPARE_FAIL', 'ADDP_TEST_INITIALIZE_FAIL', 'ADDP_TEST_SUITE_FAIL'):
            with self.subTest(stage=key):
                # Each case needs a fresh external secret and evidence directory.
                shutil.rmtree(self.host.artifacts, ignore_errors=True)
                self.host.trace.unlink(missing_ok=True)
                result = self.run_gate(**{key: '1'})
                self.assertNotEqual(result.returncode, 0)
                trace = self.host.trace.read_text()
                self.assertIn('security-fixture:stop', trace)
                self.assertIn('infra-down', trace)
                self.assertFalse(self.host.secrets.exists())
                if key == 'ADDP_TEST_FIXTURE_FAIL':
                    self.assertNotIn('start:-meta', trace)
                else:
                    self.assertIn('application-stop', trace)
                self.assertIn('result=failed', (self.host.artifacts / 'summary.txt').read_text())

    def test_workspace_failure_does_not_start_infra_or_application_and_removes_credentials(self):
        result = self.run_gate(ADDP_TEST_WORKSPACE_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(self.host.trace.exists())
        self.assertFalse(self.host.secrets.exists())
        summary = (self.host.artifacts / 'summary.txt').read_text()
        self.assertIn('cleanup=passed', summary)
        self.assertIn('infra_cleanup=not_started', summary)


if __name__ == '__main__':
    unittest.main()
