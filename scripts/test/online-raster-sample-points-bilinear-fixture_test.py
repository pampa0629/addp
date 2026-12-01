import importlib

base = importlib.import_module('scripts.test.online-raster-sample-points-fixture_test')
fixture = importlib.import_module('business.scripts.online-raster-sample-points-bilinear-fixture')


class SamplePointsBilinearFixtureTest(base.SamplePointsFixtureTest):
    fixture = fixture
