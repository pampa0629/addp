import importlib

base = importlib.import_module('scripts.test.online-raster-interpolate-idw-fixture_test')
fixture = importlib.import_module('business.scripts.online-raster-point-density-weighted-fixture')


class ApprovedHostedFixtureTest(base.IDWPrivateFixtureTest):
    fixture = fixture
