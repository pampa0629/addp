import importlib
base=importlib.import_module('scripts.test.online-hosted-raster-stream-shreve-d8-gate_test')


class HostedWeightedAccumulationD8GateTest(base.HostedStreamShreveD8GateTest):
    prefix='flow-accumulation-weighted-d8'
