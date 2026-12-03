import importlib

base = importlib.import_module('scripts.test.online-raster-interpolate-idw-fixture_test')
fixture = importlib.import_module('business.scripts.online-raster-interpolate-idw-max-points-fixture')


class ApprovedHostedFixtureTest(base.IDWPrivateFixtureTest):
    fixture = fixture
