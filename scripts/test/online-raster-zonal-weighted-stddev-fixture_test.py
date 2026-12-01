import importlib
import os
import tempfile
from pathlib import Path
from unittest.mock import patch

base = importlib.import_module('scripts.test.online-raster-polygonize-fixture_test')
fixture = importlib.import_module('business.scripts.online-raster-zonal-weighted-stddev-fixture')


class ZonalWeightedStddevFixtureTest(base.PolygonizeFixtureTest):
    fixture = fixture

    def test_seed_stores_exact_state_exclusively(self):
        with tempfile.TemporaryDirectory() as directory:
            secret = Path(directory)
            state = secret / f'{fixture.PREFIX}-source.json'
            seeded = {'sources': {'源.tif': {'size_bytes': 128, 'sha256': 'a' * 64}}}
            with patch.object(fixture, 'guard', return_value=secret), \
                 patch.object(fixture, 'owned_root', return_value=secret), \
                 patch.object(fixture, 'runtime_worker', side_effect=[seeded, {'sources': {}}]):
                self.assertEqual(fixture.main('seed'), seeded)
                self.assertEqual(state.read_bytes(), fixture.encoded(seeded))
                with self.assertRaises(FileExistsError):
                    fixture.main('seed')
                self.assertEqual(state.read_bytes(), fixture.encoded(seeded))

    def test_worker_rejects_unknown_actions_and_missing_frozen_anchor(self):
        for action, names in [('verify', ['output.tif']), ('save', [])]:
            with self.subTest(action=action), self.assertRaises(fixture.FixtureError):
                fixture.worker(action, Path('/tmp/unused'), names)

    def test_verify_compares_seed_source_digests(self):
        import json
        with tempfile.TemporaryDirectory() as directory:
            secret = Path(directory)
            (secret / 'zonal-weighted-stddev-source.json').write_text(json.dumps({'sources': {'source': {'size_bytes': 1, 'sha256': 'old'}}}))
            with patch.dict(os.environ, {'ADDP_ONLINE_ZONAL_WEIGHTED_STDDEV_ORACLE_SHA256': 'a'*64}), patch.object(fixture, 'guard', return_value=secret), patch.object(fixture, 'owned_root', return_value=secret), \
                    patch.object(fixture, 'runtime_worker', return_value={'sources': {'source': {'size_bytes': 1, 'sha256': 'new'}}}):
                with self.assertRaisesRegex(fixture.FixtureError, 'source file changed'):
                    fixture.main('verify')
