import importlib

surface = importlib.import_module('scripts.test.online-hosted-raster-surface-area-gate_test')


class HostedLineOfSightGateTest(surface.HostedSurfaceAreaGateTest):
    prefix = 'line-of-sight'

    def test_provisions_line_of_sight_preparer_before_business(self):
        result = self.run_gate()
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        trace = self.host.trace.read_text().splitlines()
        identity, = [line for line in trace if line.startswith('identity:')]
        self.assertIn(' --suite raster-line-of-sight-persistence --wait-protection-owners develop,manager ', identity)
        self.assertLess(trace.index(identity), trace.index('make:test-online ONLINE_SUITE=raster-line-of-sight-persistence'))
