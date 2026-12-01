import importlib
import json
import os
from pathlib import Path
import shutil
import tempfile
from unittest.mock import patch

base = importlib.import_module('scripts.test.online-raster-polygonize-fixture_test')
fixture = importlib.import_module('business.scripts.online-raster-sample-points-fixture')


class SamplePointsFixtureTest(base.PolygonizeFixtureTest):
    fixture = fixture

    def test_start_prepares_private_publication_staging_before_seed(self):
        fixture = self.fixture
        run_id = fixture.PREFIX + '-123-1'
        env = {'GITHUB_ACTIONS': 'true', 'RUNNER_OS': 'Linux', 'ADDP_ONLINE_HOST': '1',
               'ADDP_ONLINE_HOSTED': '1', 'ADDP_ONLINE_TEST_RUN_ID': run_id}
        runtime = {'Config': {'Labels': {'com.addp.online-runtime': fixture.SUITE, 'com.addp.online-run-id': run_id},
                              'Cmd': ['sh', 'container_entrypoint.sh']},
                   'State': {'Running': True}, 'Mounts': [], 'Image': 'sha256:' + 'a' * 64}
        exports = []
        with tempfile.TemporaryDirectory() as directory:
            secret = Path(directory).resolve()
            with tempfile.TemporaryDirectory(prefix='addp-' + fixture.PREFIX + '-', dir='/tmp') as source:
                root = Path(source).resolve()

                def command(args, **kwargs):
                    if args == ['uname', '-sm']:
                        return 'Linux x86_64'
                    if args == ['sudo', 'exportfs', '-s']:
                        return ''.join(exports)
                    if args[:2] == ['sudo', 'tee']:
                        exports.append(kwargs['input'])
                    if args[:2] == ['showmount', '-e']:
                        return 'Export list:\n' + ''.join(exports)
                    if args == ['docker', 'inspect', fixture.RUNTIME]:
                        return json.dumps([runtime])
                    if args[:2] == ['docker', 'run']:
                        self.assertEqual(args[-3:], ['--worker', 'seed', str(root)])
                        return '{"sources": {}}'
                    if args[:3] == ['sudo', 'rm', '-f']:
                        exports.clear()
                    elif args[:4] == ['sudo', 'rm', '-rf', '--']:
                        self.assertEqual(args[4], str(root))
                        shutil.rmtree(root)
                    return ''

                with patch.dict(os.environ, {**env, 'ADDP_ONLINE_SECRET_DIR': str(secret)}), \
                        patch.object(fixture, 'command', side_effect=command), \
                        patch.object(tempfile, 'mkdtemp', return_value=str(root)):
                    self.assertEqual(fixture.main('start'), {'started': True})
                    descriptor = secret / (fixture.PREFIX + '-nfs-engine.json')
                    try:
                        with patch.object(fixture.sys, 'argv', [fixture.__file__, 'seed']):
                            self.assertEqual(fixture.main('seed'), {'sources': {}})
                        self.assertEqual(json.loads(descriptor.read_bytes())['connection_info'],
                                         {'server': '127.0.0.1', 'export_path': str(root),
                                          'publication_staging_path': '.addp-publication'})
                        stage = root / '.addp-publication'
                        self.assertEqual(stage.stat().st_uid, os.getuid())
                        self.assertEqual(stage.stat().st_mode & 0o7777, 0o700)
                        self.assertEqual(list(stage.iterdir()), [])
                        self.assertIn('root_squash', exports[0])
                    finally:
                        self.assertEqual(fixture.main('stop')['cleanup'], 'passed')
                    self.assertFalse(descriptor.exists())
                    self.assertEqual(exports, [])

    def test_runtime_ownership_and_product_entry_are_mandatory(self):
        fixture = self.fixture
        run_id = fixture.PREFIX + '-123-1'
        runtime = {'Config': {'Labels': {'com.addp.online-runtime': fixture.SUITE, 'com.addp.online-run-id': run_id},
                              'Cmd': ['sh', 'container_entrypoint.sh']},
                   'State': {'Running': True}, 'Mounts': [], 'Image': 'sha256:'+'a'*64}
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, ADDP_ONLINE_TEST_RUN_ID=run_id):
            root = Path(directory)
            (root/'.addp-publication').mkdir(mode=0o700)
            with patch.object(fixture,'command',side_effect=[json.dumps([runtime]),'','{"verified":true}']) as command:
                result = fixture.runtime_worker('verify',root)
                self.assertEqual(result, {'verified':True,'publication_staging_empty':True,'runtime_business_mounts':0})
                oracle = command.call_args.args[0]
                self.assertIn('--mount',oracle)
                self.assertIn('--worker',oracle)
                self.assertEqual(oracle[oracle.index('--network')+1],'none')
                self.assertIn(runtime['Image'],oracle)
                self.assertIn('addp-workflow-',command.call_args_list[1].args[0][-1])
            for broken in ({**runtime,'Mounts':[{'Source':str(root)}]}, {**runtime,'State':{'Running':False}},
                           {**runtime,'Config':{**runtime['Config'],'Cmd':['python','api_server.py']}}):
                with patch.object(fixture,'command',return_value=json.dumps([broken])) as command:
                    with self.assertRaisesRegex(fixture.FixtureError,'without business mounts'):
                        fixture.runtime_worker('seed',root)
                    self.assertEqual(command.call_count,1)
            (root/'.addp-publication/leftover').write_text('unexpected')
            with patch.object(fixture,'command',return_value=json.dumps([runtime])) as command:
                with self.assertRaisesRegex(fixture.FixtureError,'staging leaked'):
                    fixture.runtime_worker('verify',root)
                self.assertEqual(command.call_count,1)

    def test_worker_rejects_unknown_actions_and_missing_frozen_anchor(self):
        fixture = self.fixture
        for action, names in [('verify', ['output.tif']), ('save', [])]:
            with self.subTest(action=action), self.assertRaises(fixture.FixtureError):
                fixture.worker(action, Path('/tmp/unused'), names)

    def test_verify_compares_seed_source_digests(self):
        fixture = self.fixture
        anchor_env = "ADDP_ONLINE_" + fixture.PREFIX.upper().replace("-", "_") + "_ORACLE_SHA256"
        with tempfile.TemporaryDirectory() as directory:
            secret = Path(directory)
            (secret / (fixture.PREFIX+'-source.json')).write_text(json.dumps({'sources': {'source': {'size_bytes': 1, 'sha256': 'old'}}}))
            with patch.dict(os.environ, {anchor_env: 'a'*64}), patch.object(fixture, 'guard', return_value=secret), patch.object(fixture, 'owned_root', return_value=secret), \
                    patch.object(fixture, 'runtime_worker', return_value={'sources': {'source': {'size_bytes': 1, 'sha256': 'new'}}}):
                with self.assertRaisesRegex(fixture.FixtureError, 'source file changed'):
                    fixture.main('verify')
