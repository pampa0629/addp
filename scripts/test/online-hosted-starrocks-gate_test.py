from importlib import import_module
import os
from pathlib import Path
import shutil
import subprocess
import sys
from unittest.mock import patch

HIGHGO=import_module('scripts.test.online-hosted-highgo-gate_test')
ROOT=Path(__file__).resolve().parents[2]


class HostedStarRocksTest(HIGHGO.HostedHighGoTest):
    """Reuse the existing disposable Hosted harness, with StarRocks-only wiring."""
    def setUp(self):
        super().setUp()
        shutil.copyfile(ROOT/'scripts/test/online-hosted-analytic-sql-gate.sh',self.host.repository/'scripts/test/online-hosted-analytic-sql-gate.sh')
        self.host._write_repository_script('business/starrocks/admission.py','''
            import os,sys
            assert os.environ['ADDP_STARROCKS_ADMISSION_DIR']==os.environ['ADDP_ONLINE_SECRET_DIR']
            with open(os.environ['ADDP_TEST_GATE_TRACE'],'a') as trace:trace.write('starrocks-fixture:'+sys.argv[1]+'\\n')
            if os.environ.get('ADDP_TEST_FIXTURE_FAIL')==sys.argv[1]:sys.exit(1)
        ''')
        # Retain the shared identity fixture while enforcing the existing
        # System-owned readiness observation before any consumer is exported.
        identity=(self.host.bin/'go').read_text()
        self.host._executable('go',identity.replace('previous=', '''
            [[ "$*" == *'--wait-protection-owners manager,develop'* ]] || exit 1
            [ "${ADDP_TEST_PROTECTION_WAIT_FAIL:-0}" != 1 ] || exit 1
            previous=''',1))
        self.host._executable('make','''
            #!/usr/bin/env bash
            echo "make:$*" >> "$ADDP_TEST_GATE_TRACE"
            [ "$ADDP_ONLINE_CONSUMER_ENGINE_ID" = 17 ] &&
              [ "$SECURITY_URL" = http://127.0.0.1:8194 ] &&
              [ "$DEVELOP_URL" = http://127.0.0.1:8185 ] &&
              [ "$ADDP_ONLINE_TEST_USER_USERNAME" = external-online-consumer ] &&
              [ -z "${ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN:-}" ] &&
              [ -z "${ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN:-}" ] || exit 1
            [ "${ADDP_TEST_SUITE_FAIL:-0}" != 1 ]
        ''')
        for engine in ('doris', 'clickhouse', 'oracle'):
            self.host._write_repository_script(f'scripts/test/common-{engine}-decimal-gate.sh', f"""
                #!/usr/bin/env bash
                echo "{engine}-fixture:$1" >> "$ADDP_TEST_GATE_TRACE"
                [ "${{ADDP_TEST_FIXTURE_FAIL:-}}" != "$1" ]
            """)
        self.host._write_repository_script('scripts/lib/opengauss-official-media.sh',
            'OPENGAUSS_OFFICIAL_IMAGE=opengauss:6.0.6')
        self.host._write_repository_script('business/scripts/online-opengauss-consumer-fixture.sh', """
            set -e
            [ "$ONLINE_SUITE" = opengauss-source-grants ]
            [ "$ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE" = "$ADDP_ONLINE_SECRET_DIR/opengauss-engine.json" ]
            echo "opengauss-fixture:$1" >> "$ADDP_TEST_GATE_TRACE"
            [ "${ADDP_TEST_FIXTURE_FAIL:-}" != "$1" ]
        """)
        self.host._write_repository_script('scripts/test/readonly-sql-consumer-flow-online.py', """
            import os,sys
            from pathlib import Path
            operation=sys.argv[-1]
            with open(os.environ['ADDP_TEST_GATE_TRACE'],'a') as trace:trace.write('readonly:'+operation+'\\n')
            if operation=='verify-revoked':
                assert not os.environ.get('ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN')
            else:
                assert os.environ['ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN']=='source-token'
            if operation=='prepare': Path(os.environ['ADDP_ONLINE_SECRET_DIR'],'readonly-sql-grants.json').write_text('[]')
            if os.environ.get('ADDP_TEST_READONLY_FAIL')==operation:sys.exit(1)
        """)
        subprocess.run(['git','add','.'],cwd=self.host.repository,check=True)
        subprocess.run(['git','commit','-qm','starrocks gate fixture'],cwd=self.host.repository,check=True)

    def run_gate(self,check=False,**overrides):
        environment={**os.environ,'PATH':f'{self.host.bin}:{os.environ["PATH"]}',
            'PYTHONDONTWRITEBYTECODE':'1','GITHUB_ACTIONS':'true','RUNNER_OS':'Linux','RUNNER_TEMP':str(self.host.root),
            'ADDP_ONLINE_HOST':'1','ADDP_ONLINE_HOSTED':'1','ONLINE_SUITE_INPUT':'starrocks-consumer-flow',
            'ADDP_ONLINE_ARTIFACT_DIR':str(self.host.artifacts),'ADDP_ONLINE_SECRET_DIR':str(self.host.secrets),
            'ADDP_TEST_GATE_TRACE':str(self.host.trace),'ADDP_TEST_BACKGROUND_PIDS':str(self.host.background_pids),**overrides}
        return subprocess.run(['bash','scripts/test/online-hosted-analytic-sql-gate.sh']+(['--check-only'] if check else []),cwd=self.host.repository,env=environment,capture_output=True,text=True,timeout=20)

    def test_success_registers_two_engines_and_checks_native_then_cleans_everything(self):
        # Override the inherited two-engine case: StarRocks admits only reads.
        result=self.run_gate()
        self.assertEqual(result.returncode,0,result.stderr+result.stdout)
        trace=self.host.trace.read_text()
        order=['infra-up','starrocks-fixture:start','starrocks-fixture:persistence','start:-security','start:-manager','start:-develop','--suite starrocks-consumer-flow',
            '--wait-protection-owners manager,develop',
            'register:starrocks-engine.json','readonly:prepare','make:test-online ONLINE_SUITE=starrocks-consumer-flow',
            'readonly:cleanup','readonly:verify-revoked','application-stop','starrocks-fixture:stop','infra-down']
        positions=[trace.index(step) for step in order]
        self.assertEqual(positions,sorted(positions))
        self.assertEqual(trace.count('register:'),1)
        self.assertNotIn('start:-transfer',trace)
        self.assertFalse(self.host.secrets.exists())
        self.assertIn('infra_cleanup=zero_residuals',(self.host.artifacts/'summary.txt').read_text())

    def test_analytical_fixtures_reuse_identity_revocation_and_cleanup(self):
        for engine in ('doris', 'clickhouse', 'oracle'):
            for failure in ('', 'online-start'):
                with self.subTest(engine=engine, failure=failure):
                    self.host.trace.unlink(missing_ok=True)
                    suite = f'{engine}-consumer-flow'
                    result = self.run_gate(ONLINE_SUITE_INPUT=suite, ADDP_TEST_FIXTURE_FAIL=failure)
                    trace = self.host.trace.read_text()
                    self.assertEqual(result.returncode == 0, not failure, result.stderr + result.stdout)
                    self.assertIn(f'{engine}-fixture:online-stop', trace)
                    self.assertIn('infra-down', trace)
                    self.assertFalse(self.host.secrets.exists())
                    self.assertNotIn('starrocks-fixture:', trace)
                    if failure:
                        self.assertNotIn('register:', trace)
                    else:
                        steps = [f'{engine}-fixture:online-start', f'--suite {suite}',
                                 f'register:{engine}-engine.json', 'readonly:prepare',
                                 f'make:test-online ONLINE_SUITE={suite}',
                                 'readonly:cleanup', 'readonly:verify-revoked', f'{engine}-fixture:online-stop']
                        self.assertEqual([trace.index(step) for step in steps],
                                         sorted(trace.index(step) for step in steps))

    def test_failure_at_each_owned_stage_still_cleans_platform_and_fixture(self):
        for flags in ({'ADDP_TEST_FIXTURE_FAIL':'start'},{'ADDP_TEST_FIXTURE_FAIL':'persistence'},{'ADDP_TEST_IDENTITY_FAIL':'1'},
                      {'ADDP_TEST_PROTECTION_WAIT_FAIL':'1'},
                      {'ADDP_TEST_REGISTRATION_FAIL':'1'},{'ADDP_TEST_SUITE_FAIL':'1'}):
            with self.subTest(flags=flags):
                self.host.trace.unlink(missing_ok=True)
                result=self.run_gate(**flags)
                self.assertNotEqual(result.returncode,0)
                trace=self.host.trace.read_text()
                self.assertIn('starrocks-fixture:stop',trace)
                self.assertIn('infra-down',trace)
                self.assertFalse(self.host.secrets.exists())
                if flags.get('ADDP_TEST_PROTECTION_WAIT_FAIL')=='1':
                    self.assertNotIn('register:',trace)
                    self.assertNotIn('make:test-online',trace)

    def test_preparation_or_revocation_failure_still_cleans_owned_services(self):
        for failure in ('prepare','cleanup'):
            self.host.trace.unlink(missing_ok=True)
            result=self.run_gate(ADDP_TEST_READONLY_FAIL=failure)
            self.assertNotEqual(result.returncode,0,result.stderr+result.stdout)
            trace=self.host.trace.read_text()
            self.assertLess(trace.index('readonly:cleanup'),trace.index('application-stop'))
            self.assertIn('infra-down',trace)
            self.assertFalse(self.host.secrets.exists())


    def test_opengauss_uses_official_fixture_and_releases_its_grants_before_replay(self):
        for failed in (False, True):
            self.host.trace.unlink(missing_ok=True)
            result = self.run_gate(ONLINE_SUITE_INPUT='opengauss-source-grants',
                                   ADDP_TEST_SUITE_FAIL=str(int(failed)))
            self.assertEqual(result.returncode, int(failed), result.stderr + result.stdout)
            trace = self.host.trace.read_text()
            self.assertNotIn('start:-transfer', trace)
            order = ['opengauss-fixture:start', '--suite opengauss-source-grants',
                     'register:opengauss-engine.json', 'readonly:prepare', 'make:test-online',
                     'readonly:cleanup']
            if not failed:
                order.append('readonly:verify-revoked')
            order.extend(['application-stop', 'opengauss-fixture:stop', 'infra-down'])
            self.assertEqual(sorted(map(trace.index, order)), list(map(trace.index, order)))
            self.assertEqual(trace.count('readonly:cleanup'), 1)
            self.assertEqual('readonly:verify-revoked' in trace, not failed)
            self.assertFalse(self.host.secrets.exists())
            summary = dict(line.split('=', 1) for line in (self.host.artifacts/'summary.txt').read_text().splitlines())
            self.assertEqual(summary['result'], 'failed' if failed else 'passed')
            self.assertEqual(summary['cleanup'], 'passed')
            self.assertEqual(summary['infra_cleanup'], 'zero_residuals')

    def test_opengauss_reports_actual_fixture_stop_failure(self):
        result = self.run_gate(ONLINE_SUITE_INPUT='opengauss-source-grants', ADDP_TEST_FIXTURE_FAIL='stop')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('Hosted cleanup failed: fixture', result.stderr)
        self.assertIn('\ncleanup=failed\n', (self.host.artifacts/'summary.txt').read_text())

    def test_trino_single_file_probes_start_without_repository(self):
        # Both containers mount this file alone at /probe.py. Stop at the first
        # external operation without binding a port or launching Go binaries.
        directory = self.host.repository
        shutil.copyfile(ROOT / 'scripts/test/trino-admission.py', directory / 'probe.py')
        entry = """
from pathlib import Path
import sys
from unittest.mock import patch
source = compile(Path('probe.py').read_bytes(), '/probe.py', 'exec')
sys.argv[0] = '/probe.py'
class Started(Exception):
    pass
target = 'http.server.ThreadingHTTPServer' if sys.argv[1] == '--policy' else 'subprocess.Popen'
with patch(target, side_effect=Started) as startup:
    try:
        exec(source, {'__name__': '__main__', '__file__': '/probe.py'})
    except Started:
        pass
    startup.assert_called_once()
"""
        for mode in ('--policy', '--develop-authority'):
            with self.subTest(mode=mode):
                result = subprocess.run([sys.executable, '-I', '-c', entry, mode], cwd=directory,
                                        capture_output=True, text=True, timeout=10)
                self.assertEqual(result.returncode, 0, result.stderr)

    def test_trino_worker_configuration_keeps_the_coordinator_key_private(self):
        trino = import_module('scripts.test.trino-admission')
        directory = self.host.repository
        probe = trino.Probe(directory, self.host.artifacts)
        probe.configure()
        trino.configure_tls(directory, '172.20.0.1', 8444)
        spec = {'services': {}}
        trino.configure_online_worker(directory, spec)
        coordinator = dict(line.split('=', 1) for line in (directory / 'config.properties').read_text().splitlines())
        worker = dict(line.split('=', 1) for line in (directory / 'worker.properties').read_text().splitlines())
        self.assertEqual(coordinator['node-scheduler.include-coordinator'], 'false')
        self.assertEqual(coordinator['query-manager.required-workers-max-wait'], '8s')
        self.assertNotIn('query-manager.required-workers-max-wait', worker)
        self.assertEqual(worker['coordinator'], 'false')
        self.assertEqual(worker['discovery.uri'], 'http://business-trino:8080')
        self.assertEqual(worker['internal-communication.shared-secret'], coordinator['internal-communication.shared-secret'])
        self.assertFalse(any(key.startswith('http-server.https.') for key in worker))
        self.assertNotIn('key-store', (directory / 'worker-access-control.properties').read_text())
        definition = spec['services']['trino-worker']
        self.assertEqual(definition['image'], 'addp/business-trino:484')
        self.assertNotIn('ports', definition)
        self.assertTrue(all(mount.endswith(':ro') for mount in definition['volumes']))
        self.assertFalse(any('coordinator.p12' in mount for mount in definition['volumes']))

    def test_trino_worker_lifecycle_waits_for_coordinator_observation(self):
        trino = import_module('scripts.test.trino-admission')
        probe = trino.Probe(self.host.repository, self.host.artifacts)
        with patch.object(trino.subprocess, 'check_output', side_effect=['1', '1', '0', '0', '1']) as read:
            for expected, calls in [(1, 1), (0, 3), (1, 5)]:
                observation = trino.wait_for_active_workers(probe, 'coordinator-id', expected)
                self.assertEqual(observation['count'], expected)
                self.assertEqual(read.call_count, calls)
        with patch.object(trino.subprocess, 'check_output', return_value=''):
            with self.assertRaises(ValueError):
                trino.wait_for_active_workers(probe, 'coordinator-id', 0)

    def test_trino_browser_uses_only_consumer_after_prepare_and_revocation(self):
        self.host._write_repository_script('scripts/test/trino-admission.py', """
            import os,sys
            from pathlib import Path
            operation=sys.argv[-1]
            directory=Path(os.environ['ADDP_ONLINE_SECRET_DIR'],'trino')
            with open(os.environ['ADDP_TEST_GATE_TRACE'],'a') as trace:trace.write('trino:'+operation+'\\n')
            if operation=='start':
                directory.mkdir()
                (directory/'callback-listen').write_text('172.20.0.1:8444')
            if operation in ('prepare','cleanup','revoke','approve-rotation','advance-source-version','approve-source-version'):
                assert os.environ['ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN']=='source-token'
                assert os.environ['ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN']=='provisioner-token'
            if operation=='prepare':
                (directory/'grants.json').write_text('[]')
            if operation in ('rotate','rotation-blocked','rotation-recovered','denied',
                             'stop-worker','worker-unavailable','rejoin-worker','worker-recovered',
                             'source-binding-stale','source-binding-recovered'):
                assert 'ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN' not in os.environ
                assert 'ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN' not in os.environ
                assert os.environ['ADDP_ONLINE_TEST_USER_USERNAME']=='external-online-consumer'
            if operation=='rotation-blocked' and os.environ.get('ADDP_TEST_SUITE_FAIL')=='rotation':
                sys.exit(1)
            if operation=='worker-unavailable' and os.environ.get('ADDP_TEST_SUITE_FAIL')=='worker':
                sys.exit(1)
            if operation=='source-binding-stale' and os.environ.get('ADDP_TEST_SUITE_FAIL')=='stale':
                sys.exit(1)
        """)
        self.host._executable('make', '''
            #!/usr/bin/env bash
            echo "make:$*" >> "$ADDP_TEST_GATE_TRACE"
            [ "$DEVELOP_TRINO_CALLBACK_LISTEN" = 172.20.0.1:8444 ] &&
              [ "$ADDP_ONLINE_TEST_USER_USERNAME" = external-online-consumer ] &&
              [ -z "${ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN:-}" ] &&
              [ -z "${ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN:-}" ] || exit 1
            [ "${ADDP_TEST_SUITE_FAIL:-}" != baseline ]
        ''')
        subprocess.run(['git','add','.'],cwd=self.host.repository,check=True)
        subprocess.run(['git','commit','-qm','trino gate fixture'],cwd=self.host.repository,check=True)
        for failure in ('', 'baseline', 'rotation', 'worker', 'stale'):
            self.host.trace.unlink(missing_ok=True)
            result=self.run_gate(ONLINE_SUITE_INPUT='trino-consumer-flow', ADDP_TEST_SUITE_FAIL=failure)
            self.assertEqual(result.returncode == 0, not failure, result.stderr+result.stdout)
            trace=self.host.trace.read_text()
            order=['trino:start','start:-develop','--suite trino-consumer-flow','trino:prepare',
                   'make:test-online ONLINE_SUITE=trino-consumer-flow']
            if failure != 'baseline':
                order.extend(('trino:rotate','trino:rotation-blocked'))
            if failure in ('', 'worker', 'stale'):
                order.extend(('trino:approve-rotation','trino:rotation-recovered','trino:stop-worker','trino:worker-unavailable'))
            else:
                if failure == 'baseline':
                    self.assertNotIn('trino:rotate', trace)
                self.assertNotIn('trino:approve-rotation', trace)
            if failure in ('', 'worker', 'stale'):
                order.extend(('trino:rejoin-worker','trino:worker-recovered','trino:advance-source-version','trino:source-binding-stale'))
            else:
                self.assertNotIn('trino:rejoin-worker', trace)
            if failure in ('', 'worker'):
                order.extend(('trino:approve-source-version','trino:source-binding-recovered','trino:revoke','trino:denied'))
            else:
                self.assertNotIn('trino:approve-source-version', trace)
                self.assertNotIn('trino:denied', trace)
            order.extend(('trino:cleanup','application-stop','trino:stop','infra-down'))
            positions = [trace.index(step + '\n' if step.startswith('trino:') else step) for step in order]
            self.assertEqual(positions, sorted(positions))
            self.assertFalse(self.host.secrets.exists())
            summary = dict(line.split('=', 1) for line in (self.host.artifacts/'summary.txt').read_text().splitlines())
            self.assertEqual(summary['result'], 'failed' if failure else 'passed')
            self.assertEqual(summary['cleanup'], 'passed')
            self.assertEqual(summary['infra_cleanup'], 'zero_residuals')
