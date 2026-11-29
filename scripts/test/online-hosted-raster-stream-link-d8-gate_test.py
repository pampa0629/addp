import importlib
base=importlib.import_module('scripts.test.online-hosted-raster-stream-shreve-d8-gate_test')


class HostedStreamLinkD8GateTest(base.HostedStreamShreveD8GateTest):
    prefix='stream-link-d8'
