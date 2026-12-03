import importlib

base = importlib.import_module('scripts.test.online-raster-sample-points-fixture_test')


class VectorClassFrequencyFixtureTest(base.SamplePointsFixtureTest):
    fixture = importlib.import_module('business.scripts.online-vector-zonal-class-frequency-fixture')
