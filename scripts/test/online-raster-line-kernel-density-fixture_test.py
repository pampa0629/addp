import importlib

base = importlib.import_module('scripts.test.online-raster-interpolate-idw-fixture_test')
fixture = importlib.import_module('business.scripts.online-raster-line-kernel-density-fixture')


class ApprovedHostedFixtureTest(base.IDWPrivateFixtureTest):
    fixture = fixture
