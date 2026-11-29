import importlib
import subprocess

base=importlib.import_module('scripts.test.online-hosted-raster-contour-gate_test')


class HostedStreamShreveD8GateTest(base.HostedContourGateTest):
    prefix='stream-shreve-d8'

    def setUp(self):
        super().setUp()
        self.host._write_repository_script('scripts/utils/online_raster_lineage.py', '''
            import os, sys
            assert sys.argv[1:] == ['prepare'] and os.environ['POSTGRES_DB'] == 'addp_online'
            with open(os.environ['ADDP_TEST_GATE_TRACE'], 'a') as trace:
                trace.write('shreve-observer:prepare\\n')
        ''')
        subprocess.run(['git', 'add', 'scripts/utils/online_raster_lineage.py'], cwd=self.host.repository, check=True)
        subprocess.run(['git', 'commit', '-qm', 'Shreve observer fixture'], cwd=self.host.repository, check=True)

    def test_source_preparation_uses_exact_d8_identity_before_business(self):
        outcome = self.run_gate()
        self.assertEqual(outcome.returncode, 0, outcome.stderr + outcome.stdout)
        trace = self.host.trace.read_text()
        fixture = f'--suite raster-{self.prefix}-persistence --wait-protection-owners develop,manager'
        self.assertLess(trace.index(fixture), trace.index('shreve-observer:prepare'))
        self.assertLess(trace.index('shreve-observer:prepare'), trace.index('make:test-online'))
