import importlib
import json
import os
import shutil
import subprocess
import unittest
from pathlib import Path

SUPPORT = importlib.import_module("scripts.test.online-hosted-opengauss-gate_test")
SCRIPT = Path(__file__).with_name("online-hosted-manager-gate.sh")


class HostedManagerGateTest(unittest.TestCase):
    def setUp(self):
        self.host = SUPPORT.OnlineHostedOpenGaussGateTest()
        self.host.setUp()
        self.addCleanup(self.host.tearDown)
        self.host.prepare_run_fixture()
        # Lifecycle fakes only check these admission dependencies exist. Fail
        # unexpected execution instead of depending on the host's installed tools.
        for command in ('lsof', 'node', 'sudo'):
            self.host._executable(command, '#!/usr/bin/env bash\nexit 125\n')
        go = self.host.bin / "go"
        go.write_text(go.read_text().replace("previous=", '''echo "identity:$*" >> "$ADDP_TEST_GATE_TRACE"
            echo "security-url:${SECURITY_URL:-}" >> "$ADDP_TEST_GATE_TRACE"
            [ "${ADDP_TEST_PROTECTION_WAIT_FAIL:-0}" != 1 ] || exit 1
            previous=''', 1))
        shutil.copy2(SCRIPT, self.host.repository / "scripts/test/online-hosted-manager-gate.sh")
        fixture=SCRIPT.resolve().parents[2]/'business/scripts/online-envi-fixture.py'
        target=self.host.repository/'business/scripts/online-envi-fixture.py'
        target.parent.mkdir(parents=True,exist_ok=True)
        shutil.copy2(fixture,target)
        self.host._write_repository_script("business/scripts/online-manager-minio-fixture.sh", '''
            #!/usr/bin/env bash
            echo "source-fixture:$1" >> "$ADDP_TEST_GATE_TRACE"
            if [ "$1" = start ]; then
              printf '{}\\n' > "$ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE"
              [ "${ADDP_TEST_FIXTURE_FAIL:-0}" != 1 ] || exit 1
            fi
        ''')
        self.host._write_repository_script("scripts/infra/ports.sh", '''
            addp_infra_verify_container() { [[ "$*" = "postgres addp-postgres" || "$*" = "meilisearch addp-meilisearch" ]]; }
            addp_infra_mapped_port() { if [ "$*" = "addp-postgres 5432" ]; then echo 25432; return; fi; [ "$*" = "addp-meilisearch 7700" ] && printf '%s\n' 17700; }
            addp_infra_read_actual_ports() {
              [ "${ADDP_INFRA_PORT_SCOPE:-}" = core ] || return 1
              POSTGRES_PORT=$(addp_infra_mapped_port addp-postgres 5432) || return 1
              MEILISEARCH_PORT=$(addp_infra_mapped_port addp-meilisearch 7700) || return 1
              export POSTGRES_PORT MEILISEARCH_PORT
              export MEILISEARCH_URL="http://${SERVICE_HOST:-localhost}:$MEILISEARCH_PORT"
            }
        ''')
        self.host._write_repository_script("business/scripts/online-manager-nfs-fixture.sh", """
            #!/usr/bin/env bash
            echo "nfs-fixture:$1" >> "$ADDP_TEST_GATE_TRACE"
            if [ "$1" = start ]; then
              printf '{}\\n' > "$ADDP_ONLINE_SECRET_DIR/manager-nfs-engine.json"
              printf '/tmp/owned-orc-unit\\n' > "$ADDP_ONLINE_SECRET_DIR/nfs-root"
              [ "${ADDP_TEST_NFS_FIXTURE_FAIL:-0}" != 1 ] || exit 1
            fi
        """)
        self.host._write_repository_script("business/scripts/online-metric-postgres-fixture.sh", '''
            #!/usr/bin/env bash
            echo "kml-pg-fixture:$1" >> "$ADDP_TEST_GATE_TRACE"
            if [ "$1" = start ]; then
              printf '{}\\n' > "$ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE"
              [ "${ADDP_TEST_KML_FIXTURE_FAIL:-0}" != 1 ] || exit 1
            fi
            [ "$1" != stop ] || [ "${ADDP_TEST_KML_CLEANUP_FAIL:-0}" != 1 ] || exit 1
        ''')
        self.host._write_repository_script("business/scripts/online-manager-mysql-fixture.sh", '''
            #!/usr/bin/env bash
            echo "mysql-filegdb-fixture:$1" >> "$ADDP_TEST_GATE_TRACE"
            if [ "$1" = start ]; then
              printf '{}\\n' > "$ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE"
              [ "${ADDP_TEST_MYSQL_FIXTURE_FAIL:-0}" != 1 ] || exit 1
            fi
        ''')
        self.host._write_repository_script("scripts/infra/up.sh", '''
            #!/usr/bin/env bash
            set -euo pipefail
            [ ! -e .env ]
            [ "$ADDP_ONLINE_ENV_FILE" = "$ADDP_ONLINE_SECRET_DIR/runtime.env" ]
            [ -f "$ADDP_ONLINE_ENV_FILE" ]
            [ "$ADDP_RUNTIME_LOG_OWNER" = "$(id -u):$(id -g)" ]
            python3 - <<'PYCREDENTIALS'
            import os
            from pathlib import Path
            secret = Path(os.environ['ADDP_ONLINE_ENV_FILE'])
            assert secret.stat().st_mode & 0o777 == 0o600
            assert len(os.environ['LOKI_READ_TOKEN']) == 64
            assert os.environ['LOKI_READ_TOKEN'] != os.environ['LOKI_WRITE_TOKEN']
            assert not secret.is_relative_to(Path(os.environ['ADDP_ONLINE_ARTIFACT_DIR']))
            witness = Path(os.environ['ADDP_TEST_RUNTIME_SECRET_WITNESS'])
            witness.write_text(secret.read_text())
            witness.chmod(0o600)
            PYCREDENTIALS
            echo infra-up >> "$ADDP_TEST_GATE_TRACE"
        ''')
        self.host._executable("make", '''
            #!/usr/bin/env bash
            echo "make:$*" >> "$ADDP_TEST_GATE_TRACE"
            echo "manager-case:$ADDP_ONLINE_MANAGER_CASE" >> "$ADDP_TEST_GATE_TRACE"
            [ "${ADDP_TEST_SUITE_FAIL:-0}" != 1 ]
        ''')
        self.host._executable("docker", '''
            #!/usr/bin/env bash
            if [ "$1 $2" = "container inspect" ]; then
              [ "${ADDP_TEST_EXISTING_CONTAINER:-}" = "$3" ]; exit
            fi
            if [ "$1 $2" = "compose version" ]; then exit 0; fi
            if [ "$1 $2" = "image inspect" ]; then exit 1; fi
            if [ "$1" = ps ] || [ "${2:-}" = ls ]; then exit 0; fi
            echo "docker:$*" >> "$ADDP_TEST_GATE_TRACE"
            exit 0
        ''')
        self.host._write_repository_script("scripts/build/build-images.sh", '''
            #!/usr/bin/env bash
            echo "build:$*" >> "$ADDP_TEST_GATE_TRACE"
            [ "$MODEL3D_DOCKER_PLATFORM" = linux/amd64 ]
            [ "${ADDP_TEST_BUILD_FAIL:-0}" != 1 ] || exit 1
            touch "${ADDP_TEST_GATE_TRACE}.image"
        ''')
        self.host._executable("curl", "#!/usr/bin/env bash\nexit 0\n")
        self.host._executable("npm", '''
            #!/usr/bin/env bash
            echo "npm:$*" >> "$ADDP_TEST_GATE_TRACE"
        ''')
        importlib.import_module('scripts.test.online-hosted-hdfs-gate_test').install_spark_container_fixture(
            self.host, 'manager-internal-artifact-lineage', 'addp-manager-raster-runtime')
        docker = self.host.bin / 'docker'
        docker.write_text(docker.read_text().replace('["python","api_server.py"]', '["sh","container_entrypoint.sh"]')
                          .replace('ADDP_TEST_PREEXIST_CONTAINER', 'ADDP_TEST_EXISTING_CONTAINER')
                          .replace("echo '[\"sh\",\"container_entrypoint.sh\"]'", "if [ \"$4\" = addp-manager-model3d-runtime ]; then echo '[\"python\",\"api_server.py\"]'; else echo '[\"sh\",\"container_entrypoint.sh\"]'; fi")
                          .replace('case "$1 $2" in', '''
            if [ "${ADDP_TEST_FOREIGN_MODEL_IMAGE:-0}" = 1 ] && [[ "${@: -1}" = *model3d* ]]; then
              echo "foreign-model-image:$*" >> "$ADDP_TEST_GATE_TRACE"
              [ "$1 $2" = 'image inspect' ] && exit 0
              exit 125
            fi
            if [ "$1" = logs ]; then
              echo "runtime-logs:$2" >> "$ADDP_TEST_GATE_TRACE"
              echo "runtime diagnostic for $2"
              [ "$2" != addp-manager-model3d-runtime ] || [ "${ADDP_TEST_MODEL3D_LOG_FAIL:-0}" != 1 ] || exit 1
              exit 0
            fi
            case "$1 $2" in''', 1))
        self.host._write_repository_script('business/scripts/online-raster-minio-fixture.py', """
            import os, sys
            assert sys.argv[1] == 'manager-seed'
            assert os.environ['ADDP_ONLINE_RASTER_RUNTIME_IMAGE'].endswith(':manager-raster-online')
            assert os.environ['ADDP_ONLINE_TEST_RUN_ID'] == 'manager-4242-1'
            with open(os.environ['ADDP_TEST_GATE_TRACE'], 'a') as stream: stream.write('raster-seed\\n')
            if os.environ.get('ADDP_TEST_RASTER_SEED_FAIL') == '1': sys.exit(1)
        """)
        self.host._write_repository_script('.env.example', 'GEOPYTHON_WORKFLOW_PORT=8099\nMODEL3D_WORKFLOW_PORT=8101\n')
        self.host._write_repository_script('scripts/test/online-engine-registration.py', """
            import argparse
            parser = argparse.ArgumentParser()
            parser.add_argument('--descriptor', required=True)
            parser.add_argument('--output', required=True)
            args = parser.parse_args()
            engine = 18 if args.descriptor.endswith('manager-nfs-engine.json') else 17
            with open(args.output, 'w') as stream: stream.write(f'ADDP_ONLINE_CONSUMER_ENGINE_ID={engine}\\n')
        """)
        self.host._executable('make', """
            #!/usr/bin/env bash
            set -euo pipefail
            echo "make:$*" >> "$ADDP_TEST_GATE_TRACE"
            echo "manager-case:$ADDP_ONLINE_MANAGER_CASE" >> "$ADDP_TEST_GATE_TRACE"
            if [ "$1" = build-images ]; then
              [ "${ADDP_TEST_RASTER_BUILD_FAIL:-0}" != 1 ] || exit 1
              touch "${ADDP_TEST_GATE_TRACE}.image"
              exit 0
            fi
            if [ "$ADDP_ONLINE_MANAGER_CASE" = kml-export ]; then
              [ "$ADDP_ONLINE_MANAGER_PG_ENGINE_ID" = 17 ]
            elif [ "$ADDP_ONLINE_MANAGER_CASE" = filegdb-export ] || [ "$ADDP_ONLINE_MANAGER_CASE" = filegdb-mysql-export ]; then
              [ "$ADDP_ONLINE_MANAGER_EXPORT_ENGINE_ID" = 17 ]
            elif [ "$ADDP_ONLINE_MANAGER_CASE" = filegdb-authorization ] || [ "$ADDP_ONLINE_MANAGER_CASE" = nfs-upload-initial ] || [ "$ADDP_ONLINE_MANAGER_CASE" = nfs-tiff-metadata-grant ]; then
              [ "$ADDP_ONLINE_MANAGER_NFS_ENGINE_ID" = 18 ]
              [ -z "${ADDP_ONLINE_MANAGER_MINIO_ENGINE_ID:-}" ]
            elif [ "$ADDP_ONLINE_MANAGER_CASE" = minio-node-rescan ]; then
              [ "$ADDP_ONLINE_MANAGER_MINIO_ENGINE_ID" = 17 ]
              [ "$ADDP_ONLINE_MANAGER_MINIO_BUCKET" = addp-rescan-4242-1 ]
              [ -z "${ADDP_ONLINE_MANAGER_NFS_ENGINE_ID:-}" ]
            else
              [ "$ADDP_ONLINE_MANAGER_MINIO_ENGINE_ID" = 17 ]
              [ "$ADDP_ONLINE_MANAGER_NFS_ENGINE_ID" = 18 ]
            fi
            [ "${ADDP_TEST_SUITE_FAIL:-0}" != 1 ]
        """)
        self.host._write_repository_script('scripts/test/manager-filegdb-physical.py', """
            import os, sys
            from pathlib import Path
            with open(os.environ['ADDP_TEST_GATE_TRACE'], 'a') as out:
                out.write('filegdb-physical:' + sys.argv[1] + '\\n')
            state = Path(os.environ['ADDP_ONLINE_SECRET_DIR']) / 'filegdb-nfs-mount'
            if sys.argv[1] == 'mount': state.write_text('/tmp/filegdb-test-read-mount')
            else: state.unlink(missing_ok=True)
        """)
        subprocess.run(["git", "add", "."], cwd=self.host.repository, check=True)
        subprocess.run(["git", "commit", "-qm", "test fixture"], cwd=self.host.repository, check=True)

    def test_tiff_metadata_case_uses_only_the_nfs_fixture_and_cleans_on_exit(self):
        for fail in ('0', '1'):
            with self.subTest(fail=fail):
                self.host.trace.unlink(missing_ok=True)
                result = self.run_gate(ADDP_ONLINE_MANAGER_CASE='nfs-tiff-metadata-grant', ADDP_TEST_SUITE_FAIL=fail)
                self.assertEqual(result.returncode == 0, fail == '0', result.stderr)
                trace = self.host.trace.read_text()
                for action in ('nfs-fixture:start', 'manager-case:nfs-tiff-metadata-grant', 'application-stop', 'nfs-fixture:stop', 'infra-down'):
                    self.assertIn(action, trace)
                for action in ('source-fixture:start', 'raster-seed', 'playwright install', 'build-images', 'start:-develop'):
                    self.assertNotIn(action, trace)

    def check_filegdb_case(self, failure):
        result = self.run_gate(ADDP_ONLINE_MANAGER_CASE='filegdb-authorization',
            **({'ADDP_TEST_SUITE_FAIL':'1'} if failure else {}))
        self.assertEqual(result.returncode == 0, not failure, result.stderr)
        trace = self.host.trace.read_text()
        self.assertIn('filegdb-physical:mount', trace)
        self.assertIn('filegdb-physical:unmount', trace)
        self.assertIn('npm:--prefix console/frontend exec -- playwright install --with-deps chromium', trace)
        self.assertNotIn('source-fixture:start', trace)
        self.assertNotIn('source-fixture:stop', trace)
        self.assertIn('nfs-fixture:stop', trace)
        self.assertIn('infra-down', trace)
        self.assertFalse(self.host.secrets.exists())

    def test_filegdb_case_owns_only_nfs_mount(self):
        self.check_filegdb_case(False)

    def test_filegdb_case_cleans_after_scenario_failure(self):
        self.check_filegdb_case(True)

    def test_upload_case_uses_nfs_without_converter_or_browser_and_cleans_on_exit(self):
        result = self.run_gate(ADDP_ONLINE_MANAGER_CASE='nfs-upload-initial')
        self.assertEqual(result.returncode, 0, result.stderr)
        trace = self.host.trace.read_text()
        self.assertIn('nfs-fixture:start', trace)
        self.assertIn('nfs-fixture:stop', trace)
        self.assertIn('infra-down', trace)
        self.assertNotIn('filegdb-physical:mount', trace)
        self.assertNotIn('source-fixture:start', trace)
        self.assertNotIn('playwright install', trace)
        self.assertFalse(self.host.secrets.exists())

    def test_upload_case_failure_still_cleans_nfs_and_infra(self):
        result = self.run_gate(ADDP_ONLINE_MANAGER_CASE='nfs-upload-initial', ADDP_TEST_SUITE_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        self.assertIn('nfs-fixture:stop', trace)
        self.assertIn('infra-down', trace)
        self.assertFalse(self.host.secrets.exists())

    def test_rescan_case_owns_only_minio_and_cleans_after_success_or_failure(self):
        for fail in ('0', '1'):
            with self.subTest(fail=fail):
                self.host.trace.unlink(missing_ok=True)
                result = self.run_gate(ADDP_ONLINE_MANAGER_CASE='minio-node-rescan', ADDP_TEST_SUITE_FAIL=fail)
                self.assertEqual(result.returncode == 0, fail == '0', result.stderr)
                trace = self.host.trace.read_text()
                for step in ('source-fixture:start', 'make:test-online ONLINE_SUITE=manager-internal-artifact-lineage',
                             'application-stop', 'source-fixture:stop', 'infra-down'):
                    self.assertIn(step, trace)
                for unrelated in ('nfs-fixture:', 'playwright install', 'build-images', 'online-registry'):
                    self.assertNotIn(unrelated, trace)
                self.assertFalse(self.host.secrets.exists())

    def test_unknown_or_empty_case_is_rejected_before_lifecycle(self):
        for case in ('', 'other'):
            with self.subTest(case=case):
                result = self.run_gate(ADDP_ONLINE_MANAGER_CASE=case)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn('ADDP_ONLINE_MANAGER_CASE', result.stderr)
                self.assertFalse(self.host.trace.exists())
                self.assertFalse(self.host.secrets.exists())

    def test_orc_case_uses_transfer_and_only_native_table_runtime(self):
        result=self.run_gate(ADDP_ONLINE_MANAGER_CASE='native-table-orc')
        self.assertEqual(result.returncode,0,result.stdout+result.stderr)
        trace=self.host.trace.read_text()
        self.assertIn('manager-case:native-table-orc',trace)
        self.assertIn('manager,transfer',trace)
        self.assertNotIn('start:-pointcloud-workflow',trace)
        self.assertNotIn('--services model3d-workflow-engine',trace)
        report=json.loads((self.host.artifacts/'manager-case.json').read_text())
        self.assertEqual(report['case'],'native-table-orc')

    def test_delimited_case_keeps_existing_runtime_without_transfer_or_models(self):
        result = self.run_gate(ADDP_ONLINE_MANAGER_CASE='delimited-read-settings')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        trace = self.host.trace.read_text()
        self.assertIn('manager-case:delimited-read-settings', trace)
        self.assertNotIn('start:-transfer', trace)
        self.assertNotIn('start:-pointcloud-workflow', trace)
        self.assertNotIn('--services model3d-workflow-engine', trace)
        self.assertNotIn('raster-seed', trace)
        self.assertEqual(json.loads((self.host.artifacts/'manager-case.json').read_text())['case'], 'delimited-read-settings')

    def test_avro_case_uses_transfer_and_only_native_table_runtime(self):
        result=self.run_gate(ADDP_ONLINE_MANAGER_CASE='native-table-avro')
        self.assertEqual(result.returncode,0,result.stdout+result.stderr)
        trace=self.host.trace.read_text()
        self.assertIn('manager-case:native-table-avro',trace)
        self.assertIn('manager,transfer',trace)
        self.assertNotIn('start:-pointcloud-workflow',trace)
        self.assertNotIn('--services model3d-workflow-engine',trace)
        report=json.loads((self.host.artifacts/'manager-case.json').read_text())
        self.assertEqual(report['case'],'native-table-avro')

    def test_feather_case_uses_transfer_and_only_native_table_runtime(self):
        result=self.run_gate(ADDP_ONLINE_MANAGER_CASE='native-table-feather')
        self.assertEqual(result.returncode,0,result.stdout+result.stderr)
        trace=self.host.trace.read_text()
        self.assertIn('manager-case:native-table-feather',trace)
        self.assertIn('manager,transfer',trace)
        self.assertNotIn('start:-pointcloud-workflow',trace)
        self.assertNotIn('--services model3d-workflow-engine',trace)
        report=json.loads((self.host.artifacts/'manager-case.json').read_text())
        self.assertEqual(report['case'],'native-table-feather')

    def test_netcdf_case_uses_six_permission_profile_without_model_or_transfer_runtime(self):
        result=self.run_gate(ADDP_ONLINE_MANAGER_CASE='native-netcdf')
        self.assertEqual(result.returncode,0,result.stdout+result.stderr)
        trace=self.host.trace.read_text()
        for fragment in ('manager-case:native-netcdf','application-stop','source-fixture:stop','nfs-fixture:stop','infra-down'):
            self.assertIn(fragment,trace)
        for fragment in ('start:-pointcloud-workflow','start:-document-workflow','start:-transfer','--services model3d-workflow-engine'):
            self.assertNotIn(fragment,trace)
        report=json.loads((self.host.artifacts/'manager-case.json').read_text())
        self.assertEqual(report['case'],'native-netcdf')

    def test_grib_case_uses_read_only_profile_and_full_cleanup(self):
        result=self.run_gate(ADDP_ONLINE_MANAGER_CASE='native-grib')
        self.assertEqual(result.returncode,0,result.stdout+result.stderr)
        trace=self.host.trace.read_text()
        for fragment in ('manager-case:native-grib','application-stop','source-fixture:stop','nfs-fixture:stop','infra-down'):
            self.assertIn(fragment,trace)
        for fragment in ('start:-pointcloud-workflow','start:-document-workflow','start:-transfer','--services model3d-workflow-engine'):
            self.assertNotIn(fragment,trace)
        self.assertEqual(json.loads((self.host.artifacts/'manager-case.json').read_text())['case'],'native-grib')

    def test_envi_case_keeps_owned_native_runtime_and_full_cleanup(self):
        result=self.run_gate(ADDP_ONLINE_MANAGER_CASE='native-envi')
        self.assertEqual(result.returncode,0,result.stdout+result.stderr)
        trace=self.host.trace.read_text()
        for fragment in ('manager-case:native-envi','start:-system','application-stop','source-fixture:stop','nfs-fixture:stop','infra-down'):
            self.assertIn(fragment,trace)
        for fragment in ('start:-pointcloud-workflow','start:-document-workflow','start:-transfer','--services model3d-workflow-engine'):
            self.assertNotIn(fragment,trace)
        self.assertEqual(json.loads((self.host.artifacts/'manager-case.json').read_text())['case'],'native-envi')

    def test_envi_system_frontend_failure_stops_suite_and_cleans_owned_resources(self):
        self.host._write_repository_script('scripts/dev/start.sh', '''
            #!/usr/bin/env bash
            echo "start:$*" >> "$ADDP_TEST_GATE_TRACE"
            [ "$1" != -system ]
        ''')
        subprocess.run(['git','add','scripts/dev/start.sh'],cwd=self.host.repository,check=True)
        subprocess.run(['git','commit','-qm','System frontend failure fixture'],cwd=self.host.repository,check=True)
        result=self.run_gate(ADDP_ONLINE_MANAGER_CASE='native-envi')
        self.assertNotEqual(result.returncode,0)
        trace=self.host.trace.read_text()
        for fragment in ('start:-system','application-stop','source-fixture:stop','nfs-fixture:stop','infra-down'):
            self.assertIn(fragment,trace)
        self.assertNotIn('make:test-online',trace)
        self.assertFalse(self.host.secrets.exists())

    def test_native_media_case_uses_only_raster_runtime_and_same_cleanup(self):
        result = self.run_gate(ADDP_ONLINE_MANAGER_CASE='native-raster-media')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        report = json.loads((self.host.artifacts / 'manager-case.json').read_text())
        self.assertEqual(report, {'schema_version': 'addp.manager-acceptance-case/v1',
                                 'suite': 'manager-internal-artifact-lineage', 'case': 'native-raster-media'})
        trace = self.host.trace.read_text()
        for fragment in ('manager-case:native-raster-media', 'make:test-online ONLINE_SUITE=manager-internal-artifact-lineage',
                         'start:-security', 'start:-meta', 'start:-manager', 'start:-monitor',
                         'make:build-images IMAGE_BUILD_ARGS=--services geopython-workflow-engine',
                         'docker-run:addp-manager-raster-runtime', 'raster-seed',
                         'application-stop', 'source-fixture:stop', 'nfs-fixture:stop', 'infra-down'):
            self.assertIn(fragment, trace)
        for fragment in ('model3d', 'start:-pointcloud-workflow', 'start:-document-workflow', 'start:-transfer', '--mount'):
            self.assertNotIn(fragment, trace)
        self.assertIn('infra_cleanup=zero_residuals', (self.host.artifacts / 'summary.txt').read_text())
        self.assertFalse(self.host.secrets.exists())
        self.assertFalse((self.host.artifacts / 'model3d-runtime.log').exists())

    def test_native_media_does_not_own_unrelated_model_container_or_images(self):
        for overrides in ({'ADDP_TEST_EXISTING_CONTAINER': 'addp-manager-model3d-runtime'},
                          {'ADDP_TEST_FOREIGN_MODEL_IMAGE': '1'}):
            with self.subTest(overrides=overrides):
                self.host.trace.write_text('')
                result = self.run_gate(ADDP_ONLINE_MANAGER_CASE='native-raster-media', **overrides)
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertNotIn('model3d', self.host.trace.read_text())
                self.assertNotIn('foreign-model-image', self.host.trace.read_text())

    def test_native_media_seed_or_suite_failure_cleans_only_owned_resources(self):
        for failure in ('ADDP_TEST_RASTER_SEED_FAIL', 'ADDP_TEST_SUITE_FAIL'):
            with self.subTest(failure=failure):
                self.host.trace.write_text('')
                result = self.run_gate(ADDP_ONLINE_MANAGER_CASE='native-raster-media', **{failure: '1'})
                self.assertNotEqual(result.returncode, 0)
                trace = self.host.trace.read_text()
                for fragment in ('docker-rm:addp-manager-raster-runtime', 'source-fixture:stop',
                                 'nfs-fixture:stop', 'application-stop', 'infra-down'):
                    self.assertIn(fragment, trace)
                self.assertNotIn('model3d', trace)
                self.assertFalse(self.host.secrets.exists())
                self.assertIn('cleanup=passed', (self.host.artifacts / 'summary.txt').read_text())

    def test_native_media_raster_build_failure_cleans_owned_deployment(self):
        result = self.run_gate(ADDP_ONLINE_MANAGER_CASE='native-raster-media', ADDP_TEST_RASTER_BUILD_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        for fragment in ('source-fixture:stop', 'nfs-fixture:stop', 'docker-rm:addp-manager-online-registry',
                         'application-stop', 'infra-down'):
            self.assertIn(fragment, trace)
        for fragment in ('model3d', 'docker-run:addp-manager-raster-runtime', 'make:test-online'):
            self.assertNotIn(fragment, trace)
        self.assertFalse(self.host.secrets.exists())
        self.assertIn('cleanup=passed', (self.host.artifacts / 'summary.txt').read_text())

    def test_native_media_runtime_cleanup_failure_is_not_reported_as_success(self):
        result = self.run_gate(ADDP_ONLINE_MANAGER_CASE='native-raster-media', ADDP_TEST_RUNTIME_CLEANUP_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        for fragment in ('docker-rm:addp-manager-raster-runtime', 'source-fixture:stop', 'nfs-fixture:stop', 'infra-down'):
            self.assertIn(fragment, trace)
        self.assertNotIn('model3d', trace)
        self.assertFalse(self.host.secrets.exists())
        self.assertIn('cleanup=failed', (self.host.artifacts / 'summary.txt').read_text())

    def test_kml_case_runs_transfer_without_model_services_and_cleans_after_failure(self):
        for failure in ('', 'ADDP_TEST_SUITE_FAIL', 'ADDP_TEST_KML_FIXTURE_FAIL', 'ADDP_TEST_KML_CLEANUP_FAIL'):
            with self.subTest(failure=failure):
                result = self.run_gate(ADDP_ONLINE_MANAGER_CASE='kml-export', **({failure:'1'} if failure else {}))
                self.assertEqual(result.returncode == 0, not failure, result.stdout + result.stderr)
                summary = dict(line.split('=', 1) for line in (self.host.artifacts / 'summary.txt').read_text().splitlines())
                self.assertEqual(summary['result'], 'failed' if failure else 'passed')
                self.assertEqual(summary['cleanup'], 'failed' if failure == 'ADDP_TEST_KML_CLEANUP_FAIL' else 'passed')
                self.assertEqual(summary['infra_cleanup'], 'zero_residuals')
                trace = self.host.trace.read_text()
                for fragment in ('kml-pg-fixture:start', 'kml-pg-fixture:stop', 'infra-down'):
                    self.assertIn(fragment, trace)
                self.assertNotIn('start:-pointcloud-workflow', trace)
                self.assertNotIn('start:-document-workflow', trace)
                self.assertNotIn('model3d-runtime', trace)
                if failure != 'ADDP_TEST_KML_FIXTURE_FAIL':
                    self.assertIn('start:-transfer', trace)
                    self.assertIn('--wait-protection-owners manager,transfer', trace)
                    self.assertIn('manager-case:kml-export', trace)
                self.assertFalse(self.host.secrets.exists())
                self.host.trace.unlink()

    def test_filegdb_export_uses_postgis_and_product_geopython_and_cleans(self):
        result = self.run_gate(ADDP_ONLINE_MANAGER_CASE='filegdb-export')
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        trace = self.host.trace.read_text()
        for fragment in ('kml-pg-fixture:start', 'kml-pg-fixture:stop', 'start:-transfer',
                         'manager-case:filegdb-export', '--services geopython-workflow-engine',
                         'runtime-logs:addp-manager-raster-runtime', 'application-stop', 'infra-down'):
            self.assertIn(fragment, trace)
        for fragment in ('start:-model3d-workflow', 'nfs-fixture:start', 'source-fixture:start'):
            self.assertNotIn(fragment, trace)
        self.assertFalse(self.host.secrets.exists())

    def test_mysql_filegdb_case_owns_only_mysql_and_retains_cleanup_on_failure(self):
        for failure in ('', 'ADDP_TEST_SUITE_FAIL', 'ADDP_TEST_MYSQL_FIXTURE_FAIL'):
            with self.subTest(failure=failure):
                self.host.trace.write_text('')
                result = self.run_gate(ADDP_ONLINE_MANAGER_CASE='filegdb-mysql-export', **({failure: '1'} if failure else {}))
                self.assertEqual(result.returncode == 0, not failure, result.stdout + result.stderr)
                trace = self.host.trace.read_text()
                self.assertIn('mysql-filegdb-fixture:start', trace)
                self.assertIn('mysql-filegdb-fixture:stop', trace)
                self.assertIn('infra-down', trace)
                self.assertNotIn('kml-pg-fixture:start', trace)
                self.assertNotIn('nfs-fixture:start', trace)
                self.assertFalse(self.host.secrets.exists())

    def run_gate(self, check=False, **overrides):
        env = dict(os.environ, PATH=f"{self.host.bin}:{os.environ['PATH']}", GITHUB_ACTIONS="true", RUNNER_OS="Linux",
                   GITHUB_RUN_ID="4242", GITHUB_RUN_ATTEMPT="1",
                   RUNNER_TEMP=str(self.host.root), ADDP_ONLINE_HOST="1", ADDP_ONLINE_HOSTED="1",
                   ADDP_ONLINE_MANAGER_CASE="full", ONLINE_SUITE_INPUT="manager-internal-artifact-lineage", ADDP_ONLINE_ARTIFACT_DIR=str(self.host.artifacts),
                   ADDP_ONLINE_SECRET_DIR=str(self.host.secrets), ADDP_TEST_GATE_TRACE=str(self.host.trace),
                   ADDP_TEST_BACKGROUND_PIDS=str(self.host.background_pids),
                   ADDP_TEST_RUNTIME_SECRET_WITNESS=str(self.host.root / "runtime-secret-witness.env"))
        env.update(overrides)
        return subprocess.run(["bash", "scripts/test/online-hosted-manager-gate.sh"] + (["--check-only"] if check else []),
                              cwd=self.host.repository, env=env, capture_output=True, text=True, timeout=60)

    def test_admission_rejects_personal_or_occupied_environment_without_mutation(self):
        for overrides in ({"GITHUB_ACTIONS": "false"}, {"RUNNER_OS": "macOS"}, {"ADDP_ONLINE_HOSTED": "0"},
                          {"ONLINE_SUITE_INPUT": "compose-public-origin"},
                          {"ADDP_TEST_EXISTING_CONTAINER": "business-minio"}):
            with self.subTest(overrides=overrides):
                result = self.run_gate(check=True, **overrides)
                self.assertNotEqual(result.returncode, 0, result.stderr)
                self.assertFalse(self.host.trace.exists())

    def test_raster_seed_failure_still_removes_product_runtime_and_credentials(self):
        result = self.run_gate(ADDP_TEST_RASTER_SEED_FAIL="1")
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        self.assertIn("docker-rm:addp-manager-raster-runtime", trace)
        self.assertIn("source-fixture:stop", trace)
        self.assertIn("docker-rm:addp-manager-model3d-runtime", trace)
        self.assertIn("infra-down", trace)
        self.assertFalse(self.host.secrets.exists())
        self.assertIn("runtime diagnostic for addp-manager-model3d-runtime",
                      (self.host.artifacts / "model3d-runtime.log").read_text())

    def test_nfs_fixture_failure_still_cleans_both_storage_fixtures(self):
        result = self.run_gate(ADDP_TEST_NFS_FIXTURE_FAIL="1")
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        self.assertIn("nfs-fixture:start", trace)
        self.assertIn("nfs-fixture:stop", trace)
        self.assertIn("source-fixture:stop", trace)
        self.assertIn("infra-down", trace)
        self.assertFalse(self.host.secrets.exists())

    def test_model3d_log_failure_still_cleans_all_owned_resources(self):
        result = self.run_gate(ADDP_TEST_MODEL3D_LOG_FAIL="1")
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        trace = self.host.trace.read_text()
        for item in ("docker-rm:addp-manager-model3d-runtime", "source-fixture:stop", "infra-down"):
            self.assertIn(item, trace)
        self.assertFalse(self.host.secrets.exists())
        self.assertIn("cleanup=failed", (self.host.artifacts / "summary.txt").read_text())

    def test_run_identity_is_required_before_starting_runtime(self):
        for key in ("GITHUB_RUN_ID", "GITHUB_RUN_ATTEMPT"):
            with self.subTest(key=key):
                result = self.run_gate(**{key: ""})
                self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertFalse(self.host.trace.exists())
                self.assertFalse(self.host.secrets.exists())
                self.assertIn("result=failed", (self.host.artifacts / "summary.txt").read_text())

    def test_readiness_does_not_start_any_service(self):
        result = self.run_gate(check=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(self.host.trace.exists())
        self.assertFalse(self.host.secrets.exists())

    def test_owner_startup_and_every_exit_cleanup_use_standard_lifecycle(self):
        result = self.run_gate()
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        trace = self.host.trace.read_text()
        self.assertIn("start:-security", trace)
        self.assertLess(trace.index("install:addp-transfer:prepare-database"), trace.index("start:-manager"))
        self.assertLess(trace.index("install:addp-monitor:prepare-database"), trace.index("start:-monitor"))
        self.assertLess(trace.index("start:-security"), trace.index("start:-manager"))
        self.assertIn("security-url:http://127.0.0.1:8194", trace)
        self.assertIn("--wait-protection-owners manager", trace)
        self.assertLess(trace.index("--wait-protection-owners manager"), trace.index("make:test-online"))
        for item in ("raster-seed", "docker-run:addp-manager-raster-runtime", "source-fixture:start", "start:-meta", "start:-manager", "start:-monitor", "start:-pointcloud-workflow", "start:-document-workflow", "docker-run:addp-manager-model3d-runtime",
                     "make:test-online ONLINE_SUITE=manager-internal-artifact-lineage", "application-stop", "source-fixture:stop", "infra-down"):
            self.assertIn(item, trace)
        self.assertLess(trace.index("application-stop"), trace.index("source-fixture:stop"))
        self.assertFalse(self.host.secrets.exists())
        self.assertIn("infra_cleanup=zero_residuals", (self.host.artifacts / "summary.txt").read_text())
        self.assertFalse((self.host.repository / ".env").exists())
        self.assertIn("runtime diagnostic for addp-manager-model3d-runtime",
                      (self.host.artifacts / "model3d-runtime.log").read_text())
        self.assertLess(trace.index("runtime-logs:addp-manager-model3d-runtime"),
                        trace.index("docker-rm:addp-manager-model3d-runtime"))
        witness = (self.host.root / "runtime-secret-witness.env").read_text()
        evidence = result.stdout + result.stderr + "".join(
            path.read_text() for path in self.host.artifacts.rglob("*") if path.is_file()
        )
        for line in witness.splitlines():
            if line.startswith(("LOKI_READ_TOKEN=", "LOKI_WRITE_TOKEN=", "LOKI_S3_SECRET_KEY=", "LOG_OBSERVER_SERVICE_CLIENT_SECRET=")):
                self.assertTrue(line.split("=", 1)[1] not in evidence, "runtime credential entered artifact")

    def test_suite_failure_still_destroys_owned_source_infra_and_credentials(self):
        result = self.run_gate(ADDP_TEST_SUITE_FAIL="1")
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        for item in ("application-stop", "source-fixture:stop", "infra-down"):
            self.assertIn(item, trace)
        self.assertFalse(self.host.secrets.exists())
        self.assertIn("result=failed", (self.host.artifacts / "summary.txt").read_text())

    def test_preflight_requires_security_with_the_same_build_identity(self):
        gate = importlib.import_module("scripts.test.online-gate")
        self.assertIn(("security", "SECURITY_URL"), gate.SUITES["manager-internal-artifact-lineage"].services)

    def test_protection_wait_failure_never_runs_the_scenario_and_still_cleans(self):
        result = self.run_gate(ADDP_TEST_PROTECTION_WAIT_FAIL="1")
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        self.assertIn("--wait-protection-owners manager", trace)
        self.assertNotIn("make:test-online", trace)
        for item in ("application-stop", "source-fixture:stop", "nfs-fixture:stop", "infra-down"):
            self.assertIn(item, trace)
        self.assertFalse(self.host.secrets.exists())

    def test_security_start_failure_stops_before_manager_and_still_cleans(self):
        self.host._write_repository_script("scripts/dev/start.sh", '''
            #!/usr/bin/env bash
            echo "start:$*" >> "$ADDP_TEST_GATE_TRACE"
            [ "$1" != -security ]
        ''')
        subprocess.run(["git", "add", "scripts/dev/start.sh"], cwd=self.host.repository, check=True)
        subprocess.run(["git", "commit", "-qm", "security startup failure fixture"], cwd=self.host.repository, check=True)
        result = self.run_gate()
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        self.assertIn("start:-security", trace)
        self.assertNotIn("start:-manager", trace)
        self.assertNotIn("make:test-online", trace)
        for item in ("application-stop", "source-fixture:stop", "infra-down"):
            self.assertIn(item, trace)
        self.assertFalse(self.host.secrets.exists())

    def test_build_failure_cleans_registry_without_starting_infra(self):
        result = self.run_gate(ADDP_TEST_BUILD_FAIL="1")
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        self.assertNotIn("infra-up", trace)
        self.assertIn("docker-rm:addp-manager-online-registry", trace)
        self.assertFalse(self.host.secrets.exists())
        self.assertIn("result=failed", (self.host.artifacts / "summary.txt").read_text())

    def test_source_start_failure_cleans_infra_without_starting_application(self):
        result = self.run_gate(ADDP_TEST_FIXTURE_FAIL="1")
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()
        self.assertNotIn("start:-meta", trace)
        self.assertIn("source-fixture:stop", trace)
        self.assertIn("infra-down", trace)
        self.assertFalse(self.host.secrets.exists())


if __name__ == "__main__":
    unittest.main()
