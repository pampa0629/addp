import importlib
import subprocess

base = importlib.import_module('scripts.test.online-hosted-raster-contour-gate_test')


class HostedStatisticsPercentilesGateTest(base.HostedContourGateTest):
    prefix = 'statistics-percentiles'

    def setUp(self):
        super().setUp()
        docker = self.host.bin / 'docker'
        docker.write_text(docker.read_text().replace('raster-statistics-percentiles-persistence', 'raster-statistics-percentiles-workflow'))
        self.host._executable('timeout', '''
            #!/usr/bin/env python3
            import os, sys, time
            assert sys.argv[1] == '--kill-after=5'
            started = float(os.environ['ADDP_ONLINE_STATISTICS_PERCENTILES_STARTED'])
            assert 0 < float(sys.argv[2]) <= 600 and 0 < started <= time.monotonic()
            with open(os.environ['ADDP_TEST_GATE_TRACE'], 'a') as stream:
                stream.write(f'business-clock:{started}\\n')
            os.execvp(sys.argv[3], sys.argv[3:])
        ''')
        self.host._write_repository_script('scripts/utils/online_raster_lineage.py', """
            import os,sys
            assert sys.argv[1:] == ['prepare'] and os.environ['POSTGRES_DB'] == 'addp_online'
            with open(os.environ['ADDP_TEST_GATE_TRACE'],'a') as stream:
                stream.write('lineage-owner:prepare\\n')
            if os.environ.get('ADDP_TEST_OBSERVER_FAIL') == '1': sys.exit(1)
        """)
        subprocess.run(['git','add','scripts/utils/online_raster_lineage.py'], cwd=self.host.repository, check=True)
        subprocess.run(['git','commit','-qm','owned statistics observer fixture'], cwd=self.host.repository, check=True)

    def run_gate(self, check=False, **overrides):
        overrides.setdefault('ONLINE_SUITE_INPUT', 'raster-statistics-percentiles-workflow')
        return super().run_gate(check, **overrides)

    def test_default_product_entry_and_same_raster_identity_precede_business(self):
        result = self.run_gate()
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        trace = self.host.trace.read_text()
        for step in ('statistics-percentiles:start', 'statistics-percentiles:seed',
                     '--suite raster-statistics-percentiles-workflow --wait-protection-owners develop,manager', 'lineage-owner:prepare',
                     'make:test-online ONLINE_SUITE=raster-statistics-percentiles-workflow', 'statistics-percentiles:stop', 'infra-down'):
            self.assertIn(step, trace)
        self.assertNotIn('make:test-online ONLINE_SUITE=raster-statistics-percentiles-persistence', trace)
        clocks = [line for line in trace.splitlines() if line.startswith('business-clock:')]
        self.assertEqual(len(clocks), 5)
        self.assertEqual(len(set(clocks)), 1)
        self.assertLess(trace.index(clocks[0]), trace.index('statistics-percentiles:seed'))
        self.assertFalse(self.host.secrets.exists())

    def test_observer_prepare_failure_cleans_before_business(self):
        result = self.run_gate(ADDP_TEST_OBSERVER_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        self.assertIn('lineage-owner:prepare', trace)
        self.assertNotIn('make:test-online', trace)
        self.assertFalse(self.host.secrets.exists())
