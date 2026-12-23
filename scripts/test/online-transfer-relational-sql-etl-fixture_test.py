import json
import os
import shutil
import stat
import subprocess
import tempfile
import unittest
from pathlib import Path

SCRIPT = Path(__file__).parents[2] / 'business/scripts/online-transfer-relational-sql-etl-fixture.sh'


class OnlineTransferRelationalSQLETLFixtureTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix='addp-online-transfer-sql-etl-')
        self.root = Path(self.temporary.name)
        self.bin = self.root / 'bin'
        self.postgres_state = self.root / 'postgres-running'
        self.mongodb_state = self.root / 'mongodb-running'
        self.doris_state = self.root / 'doris-running'
        self.clickhouse_state = self.root / 'clickhouse-running'
        self.minio_state = self.root / 'minio-running'
        self.rustfs_state = self.root / 'rustfs-running'
        self.schema_state = self.root / 'evolved-schema'
        self.log = self.root / 'fixture.log'
        self.secrets = self.root / 'addp-online-secret-test'
        (self.root / 'business/scripts').mkdir(parents=True)
        self.bin.mkdir()
        self.secrets.mkdir(mode=0o700)
        shutil.copy2(SCRIPT, self.root / 'business/scripts/online-transfer-relational-sql-etl-fixture.sh')
        shutil.copy2(SCRIPT.with_name('online-raster-minio-fixture.py'), self.root / 'business/scripts/online-raster-minio-fixture.py')
        shutil.copytree(SCRIPT.parents[2] / 'transfer/backend/internal/planner/testdata/rustfs-orders',
                        self.root / 'transfer/backend/internal/planner/testdata/rustfs-orders')
        (self.root / 'sitecustomize.py').write_text('''import urllib.request
class Ready:
 status=200
 def __enter__(self): return self
 def __exit__(self,*args): pass
urllib.request.urlopen=lambda *args,**kwargs: Ready()
''')
        self._executable('uname', '#!/bin/bash\n[ "$1" != -s ] || { echo "${ADDP_TEST_OS:-Linux}"; exit; }\necho x86_64\n')
        self._executable('sleep', '#!/bin/bash\nexit 0\n')
        self._executable('timeout', """#!/usr/bin/env python3
import os, subprocess, sys

kill_after, budget, *command = sys.argv[1:]
assert kill_after == '--kill-after=5s'
phase = None
if command[1] == 'pull':
    phase = 'pull'
elif 'addp-transfer-clickhouse-online-disposable' in command:
    if command[1] == 'run':
        phase = 'start'
    elif command[1] == 'port':
        phase = 'port'
    elif any('/proc/1/cmdline' in arg for arg in command):
        phase = 'readiness-process'
    elif 'SELECT 1' in command:
        phase = 'readiness-sql'
    elif '--multiquery' in command:
        phase = 'seed'
if phase:
    with open(os.environ['ADDP_TEST_FIXTURE_LOG'], 'a') as log:
        print(f'timeout:{phase}:{budget}', file=log)
if phase and phase == os.environ.get('ADDP_TEST_CLICKHOUSE_HANG'):
    try:
        sys.exit(subprocess.run(command, timeout=0.25).returncode)
    except subprocess.TimeoutExpired:
        sys.exit(124)
os.execvp(command[0], command)
""")
        self._executable('docker', '''#!/bin/bash
printf 'docker:%s:%s\n' "$1" "${2:-}" >> "$ADDP_TEST_FIXTURE_LOG"
state=$ADDP_TEST_POSTGRES_STATE
case "$*" in
 *addp-transfer-mongodb-online-disposable*) state=$ADDP_TEST_MONGODB_STATE ;;
 *addp-transfer-doris-online-disposable*) state=$ADDP_TEST_DORIS_STATE ;;
 *addp-transfer-clickhouse-online-disposable*) state=$ADDP_TEST_CLICKHOUSE_STATE ;;
 *addp-transfer-upload-online-disposable*) state=$ADDP_TEST_MINIO_STATE ;;
 *addp-transfer-rustfs-online-disposable*) state=$ADDP_TEST_RUSTFS_STATE ;;
esac
case "$1" in
  compose) echo '{"services":{"rustfs":{"image":"test-rustfs:1.0.5"}}}' ;;
  container)
    [ -f "$state" ]
    ;;
  inspect)
    [ -f "$state" ] || exit 1
    case "$*" in
      *com.addp.online-fixture*) cat "$state" ;;
      *"MongoDB state:"*) echo 'MongoDB state: running=false exit=14 oom=false' ;;
      *) echo true ;;
    esac
    ;;
  run)
    if [[ "$*" == *'--entrypoint mc '* ]]; then
      [ -f "$state" ] && [ -n "$MC_HOST_fixture" ] || exit 1
      case "$*" in
        *' mb fixture/addp-later') touch "$state.bucket" ;;
        *' pipe fixture/addp-later/tables/node-future.csv') [ -f "$state.bucket" ] || exit 1
          cat > "$state.later" ;;
        *' pipe fixture/'*) cat > "$state.orders" ;;
        *' cat fixture/'*) cat "$state.orders"
          [ "${ADDP_TEST_RUSTFS_CONTENT_DRIFT:-0}" != 1 ] || printf 'unexpected-byte' ;;
      esac
      exit 0
    fi
    if [ "$state" = "$ADDP_TEST_MINIO_STATE" ] && [ "${ADDP_TEST_MINIO_START_FAIL:-0}" = 1 ]; then exit 1; fi
    printf '%s\n' "$*" >> "$ADDP_TEST_FIXTURE_LOG"
    echo transfer-relational-sql-etl > "$state"
    if [ "$state" = "$ADDP_TEST_CLICKHOUSE_STATE" ] && [ "${ADDP_TEST_CLICKHOUSE_HANG:-}" = start ]; then
      echo 'SECRET_MARKER' >&2
      exec /bin/sleep 30
    fi
    ;;
  pull)
    if [ "${ADDP_TEST_CLICKHOUSE_HANG:-}" = pull ]; then
      echo 'SECRET_MARKER' >&2
      exec /bin/sleep 30
    fi
    ;;
  ps)
    [ "${ADDP_TEST_VERIFY_FAIL:-0}" != 1 ] || exit 1
    [ ! -f "$state" ] || echo fixture-container
    ;;
  rm)
    if [ "$state" = "$ADDP_TEST_MINIO_STATE" ] && [ "${ADDP_TEST_MINIO_RESIDUAL:-0}" = 1 ]; then exit 0; fi
    if [ "$state" = "$ADDP_TEST_MONGODB_STATE" ] && [ "${ADDP_TEST_MONGODB_REMOVE_FAIL:-0}" = 1 ]; then exit 0; fi
    [ "${ADDP_TEST_REMOVE_FAIL:-0}" = 1 ] || rm -f "$state"
    ;;
  port)
    if [ "$state" = "$ADDP_TEST_CLICKHOUSE_STATE" ] && [ "${ADDP_TEST_CLICKHOUSE_HANG:-}" = port ]; then
      echo 'SECRET_MARKER' >&2
      exec /bin/sleep 30
    fi
    echo 127.0.0.1:55435 ;;
  logs)
    echo 'WiredTiger error: SECRET_MARKER'
    ;;
  exec)
    [ -f "$state" ] || exit 1
    case " $* " in
      *" exec mc "*)
        case " $* " in
          *" stat "*) echo '{"status":"success","type":"file","size":7,"etag":"physical-etag","lastModified":"2026-10-18T00:00:00Z"}' ;;
          *" ls "*)
            for name in upload-check.csv points.shp points.shx points.dbf points.cpg points.prj; do
              printf '{"status":"success","type":"file","key":"%s"}\n' "$name"
            done
            [ "${ADDP_TEST_MINIO_EXTRA_OBJECT:-0}" != 1 ] || echo '{"status":"success","type":"file","key":"unowned.txt"}' ;;
          *" cat "*) printf fixture ;;
        esac
        exit 0 ;;
      *pg_isready*) exit 0 ;;
      */addp-doris-init.sh*) [ "${ADDP_TEST_DORIS_READY_FAIL:-0}" != 1 ]; exit $? ;;
      */proc/1/cmdline*)
        if [ "${ADDP_TEST_CLICKHOUSE_HANG:-}" = readiness-process ]; then
          echo 'SECRET_MARKER' >&2
          exec /bin/sleep 30
        fi
        [ "${ADDP_TEST_CLICKHOUSE_READY_FAIL:-0}" != 1 ]; exit $? ;;
      *clickhouse-client*|*mysql*)
        printf 'native-target:%s\n' "$*" >> "$ADDP_TEST_FIXTURE_LOG"
        case "$*" in
          *"SELECT 1"*)
            if [ "${ADDP_TEST_CLICKHOUSE_HANG:-}" = readiness-sql ]; then
              echo 'SECRET_MARKER' >&2
              exec /bin/sleep 30
            fi
            if [ "${ADDP_TEST_CLICKHOUSE_NETWORK_NOT_READY:-0}" = 1 ] && [ ! -f "$state.network-probed" ]; then
              touch "$state.network-probed"
              echo 'ClickHouse network error: SECRET_MARKER' >&2
              exit 210
            fi
            echo 1 ;;
          *--multiquery*)
            if [ "${ADDP_TEST_CLICKHOUSE_HANG:-}" = seed ]; then
              echo 'SECRET_MARKER' >&2
              exec /bin/sleep 30
            fi ;;
          *"FORMAT JSONEachRow"*)
            printf '%s\n' '{"id":3,"payload_hex":"","byte_length":0,"is_null":false,"label":"empty"}' ;;
          *"SELECT COUNT(*)"*"write_failure"*) printf "${ADDP_TEST_COMMITTED_ROWS:-1001}\t1\t1000\t0\n" ;;
          *"SELECT COUNT(*)"*"json_failure"*) printf "1\t1\t0\t0\n" ;;
        esac
        exit 0 ;;
      */proc/1/comm*)
        printf 'mongodb-process-probe\n' >> "$ADDP_TEST_FIXTURE_LOG"
        if [ "${ADDP_TEST_MONGODB_BOOTSTRAP_STUCK:-0}" = 1 ]; then exit 1; fi
        if [ "${ADDP_TEST_MONGODB_BOOTSTRAP_RACE:-0}" = 1 ]; then
          counter_file="$ADDP_TEST_MONGODB_STATE.probes"
          count=0
          [ ! -f "$counter_file" ] || count=$(cat "$counter_file")
          count=$((count + 1))
          echo "$count" > "$counter_file"
          [ "$count" -ge 3 ] || exit 1
        fi
        touch "$ADDP_TEST_MONGODB_STATE.final"
        exit 0 ;;
      *mongosh*) input=$(cat)
        printf 'mongodb-stdin:%s\n' "$input" >> "$ADDP_TEST_FIXTURE_LOG"
        if [[ "$input" == *"ping: 1"* ]] && [ "${ADDP_TEST_MONGODB_READY_FAIL:-0}" = 1 ]; then
          echo 'MongoNetworkError: ECONNREFUSED SECRET_MARKER' >&2; exit 1
        fi
        if [[ "$input" == *"createUser"* ]] && [ "${ADDP_TEST_MONGODB_SEED_FAIL:-0}" = 1 ]; then
          echo 'MongoNetworkError: connection closed SECRET_MARKER' >&2; exit 1
        fi
        if [[ "$input" == *"createUser"* ]] && [ "${ADDP_TEST_MONGODB_BOOTSTRAP_RACE:-0}" = 1 ] &&
          [ ! -f "$ADDP_TEST_MONGODB_STATE.final" ]; then
          echo 'MongoNetworkError: connection closed SECRET_MARKER' >&2; exit 1
        fi
        [[ "$input" != *"countDocuments"* ]] || echo 3
        exit 0 ;;
      *" -Atc "*|*" -c "*) printf 'query:%s\n' "$*" >> "$ADDP_TEST_FIXTURE_LOG" ;;
      *) input=$(cat)
         printf 'stdin:%s\n' "$input" >> "$ADDP_TEST_FIXTURE_LOG"
         if [[ "$input" == *"Manager import rows or geometry differ"* ]] && [ "${ADDP_TEST_IMPORT_GEOMETRY_FAIL:-0}" = 1 ]; then
           echo 'Manager import rows or geometry differ' >&2; exit 1
         fi
         if [[ "$input" == *"ALTER TABLE public.addp_online_transfer_dwd_activity RENAME COLUMN"* ]]; then
           [ "${ADDP_TEST_EVOLVE_FAIL:-0}" != 1 ] || exit 1
           touch "$ADDP_TEST_SCHEMA_STATE"
         fi
         if [[ "$input" == *"CREATE ROLE"* ]] && [ "${ADDP_TEST_SEED_FAIL:-0}" = 1 ]; then
           echo "SECRET_MARKER: $*" >&2
           exit 1
         fi ;;
    esac
    case " $* " in
      *"information_schema.columns"*"addp_online_transfer_binary_target"*) echo 'bytea:YES' ;;
      *"json_build_object"*"addp_online_transfer_binary_target"*)
        printf '%s\n' '{"id":4,"payload_hex":null,"byte_length":null,"is_null":true,"label":"null"}' ;;
      *"json_build_object"*"addp_online_transfer_header_guard"*)
        oid='"4294967295"'
        if [[ "$*" == *'::regclass::oid::bigint'* ]]; then oid=4294967295; fi
        printf '{"oid":%s,"rows":[{"id":1,"label":"original A"},{"id":2,"label":"original B"}]}\n' "$oid" ;;
      *"to_regclass('public.addp_online_transfer_config_check')"*) echo "${ADDP_TEST_PRECHECK_TARGET_ABSENT:-t}" ;;
      *"information_schema.columns"*"addp_wide"*) echo "${ADDP_TEST_WIDE_COLUMNS:-500}" ;;
      *"differences"*) echo "${ADDP_TEST_WIDE_DIFFERENCES:-0}" ;;
      *"string_agg(column_name"*"addp_online_transfer_multi_query_target"*) echo 'id,combined_label,combined_amount' ;;
      *"addp_online_transfer_multi_query_target"*) echo "${ADDP_TEST_MULTI_VALUES:-3|north:active|600.50;3|north:active|600.50;4|east:active|801.50;4|east:active|801.50}" ;;
      *"string_agg(column_name"*"addp_online_transfer_mongodb_ods"*) echo 'activity_id,activity_status,activity_date_raw,activity_level_raw,leader_person_id,leader_nickname_snapshot' ;;
      *"addp_online_transfer_mongodb_ods"*) echo "${ADDP_TEST_MONGODB_VALUES:-activity-1|active|2026-01-01|easy|person-1|Alice;activity-2|inactive|2026-01-02|moderate|person-2|Bob;activity-3|active|2026-01-03|hard|person-3|Carol}" ;;

      *"string_agg(table_name"*) echo "${ADDP_TEST_DATE_TYPES:-addp_online_transfer_dim_activity:date,addp_online_transfer_dwd_activity:timestamp without time zone}" ;;
      *"string_agg(column_name ||"*)
        if [ -f "$ADDP_TEST_SCHEMA_STATE" ]; then echo 'changed'; else echo 'activity_id:text,activity_date:date,person_nickname:text,intensity:text'; fi ;;
      *"string_agg(column_name"*"addp_online_transfer_dwd_activity"*) echo "${ADDP_TEST_DWD_COLUMNS:-activity_id,activity_date,person_display_name,intensity}" ;;
      *"addp_online_transfer_dim_activity"*) echo "${ADDP_TEST_DIM_VALUES:-activity-1|2026-01-01;activity-2|2026-01-02;activity-3|2026-01-03}" ;;
      *"addp_online_transfer_dwd_activity"*)
        if [ -f "$ADDP_TEST_SCHEMA_STATE" ]; then
          echo "${ADDP_TEST_DWD_VALUES:-activity-1|2026-01-01 00:00:00|Alice|EASY;activity-3|2026-01-03 00:00:00|Carol|HARD}"
        else
          echo "${ADDP_TEST_DWD_VALUES:-activity-1|2026-01-01|Alice|EASY;activity-3|2026-01-03|Carol|HARD}"
        fi ;;
      *"numeric_precision"*) echo '8|2' ;;
      *"generated_label"*) echo "${ADDP_TEST_NATIVE_VALUES:-5|1411.50|3|2|5}" ;;
      *"WHERE area"*) echo '5|1411.50|3|2' ;;
      *"CONCAT_WS"*) echo '2|3|4|701.00' ;;
      *"string_agg(column_name"*) echo 'id,region,amount' ;;
      *"COUNT(*) FROM public.addp_online_transfer_sql_etl_source"*) echo 5 ;;
    esac
    ;;
esac
''')
        self.environment = dict(os.environ, PATH=str(self.bin) + os.pathsep + os.environ['PATH'],
                                GITHUB_ACTIONS='true', RUNNER_OS='Linux', RUNNER_TEMP=str(self.root),
                                ADDP_ONLINE_HOST='1', ADDP_ONLINE_HOSTED='1',
                                ADDP_ONLINE_SECRET_DIR=str(self.secrets),
                                ADDP_ONLINE_FIXTURE_ENGINE_DESCRIPTOR_FILE=str(self.secrets / 'transfer-engine.json'),
                                ADDP_ONLINE_FIXTURE_MONGODB_ENGINE_DESCRIPTOR_FILE=str(self.secrets / 'transfer-mongodb-engine.json'),
                                ADDP_TEST_MONGODB_STATE=str(self.mongodb_state), ADDP_TEST_DORIS_STATE=str(self.doris_state), ADDP_TEST_CLICKHOUSE_STATE=str(self.clickhouse_state),
                                ADDP_TEST_MINIO_STATE=str(self.minio_state),
                                ADDP_TEST_RUSTFS_STATE=str(self.rustfs_state),
                                ADDP_ONLINE_TEST_RUN_ID='transfer-fixture-run', PYTHONPATH=str(self.root), ADDP_TEST_SCHEMA_STATE=str(self.schema_state),
                                ADDP_TEST_POSTGRES_STATE=str(self.postgres_state), ADDP_TEST_FIXTURE_LOG=str(self.log))

    def tearDown(self):
        self.temporary.cleanup()

    def _executable(self, name, content):
        path = self.bin / name
        path.write_text(content)
        path.chmod(0o755)

    def run_fixture(self, action, **overrides):
        environment = dict(self.environment)
        environment.update(overrides)
        return subprocess.run(['bash', 'business/scripts/online-transfer-relational-sql-etl-fixture.sh', action],
                              cwd=self.root, env=environment, capture_output=True, text=True, timeout=20)


    def test_object_fixture_reads_independent_stat_and_bytes_and_cleans_source(self):
        started = self.run_fixture('start')
        self.assertEqual(started.returncode, 0, started.stderr)
        descriptor = self.secrets / 'transfer-minio-engine.json'
        self.assertEqual(stat.S_IMODE(descriptor.stat().st_mode), 0o600)
        self.assertEqual(json.loads(descriptor.read_text())['engine_type'], 'minio')
        proof = self.run_fixture('object-facts')
        self.assertEqual(proof.returncode, 0, proof.stderr)
        value = json.loads(proof.stdout)
        self.assertEqual(value['schema_version'], 'addp.manager-object-physical/v1')
        self.assertEqual(len(value['objects']), 6)
        self.assertEqual(value['objects']['upload-check.csv']['size_bytes'], 7)
        extra = self.run_fixture('object-facts', ADDP_TEST_MINIO_EXTRA_OBJECT='1')
        self.assertNotEqual(extra.returncode, 0)
        stopped = self.run_fixture('stop')
        self.assertEqual(stopped.returncode, 0, stopped.stderr)
        self.assertFalse(self.minio_state.exists())

    def test_rustfs_orders_fixture_uploads_exact_bytes_and_checks_cleanup(self):
        started = self.run_fixture('start')
        self.assertEqual(started.returncode, 0, started.stderr)
        descriptor = self.secrets / 'transfer-rustfs-engine.json'
        self.assertEqual(stat.S_IMODE(descriptor.stat().st_mode), 0o600)
        engine = json.loads(descriptor.read_text())
        self.assertEqual(engine['engine_type'], 'rustfs')
        self.assertNotIn(engine['connection_info']['secret_key'], self.log.read_text())
        saved = Path(str(self.rustfs_state) + '.orders')
        self.assertEqual(saved.read_bytes(), (self.root / 'transfer/backend/internal/planner/testdata/rustfs-orders/orders.parquet').read_bytes())
        self.assertEqual(self.run_fixture('rustfs-root-seed').returncode, 0)
        self.assertEqual(Path(str(self.rustfs_state)+'.later').read_bytes(), b'id,name\n38,root-future\n')
        self.assertEqual(saved.read_bytes(), (self.root / 'transfer/backend/internal/planner/testdata/rustfs-orders/orders.parquet').read_bytes())
        self.assertEqual(self.run_fixture('stop').returncode, 0)
        self.assertFalse(self.rustfs_state.exists())

    def test_root_seed_refuses_foreign_rustfs(self):
        self.rustfs_state.write_text('foreign-owner')
        result = self.run_fixture('rustfs-root-seed')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('ownership mismatch', result.stderr)
        self.assertFalse(Path(str(self.rustfs_state)+'.bucket').exists())

    def test_rustfs_fixture_rejects_changed_object_and_cleans_partial_startup(self):
        started = self.run_fixture('start', ADDP_TEST_RUSTFS_CONTENT_DRIFT='1')
        self.assertNotEqual(started.returncode, 0)
        self.assertIn('RustFS orders object differs', started.stderr)
        self.assertFalse((self.secrets / 'transfer-rustfs-engine.json').exists())
        self.assertEqual(self.run_fixture('stop').returncode, 0)
        self.assertFalse(self.rustfs_state.exists())


    def test_object_fixture_failure_and_foreign_ownership_do_not_escape_cleanup(self):
        failed=self.run_fixture('start',ADDP_TEST_MINIO_START_FAIL='1')
        self.assertNotEqual(failed.returncode,0)
        self.assertEqual(self.run_fixture('stop').returncode,0)
        self.assertFalse(self.postgres_state.exists())
        self.assertFalse(self.mongodb_state.exists())
        self.minio_state.write_text('different-owner')
        offset=len(self.log.read_text())
        self.assertNotEqual(self.run_fixture('stop').returncode,0)
        self.assertTrue(self.minio_state.exists())
        self.assertNotIn('docker:rm:',self.log.read_text()[offset:])

    def test_object_fixture_residual_cannot_claim_zero_resources(self):
        self.assertEqual(self.run_fixture('start').returncode,0)
        result=self.run_fixture('stop',ADDP_TEST_MINIO_RESIDUAL='1')
        self.assertNotEqual(result.returncode,0)
        self.assertTrue(self.minio_state.exists())
        self.assertEqual(self.run_fixture('stop').returncode,0)

    def test_import_physical_proof_is_independent_of_other_scenarios(self):
        self.assertEqual(self.run_fixture('start').returncode, 0)
        for state in (self.mongodb_state, self.doris_state, self.clickhouse_state):
            state.unlink()
        offset = len(self.log.read_text())
        result = self.run_fixture('manager-import')
        self.assertEqual(result.returncode, 0, result.stderr)
        query = self.log.read_text()[offset:]
        self.assertIn('ST_AsText', query)
        self.assertIn('ST_SRID', query)
        self.assertIn('POINT(10 20)', query)
        self.assertNotIn('EXCEPT ALL', query)
        failed = self.run_fixture('manager-import', ADDP_TEST_IMPORT_GEOMETRY_FAIL='1')
        self.assertNotEqual(failed.returncode, 0)
        self.assertIn('Manager import rows or geometry differ', failed.stderr)

    def test_binary_roundtrip_reads_each_owned_database_independently(self):
        started = self.run_fixture('start')
        self.assertEqual(started.returncode, 0, started.stderr)
        self.assertIn('addp:type=bytes', self.log.read_text())
        proof = self.run_fixture('binary-roundtrip')
        self.assertEqual(proof.returncode, 0, proof.stderr)
        facts = json.loads(proof.stdout)
        self.assertEqual(facts['source_rows'][0]['payload_hex'], '')
        self.assertIsNone(facts['target_rows'][0]['payload_hex'])
        self.assertEqual(facts['target_column'], 'bytea:YES')
        self.clickhouse_state.write_text('different-owner')
        self.assertNotEqual(self.run_fixture('binary-roundtrip').returncode, 0)
        self.clickhouse_state.write_text('transfer-relational-sql-etl')
        self.assertEqual(self.run_fixture('stop').returncode, 0)

    def test_rejects_import_physical_geometry_failure(self):
        self.assertEqual(self.run_fixture('start').returncode, 0)
        result = self.run_fixture('verify', ADDP_TEST_IMPORT_GEOMETRY_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('Manager import rows or geometry differ', result.stderr)
        self.assertEqual(self.run_fixture('stop').returncode, 0)

    def test_rejects_incomplete_wide_schema_or_rows(self):
        self.assertEqual(self.run_fixture('start').returncode, 0)
        for override in ({'ADDP_TEST_WIDE_COLUMNS': '499'}, {'ADDP_TEST_WIDE_DIFFERENCES': '1'}):
            result = self.run_fixture('verify', **override)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn('wide target', result.stderr)
        self.assertEqual(self.run_fixture('stop').returncode, 0)

    def test_readonly_config_check_target_must_remain_absent(self):
        self.assertEqual(self.run_fixture('start').returncode, 0)
        result = self.run_fixture('verify', ADDP_TEST_PRECHECK_TARGET_ABSENT='f')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('read-only configuration check created a target table', result.stderr)
        self.assertEqual(self.run_fixture('stop').returncode, 0)

    def test_header_snapshot_requires_owned_postgres(self):
        self.assertNotEqual(self.run_fixture('header-target').returncode, 0)
        self.postgres_state.write_text('transfer-relational-sql-etl')
        proof = self.run_fixture('header-target')
        self.assertEqual(proof.returncode, 0, proof.stderr)
        self.assertEqual(json.loads(proof.stdout), {
            'oid': 4294967295, 'rows': [{'id': 1, 'label': 'original A'}, {'id': 2, 'label': 'original B'}],
        })
        self.postgres_state.write_text('another-fixture')
        self.assertNotEqual(self.run_fixture('header-target').returncode, 0)

    def test_owns_projection_filter_verification_and_cleanup(self):
        for action in ('start', 'status', 'evolve', 'verify', 'stop'):
            result = self.run_fixture(action)
            self.assertEqual(result.returncode, 0, result.stderr)
        commands = self.log.read_text()
        self.assertIn('CREATE TABLE public.addp_online_transfer_sql_etl_source', commands)
        self.assertIn("(3, 'north', 'active', 300.25, 'hidden-3')", commands)
        self.assertIn('GRANT SELECT ON public.addp_online_transfer_sql_etl_source, public.addp_wide_source', commands)
        self.assertIn('generate_series(0,499)', commands)
        self.assertIn('EXCEPT ALL', commands)
        self.assertIn('GRANT USAGE, CREATE ON SCHEMA public TO transfer_writer', commands)
        self.assertNotIn('GRANT ALL', commands)
        self.assertIn('--tmpfs /var/lib/postgresql/data', commands)
        self.assertNotIn('business-postgres', commands)
        self.assertFalse(self.postgres_state.exists())
        self.assertFalse(self.mongodb_state.exists())
        self.assertIn('--tmpfs /data/db --tmpfs /data/configdb', commands)
        self.assertIn('mongo:7.0', commands)
        self.assertIn("roles: [{role: 'read', db: 'transfer_fixture'}, {role: 'read', db: 'transfer_neighbor'}]", commands)
        self.assertIn("nickName: 'Alice'", commands)
        mongo_descriptor = self.secrets / 'transfer-mongodb-engine.json'
        self.assertEqual(stat.S_IMODE(mongo_descriptor.stat().st_mode), 0o600)
        mongo = json.loads(mongo_descriptor.read_text())
        self.assertEqual(mongo['engine_type'], 'mongodb')
        self.assertEqual(mongo['connection_info']['user'], 'transfer_reader')
        self.assertEqual(mongo['connection_info']['auth_source'], 'transfer_fixture')
        self.assertNotIn(mongo['connection_info']['password'], commands)
        descriptor = self.secrets / 'transfer-engine.json'
        self.assertEqual(stat.S_IMODE(descriptor.stat().st_mode), 0o600)
        engine = json.loads(descriptor.read_text())
        self.assertEqual(engine['connection_info']['user'], 'transfer_writer')
        self.assertEqual(engine['connection_info']['database'], 'transfer_fixture')
        self.assertEqual(engine['connection_info']['host'], '127.0.0.1')
        self.assertNotIn(engine['connection_info']['password'], commands)

    def test_write_failures_verify_physical_rows_and_clean_all_targets(self):
        self.assertEqual(self.run_fixture('start').returncode, 0)
        checked = self.run_fixture('write-failures')
        self.assertEqual(checked.returncode, 0, checked.stderr)
        evidence = json.loads(checked.stdout)
        self.assertEqual(set(evidence), {'doris', 'clickhouse'})
        for engine in evidence.values():
            self.assertEqual(engine['late_execute_failure']['rows'], 1001)
            self.assertEqual(engine['invalid_json']['rows'], 1)
        bad = self.run_fixture('write-failures', ADDP_TEST_COMMITTED_ROWS='0')
        self.assertNotEqual(bad.returncode, 0)
        self.assertIn('physical row evidence mismatch', bad.stderr)
        for engine in ('doris', 'clickhouse'):
            descriptor = self.secrets / f'transfer-{engine}-engine.json'
            self.assertEqual(stat.S_IMODE(descriptor.stat().st_mode), 0o600)
            self.assertEqual(json.loads(descriptor.read_text())['engine_type'], engine)
        self.assertEqual(self.run_fixture('stop').returncode, 0)
        self.assertFalse(self.doris_state.exists())
        self.assertFalse(self.clickhouse_state.exists())

    def test_clickhouse_retries_sql_network_error_during_startup(self):
        result = self.run_fixture('start', ADDP_TEST_CLICKHOUSE_NETWORK_NOT_READY='1')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('ClickHouse stage=readiness result=passed', result.stdout)
        self.assertNotIn('SECRET_MARKER', result.stdout + result.stderr)
        self.assertEqual(self.log.read_text().count('timeout:readiness-sql:10s'), 2)
        self.assertTrue((self.secrets / 'transfer-clickhouse-engine.json').is_file())
        self.assertEqual(self.run_fixture('stop').returncode, 0)

    def test_clickhouse_startup_hangs_report_stage_and_allow_owned_cleanup(self):
        for stage, budget in (('pull', 300), ('start', 60), ('readiness-process', 10), ('readiness-sql', 10),
                              ('port', 10), ('seed', 30)):
            with self.subTest(stage=stage):
                self.log.unlink(missing_ok=True)
                result = self.run_fixture('start', ADDP_TEST_CLICKHOUSE_HANG=stage)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(f'ClickHouse stage={stage} result=timed_out', result.stderr)
                self.assertNotIn('SECRET_MARKER', result.stdout + result.stderr)
                self.assertIn(f'timeout:{stage}:{budget}s', self.log.read_text())
                self.assertNotIn('ClickHouse stage=seed result=passed', result.stdout)
                self.assertFalse((self.secrets / 'transfer-clickhouse-engine.json').exists())
                stopped = self.run_fixture('stop')
                self.assertEqual(stopped.returncode, 0, stopped.stderr)
                self.assertIn('zero residuals', stopped.stdout)
                for state in (self.postgres_state, self.mongodb_state, self.doris_state, self.clickhouse_state, self.minio_state):
                    self.assertFalse(state.exists())
                for descriptor in self.secrets.glob('*.json'):
                    descriptor.unlink()

    def test_partial_native_target_initialization_still_cleans_owned_containers(self):
        for key in ('ADDP_TEST_DORIS_READY_FAIL', 'ADDP_TEST_CLICKHOUSE_READY_FAIL'):
            result = self.run_fixture('start', **{key: '1'})
            self.assertNotEqual(result.returncode, 0)
            self.assertEqual(self.run_fixture('stop').returncode, 0)
            for state in (self.postgres_state, self.mongodb_state, self.doris_state, self.clickhouse_state):
                self.assertFalse(state.exists())
            for descriptor in self.secrets.glob('*.json'):
                descriptor.unlink()

    def test_requires_github_hosted_linux_before_docker(self):
        for flags in ({'ADDP_ONLINE_HOST': '0'}, {'ADDP_ONLINE_HOSTED': '0'},
                      {'GITHUB_ACTIONS': 'false'}, {'RUNNER_OS': 'macOS'},
                      {'ADDP_ONLINE_OWNER_MANAGED': '1'}, {'ADDP_TEST_OS': 'Darwin'}):
            result = self.run_fixture('start', **flags)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn('GitHub Hosted Linux', result.stderr)
            self.assertFalse(self.log.exists())

    def test_refuses_existing_source_and_foreign_ownership(self):
        self.postgres_state.write_text('foreign-owner')
        self.assertNotEqual(self.run_fixture('start').returncode, 0)
        for action in ('stop', 'evolve', 'verify', 'status'):
            result = self.run_fixture(action)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn('ownership mismatch', result.stderr)
            self.assertTrue(self.postgres_state.exists())

    def test_rejects_incorrect_multi_source_query_rows(self):
        self.assertEqual(self.run_fixture('start').returncode, 0)
        result = self.run_fixture('verify', ADDP_TEST_MULTI_VALUES='3|north:active|600.50')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('multi-source CTE/JOIN/UNION rows differ', result.stderr)

    def test_rejects_native_rows_that_do_not_prove_replace_and_generation(self):
        self.assertEqual(self.run_fixture('start').returncode, 0)
        result = self.run_fixture('verify', ADDP_TEST_NATIVE_VALUES='5|1411.50|5|0|5')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('native target does not prove', result.stderr)

    def test_mongodb_new_collections_are_confined_to_the_owned_fixture(self):
        for action, database in (("mongodb-node-seed", "transfer_fixture"), ("mongodb-root-seed", "transfer_neighbor")):
            self.mongodb_state.write_text("foreign-owner")
            self.assertNotEqual(self.run_fixture(action).returncode, 0)
            self.assertNotIn("later.insertOne", self.log.read_text())
            self.mongodb_state.write_text("transfer-relational-sql-etl")
            result = self.run_fixture(action)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn(f"getSiblingDB('{database}').later.insertOne", self.log.read_text())
            self.log.write_text("")

    def test_refuses_foreign_mongodb_before_creating_or_removing_any_fixture(self):
        self.mongodb_state.write_text('foreign-owner')
        self.assertNotEqual(self.run_fixture('start').returncode, 0)
        self.assertFalse(self.postgres_state.exists())
        self.postgres_state.write_text('transfer-relational-sql-etl')
        result = self.run_fixture('stop')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('ownership mismatch', result.stderr)
        self.assertTrue(self.postgres_state.exists())
        self.assertTrue(self.mongodb_state.exists())

    def test_rejects_chain_duplicate_append_or_wrong_derived_values(self):
        self.assertEqual(self.run_fixture('start').returncode, 0)
        self.assertIn('GRANT SELECT, INSERT, DELETE ON public.addp_online_transfer_dim_activity, public.addp_online_transfer_dwd_activity', self.log.read_text())
        for flags, message in (({'ADDP_TEST_DIM_VALUES': 'activity-1|2026-01-01'}, 'DIM rows differ'),
                               ({'ADDP_TEST_DWD_VALUES': 'activity-1|2026-01-01|Alice|easy'}, 'DWD rows differ')):
            result = self.run_fixture('verify', **flags)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn(message, result.stderr)

    def test_physical_evolution_is_atomic_once_and_retains_least_privilege(self):
        self.assertEqual(self.run_fixture('start').returncode, 0)
        self.assertEqual(self.run_fixture('evolve').returncode, 0)
        commands = self.log.read_text()
        self.assertIn('BEGIN;\nALTER TABLE public.addp_online_transfer_dwd_activity RENAME COLUMN person_nickname TO person_display_name;', commands)
        self.assertIn('TYPE timestamp without time zone USING activity_date::timestamp;\nCOMMIT;', commands)
        self.assertNotIn('GRANT ALTER', commands)
        self.assertNotIn('GRANT ALL', commands)
        self.assertNotEqual(self.run_fixture('evolve').returncode, 0)
        self.assertEqual(self.log.read_text().count('RENAME COLUMN person_nickname'), 1)
        for flags, message in (({'ADDP_TEST_DATE_TYPES': 'addp_online_transfer_dim_activity:date,addp_online_transfer_dwd_activity:date'}, 'expected physical types'),
                               ({'ADDP_TEST_DWD_COLUMNS': 'activity_id,activity_date,person_nickname,intensity'}, 'evolved DWD columns')):
            result = self.run_fixture('verify', **flags)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn(message, result.stderr)

    def test_evolution_failure_and_bad_previous_rows_cannot_claim_success(self):
        self.assertEqual(self.run_fixture('start').returncode, 0)
        for flags in ({'ADDP_TEST_EVOLVE_FAIL': '1'}, {'ADDP_TEST_DWD_VALUES': 'wrong-old-rows'}):
            result = self.run_fixture('evolve', **flags)
            self.assertNotEqual(result.returncode, 0)
            self.assertNotIn('physical schema is evolved', result.stdout)
            self.assertFalse(self.schema_state.exists())

    def test_rejects_incorrect_nested_ods_values(self):
        self.assertEqual(self.run_fixture('start').returncode, 0)
        result = self.run_fixture('verify', ADDP_TEST_MONGODB_VALUES='activity-1|active|wrong-date|easy|person-1|Alice')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('exact nested mapping', result.stderr)

    def test_partial_mongodb_initialization_is_redacted_and_cleans_both_containers(self):
        result = self.run_fixture('start', ADDP_TEST_MONGODB_SEED_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn('SECRET_MARKER', result.stdout + result.stderr)
        self.assertIn('mongodb-fixture-error.log: connection-closed', result.stderr)
        self.assertEqual(self.log.read_text().count('fixture.createUser('), 1)
        self.assertFalse((self.secrets / 'transfer-mongodb-engine.json').exists())
        self.assertEqual(self.run_fixture('stop').returncode, 0)
        self.assertFalse(self.postgres_state.exists())
        self.assertFalse(self.mongodb_state.exists())

    def test_waits_for_final_mongod_before_authentication_and_single_seed(self):
        result = self.run_fixture('start', ADDP_TEST_MONGODB_BOOTSTRAP_RACE='1')
        self.assertEqual(result.returncode, 0, result.stderr)
        commands = self.log.read_text()
        self.assertEqual(commands.count('mongodb-process-probe'), 3)
        self.assertEqual(commands.count('ping: 1'), 1)
        self.assertEqual(commands.count('fixture.createUser('), 1)
        self.assertLess(commands.rindex('mongodb-process-probe'), commands.index('ping: 1'))
        self.assertTrue((self.secrets / 'transfer-mongodb-engine.json').exists())
        self.assertEqual(self.run_fixture('stop').returncode, 0)
        self.assertFalse(self.postgres_state.exists())
        self.assertFalse(self.mongodb_state.exists())

    def test_unfinished_bootstrap_cannot_seed_or_publish_descriptor(self):
        result = self.run_fixture('start', ADDP_TEST_MONGODB_BOOTSTRAP_STUCK='1')
        self.assertNotEqual(result.returncode, 0)
        commands = self.log.read_text()
        self.assertEqual(commands.count('mongodb-process-probe'), 60)
        self.assertNotIn('ping: 1', commands)
        self.assertNotIn('fixture.createUser(', commands)
        self.assertFalse((self.secrets / 'transfer-mongodb-engine.json').exists())
        self.assertNotIn('Traceback', result.stderr)
        self.assertNotIn('SECRET_MARKER', result.stdout + result.stderr)
        self.assertEqual(self.run_fixture('stop').returncode, 0)
        self.assertFalse(self.postgres_state.exists())
        self.assertFalse(self.mongodb_state.exists())

    def test_readiness_failure_reports_only_safe_categories_and_cleans_both_containers(self):
        result = self.run_fixture('start', ADDP_TEST_MONGODB_READY_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('MongoDB state: running=false exit=14 oom=false', result.stderr)
        self.assertIn('mongodb-readiness-error.log: connection-refused', result.stderr)
        self.assertIn('mongodb-startup.log: storage-error', result.stderr)
        self.assertNotIn('SECRET_MARKER', result.stdout + result.stderr)
        for name in ('mongodb-readiness-error.log', 'mongodb-startup.log'):
            path = self.secrets / name
            self.assertIn('SECRET_MARKER', path.read_text())
            self.assertEqual(stat.S_IMODE(path.stat().st_mode), 0o600)
        self.assertEqual(self.run_fixture('stop').returncode, 0)
        self.assertFalse(self.postgres_state.exists())
        self.assertFalse(self.mongodb_state.exists())

    def test_mongodb_residual_cannot_be_hidden_by_successful_postgresql_cleanup(self):
        self.assertEqual(self.run_fixture('start').returncode, 0)
        result = self.run_fixture('stop', ADDP_TEST_MONGODB_REMOVE_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('container remains after cleanup: addp-transfer-mongodb-online-disposable', result.stderr)
        self.assertFalse(self.postgres_state.exists())
        self.assertTrue(self.mongodb_state.exists())

    def test_cleanup_fails_if_container_remains(self):
        self.assertEqual(self.run_fixture('start').returncode, 0)
        result = self.run_fixture('stop', ADDP_TEST_REMOVE_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('container remains', result.stderr)
        self.assertTrue(self.postgres_state.exists())

    def test_cleanup_cannot_claim_zero_residuals_when_docker_verification_fails(self):
        self.assertEqual(self.run_fixture('start').returncode, 0)
        result = self.run_fixture('stop', ADDP_TEST_VERIFY_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('cannot verify container cleanup', result.stderr)

    def test_seed_error_keeps_credentials_out_of_output(self):
        result = self.run_fixture('start', ADDP_TEST_SEED_FAIL='1')
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn('SECRET_MARKER', result.stdout + result.stderr)
        self.assertEqual(self.run_fixture('stop').returncode, 0)
        self.assertFalse(self.postgres_state.exists())


if __name__ == '__main__':
    unittest.main()
