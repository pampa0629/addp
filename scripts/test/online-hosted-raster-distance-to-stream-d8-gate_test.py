import importlib
base=importlib.import_module('scripts.test.online-hosted-raster-stream-shreve-d8-gate_test')


class HostedDistanceToStreamD8GateTest(base.HostedStreamShreveD8GateTest):
    prefix='distance-to-stream-d8'
