import importlib

base = importlib.import_module('scripts.test.online-raster-sample-points-fixture_test')


class VectorZonalPercentileFixtureTest(base.SamplePointsFixtureTest):
    fixture = importlib.import_module('business.scripts.online-vector-zonal-percentile-fixture')
