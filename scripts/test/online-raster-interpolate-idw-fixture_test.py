import importlib
import json
import os
from pathlib import Path
from unittest.mock import patch

base = importlib.import_module('scripts.test.online-raster-sample-points-fixture_test')
fixture = importlib.import_module('business.scripts.online-raster-interpolate-idw-fixture')


class IDWPrivateFixtureTest(base.SamplePointsFixtureTest):
    fixture = fixture

    def test_foreign_runtime_owner_is_rejected_before_seed(self):
        fixture = self.fixture
        run_id = fixture.PREFIX + '-123-1'
        for key, value in (('com.addp.online-runtime', 'foreign-suite'),
                           ('com.addp.online-run-id', fixture.PREFIX + '-124-1')):
            labels = {'com.addp.online-runtime': fixture.SUITE, 'com.addp.online-run-id': run_id}
            labels[key] = value
            runtime = {'Config': {'Labels': labels, 'Cmd': ['sh', 'container_entrypoint.sh']},
                       'State': {'Running': True}, 'Mounts': [],
                       'Image': 'sha256:' + 'a' * 64}
            with self.subTest(label=key), patch.dict(os.environ, ADDP_ONLINE_TEST_RUN_ID=run_id), \
                    patch.object(fixture, 'command', return_value=json.dumps([runtime])) as command:
                with self.assertRaises(fixture.FixtureError):
                    fixture.runtime_worker('seed', Path('/tmp/owned'))
                self.assertEqual(command.call_count, 1)
