import importlib
base=importlib.import_module('scripts.test.online-hosted-raster-sample-points-gate_test')


class HostedFlowLengthD8GateTest(base.HostedSamplePointsGateTest):
    prefix='flow-length-d8'

    def configure_fixture(self):
        gate = (self.host.repository / 'scripts/test/online-hosted-raster-flow-length-d8-gate.sh').read_text()
        self.assertIn('--suite raster-sample-points-persistence', gate)
        self.assertIn('start_online_geopython_runtime "$RUNTIME_TAG"\n', gate)
        self.assertNotIn('--mount', gate)
        self.assertIn('MANAGER_SERVICE_CLIENT_SECRET=', gate)
