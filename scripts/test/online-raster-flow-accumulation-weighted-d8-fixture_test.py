import importlib
import os
from pathlib import Path
import subprocess
import tempfile
from unittest.mock import patch
base=importlib.import_module('scripts.test.online-raster-polygonize-fixture_test')


class WeightedAccumulationD8FixtureTest(base.PolygonizeFixtureTest):
    fixture=importlib.import_module('business.scripts.online-raster-flow-accumulation-weighted-d8-fixture')

    def test_host_archives_verified_originals_and_rejects_modified_bytes(self):
        f = self.fixture
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            export, artifacts, secret = (root/name for name in ('export', 'artifacts', 'secret'))
            for path in (export, artifacts, secret, export/'outputs'):
                path.mkdir()
            for name in f.SOURCES:
                (export/name).write_bytes(name.encode())
            name = f.TARGETS[0]
            original = export/'outputs'/name
            original.write_bytes(b'original COG')
            sources = {source: f.digest(export/source) for source in f.SOURCES}
            verified = {'sources': sources, 'targets': {name: f.digest(original)}}
            with patch.dict(os.environ, ADDP_ONLINE_ARTIFACT_DIR=str(artifacts)), patch.object(f, 'guard', return_value=secret), \
                    patch.object(f, 'owned_root', return_value=export), patch.object(f, 'runtime_worker') as worker, \
                    patch.object(f.sys, 'argv', [f.__file__, 'verify', name]):
                worker.return_value = {'sources': sources}
                f.main('seed')
                worker.return_value = verified
                report = f.main('verify')
                copy = artifacts/report['archived_cogs'][name]['path']
                self.assertEqual(copy.read_bytes(), original.read_bytes())
                self.assertEqual(set(report['archived_sources']), set(f.SOURCES))
                copy.chmod(0o600)
                copy.write_bytes(b'modified COG')
                with self.assertRaisesRegex(f.FixtureError, 'previous archived bytes changed'):
                    f.main('verify')

    def test_worker_failure_preserves_actual_stderr_without_input_or_stdout(self):
        failure = subprocess.CalledProcessError(1, ['docker', 'exec'],
            output='private fixture state', stderr='Raster D8 weighted accumulation fixture failed: FixtureError: complete pixel values differ\n')
        with patch.object(self.fixture.subprocess, 'run', side_effect=failure):
            with self.assertRaises(self.fixture.FixtureError) as caught:
                self.fixture.command(['docker', 'exec'], input='private stdin')
        self.assertIn('complete pixel values differ', str(caught.exception))
        self.assertIn('exit 1', str(caught.exception))
        self.assertNotIn('private', str(caught.exception))

    def test_command_failure_diagnostic_is_bounded_and_handles_missing_stderr(self):
        for stderr, expected in ((None, 'no stderr diagnostic'), ('x'*5000+'root cause', 'root cause')):
            with self.subTest(stderr_length=len(stderr or '')):
                failure = subprocess.CalledProcessError(2, ['docker'], stderr=stderr)
                with patch.object(self.fixture.subprocess, 'run', side_effect=failure):
                    with self.assertRaises(self.fixture.FixtureError) as caught:
                        self.fixture.command(['docker'])
                self.assertIn(expected, str(caught.exception))
                self.assertLessEqual(len(str(caught.exception)), 4050)
