from importlib import import_module
import os
from pathlib import Path
import shutil
import subprocess
import unittest

SUPPORT = import_module('scripts.test.online-hosted-opengauss-gate_test')
ROOT = Path(__file__).resolve().parents[2]


class HostedHighGoTest(unittest.TestCase):
    def setUp(self):
        self.host = SUPPORT.OnlineHostedOpenGaussGateTest()
        self.host.setUp()
        self.host.prepare_run_fixture()
        shutil.copyfile(ROOT / 'scripts/test/online-hosted-highgo-gate.sh', self.host.repository / 'scripts/test/online-hosted-highgo-gate.sh')
        self.host._write_repository_script('business/scripts/online-highgo-consumer-fixture.py', '''
            import os, sys
            from pathlib import Path
            with open(os.environ['ADDP_TEST_GATE_TRACE'], 'a') as trace:
                trace.write('highgo-fixture:' + sys.argv[1] + '\\n')
            if os.environ.get('ADDP_TEST_FIXTURE_FAIL') == sys.argv[1]: sys.exit(1)
        ''')
        self.host._executable('go', '''
            #!/usr/bin/env bash
            echo "identity:$*" >> "$ADDP_TEST_GATE_TRACE"
            [ "${ADDP_TEST_IDENTITY_FAIL:-0}" != 1 ] || exit 1
            previous=
            for argument in "$@"; do
              if [ "$previous" = --output ]; then
                cat > "$argument" <<'EOF'
            export ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN=provisioner-token
            export ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN=source-token
            export ADDP_ONLINE_TEST_TENANT_ID=2
            export ADDP_ONLINE_TEST_USER_ACCESS_TOKEN=consumer-token
            export ADDP_ONLINE_TEST_USER_USERNAME=external-online-consumer
            export ADDP_ONLINE_TEST_USER_PASSWORD=consumer-password
            EOF
                exit 0
              fi
              previous=$argument
            done
            exit 2
        ''')
        self.host._write_repository_script('scripts/test/online-engine-registration.py', '''
            import os, sys
            from pathlib import Path
            name = Path(sys.argv[2]).name
            with open(os.environ['ADDP_TEST_GATE_TRACE'], 'a') as trace:
                trace.write('register:' + name + '\\n')
            if os.environ.get('ADDP_TEST_REGISTRATION_FAIL') == '1': sys.exit(1)
            assert os.environ['ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN'] == 'provisioner-token'
            identifier = 18 if name == 'highgo-pg-engine.json' else 17
            Path(sys.argv[-1]).write_text(f'export ADDP_ONLINE_CONSUMER_ENGINE_ID={identifier}\\n')
        ''')
        self.host._executable('make', '''
            #!/usr/bin/env bash
            echo "make:$*" >> "$ADDP_TEST_GATE_TRACE"
            [ "$ADDP_ONLINE_HIGHGO_ENGINE_ID" = 17 ] &&
              [ "$ADDP_ONLINE_TEST_USER_USERNAME" = external-online-consumer ] &&
              [ -z "${ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN:-}" ] || exit 1
            if [ "$ADDP_ONLINE_HIGHGO_CASE" != business ]; then
              [ -z "${ADDP_ONLINE_HIGHGO_PG_ENGINE_ID:-}" ] &&
                [ -z "${ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN:-}" ] || exit 1
            else
              [ "$ADDP_ONLINE_HIGHGO_PG_ENGINE_ID" = 18 ] &&
                [ -z "${ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN:-}" ] || exit 1
            fi
            [ "${ADDP_TEST_SUITE_FAIL:-0}" != 1 ]
        ''')
        self.host._write_repository_script('scripts/test/highgo-sql-timeout-online.py', '''
            import os, sys
            from pathlib import Path
            with open(os.environ['ADDP_TEST_GATE_TRACE'], 'a') as trace:
                trace.write('timeout:' + sys.argv[1] + '\\n')
            assert os.environ['ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN'] == 'source-token'
            if sys.argv[1] == 'prepare':
                Path(os.environ['ADDP_ONLINE_SECRET_DIR'], 'highgo-timeout-grant.json').write_text('{}')
            if os.environ.get('ADDP_TEST_TIMEOUT_FAIL') == sys.argv[1]: sys.exit(1)
        ''')
        self.host._write_repository_script('scripts/test/highgo-consumer-flow-online.py', """
            import os, sys
            from pathlib import Path
            with open(os.environ['ADDP_TEST_GATE_TRACE'], 'a') as trace:
                trace.write('business:' + sys.argv[1] + '\\n')
            assert os.environ['ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN'] == 'source-token'
            if sys.argv[1] == 'prepare':
                Path(os.environ['ADDP_ONLINE_SECRET_DIR'], 'highgo-business-grants.json').write_text('[]')
            if os.environ.get('ADDP_TEST_BUSINESS_FAIL') == sys.argv[1]: sys.exit(1)
        """)
        self.host._write_repository_script('scripts/test/readonly-sql-consumer-flow-online.py', """
            import os, sys
            from pathlib import Path
            operation = sys.argv[-1]
            assert sys.argv[1:3] == ['--engine-type', 'highgo']
            with open(os.environ['ADDP_TEST_GATE_TRACE'], 'a') as trace:
                trace.write('source-grants:' + operation + '\\n')
            if operation == 'verify-revoked':
                assert not os.environ.get('ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN')
                assert not os.environ.get('ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN')
            else:
                assert os.environ['ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN'] == 'source-token'
            if operation == 'prepare':
                Path(os.environ['ADDP_ONLINE_SECRET_DIR'], 'readonly-sql-grants.json').write_text('[]')
        """)
        self.host._executable('npm', '#!/usr/bin/env bash\necho "browser-install" >> "$ADDP_TEST_GATE_TRACE"\n')
        subprocess.run(['git', 'add', '.'], cwd=self.host.repository, check=True)
        subprocess.run(['git', 'commit', '-qm', 'highgo gate fixture'], cwd=self.host.repository, check=True)

    def tearDown(self):
        self.host.tearDown()

    def run_gate(self, check=False, **overrides):
        env = dict(os.environ, PATH=f'{self.host.bin}:{os.environ["PATH"]}',
                   PYTHONDONTWRITEBYTECODE='1',
                   GITHUB_ACTIONS='true', RUNNER_OS='Linux', RUNNER_TEMP=str(self.host.root),
                   ADDP_ONLINE_HOST='1', ADDP_ONLINE_HOSTED='1', ONLINE_SUITE_INPUT='highgo-consumer-flow',
                   ADDP_ONLINE_ARTIFACT_DIR=str(self.host.artifacts), ADDP_ONLINE_SECRET_DIR=str(self.host.secrets),
                   ADDP_TEST_GATE_TRACE=str(self.host.trace), ADDP_TEST_BACKGROUND_PIDS=str(self.host.background_pids))
        env.update(overrides)
        return subprocess.run(['bash', 'scripts/test/online-hosted-highgo-gate.sh'] + (['--check-only'] if check else []),
                              cwd=self.host.repository, env=env, capture_output=True, text=True, timeout=20)

    def test_preflight_is_read_only_and_rejects_personal_and_wrong_profile(self):
        result = self.run_gate(check=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(self.host.trace.exists())
        self.assertFalse(self.host.secrets.exists())
        for flags in ({'ADDP_ONLINE_HOSTED': '0'}, {'GITHUB_ACTIONS': 'false'},
                      {'ONLINE_SUITE_INPUT': 'redis-consumer-flow'}, {'ADDP_TEST_UNAME_M': 'aarch64'}):
            result = self.run_gate(check=True, **flags)
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse(self.host.trace.exists())

    def test_success_registers_two_engines_and_checks_native_then_cleans_everything(self):
        result = self.run_gate()
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        trace = self.host.trace.read_text()
        order = ['infra-up', 'highgo-fixture:start', 'start:-transfer', 'start:-manager', '--suite highgo-consumer-flow',
                 'register:highgo-engine.json', 'register:highgo-pg-engine.json', 'make:test-online ONLINE_SUITE=highgo-consumer-flow',
                 'highgo-fixture:verify', 'business:cleanup', 'application-stop', 'highgo-fixture:stop', 'infra-down']
        indexes = [trace.index(step) for step in order]
        self.assertEqual(indexes, sorted(indexes))
        self.assertFalse(self.host.secrets.exists())
        self.assertIn('infra_cleanup=zero_residuals', (self.host.artifacts / 'summary.txt').read_text())

    def test_failure_at_each_owned_stage_still_cleans_platform_and_fixture(self):
        for flags in ({'ADDP_TEST_FIXTURE_FAIL': 'start'}, {'ADDP_TEST_IDENTITY_FAIL': '1'},
                      {'ADDP_TEST_REGISTRATION_FAIL': '1'}, {'ADDP_TEST_SUITE_FAIL': '1'}, {'ADDP_TEST_FIXTURE_FAIL': 'verify'}):
            with self.subTest(flags=flags):
                self.host.trace.unlink(missing_ok=True)
                result = self.run_gate(**flags)
                self.assertNotEqual(result.returncode, 0)
                trace = self.host.trace.read_text()
                self.assertIn('highgo-fixture:stop', trace)
                self.assertIn('infra-down', trace)
                self.assertFalse(self.host.secrets.exists())

class HostedHighGoTimeoutTest(unittest.TestCase):
    # These HighGo-only cases must not propagate to other suites which reuse
    # HostedHighGoTest as their lifecycle harness.
    setUp = HostedHighGoTest.setUp
    tearDown = HostedHighGoTest.tearDown
    run_gate = HostedHighGoTest.run_gate

    def test_business_preparation_and_cleanup_failures_preserve_pre_stop_revocation(self):
        for failure in ('prepare', 'cleanup'):
            self.host.trace.unlink(missing_ok=True)
            result = self.run_gate(ADDP_TEST_BUSINESS_FAIL=failure)
            self.assertNotEqual(result.returncode, 0)
            trace = self.host.trace.read_text()
            self.assertLess(trace.index('business:cleanup'), trace.index('application-stop'))
            self.assertIn('highgo-fixture:stop', trace)
            self.assertFalse(self.host.secrets.exists())

    def test_timeout_preflight_rejects_unknown_scope_without_mutation(self):
        result = self.run_gate(check=True, ADDP_ONLINE_HIGHGO_CASE='unknown')
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(self.host.trace.exists())
        self.assertFalse(self.host.secrets.exists())

    def test_timeout_case_has_only_highgo_query_services_and_pre_stop_revocation(self):
        result = self.run_gate(ADDP_ONLINE_HIGHGO_CASE='sql-timeout')
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        trace = self.host.trace.read_text()
        self.assertNotIn('highgo-pg-engine.json', trace)
        self.assertNotIn('start:-transfer', trace)
        self.assertIn('start:-develop', trace)
        self.assertIn('--wait-protection-owners manager,develop', trace)
        order = ['register:highgo-engine.json', 'timeout:prepare', 'make:test-online',
                 'highgo-fixture:verify', 'timeout:cleanup', 'application-stop', 'highgo-fixture:stop']
        self.assertEqual([trace.index(step) for step in order], sorted(trace.index(step) for step in order))
        self.assertFalse(self.host.secrets.exists())

    def test_timeout_failure_still_revokes_before_stopping_owned_services(self):
        for failure in ('prepare', 'suite', 'cleanup'):
            self.host.trace.unlink(missing_ok=True)
            flags = {'ADDP_TEST_SUITE_FAIL': '1'} if failure == 'suite' else {'ADDP_TEST_TIMEOUT_FAIL': failure}
            result = self.run_gate(ADDP_ONLINE_HIGHGO_CASE='sql-timeout', **flags)
            self.assertNotEqual(result.returncode, 0)
            trace = self.host.trace.read_text()
            self.assertLess(trace.index('timeout:cleanup'), trace.index('application-stop'))
            self.assertIn('highgo-fixture:stop', trace)
            self.assertFalse(self.host.secrets.exists())


if __name__ == '__main__':
    unittest.main()


    def test_source_grants_revokes_before_replay_and_on_failure(self):
        for failed in (False, True):
            self.host.trace.unlink(missing_ok=True)
            result = self.run_gate(ADDP_ONLINE_HIGHGO_CASE='source-grants', ADDP_TEST_SUITE_FAIL=str(int(failed)))
            self.assertEqual(result.returncode, int(failed), result.stderr + result.stdout)
            trace = self.host.trace.read_text()
            self.assertNotIn('browser-install', trace)
            self.assertNotIn('highgo-pg-engine.json', trace)
            self.assertNotIn('start:-transfer', trace)
            self.assertIn('start:-develop', trace)
            order = ['source-grants:prepare', 'make:test-online', 'source-grants:cleanup']
            if not failed:
                order.append('source-grants:verify-revoked')
            order.extend(['application-stop', 'highgo-fixture:stop', 'infra-down'])
            self.assertEqual(sorted(map(trace.index, order)), list(map(trace.index, order)))
            self.assertEqual(trace.count('source-grants:cleanup'), 1)
            self.assertEqual('source-grants:verify-revoked' in trace, not failed)
            self.assertFalse(self.host.secrets.exists())
