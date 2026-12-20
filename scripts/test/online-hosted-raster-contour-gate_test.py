import importlib
import os
from pathlib import Path
import shutil
import subprocess
import unittest

base = importlib.import_module('scripts.test.online-hosted-raster-gate_test')


class HostedContourGateTest(unittest.TestCase):
    prefix = "contour"
    family = "raster"
    runtime_family = "raster"

    @classmethod
    def setUpClass(cls):
        super().setUpClass()
        # Build only the committed, pre-run fixture once per concrete suite.
        raster = base.HostedRasterGateTest()
        cls.addClassCleanup(raster.doCleanups)
        raster.setUp()
        host = raster.host
        cls.template = host.root
        source = Path(__file__).with_name(f'online-hosted-{cls.family}-{cls.prefix}-gate.sh')
        shutil.copy2(source, host.repository / 'scripts/test' / source.name)
        host._write_repository_script(f'business/scripts/online-{cls.family}-{cls.prefix}-fixture.py', '''
            import os, sys
            from pathlib import Path
            action = sys.argv[1]
            with open(os.environ['ADDP_TEST_GATE_TRACE'], 'a') as s: s.write('contour:' + action + '\\n')
            if action == 'start':
                root = Path(os.environ['ADDP_ONLINE_SECRET_DIR'])
                (root/'contour-root').write_text('/tmp/owned-contour')
                (root/'contour-nfs-engine.json').write_text('{}')
            if os.environ.get('ADDP_TEST_FAIL_ACTION') == action: sys.exit(1)
        '''.replace('contour', cls.prefix).replace('CONTOUR', cls.prefix.upper().replace('-', '_')))
        host._write_repository_script('scripts/test/online-engine-registration.py', '''
            import sys
            from pathlib import Path
            Path(sys.argv[-1]).write_text('export ADDP_ONLINE_CONSUMER_ENGINE_ID=15\\n')
        ''')
        fixture = importlib.import_module('scripts.test.online-hosted-hdfs-gate_test')
        fixture.install_spark_container_fixture(host, f'{cls.family}-{cls.prefix}-persistence', f'addp-{cls.runtime_family}-{cls.prefix}-runtime')
        docker = host.bin / 'docker'
        stub = docker.read_text().replace('["python","api_server.py"]', '["sh","container_entrypoint.sh"]')
        stub = stub.replace('case "$1 $2" in', '''
            if [ "$1" = run ] && [[ " $* " == *' --cpus 4 --memory 2g --memory-swap 2g '* ]]; then
              echo 'docker-runtime-limits:4cpu/2gib/no-swap' >> "$ADDP_TEST_GATE_TRACE"
            fi
            if [ "$1" = inspect ] && [[ "$3" == *HostConfig.NanoCpus* ]]; then
              printf '%s\\n' "${ADDP_TEST_RUNTIME_DOCKER_LIMITS:-[4000000000,2147483648,2147483648]}"
              exit 0
            fi
            if [ "$1" = exec ] && [[ "$*" == *'/sys/fs/cgroup/cpu.max /sys/fs/cgroup/memory.max /sys/fs/cgroup/memory.swap.max' ]]; then
              printf '%s\\n' "${ADDP_TEST_RUNTIME_CPU_MAX:-400000 100000}" "${ADDP_TEST_RUNTIME_MEMORY_MAX:-2147483648}" "${ADDP_TEST_RUNTIME_SWAP_MAX:-0}"
              exit 0
            fi
            case "$1 $2" in''', 1)
        docker.write_text(stub)
        host._executable('make', '''
            #!/usr/bin/env bash
            echo "make:$*" >> "$ADDP_TEST_GATE_TRACE"
            if [ "$1" = build-images ]; then touch "${ADDP_TEST_GATE_TRACE}.image"; exit 0; fi
            [ "$ADDP_ONLINE_CONTOUR_NFS_ENGINE_ID" = 15 ] && [ "$ADDP_ONLINE_TEST_TIMEOUT_SECONDS" = 600 ]
            [ -z "${ADDP_ONLINE_FIXTURE_ENGINE_ACCESS_TOKEN:-}" ] && [ -z "${POSTGRES_PASSWORD:-}" ]
            [ "${ADDP_TEST_SUITE_FAIL:-0}" != 1 ]
        '''.replace('contour', cls.prefix).replace('CONTOUR', cls.prefix.upper().replace('-', '_')))
        subprocess.run(['git', 'add', '.'], cwd=host.repository, check=True)
        subprocess.run(['git', 'commit', '-qm', 'contour fixture'], cwd=host.repository, check=True)

    def setUp(self):
        self.host = base.support.OnlineHostedOpenGaussGateTest()
        self.host.create_workspace()
        self.addCleanup(self.host.tearDown)
        # No hard links or shared Git state. Each test owns its checkout,
        # executable stubs, credentials, trace and cleanup paths.
        for entry in ('repository', 'bin'):
            shutil.copytree(self.template / entry, self.host.root / entry)

    def run_gate(self, check=False, **overrides):
        env = dict(os.environ, PATH=f'{self.host.bin}:{os.environ["PATH"]}', GITHUB_ACTIONS='true', GITHUB_RUN_ID='123',
            GITHUB_RUN_ATTEMPT='1', RUNNER_OS='Linux', RUNNER_TEMP=str(self.host.root), ADDP_ONLINE_HOST='1',
            ADDP_ONLINE_HOSTED='1', ONLINE_SUITE_INPUT=f'{self.family}-{self.prefix}-persistence',
            ADDP_ONLINE_ARTIFACT_DIR=str(self.host.artifacts), ADDP_ONLINE_SECRET_DIR=str(self.host.secrets),
            ADDP_TEST_GATE_TRACE=str(self.host.trace), ADDP_TEST_BACKGROUND_PIDS=str(self.host.background_pids))
        env.update(overrides)
        return subprocess.run(['bash', f'scripts/test/online-hosted-{self.family}-{self.prefix}-gate.sh'] + (['--check-only'] if check else []),
            cwd=self.host.repository, env=env, capture_output=True, text=True, timeout=60)

    def test_admission_is_read_only_and_rejects_personal_context(self):
        self.assertEqual(self.run_gate(check=True).returncode, 0)
        self.assertFalse(self.host.secrets.exists())
        self.assertNotEqual(self.run_gate(GITHUB_ACTIONS='false').returncode, 0)

    def test_default_product_entry_and_same_raster_identity_precede_business(self):
        result = self.run_gate(); self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        trace = self.host.trace.read_text()
        for step in ('contour:start', 'contour:seed', '--wait-protection-owners develop,manager',
                     'make:test-online ONLINE_SUITE=raster-contour-persistence', 'contour:stop', 'infra-down'):
            self.assertIn(step.replace('raster-contour-persistence', f'{self.family}-{self.prefix}-persistence').replace('contour', self.prefix), trace)
        self.assertFalse(self.host.secrets.exists())

    def test_seed_and_business_failure_always_clean(self):
        for overrides in ({'ADDP_TEST_FAIL_ACTION': 'seed'}, {'ADDP_TEST_SUITE_FAIL': '1'}):
            # Each lifecycle needs fresh directories and a clean checkout.
            result = self.run_gate(**overrides)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn(self.prefix + ':stop', self.host.trace.read_text())
            self.assertFalse(self.host.secrets.exists())
            if self.host.artifacts.exists(): shutil.rmtree(self.host.artifacts)

    def test_cleanup_failure_invalidates_success(self):
        result = self.run_gate(ADDP_TEST_FAIL_ACTION='stop')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('cleanup=failed', (self.host.artifacts / 'summary.txt').read_text())

    def test_wrong_suite_and_occupied_runtime_are_rejected_before_fixture_start(self):
        for env in ({'ONLINE_SUITE_INPUT': 'raster-workflow'}, {'ADDP_TEST_PREEXIST_CONTAINER': f'addp-{self.runtime_family}-{self.prefix}-runtime'}):
            result = self.run_gate(**env)
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse(self.host.secrets.exists())
            self.assertNotIn(self.prefix + ':start', self.host.trace.read_text() if self.host.trace.exists() else '')


class RasterFixtureIsolationTest(unittest.TestCase):
    def test_checkout_and_runtime_state_are_private_to_each_case(self):
        class Fixture(HostedContourGateTest):
            pass

        self.addCleanup(Fixture.doClassCleanups)
        Fixture.setUpClass()

        def workspace():
            case = Fixture()
            self.addCleanup(case.doCleanups)
            case.setUp()
            return case.host

        first = workspace()
        docker = (first.bin / 'docker').read_bytes()
        (first.bin / 'docker').write_text('changed')
        (first.repository / '.gitignore').write_text('changed')
        subprocess.run(['git', 'add', '.gitignore'], cwd=first.repository, check=True)
        first.secrets.mkdir()
        first.trace.touch()
        second = workspace()
        self.assertEqual((second.bin / 'docker').read_bytes(), docker)
        self.assertFalse(second.secrets.exists())
        self.assertFalse(second.trace.exists())
        self.assertEqual(subprocess.check_output(
            ['git', 'status', '--porcelain'], cwd=second.repository), b'')
