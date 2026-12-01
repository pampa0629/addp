import importlib

base = importlib.import_module('scripts.test.online-raster-sample-points-fixture_test')
fixture = importlib.import_module('business.scripts.online-raster-sample-lines-fixture')


class SampleLinesFixtureTest(base.SamplePointsFixtureTest):
    fixture = fixture
