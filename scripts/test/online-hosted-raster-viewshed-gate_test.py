import importlib

base=importlib.import_module('scripts.test.online-hosted-raster-surface-area-gate_test')

class HostedViewshedGateTest(base.HostedSurfaceAreaGateTest):
    prefix='viewshed'
