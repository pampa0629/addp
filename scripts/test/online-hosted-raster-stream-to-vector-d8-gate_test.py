import importlib
base=importlib.import_module('scripts.test.online-hosted-raster-stream-shreve-d8-gate_test')


class HostedStreamToVectorD8GateTest(base.HostedStreamShreveD8GateTest):
    prefix='stream-to-vector-d8'
