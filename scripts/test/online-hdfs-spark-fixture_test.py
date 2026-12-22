import json
import importlib
import os
import signal
from pathlib import Path
import shutil
import stat
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parents[2] / 'business/scripts/online-hdfs-spark-fixture.sh'
REGISTRATION = importlib.import_module('scripts.test.online-engine-registration')


class HDFSOnlineFixtureTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix='addp-hdfs-fixture-')
        self.root = Path(self.temporary.name)
        (self.root / 'business/scripts').mkdir(parents=True)
        (self.root / 'scripts/test').mkdir(parents=True)
        shutil.copy2(SCRIPT.parents[2] / 'scripts/test/docker-compose.hdfs-t2.yml', self.root / 'scripts/test/docker-compose.hdfs-t2.yml')
        shutil.copy2(SCRIPT.parents[2] / 'scripts/test/common-spark-table-gate.sh', self.root / 'scripts/test/common-spark-table-gate.sh')
        shutil.copy2(SCRIPT, self.root / 'business/scripts' / SCRIPT.name)
        self.bin = self.root / 'bin'; self.bin.mkdir()
        self.secret = self.root / 'secret'; self.secret.mkdir(mode=0o700)
        self.state = self.root / 'state'; self.state.mkdir()
        self.trace = self.root / 'trace'
        self.executable('uname', '#!/bin/bash\n[ "$1" != -s ] || { echo "${FAKE_OS:-Linux}"; exit; }\necho x86_64\n')
        self.executable('docker', '''#!/usr/bin/env python3
import json, os, sys
from pathlib import Path
a = sys.argv[1:]; root = Path(os.environ['FAKE_STATE'])
with open(os.environ['FAKE_TRACE'], 'a') as f: f.write(json.dumps(a) + '\\n')
if a[0] == 'container':
    if a[-1] == 'addp-minio':
        print('sha256:' + 'a' * 64); sys.exit(0)
    state = root / a[-1]
    if not state.exists(): sys.exit(1)
    if '--format' in a: print(state.read_text())
elif a[0] == 'inspect':
    pass  # Deterministic fixture has no anonymous volumes.
elif a[0] == 'compose':
    print(json.dumps({'services': {'hdfs-namenode': {'image': os.environ['HADOOP_IMAGE']}, 'spark-master': {'image': os.environ['SPARK_IMAGE']}}}))
elif a[0] == 'run':
    container = a[a.index('--name') + 1]; (root / container).write_text('hdfs-spark-consumer-flow')
    if os.environ.get('FAIL_SIGNAL') == container:
        import signal
        os.kill(os.getppid(), signal.SIGTERM)
    if os.environ.get('FAIL_RUN') == container: sys.exit(1)
elif a[0] == 'exec':
    if os.environ.get('FAIL_MYSQL_READINESS') == '1' and 'addp-hdfs-online-mysql' in a:
        secret = Path(os.environ['ADDP_ONLINE_SECRET_DIR'], 'mysql.env').read_text()
        password = next(line.split('=', 1)[1] for line in secret.splitlines() if line.startswith('MYSQL_ROOT_PASSWORD='))
        print('ERROR 2003 simulated readiness failure ' + password); sys.exit(1)
    if os.environ.get('FAIL_DORIS_READINESS') == '1' and 'addp-hdfs-online-doris' in a:
        print('ERROR 2003 simulated Doris failure'); sys.exit(1)
    if os.environ.get('FAIL_SEED') == '1' and ('psql' in a or '/opt/spark/bin/spark-submit' in a): sys.exit(1)
    print('HDFS_SAMPLE_PASS rows=20 amount_sum=2100 formats=csv,json,parquet')
elif a[0] == 'logs':
    if os.environ.get('FAIL_LOGS') == '1': sys.exit(1)
    print('fixture diagnostic')
elif a[0] == 'rm':
    if os.environ.get('FAIL_REMOVE') == '1': sys.exit(1)
    (root / a[-1]).unlink(missing_ok=True)
elif a[0] == 'ps':
    if os.environ.get('FAIL_VERIFY') == '1': sys.exit(1)
    for state in root.iterdir(): print(state.name)
else: sys.exit(2)
''')
        # Inline readiness and bind probes are isolated; physical Docker invocations remain observable.
        self.executable('python3', f'''#!{sys.executable}
import io, json, os, subprocess, sys
from unittest.mock import patch, MagicMock
if sys.argv[1:] != ['-']:
    os.execv({sys.executable!r}, [{sys.executable!r}] + sys.argv[1:])
code = sys.stdin.read()
master = {{'status': 'ALIVE', 'aliveworkers': 1, 'activeapps': []}}
probe = MagicMock()
def bind(address):
    if str(address[1]) == os.environ.get('FAIL_PORT'):
        raise OSError('port already owned')
probe.return_value.__enter__.return_value.bind.side_effect = bind
with patch('socket.socket', probe), patch('urllib.request.urlopen', side_effect=lambda *a, **k: io.BytesIO(json.dumps(master).encode())):
    exec(compile(code, '<fixture-inline>', 'exec'), {{'__name__': '__main__'}})
''')
        compose = (SCRIPT.parents[1] / 'docker-compose.yml').read_text()
        images = [line.strip().split('image: ', 1)[1] for line in compose.splitlines() if 'image:' in line]
        self.env = dict(os.environ, PATH=str(self.bin) + os.pathsep + os.environ['PATH'], GITHUB_ACTIONS='true', RUNNER_OS='Linux',
                        ADDP_ONLINE_HOST='1', ADDP_ONLINE_HOSTED='1', ADDP_ONLINE_SECRET_DIR=str(self.secret),
                        FAKE_STATE=str(self.state), FAKE_TRACE=str(self.trace),
                        HADOOP_IMAGE=next(value for value in images if value.startswith('ghcr.io/apache/hadoop:')),
                        SPARK_IMAGE=next(value for value in images if value.startswith('apache/spark:')))

    def executable(self, name, content):
        path = self.bin / name; path.write_text(content); path.chmod(0o755)

    def tearDown(self): self.temporary.cleanup()

    def run_fixture(self, action, **flags):
        with subprocess.Popen(['bash', 'business/scripts/' + SCRIPT.name, action], cwd=self.root,
                              env=dict(self.env, **flags), stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                              text=True, start_new_session=True) as process:
            try:
                # Ten containers require more Python stub invocations than the former eight;
                # keep a bounded test-only budget and kill the whole fake process group on failure.
                stdout, stderr = process.communicate(timeout=30)
            except subprocess.TimeoutExpired:
                os.killpg(process.pid, signal.SIGKILL)
                process.communicate()
                commands = [json.loads(line) for line in self.trace.read_text().splitlines()] if self.trace.exists() else []
                message = f'fixture {action} exceeded 30 seconds after {len(commands)} Docker calls; last command={commands[-1][:3] if commands else []}'
                print(message, file=sys.stderr)
                raise AssertionError(message)
            return subprocess.CompletedProcess(process.args, process.returncode, stdout, stderr)

    def test_future_seed_requires_owned_namenode_and_dedicated_case(self):
        flags = dict(ADDP_ONLINE_HDFS_CASE='hdfs-node-grants')
        node = self.state / 'addp-hdfs-online-namenode'
        for action in ('seed-future', 'seed-engine-future'):
            node.write_text('foreign')
            self.assertNotEqual(self.run_fixture(action, **flags).returncode, 0)
            node.write_text('hdfs-spark-consumer-flow')
            self.assertNotEqual(self.run_fixture(action, ADDP_ONLINE_HDFS_CASE='full').returncode, 0)
            result = self.run_fixture(action, **flags)
            self.assertEqual(result.returncode, 0, result.stderr)
        calls = [json.loads(line) for line in self.trace.read_text().splitlines()]
        writes = [a for a in calls if a[0] == 'exec']
        self.assertEqual([a[-1] for a in writes], ['seed-future', 'seed-engine-future'])
        self.assertIn('dfs -cp /addp/samples/orders.csv /addp/samples/nested/later.csv', writes[0][-3])
        self.assertIn('dfs -cp /addp/samples/orders.csv /addp/after-root/later.csv', writes[1][-3])

    def test_shared_images_samples_host_network_and_distinct_owner_only_descriptors(self):
        result = self.run_fixture('start')
        self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
        for engine in ('hdfs', 'spark', 'spark-b', 'postgres', 'minio', 'mysql', 'doris'):
            descriptor = self.secret / (engine + '-engine.json')
            self.assertEqual(stat.S_IMODE(descriptor.stat().st_mode), 0o600)
            self.assertEqual(REGISTRATION.load_descriptor(descriptor)['engine_type'], 'postgresql' if engine == 'postgres' else 'spark' if engine == 'spark-b' else engine)
        hdfs = json.loads((self.secret / 'hdfs-engine.json').read_text())['connection_info']
        self.assertEqual((hdfs['authentication'], hdfs['user'], hdfs['root_path']), ('simple', 'addp_business_reader', '/addp'))
        spark = json.loads((self.secret / 'spark-engine.json').read_text())['connection_info']
        self.assertEqual(spark, {'host': '127.0.0.1', 'port': 7077, 'web_ui_url': 'http://127.0.0.1:18080'})
        spark_b = json.loads((self.secret / 'spark-b-engine.json').read_text())['connection_info']
        self.assertEqual(spark_b, {'host': '127.0.0.1', 'port': 7078, 'web_ui_url': 'http://127.0.0.1:18082'})
        self.assertNotIn('start-thriftserver', self.trace.read_text())
        postgres = json.loads((self.secret / 'postgres-engine.json').read_text())['connection_info']
        self.assertEqual(postgres['user'], 'spark_writer')
        self.assertEqual(postgres['port'], 15435)
        for name in ('postgres.env', 'postgres-seed.sql', 'postgres-before.json', 'minio.env'):
            self.assertEqual(stat.S_IMODE((self.secret / name).stat().st_mode), 0o600)
        self.assertNotIn(postgres['password'], result.stdout + result.stderr)
        minio = json.loads((self.secret / 'minio-engine.json').read_text())['connection_info']
        self.assertEqual(minio['bucket'], 'result')
        self.assertNotIn(minio['secret_key'], result.stdout + result.stderr)
        mysql = json.loads((self.secret / 'mysql-engine.json').read_text())['connection_info']
        self.assertEqual(mysql['port'], 15438)
        self.assertNotIn(mysql['password'], result.stdout + result.stderr)
        self.assertEqual(stat.S_IMODE((self.secret / 'mysql.env').stat().st_mode), 0o600)
        self.assertEqual(len(list(self.state.iterdir())), 10)
        commands = [json.loads(line) for line in self.trace.read_text().splitlines()]
        for command in commands:
            if command[0] == 'run': self.assertIn('host', command)
        self.assertTrue(any('/addp/hdfs/init.py' in command for command in commands))
        for container in ('doris', 'worker'):
            run = next(command for command in commands if command[0] == 'run' and 'addp-hdfs-online-' + container in command)
            self.assertIn('host.docker.internal:127.0.0.1', run)
            if container == 'doris':
                hostname = run[run.index('--hostname') + 1]
                self.assertIn(hostname + ':127.0.0.1', run, 'host networking must resolve the Doris FE hostname')
        self.assertNotIn('local[*]', self.trace.read_text())
        self.assertEqual(self.run_fixture('stop').returncode, 0)
        self.assertEqual(list(self.state.iterdir()), [])

    def test_second_cluster_port_conflict_refuses_before_creating_services(self):
        for port in ('7078', '18082', '18084'):
            with self.subTest(port=port):
                result = self.run_fixture('start', FAIL_PORT=port)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(list(self.state.iterdir()), [])
                self.assertEqual(list(self.secret.iterdir()), [])
                commands = [json.loads(line) for line in self.trace.read_text().splitlines()]
                self.assertFalse(any(command[0] == 'run' for command in commands))

    def test_personal_profile_rejected_before_docker(self):
        for flags in ({'GITHUB_ACTIONS': 'false'}, {'ADDP_ONLINE_HOSTED': '0'}, {'ADDP_ONLINE_OWNER_MANAGED': '1'}, {'FAKE_OS': 'Darwin'}):
            self.assertNotEqual(self.run_fixture('start', **flags).returncode, 0)
            self.assertFalse(self.trace.exists())

    def test_readiness_failure_identifies_each_service_redacts_password_and_cleans(self):
        self.executable('sleep', '#!/bin/sh\nexit 0\n')
        # Keep the actual probe arguments; reduce only the deterministic wait count.
        self.executable('seq', '#!/bin/sh\n[ "$2" != 120 ] || { echo 120; exit; }\nexec /usr/bin/seq "$@"\n')
        artifacts = self.root / 'artifacts'; artifacts.mkdir()
        for engine in ('mysql', 'doris'):
            with self.subTest(engine=engine):
                result = self.run_fixture('start', ADDP_ONLINE_ARTIFACT_DIR=str(artifacts), **{'FAIL_' + engine.upper() + '_READINESS': '1'})
                self.assertNotEqual(result.returncode, 0)
                evidence = json.loads((artifacts / 'spark-table-readiness.json').read_text())
                self.assertEqual(evidence['mysql_ready'], engine != 'mysql')
                self.assertEqual(evidence['doris_ready'], engine != 'doris')
                self.assertIn('ERROR 2003', evidence[engine + '-probe'])
                self.assertIn('doris-startup-head', evidence)
                self.assertIn('doris-fe', evidence)
                if engine == 'mysql':
                    self.assertIn('<redacted>', evidence['mysql-probe'])
                self.assertEqual(list(self.secret.iterdir()), [])
                self.assertEqual(list(self.state.iterdir()), [])

    def test_existing_or_foreign_container_is_preserved(self):
        foreign = self.state / 'addp-hdfs-online-master'; foreign.write_text('foreign')
        for action in ('start', 'stop'):
            self.assertNotEqual(self.run_fixture(action).returncode, 0)
            self.assertEqual(foreign.read_text(), 'foreign')

    def test_partial_creation_or_seed_failure_cleans_all_owned_containers(self):
        for flags in ({'FAIL_RUN': 'addp-hdfs-online-postgres'}, {'FAIL_RUN': 'addp-hdfs-online-namenode'}, {'FAIL_RUN': 'addp-hdfs-online-minio'}, {'FAIL_RUN': 'addp-hdfs-online-worker'},
                      {'FAIL_RUN': 'addp-hdfs-online-mysql'}, {'FAIL_RUN': 'addp-hdfs-online-doris'},
                      {'FAIL_RUN': 'addp-hdfs-online-master-b'}, {'FAIL_RUN': 'addp-hdfs-online-worker-b'}, {'FAIL_SIGNAL': 'addp-hdfs-online-worker-b'},
                      {'FAIL_SEED': '1'}, {'FAIL_SIGNAL': 'addp-hdfs-online-worker'}):
            with self.subTest(flags=flags):
                result = self.run_fixture('start', **flags)
                self.assertNotEqual(result.returncode, 0, result.stderr)
                self.assertEqual(list(self.state.iterdir()), [])
                self.assertEqual(list(self.secret.iterdir()), [])

    def test_unpinned_image_and_existing_descriptor_rejected_without_creation(self):
        result = self.run_fixture('start', SPARK_IMAGE='apache/spark:latest')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(list(self.state.iterdir()), [])
        (self.secret / 'hdfs-engine.json').write_text('preserve')
        self.assertNotEqual(self.run_fixture('start').returncode, 0)
        self.assertEqual((self.secret / 'hdfs-engine.json').read_text(), 'preserve')

    def test_diagnostics_archive_only_owned_containers_and_never_prevent_deletion(self):
        artifacts = self.root / 'artifacts'; artifacts.mkdir()
        for failure in ('0', '1'):
            with self.subTest(failure=failure):
                owned = self.state / 'addp-hdfs-online-worker'
                owned.write_text('hdfs-spark-consumer-flow')
                foreign = self.state / 'addp-hdfs-online-master'; foreign.write_text('foreign')
                result = self.run_fixture('stop', ADDP_ONLINE_ARTIFACT_DIR=str(artifacts), FAIL_LOGS=failure)
                self.assertNotEqual(result.returncode, 0)  # Foreign ownership must fail cleanup.
                self.assertFalse(owned.exists())
                self.assertTrue(foreign.exists())
                self.assertTrue((artifacts / 'addp-hdfs-online-worker-state.json').exists())
                self.assertTrue((artifacts / 'addp-hdfs-online-worker.log').exists())
                self.assertTrue((artifacts / 'addp-hdfs-online-worker-spark.log').exists())
                self.assertFalse((artifacts / 'addp-hdfs-online-master.log').exists())
                foreign.unlink()

    def test_cleanup_failure_never_passes(self):
        for flag in ('FAIL_REMOVE', 'FAIL_VERIFY'):
            (self.state / 'addp-hdfs-online-worker').write_text('hdfs-spark-consumer-flow')
            self.assertNotEqual(self.run_fixture('stop', **{flag: '1'}).returncode, 0)
            for state in self.state.iterdir(): state.unlink()


if __name__ == '__main__': unittest.main()
