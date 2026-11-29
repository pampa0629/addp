import importlib
base=importlib.import_module('scripts.test.online-hosted-raster-stream-shreve-d8-gate_test')


class HostedSnapPourPointsGateTest(base.HostedStreamShreveD8GateTest):
    prefix='snap-pour-points'
