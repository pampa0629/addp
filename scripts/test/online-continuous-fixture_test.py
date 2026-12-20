import json
from importlib import import_module
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parents[2] / 'business/scripts/online-continuous-fixture.sh'


class ContinuousPhysicalFixtureTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix='addp-continuous-fixture-')
        self.root = Path(self.temporary.name).resolve()
        self.secret = self.root / 'addp-online-secret-test'
        self.secret.mkdir(mode=0o700)
        self.bin = self.root / 'bin'
        self.bin.mkdir()
        self.trace = self.root / 'trace.jsonl'
        self.executable('uname', '#!/bin/sh\n[ "$1" = -s ] && echo Linux || echo x86_64\n')
        self.executable('stat', '#!/usr/bin/env python3\nimport os,sys\nprint(oct(os.stat(sys.argv[-1]).st_mode & 0o777)[2:])\n')
        self.executable('sleep', '#!/bin/sh\nexit 0\n')
        self.executable('docker', '''#!/usr/bin/env python3
import json,os,re,sqlite3,sys
from pathlib import Path
args=sys.argv[1:]
root=Path(os.environ['FAKE_ROOT'])
with Path(os.environ['FAKE_TRACE']).open('a') as output: output.write(json.dumps(args)+'\\n')
if args[:2]==['container','inspect']:
    raise SystemExit(0 if (root / args[2]).exists() else 1)
if args[0]=='inspect':
    if 'IPAddress' in args[2]: print('172.22.0.8')
    elif 'com.addp.online-run' in args[2]: print('other-run' if os.environ.get('BAD_OWNER') else 'addp-online-secret-test')
    else: print('continuous')
elif args[0]=='run':
    (root / args[args.index('--name')+1]).touch()
elif args[0]=='rm':
    (root / args[-1]).unlink()
elif args[0]=='logs':
    print(os.environ.get('PG_REPLICATION_LOG', ''), file=sys.stderr)
    if os.environ.get('PG_REPLICATION_LOG_FAIL'): raise SystemExit(1)
elif args[0]=='exec' and 'psql' in args:
    if '-Atqc' in args and 'SELECT current_database()' in args:
        attempts=root / 'pg-ready-attempts'
        count=int(attempts.read_text())+1 if attempts.exists() else 1
        attempts.write_text(str(count))
        if os.environ.get('PG_NEVER_READY') or count <= int(os.environ.get('PG_TCP_FAILURES','0')):
            raise SystemExit(1)
        (root / 'pg-final-ready').touch()
        print('continuous_fixture')
    elif '-c' in args:
        sql=args[args.index('-c')+1]
        if 'pg_replication_slots' in sql: print(os.environ.get('RESIDUAL_CAPTURE','0'))
        elif 'AS actual' in sql:
            if os.environ.get('PHYSICAL_QUERY_FAIL'): raise SystemExit('private business query details')
            rows=[row.split('|') for row in os.environ.get('PHYSICAL_ROWS','').splitlines()]
            if any(len(row)!=3 for row in rows):
                print('f'); raise SystemExit(0)
            db=sqlite3.connect(':memory:')
            db.execute("ATTACH DATABASE ':memory:' AS public")
            table=re.search(r'FROM public\\.(\\w+)',sql).group(1)
            db.execute('CREATE TABLE public.'+table+' (id BIGINT,label TEXT,scan_extra TEXT)')
            db.executemany('INSERT INTO public.'+table+' VALUES(?,?,?)',
                [(int(row[0]),row[1],row[2] if row[2] or os.environ.get('PHYSICAL_EMPTY_STRING') else None) for row in rows])
            db.executemany('INSERT INTO public.'+table+' VALUES(?,?,?)',
                [(100001+i,'private-large-row'*512,None) for i in range(int(os.environ.get('PHYSICAL_SURPLUS_ROWS','0')))])
            # Execute the fixture's SQL, including its cardinality and value predicates.
            print('t' if db.execute(sql.split(';',1)[1]).fetchone()[0] else 'f')
            db.close()
        elif 'SELECT id,label' in sql:
            if os.environ.get('PHYSICAL_QUERY_FAIL'): raise SystemExit('private business query details')
            print(os.environ.get('PHYSICAL_ROWS',''))
    else:
        sql=sys.stdin.read()
        if os.environ.get('REQUIRE_FINAL_PG') and not (root / 'pg-final-ready').exists():
            raise SystemExit('database system is shutting down')
        if 'CREATE TABLE' in sql: (root / 'sources-created').touch()
        if 'FROM addp_transfer.apply_positions' in sql:
            (root / 'target-position.sql').write_text(sql)
            print(os.environ['TARGET_POSITION'])
        if 'json_build_object' in sql and 'pg_replication_slots' in sql:
            (root / 'source-observation.sql').write_text(sql)
            print(os.environ.get('SOURCE_OBSERVATION','{}'))
elif args[0]=='exec' and 'produce' in args:
    sys.stdin.read()
''')
        self.environment = {**os.environ, 'PATH': f'{self.bin}:{os.environ["PATH"]}', 'GITHUB_ACTIONS': 'true',
                            'RUNNER_OS': 'Linux', 'RUNNER_TEMP': str(self.root), 'ADDP_ONLINE_HOSTED': '1',
                            'ADDP_ONLINE_HOST': '1', 'POSTGRES_DB': 'addp_online',
                            'ADDP_ONLINE_SECRET_DIR': str(self.secret), 'REDPANDA_IMAGE': 'redpanda-pinned',
                            'FAKE_ROOT': str(self.root), 'FAKE_TRACE': str(self.trace)}

    def executable(self, name, text):
        path = self.bin / name
        path.write_text(text.replace('#!/usr/bin/env python3', '#!' + sys.executable, 1))
        path.chmod(0o755)

    def tearDown(self):
        self.temporary.cleanup()

    def run_fixture(self, action, *arguments, **env):
        return subprocess.run(['bash', str(SCRIPT), action, *arguments], env={**self.environment, **env},
                              capture_output=True, text=True, timeout=45)

    def test_kafka_grant_records_are_scoped_to_owned_partition_zero(self):
        env = dict(ONLINE_SUITE='transfer-continuous-events', ADDP_ONLINE_CONTINUOUS_CASE='kafka-topic-grants')
        for action in ('produce-grant-1', 'produce-grant-future'):
            self.assertNotEqual(self.run_fixture(action).returncode, 0)
            self.assertNotEqual(self.run_fixture(action, BAD_OWNER='1', **env).returncode, 0)
            result = self.run_fixture(action, **env)
            self.assertEqual(result.returncode, 0, result.stderr)
        calls = [json.loads(line) for line in self.trace.read_text().splitlines()]
        self.assertEqual([call[call.index('produce')+1:call.index('produce')+4] for call in calls if 'produce' in call],
                         [['continuous_events', '--partition', '0'], ['future.events', '--partition', '0']])
        self.assertNotEqual(self.run_fixture('produce-grant-4', **env).returncode, 0)
        rows = '1|business-value-sentinel-1\n2|business-value-sentinel-2'
        for check in ('verify-grant-2', 'verify-grant-replay-2'):
            self.assertEqual(self.run_fixture(check, PHYSICAL_ROWS=rows, **env).returncode, 0)
            self.assertNotEqual(self.run_fixture(check, PHYSICAL_ROWS=rows + '\n3|leak', **env).returncode, 0)

    def test_transaction_fixture_requires_dedicated_case_and_owned_targets(self):
        env = dict(ONLINE_SUITE='transfer-continuous-events', ADDP_ONLINE_CONTINUOUS_CASE='mysql-target')
        self.assertNotEqual(self.run_fixture('install-mysql-inflight', **env).returncode, 0)
        self.assertFalse(self.trace.exists())
        env.update(ADDP_ONLINE_CDC_INFLIGHT='1', BAD_OWNER='1')
        for target in ('postgresql', 'mysql'):
            result = self.run_fixture('hold-mysql-inflight', target, **env)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn('ownership mismatch', result.stderr)
        self.assertTrue(all(json.loads(line)[0] == 'inspect' for line in self.trace.read_text().splitlines()))

    def test_scheduled_rowset_verification_rejects_missing_or_wrong_rows(self):
        self.assertEqual(self.run_fixture('start').returncode, 0)
        correct = '1|business-value-sentinel-sibling\n2|business-value-sentinel-sibling'
        self.assertEqual(self.run_fixture('verify-scheduled', PHYSICAL_ROWS=correct).returncode, 0)
        self.assertNotEqual(self.run_fixture('verify-scheduled', PHYSICAL_ROWS='').returncode, 0)
        self.assertNotEqual(self.run_fixture('verify-scheduled', PHYSICAL_ROWS=correct + '\n3|extra').returncode, 0)

    def test_infra_broker_comparison_uses_only_the_postgres_business_fixture(self):
        result = self.run_fixture('start', ADDP_ONLINE_CONTINUOUS_CASE='infra-broker-providers')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue((self.secret / 'continuous-pg.json').is_file())
        self.assertFalse((self.secret / 'continuous-kafka.json').exists())
        calls = [json.loads(line) for line in self.trace.read_text().splitlines()]
        self.assertFalse(any('addp-continuous-kafka-online-disposable' in call for call in calls if call[0] == 'run'))
        self.assertEqual(self.run_fixture('stop', ADDP_ONLINE_CONTINUOUS_CASE='infra-broker-providers').returncode, 0)

    def test_graceful_stop_peer_fixtures_are_exact_and_only_available_in_that_case(self):
        case = {'ADDP_ONLINE_CONTINUOUS_CASE': 'infra-broker-graceful-stop'}
        result = self.run_fixture('start', **case)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue((self.secret / 'continuous-pg.json').is_file())
        self.assertFalse((self.secret / 'continuous-kafka.json').exists())
        scopes = ('slot_peer', 'publication_peer', 'continuous_scan_sibling')
        present = {'slot_present': True, 'publication_present': True, 'bound': True}
        observed = self.run_fixture('observe-cdc-stop-source', *scopes, SOURCE_OBSERVATION=json.dumps(present), **case)
        self.assertEqual(json.loads(observed.stdout), present)
        query = (self.root / 'source-observation.sql').read_text()
        for fragment in ('BEGIN READ ONLY;', "slot_name=:'slot'", "pubname=:'publication'", "tablename=:'source'"):
            self.assertIn(fragment, query)
        self.assertNotEqual(self.run_fixture('observe-cdc-stop-source', *scopes).returncode, 0)
        self.assertNotEqual(self.run_fixture('observe-cdc-stop-source', *scopes[:2], 'other_table', **case).returncode, 0)
        initial = '1|business-value-sentinel-sibling\n2|business-value-sentinel-sibling'
        marked = initial + '\n3|business-value-sentinel-peer-after-stop'
        self.assertEqual(self.run_fixture('verify-cdc-peer-initial', PHYSICAL_ROWS=initial, **case).returncode, 0)
        self.assertNotEqual(self.run_fixture('verify-cdc-peer-marker', PHYSICAL_ROWS=initial, **case).returncode, 0)
        self.assertEqual(self.run_fixture('insert-cdc-peer-marker', **case).returncode, 0)
        self.assertEqual(self.run_fixture('verify-cdc-peer-marker', PHYSICAL_ROWS=marked, **case).returncode, 0)
        self.assertNotEqual(self.run_fixture('verify-cdc-peer-marker', PHYSICAL_ROWS=marked + '\n4|extra', **case).returncode, 0)
        calls = [json.loads(line) for line in self.trace.read_text().splitlines()]
        self.assertEqual(sum(any('INSERT INTO public.continuous_scan_sibling VALUES (3,' in argument for argument in call)
                             for call in calls), 1)
        self.assertFalse(any('addp-continuous-kafka-online-disposable' in call for call in calls if call[0] == 'run'))
        self.assertEqual(self.run_fixture('stop', **case).returncode, 0)

    def test_dlq_case_uses_independent_business_kafka_and_exact_source_and_target_probes(self):
        case = {'ADDP_ONLINE_CONTINUOUS_CASE': 'infra-broker-dlq'}
        result = self.run_fixture('start', **case)
        self.assertEqual(result.returncode, 0, result.stderr)
        kafka = json.loads((self.secret / 'continuous-kafka.json').read_text())
        self.assertEqual(kafka['connection_info']['bootstrap_servers'], '127.0.0.1:29094')
        self.assertNotEqual(self.run_fixture('produce-dlq-invalid').returncode, 0)
        self.assertEqual(self.run_fixture('produce-dlq-invalid', **case).returncode, 0)
        self.assertEqual(self.run_fixture('produce-dlq-valid', **case).returncode, 0)
        self.assertEqual(self.run_fixture('observe-dlq-source', '0', **case).returncode, 0)
        self.assertNotEqual(self.run_fixture('observe-dlq-source', '2', **case).returncode, 0)
        self.assertEqual(self.run_fixture('verify-dlq-target-empty', PHYSICAL_ROWS='', **case).returncode, 0)
        row = '72|business-value-sentinel-dlq-valid'
        self.assertEqual(self.run_fixture('verify-dlq-target-valid', PHYSICAL_ROWS=row, **case).returncode, 0)
        self.assertNotEqual(self.run_fixture('verify-dlq-target-valid', PHYSICAL_ROWS='71|invalid\n' + row, **case).returncode, 0)
        calls = [json.loads(line) for line in self.trace.read_text().splitlines()]
        writes = [call for call in calls if 'produce' in call]
        self.assertEqual(len(writes), 2)
        self.assertEqual([call[call.index('--key') + 1] for call in writes], ['fixture-invalid-key', 'fixture-valid-key'])
        self.assertTrue(all(call[call.index('--partition') + 1] == '0' for call in writes))
        reads = [call for call in calls if 'consume' in call]
        self.assertEqual(len(reads), 1)
        self.assertEqual(reads[0][reads[0].index('--offset') + 1], '0')
        self.assertEqual(self.run_fixture('stop', **case).returncode, 0)

    def test_separate_source_descriptors_have_private_credentials_and_real_host_address(self):
        result = self.run_fixture('start')
        self.assertEqual(result.returncode, 0, result.stderr)
        pg = json.loads((self.secret / 'continuous-pg.json').read_text())
        kafka = json.loads((self.secret / 'continuous-kafka.json').read_text())
        registration = import_module('scripts.test.online-engine-registration')
        for kind in ('pg', 'kafka'):
            descriptor = registration.load_descriptor(self.secret / f'continuous-{kind}.json')
            self.assertTrue(descriptor['description'])
        self.assertEqual(pg['connection_info']['host'], '172.22.0.8')
        self.assertEqual(kafka['connection_info'], {'bootstrap_servers': '127.0.0.1:29094'})
        self.assertNotIn(pg['connection_info']['password'], result.stdout + result.stderr)
        self.assertEqual((self.secret / 'continuous-pg.json').stat().st_mode & 0o777, 0o600)
        trace = self.trace.read_text()
        self.assertIn('wal_level=logical', trace)
        self.assertIn('com.addp.online-run=addp-online-secret-test', trace)
        self.assertNotIn('createdb', trace)

    def test_native_transfer_uses_fixed_container_advertised_broker_without_host_port(self):
        result = self.run_fixture('start', ONLINE_SUITE='cleanup-native-effects', ADDP_ONLINE_NATIVE_CASE='transfer-engine')
        self.assertEqual(result.returncode, 0, result.stderr)
        descriptor = json.loads((self.secret / 'continuous-kafka.json').read_text())
        self.assertEqual(descriptor['connection_info']['bootstrap_servers'], 'addp-continuous-kafka-online-disposable:29094')
        calls = [json.loads(line) for line in self.trace.read_text().splitlines()]
        broker = next(c for c in calls if c[0] == 'run' and 'addp-continuous-kafka-online-disposable' in c)
        self.assertIn('--network', broker)
        self.assertNotIn('-p', broker)
        self.assertEqual(broker[-1], descriptor['connection_info']['bootstrap_servers'])

    def test_native_transfer_requires_its_explicit_case_before_docker(self):
        for case in ('', 'all', 'manager-success', 'transfer-other'):
            result = self.run_fixture('start', ONLINE_SUITE='cleanup-native-effects', ADDP_ONLINE_NATIVE_CASE=case)
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse(self.trace.exists())

    def test_start_waits_for_final_tcp_database_before_creating_source_tables(self):
        result = self.run_fixture('start', REQUIRE_FINAL_PG='1', PG_TCP_FAILURES='2')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((self.root / 'pg-ready-attempts').read_text(), '3')
        self.assertTrue((self.root / 'sources-created').exists())
        calls = [json.loads(line) for line in self.trace.read_text().splitlines()]
        probes = [call for call in calls if 'SELECT current_database()' in call]
        self.assertEqual(len(probes), 3)
        for call in probes:
            self.assertIn('127.0.0.1', call)
            self.assertIn('continuous_fixture', call)
            self.assertIn('PGPASSWORD', call)
            self.assertIn('PGCONNECT_TIMEOUT', call)

    def test_exhausted_pg_readiness_refuses_seed_and_kafka_start(self):
        result = self.run_fixture('start', REQUIRE_FINAL_PG='1', PG_NEVER_READY='1')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('source PostgreSQL did not become ready', result.stderr)
        self.assertEqual((self.root / 'pg-ready-attempts').read_text(), '60')
        self.assertFalse((self.root / 'sources-created').exists())
        self.assertFalse((self.root / 'addp-continuous-kafka-online-disposable').exists())

    def test_physical_rows_must_match_exactly_and_are_not_printed(self):
        rows = '1|business-value-sentinel-updated\n3|business-value-sentinel-inserted'
        result = self.run_fixture('verify-cdc-mutated', PHYSICAL_ROWS=rows)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, '')
        self.assertNotIn('business-value-sentinel', result.stderr)
        self.assertNotEqual(self.run_fixture('verify-cdc-mutated', PHYSICAL_ROWS=rows + '\n4|unexpected').returncode, 0)
        self.assertNotEqual(self.run_fixture('verify-cdc-mutated', PHYSICAL_ROWS='').returncode, 0)

    def test_initial_probe_codes_distinguish_query_failure_from_mismatch_without_values(self):
        for action, rows in [('verify-cdc-initial', '1|business-value-sentinel-initial\n2|business-value-sentinel-delete'),
                             ('verify-kafka-initial', '1|business-value-sentinel-first\n2|business-value-sentinel-second')]:
            for options, code in [({'PHYSICAL_ROWS': rows}, 0), ({'PHYSICAL_ROWS': 'private-wrong-row'}, 3),
                                  ({'PHYSICAL_QUERY_FAIL': '1'}, 2), ({'BAD_OWNER': '1'}, 2)]:
                with self.subTest(action=action, code=code):
                    result = self.run_fixture(action, **options)
                    self.assertEqual(result.returncode, code)
                    self.assertEqual(result.stdout, '')
                    self.assertNotIn('private', result.stderr); self.assertNotIn('business-value-sentinel', result.stderr)

    def test_additive_schema_and_values_have_exact_physical_oracle(self):
        self.assertEqual(self.run_fixture('alter-cdc').returncode, 0)
        self.assertIn('ALTER TABLE public.continuous_source ADD COLUMN scan_extra text', self.trace.read_text())
        rows = '1|business-value-sentinel-updated|business-value-sentinel-added\n3|business-value-sentinel-inserted|'
        result = self.run_fixture('verify-cdc-altered', PHYSICAL_ROWS=rows)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, '')
        self.assertNotEqual(self.run_fixture('verify-cdc-altered', PHYSICAL_ROWS=rows.replace('sentinel-added', 'sentinel-wrong')).returncode, 0)
        self.assertNotEqual(self.run_fixture('verify-cdc-altered', PHYSICAL_ROWS=rows + '\n4|extra|').returncode, 0)
        rebuilt = self.run_fixture('verify-cdc-rebuilt', PHYSICAL_ROWS=rows)
        self.assertEqual(rebuilt.returncode, 0, rebuilt.stderr)
        self.assertEqual(rebuilt.stdout, '')
        self.assertNotEqual(self.run_fixture('verify-cdc-rebuilt', PHYSICAL_ROWS='1|business-value-sentinel-updated\n3|business-value-sentinel-inserted').returncode, 0)

    def test_additive_oracle_bounds_large_surplus_and_rejects_missing_duplicate_and_wrong_values(self):
        rows = '1|business-value-sentinel-updated|business-value-sentinel-added\n3|business-value-sentinel-inserted|'
        for action in ('verify-cdc-altered','verify-cdc-rebuilt'):
            with self.subTest(action=action):
                self.assertEqual(self.run_fixture(action,PHYSICAL_ROWS=rows,PHYSICAL_EMPTY_STRING='1').returncode,0)
                for values in (rows.splitlines()[0], rows+'\n'+rows.splitlines()[1],
                               rows.replace('sentinel-inserted','sentinel-wrong')):
                    result=self.run_fixture(action,PHYSICAL_ROWS=values)
                    self.assertNotEqual(result.returncode,0)
                    self.assertEqual(result.stdout,'');self.assertEqual(result.stderr,'')
                result=self.run_fixture(action,PHYSICAL_ROWS=rows,PHYSICAL_SURPLUS_ROWS='128')
                self.assertNotEqual(result.returncode,0)
                self.assertEqual(result.stdout,'');self.assertEqual(result.stderr,'')
                result=self.run_fixture(action,PHYSICAL_ROWS=rows,PHYSICAL_QUERY_FAIL='1')
                self.assertNotEqual(result.returncode,0)
                self.assertEqual(result.stdout,'');self.assertEqual(result.stderr,'')
        calls=[json.loads(line) for line in self.trace.read_text().splitlines()]
        queries=[call[call.index('-c')+1] for call in calls if '-c' in call and 'AS actual' in call[call.index('-c')+1]]
        self.assertTrue(queries)
        self.assertTrue(all('ORDER BY id LIMIT 3' in sql and "statement_timeout='3s'" in sql for sql in queries))

    def test_source_observer_is_readonly_exact_named_and_refuses_foreign_or_wildcard(self):
        native = json.dumps({'identity_matches':True, 'slot_active':True, 'wal_status':'reserved',
                             'retained_wal_bytes':'42', 'unacknowledged_wal_bytes':'2',
                             'slot_count':1, 'publication_count':1,
                             'safe_wal_size_bytes':None, 'wal_keep_unlimited':True})
        result = self.run_fixture('observe-cdc-source','owned_slot','owned_pub',SOURCE_OBSERVATION=native)
        self.assertEqual(result.returncode,0,result.stderr)
        self.assertEqual(json.loads(result.stdout),json.loads(native))
        query = (self.root / 'source-observation.sql').read_text()
        for text in ['BEGIN READ ONLY', "s.slot_name=:'slot'", "p.pubname=:'publication'", "tablename='continuous_source'", "s.slot_type='logical'", "s.plugin='pgoutput'"]:
            self.assertIn(text,query)
        self.assertIn("'slot_count', (SELECT count(*) FROM pg_replication_slots)", query)
        self.assertIn("'publication_count', (SELECT count(*) FROM pg_publication)", query)
        calls = [json.loads(line) for line in self.trace.read_text().splitlines()]
        self.assertTrue(any('slot=owned_slot' in call and 'publication=owned_pub' in call for call in calls))
        self.assertNotEqual(self.run_fixture('observe-cdc-source','owned_slot','owned_pub',BAD_OWNER='1').returncode,0)
        for name in ['*', "slot'; DROP TABLE x", 'a'*64]:
            before = self.trace.read_text()
            self.assertNotEqual(self.run_fixture('observe-cdc-source',name,'owned_pub').returncode,0)
            self.assertEqual(self.trace.read_text(),before)

    def test_grant_expiry_reads_the_exact_owned_target_position(self):
        identity = '2ee10000-ad11-4f11-a101-100000000000'
        result = self.run_fixture('observe-kafka-target-position', identity,
                                  ADDP_ONLINE_CONTINUOUS_CASE='pg-source-grant-expiry',
                                  TARGET_POSITION='{"next_offset":2}')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(json.loads(result.stdout), {'next_offset': 2})
        sql = (self.root / 'target-position.sql').read_text()
        self.assertIn('BEGIN READ ONLY;', sql)
        self.assertIn("WHERE apply_identity=:'apply'::uuid", sql)
        self.assertNotEqual(self.run_fixture('observe-kafka-target-position', identity).returncode, 0)
        self.assertNotEqual(self.run_fixture('observe-kafka-target-position', identity,
                                           ADDP_ONLINE_CONTINUOUS_CASE='pg-source-grant-expiry', BAD_OWNER='1').returncode, 0)

    def test_guarded_cdc_replication_log_matches_only_the_owned_slot_and_original_pid(self):
        log = (
            '2026-12-05 01:00:00.000 UTC [41] LOG:  received replication command: START_REPLICATION SLOT "owned_slot" LOGICAL 0/0\n'
            '2026-12-05 01:00:01.001 UTC [75] LOG:  received replication command: START_REPLICATION SLOT "owned_slot_other" LOGICAL 0/1\n'
            '2026-12-05 01:00:02.002 UTC [75] LOG:  disconnection: private client information\n'
            '2026-12-05 01:00:03.003 UTC [41] LOG:  disconnection: private client information\n'
            '2026-12-05 01:00:04.004 UTC [52] LOG:  received replication command: START_REPLICATION SLOT owned_slot LOGICAL 0/2\n'
        )
        args = ('observe-cdc-grant-replication-log', 'owned_slot', '41')
        for case in ('pg-source-grant-expiry', 'pg-source-system-outage', 'pg-source-grant-revocation'):
            with self.subTest(case=case):
                opts = dict(ONLINE_SUITE='transfer-continuous-events',
                            ADDP_ONLINE_CONTINUOUS_CASE=case, PG_REPLICATION_LOG=log)
                result = self.run_fixture(*args, **opts)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(result.stdout.splitlines(), [
                    '2026-12-05T01:00:00.000Z start 41',
                    '2026-12-05T01:00:03.003Z disconnect 41',
                    '2026-12-05T01:00:04.004Z start 52',
                ])
                self.assertNotEqual(self.run_fixture(*args, **opts, BAD_OWNER='1').returncode, 0)
                self.assertNotEqual(self.run_fixture(*args, **opts, PG_REPLICATION_LOG_FAIL='1').returncode, 0)
        self.assertNotEqual(self.run_fixture(*args, ADDP_ONLINE_CONTINUOUS_CASE='full').returncode, 0)

    def test_risk_fault_requires_suite_and_container_owner(self):
        for action in ('risk-pause-source', 'risk-unpause-source', 'risk-drop-slot',
                       'performance-target-lock', 'performance-target-unlock', 'performance-fill', 'performance-clear'):
            with self.subTest(action=action):
                result = self.run_fixture(action, 'owned_slot', 'owned_pub', ONLINE_SUITE='cleanup-native-effects')
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse(self.trace.exists())
                result = self.run_fixture(action, 'owned_slot', 'owned_pub', ONLINE_SUITE='transfer-continuous-events', BAD_OWNER='1')
                self.assertNotEqual(result.returncode, 0)
                calls = [json.loads(line) for line in self.trace.read_text().splitlines()]
                self.assertFalse(any(call[0] in ('pause', 'unpause', 'exec') for call in calls))
                self.trace.unlink()

    def test_risk_slot_drop_checks_inactive_pgoutput_and_exact_publication(self):
        result = self.run_fixture('risk-drop-slot', 'owned_slot', 'owned_pub', ONLINE_SUITE='transfer-continuous-events')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(result.stdout, '')
        # The fake psql captures the query so the deletion fence is tested independently.
        calls = [json.loads(line) for line in self.trace.read_text().splitlines()]
        self.assertTrue(any('slot=owned_slot' in c and 'publication=owned_pub' in c for c in calls))
        script = SCRIPT.read_text().split('  risk-drop-slot)', 1)[1].split('  verify-cdc-altered)', 1)[0]
        for constraint in ['NOT s.active', "s.plugin='pgoutput'", 's.database=current_database()',
                           "tablename='continuous_source'", '\\if :owned_slot', 'pg_drop_replication_slot']:
            self.assertIn(constraint, script)
        before = self.trace.read_text()
        self.assertNotEqual(self.run_fixture('risk-drop-slot', '*', 'owned_pub', ONLINE_SUITE='transfer-continuous-events').returncode, 0)
        self.assertEqual(before, self.trace.read_text())

    def test_nonzero_capture_residual_fails(self):
        self.assertEqual(self.run_fixture('verify-clean').returncode, 0)
        self.assertNotEqual(self.run_fixture('verify-clean', RESIDUAL_CAPTURE='1').returncode, 0)

    def test_stop_refuses_foreign_owned_containers(self):
        (self.root / 'addp-continuous-pg-online-disposable').touch()
        result = self.run_fixture('stop', BAD_OWNER='1')
        self.assertNotEqual(result.returncode, 0)
        self.assertTrue((self.root / 'addp-continuous-pg-online-disposable').exists())
        self.assertNotIn('"rm"', self.trace.read_text())

    def test_owned_stop_removes_both_containers(self):
        for kind in ('pg', 'kafka'):
            (self.root / f'addp-continuous-{kind}-online-disposable').touch()
        result = self.run_fixture('stop')
        self.assertEqual(result.returncode, 0, result.stderr)
        for kind in ('pg', 'kafka'):
            self.assertFalse((self.root / f'addp-continuous-{kind}-online-disposable').exists())

    def test_local_database_profile_and_nonprivate_secret_refused_before_docker(self):
        for env in [{'GITHUB_ACTIONS': 'false'}, {'POSTGRES_DB': 'addp'}, {'RUNNER_TEMP': str(self.bin)}]:
            with self.subTest(env=env):
                self.assertNotEqual(self.run_fixture('start', **env).returncode, 0)
                self.assertFalse(self.trace.exists())
        self.secret.chmod(0o755)
        self.assertNotEqual(self.run_fixture('start').returncode, 0)
        self.assertFalse(self.trace.exists())


if __name__ == '__main__':
    unittest.main()
