import os
import hashlib
from copy import deepcopy
from contextlib import redirect_stdout
from importlib import import_module
from io import StringIO
import json
import subprocess
from pathlib import Path
import tempfile
import unittest
from unittest.mock import Mock, patch

POOL = import_module("scripts.test.sql-pool-consumer-flow-online")
DISPATCH = import_module("scripts.test.online-gate")
CI = import_module("scripts.ci.check-online-ci-registration")


class SQLPoolEvidenceTest(unittest.TestCase):
    def test_preview_load_nearest_rank_p95_and_rate_include_drained_requests(self):
        workers = [[[i * 1_000_000, i * 1_000_000 + 1000, "ok"] for i in range(18)],
                   [[0, 10_000, "http_504_timeout"], [59_000_000, 61_000_000, "client_timeout"]]]
        stats = POOL.preview_load_metrics(workers)
        self.assertEqual(stats, {"peak_in_flight": 2, "attempts": 20, "success": 18, "elapsed_ms": 61_000,
                                 "success_per_minute": 17.7, "p95_ms": 10, "timeouts": 2,
                                 "timeout_reasons": {"http_504_timeout": 1, "client_timeout": 1}, "other_errors": {}})

    def test_preview_load_drains_concurrent_requests_and_keeps_their_timings(self):
        import time
        def preview():
            time.sleep(0.01)
            return "ok"
        workers = POOL.preview_load_stage(2, preview, seconds=0.06)
        stats = POOL.preview_load_metrics(workers)
        self.assertEqual(stats["peak_in_flight"], 2)
        self.assertTrue(all(worker and worker[-1][1] >= 59_999 for worker in workers))
        self.assertTrue(all(0 <= start < 60_000 and end > start for worker in workers for start, end, _ in worker))
        self.assertEqual(stats["success"], sum(map(len, workers)))

    def test_preview_benchmark_requires_the_expected_row_and_classifies_timeouts(self):
        reader = Mock()
        rows = [{"id": 7, "label": "sample"}]
        for status, data, want in [(200, {"preview_type": "table", "data": {"rows": rows}}, "ok"),
                                   (200, {"preview_type": "table", "data": {"rows": []}}, "wrong_sample"),
                                   (403, {}, "http_403"), (504, {}, "http_504_timeout")]:
            reader.request.return_value = Mock(status=status, payload=data)
            self.assertEqual(POOL.benchmark_preview(reader, "/preview", rows), want)
        def timeout(*_):
            raise POOL.SUPPORT.SuiteError("transport failed") from TimeoutError()
        reader.request.side_effect = timeout
        self.assertEqual(POOL.benchmark_preview(reader, "/preview", rows), "client_timeout")

    def test_mysql_node_grant_requires_real_selects_only_for_allowed_tables(self):
        runner = import_module("scripts.test.security-mysql-owner-protection-online")
        for fault in ("", "missing allowed SELECT", "revoked SELECT", "unrelated denial"):
            with self.subTest(fault=fault), tempfile.TemporaryDirectory() as directory:
                grantor, reader, pending = Mock(), Mock(), Mock()
                def grant(method, path, statuses, body):
                    if path.endswith("/revoke"):
                        return Mock(payload={})
                    self.assertEqual(body["node_recursive"], False)
                    self.assertEqual(body["catalog_path"]["segments"][-1]["term"], "database")
                    pending.assert_called_once()
                    return Mock(payload=dict(body, engine_id="4", operator_principal_id="11"))
                grantor.request.side_effect = grant
                counts = iter([0, 0 if fault == "missing allowed SELECT" else 1, 0, 1, 0, 0, 0, 0, 1, 2 if fault == "revoked SELECT" else 1])
                def native(engine, sql):
                    if "general_log" in sql:
                        self.assertIn("command_type IN ('Query','Execute')", sql)
                        self.assertIn("COUNT(CASE WHEN BINARY argument=BINARY 'SELECT 1 FROM `", sql)
                        self.assertIn("(from|join)", sql)
                        probes = native.calls % 2
                        native.calls += 1
                        return Mock(stdout=f"{next(counts) + probes}\t{probes}")
                    self.assertIn("pool_control.node_future", sql)
                    return Mock()
                native.calls = 0
                def result(i, value=None):
                    if value is not None:
                        return dict(execution_id=str(i), status="success", metadata={"result":{"summary":{"preview_rows":[{"id":value}]}}})
                    return dict(execution_id=str(i), status="failed", error_details={
                        "code":"different" if fault == "unrelated denial" else "develop.query.source_read_denied",
                        "diagnostic":{"stage":"authorization","reason":"permission_denied"}})
                executions = [result(1,37), result(2,41), result(3), result(4), result(5)]
                with patch.object(POOL.REGISTRATION, "source_grant_participants", return_value=("11","12")), \
                     patch.object(POOL.SUPPORT, "wait_for_scan", return_value="scan"), \
                     patch.object(POOL.SUPPORT, "required_environment", return_value=directory), \
                     patch.object(POOL, "sql", side_effect=native), \
                     patch.object(runner, "develop_execution", side_effect=executions):
                    if fault:
                        with self.assertRaises(POOL.SUPPORT.SuiteError):
                            POOL.verify_mysql_database_grant(grantor, reader, 2, 4, pending)
                        self.assertFalse((Path(directory) / "mysql-node-read.json").exists())
                    else:
                        POOL.verify_mysql_database_grant(grantor, reader, 2, 4, pending)
                        checks = json.loads((Path(directory) / "mysql-node-read.json").read_text())["checks"]
                        self.assertEqual({k:v["source_selects"] for k,v in checks.items()},
                                         {"existing":1,"future":1,"same_name_outside":0,"join_outside":0,"revoked":0})

                        self.assertTrue(all(row["identity_probes"] == 1 for row in checks.values()))

    def test_mysql_observer_rejects_unverified_native_log_type_or_conversion(self):
        valid = {"argument_type": "mediumblob", "binary_lower": "53454C454354", "decoded_lower": "73656C656374"}
        for facts in (valid, {**valid, "decoded_lower": valid["binary_lower"]}, {**valid, "argument_type": "mediumtext"}):
            with self.subTest(facts=facts), patch.object(POOL, "sql", return_value=POOL.subprocess.CompletedProcess(
                [], 0, stdout=json.dumps(facts), stderr=""
            )):
                if facts == valid:
                    self.assertEqual(POOL.mysql_log_contract(), valid)
                else:
                    with self.assertRaisesRegex(POOL.SUPPORT.SuiteError, "native log text contract"):
                        POOL.mysql_log_contract()

    def test_page_lifecycle_cannot_omit_system_frontend(self):
        root = Path(__file__).resolve().parents[2]
        registry = {POOL.NAME: DISPATCH.SUITES[POOL.NAME]}
        CI.validate_sql_pool_profile(root, registry)
        lifecycle = root / "scripts/test/online-hosted-sql-pool-gate.sh"
        original = Path.read_text

        def without_system(path, *args, **kwargs):
            text = original(path, *args, **kwargs)
            return text.replace("targets=(-system ", "targets=(") if path == lifecycle else text

        with patch.object(Path, "read_text", without_system):
            with self.assertRaisesRegex(CI.RegistrationError, "System frontend lifecycle"):
                CI.validate_sql_pool_profile(root, registry)

    def test_only_manager_backend_uses_gate_after_native_url_generation(self):
        root = Path(__file__).resolve().parents[2]
        lifecycle = (root / "scripts/test/online-hosted-sql-pool-gate.sh").read_text()
        start = (root / "scripts/dev/start.sh").read_text()
        generate_urls = start.split("generate_service_urls() {", 1)[1].split("\n}", 1)[0]
        loop = lifecycle.split('unset hosted_deploy_password\n', 1)[1].split("\ndone", 1)[0]
        probe = '''
export SERVICE_HOST=localhost META_BACKEND_PORT=8082 META_URL=http://localhost:8082
proxy_url=http://127.0.0.1:49999
targets=(-system -security -meta -manager -develop)
run_daemon_launcher_logged() (
    shift
    while [[ "$1" == *=* ]]; do export "$1"; shift; done
    shift
    generate_service_urls
    printf '%s=%s\\n' "$*" "$META_URL"
)
'''
        outcome = subprocess.run(["bash", "-c", "generate_service_urls() {" + generate_urls
            + "\n}\n" + probe + loop + "\ndone"], check=True, capture_output=True, text=True)
        self.assertEqual(outcome.stdout.splitlines(), [
            f"scripts/dev/start.sh {args}=http://localhost:{port}" for args, port in (
                ("-system", 8082), ("-security", 8082), ("-meta", 8082),
                ("--exact-process -manager", 49999), ("-manager", 8082), ("-develop", 8082))])

    credentials = {name: str(i) * 48 for i, name in enumerate(("initial", "account", "rotated", "warm", "invalidated"))}

    def fingerprints(self):
        return {hashlib.sha256(value.encode()).hexdigest() for value in self.credentials.values()}

    def test_diagnostics_detect_undisclosed_fault_password_even_inside_hex(self):
        check = """
            import {containsFixtureCredential} from './console/frontend/e2e/online/fixture-control.js'
            const fingerprints = JSON.parse(process.argv[1])
            const detect = value => containsFixtureCredential({nested: [value]}, fingerprints)
            console.log(JSON.stringify([detect('a' + '4'.repeat(48) + 'b'), detect('b'.repeat(64))]))
        """
        result = subprocess.run(["node", "--input-type=module", "-e", check, json.dumps(sorted(self.fingerprints()))],
                                cwd=POOL.ROOT, capture_output=True, check=True, timeout=10)
        self.assertEqual(json.loads(result.stdout), [True, False])

    def test_local_page_uses_only_owned_barriers_and_never_gets_database_passwords(self):
        with tempfile.TemporaryDirectory() as tmp:
            private = Path(tmp)
            sample = dict(engine_type="mysql", engine_id=9, namespace="fixture", table="orders")
            (private / "pool-expectations.json").write_text(json.dumps({"cases": [sample]}))
            (private / "mysql-credentials.json").write_text(json.dumps(self.credentials))
            gate = private / "meta"
            gate.mkdir()
            environment = {POOL.LOCAL_RUN: "addp-sql-pool-local-" + "1" * 32, "ADDP_ONLINE_SECRET_DIR": tmp,
                           "ADDP_POOL_META_GATE": str(gate), "DOCKER_HOST": "private", "PATH": os.environ["PATH"]}
            with self.assertRaisesRegex(RuntimeError, "page failed"):
                with POOL.browser_environment(environment, private, private / "report", POOL.ROOT) as env:
                    inputs = Path(env["ADDP_ONLINE_POOL_INPUTS"])
                    control = Path(env["ADDP_ONLINE_FIXTURE_CONTROL"])
                    self.assertNotIn("DOCKER_HOST", env)
                    self.assertNotIn("ADDP_ONLINE_SECRET_DIR", env)
                    self.assertNotIn("ADDP_POOL_META_GATE", env)
                    page = json.loads(inputs.read_text())
                    self.assertEqual(page["forms"], {})
                    self.assertEqual(set(page["fingerprints"]["mysql"]), self.fingerprints())

                    def request(action):
                        return subprocess.run(["node", "--input-type=module", "-e",
                            "import {controlFixture} from './console/frontend/e2e/online/fixture-control.js';"
                            "console.log(JSON.stringify(controlFixture(process.cwd(), process.argv[1], 3000)))", action],
                            cwd=POOL.ROOT, capture_output=True, env=env, timeout=10)
                    for action in ("rotate-password mysql", "meta mysql spatial", "barrier postgresql acquire queue",
                                   "barrier mysql release capacity", "meta mysql ../identity.env", "stop mysql"):
                        self.assertNotEqual(request(action).returncode, 0)
                    self.assertEqual(json.loads(request("meta mysql queue").stdout), {"ok": True})
                    (gate / "armed").rename(gate / "held")
                    self.assertEqual(json.loads(request("meta mysql held").stdout)["target"], "9\nfixture.orders")
                    with patch.object(POOL.online_browser, "fixture_result", return_value={"stage": "acquire"}) as run:
                        self.assertEqual(json.loads(request("barrier mysql acquire queue").stdout), {"stage": "acquire"})
                        self.assertEqual(run.call_args.args[0][-4:], ["--barrier-operation", "acquire", "--barrier-purpose", "queue"])
                    raise RuntimeError("page failed")
            self.assertFalse(inputs.parent.exists())
            self.assertFalse(control.parent.exists())
            self.assertTrue((private / "mysql-credentials.json").exists())

    def test_verified_browser_output_is_returned_to_online_dispatcher(self):
        evidence = {"schema_version": "addp.sql-pool-console/v16", "run_id": "run-pool", "cases": []}
        processes = {"system": [19, "9"], "develop": [23, "12"], "manager": [40, "89"]}
        with tempfile.TemporaryDirectory() as tmp:
            private = Path(tmp)
            expected = {"cases": [{"engine_type": engine} for engine in POOL.PROFILES]}
            (private / "pool-expectations.json").write_text(json.dumps(expected))
            for engine in POOL.PROFILES:
                (private / f"{engine}-credentials.json").write_text(json.dumps(self.credentials))
            (private / "sql-pool-cold-config.json").write_text(json.dumps({
                "run_id": "run-pool", "before_stop": {**processes, "manager": [24, "13"]}, "cases": {},
            }))

            def browser(*args, env, **kwargs):
                self.assertNotIn("ADDP_ONLINE_SECRET_DIR", env)
                self.assertNotIn("ADDP_ONLINE_POOL_PRIVATE", env)
                self.assertNotIn("ADDP_POOL_META_GATE", env)
                inputs = Path(env["ADDP_ONLINE_POOL_INPUTS"])
                self.assertEqual(inputs.stat().st_mode & 0o777, 0o600)
                self.assertEqual(inputs.parent.stat().st_mode & 0o777, 0o700)
                self.assertNotIn(private, inputs.parents)
                self.assertEqual(list(inputs.parent.iterdir()), [inputs])
                page = json.loads(inputs.read_text())
                self.assertEqual(page["expected"], expected)
                for engine in POOL.PROFILES:
                    self.assertEqual(page["forms"][engine], {k: v for k, v in self.credentials.items() if k != "invalidated"})
                    self.assertNotIn(self.credentials["invalidated"], inputs.read_text())
                    self.assertEqual(set(page["fingerprints"][engine]), self.fingerprints())
                Path(env["ADDP_ONLINE_POOL_REPORT"]).write_text(json.dumps(evidence))
                return POOL.subprocess.CompletedProcess(args, 0)

            stdout = StringIO()
            with patch.dict(os.environ, {"ADDP_ONLINE_TEST_RUN_ID": "run-pool"}), patch.object(POOL, "process_identity", return_value=processes), \
                 patch.object(POOL, "validate_browser") as validate, \
                 patch.object(POOL.subprocess, "run", side_effect=browser), redirect_stdout(stdout):
                POOL.run(private, private)
            validate.assert_called_once_with(evidence, expected)
            self.assertEqual(DISPATCH._parse_stage_report("scenario", stdout.getvalue()), evidence)

    def test_native_postgres_evidence_requires_reader_and_sample_table_select(self):
        lines = """
pid=27 user=pool_reader LOG:  statement: SELECT * FROM "public"."pool_source" LIMIT 1
pid=27 user=pool_reader LOG:  statement: SELECT id FROM public.pool_source
pid=28 user=pool_reader LOG:  execute stmtcache_1: SELECT id, label
    FROM public.pool_source
pid=29 user=pool_reader LOG:  statement: SELECT 'pool_source' FROM pg_class
pid=30 user=fixture_admin LOG:  statement: SELECT * FROM public.pool_source
pid=31 user=pool_reader LOG:  statement: SELECT * FROM public.pool_source_other
pid=32 user=pool_reader LOG:  statement: SELECT 1
pid=33 user=pool_reader LOG:  statement: UPDATE pool_source SET id=0
pid=34 user=pool_reader LOG:  execute stmt_2: DECLARE addp_query_read_cursor NO SCROLL CURSOR FOR SELECT id FROM ONLY "public"."pool_source"
pid=35 user=pool_reader LOG:  statement: DECLARE addp_transfer_read_cursor NO SCROLL CURSOR FOR
    SELECT label FROM ONLY public.pool_source
pid=36 user=pool_reader LOG:  statement: LOCK TABLE ONLY public.pool_source IN ACCESS SHARE MODE
pid=37 user=pool_reader LOG:  statement: FETCH FORWARD 0 FROM addp_query_read_cursor
pid=38 user=pool_reader LOG:  statement: DECLARE addp_query_read_cursor NO SCROLL CURSOR FOR SELECT id FROM ONLY public.pool_source_other
"""
        self.assertEqual(POOL.pg_statement_counts(lines), {27: 2, 28: 1, 34: 1, 35: 1})

    def test_native_postgres_evidence_separates_credential_changes(self):
        lines = """
pid=41 user=pool_reader LOG:  statement: SELECT id FROM public.pool_source
pid=42 user=pool_reader_next LOG:  execute stmt_1: SELECT id FROM public.pool_source
pid=43 user=pool_reader_next_extra LOG:  statement: SELECT id FROM public.pool_source
pid=44 user=pool_reader_next LOG:  statement: SELECT id FROM public.pool_source_other
"""
        self.assertEqual(POOL.pg_statement_counts(lines, "pool_reader"), {41: 1})
        self.assertEqual(POOL.pg_statement_counts(lines, "pool_reader_next"), {42: 1})
        with self.assertRaisesRegex(POOL.SUPPORT.SuiteError, "unknown SQL pool fixture reader"):
            POOL.pg_statement_counts(lines, "fixture_admin")

    def connection_evidence(self):
        expected = {"run_id": "run-pool", "principal_id": "4", "operator_principal_id": "6", "cases": []}
        evidence = {"schema_version": "addp.sql-pool-console/v16", "run_id": "run-pool",
                    "consumer_principal_id": "4", "operator_principal_id": "6", "cases": []}
        for engine_id, engine in ((5, "postgresql"), (8, "mysql")):
            source = {"container_id": engine, "database": "pool_fixture", "native_id": "native-" + engine}
            expected["cases"].append({"engine_id": engine_id, "engine_type": engine, "source_identity": source, "item_id": engine_id + 20})
            case = {"engine_id": engine_id, "engine_type": engine, "source_identity": source, "changes": []}
            native = {"source_identity": source, "reader": POOL.PREWARM_READER}
            case["prewarm"] = {
                "disabled": {"version": 1, "initial": 0, "idle": 1, "reader": POOL.PREWARM_READER},
                "enabled": {"version": 2, "initial": 2, "idle": 2, "reader": POOL.PREWARM_READER},
                "reset": {"version": 3, "initial": 0, "idle": 1, "reader": POOL.READER},
                "cold": {**native, "active_ids": [], "idle_ids": [], "statement_counts": {}},
                "before": {**native, "active_ids": [95, 96], "idle_ids": [95, 96], "validated_idle_ids": [95, 96], "statement_counts": {}},
                "after": {**native, "active_ids": [95, 96], "idle_ids": [95, 96], "validated_idle_ids": [95, 96], "statement_counts": {"96": 1}},
                "reused": [96], "rows": 1, "requests_before": 0, "requests_after": 1,
            }
            case["cold_start"] = {
                "version": 1, "before": {**native, "active_ids": [77, 78], "idle_ids": [77, 78], "validated_idle_ids": [77, 78], "statement_counts": {}},
                "after": {**native, "statement_counts": {"78": 1}}, "requests_before": 0, "requests_after": 1, "rows": 1,
            }
            for stage in ("cold", "before", "after"):
                case["prewarm"][stage]["statement_counts"]["78"] = 1
            anchor = {"engine": engine, "run_id": "run-pool", "source_identity": source, "holder_id": 101}
            waiters = [{"id": pid, "phase": "native"} for pid in [95, 96]]
            case["prewarm"]["capacity"] = {
                "acquired": {**anchor, "stage": "acquire", "held": True, "waiters": []},
                "snapshots": [{"elapsed_ms": interval * 1500, "active_ids": [95, 96], "sent": [1]*4, "rows": [0]*4,
                               "lock": {**anchor, "stage": "observe", "held": True, "waiters": waiters}}
                              for interval in range(4)],
                "released": {**anchor, "stage": "release", "held": False, "waiters": []},
                "sent": [4]*4, "rows": [4]*4, "recovery_rows": 1,
                "final": {**native, "active_ids": [95, 96], "idle_ids": [95, 96],
                          "statement_counts": {"78": 1, "95": 9, "96": 9}},
            }
            previous_ids = {"manager": [1], "develop": [2]}
            previous_execution = f"{engine}-initial"
            for index, phase in enumerate(POOL.PHASES):
                reader = POOL.READERS[0] if phase == "address" else POOL.READERS[1]
                old_reader = POOL.READERS[0] if phase in ("address", "account") else POOL.READERS[1]
                fields = {"address": ["host"], "account": ["password", "user"], "password": ["password"], "pool": ["pool_max_idle_conns"]}[phase]
                change = {"phase": phase, "before_version": index + 3, "after_version": index + 4,
                          "changed_fields": fields, "same_engine_confirmed": phase == "address",
                          "host": "localhost", "database": "pool_fixture", "reader": reader,
                          "max_open": 2, "max_idle": 0 if phase == "pool" else 1,
                          "connection_online": True, "consumers": {}}
                for offset, consumer in enumerate(("manager", "develop")):
                    fresh = [3 + 2 * index + offset]
                    proof = {"old_ids": previous_ids[consumer], "new_ids": fresh, "old_active_after": [] if phase in ("account", "pool") else fresh,
                             "active_after": [] if phase == "pool" else fresh, "old_reader": old_reader,
                             "reader": reader, "before_rows": 1, "after_rows": 1}
                    if consumer == "develop":
                        following = f"{engine}-{phase}"
                        proof["execution_ids"] = [previous_execution, following]
                        previous_execution = following
                    change["consumers"][consumer] = proof
                    previous_ids[consumer] = fresh
                if phase == "password":
                    change["password_proof"] = {"engine": engine, "run_id": "run-pool", "reader": POOL.READERS[1],
                        "source_identity": source, "old_password_rejected": True, "new_password_accepted": True}
                case["changes"].append(change)
            recovery = {"source_identity": source, "failed_read_ids": [], "restored_read_status": 200,
                        "manager_unavailable": {"notice_visible": True, "stale_rows_visible": False, "preview_requests": 0},
                        "develop_unavailable": {"engine_id": engine_id, "connection_status": "offline", "disabled": True,
                                                "submitted_executions": 0, "source_read_status": 200},
                        "consumers": {"manager": {"before_ids": [11], "new_ids": [12], "active_after": [], "rows": 1},
                                      "develop": {"new_ids": [13], "active_after": [], "rows": 1,
                                                  "previous_execution_id": previous_execution, "execution_id": f"{engine}-restored"}}}
            for stage, restored in (("invalidated", False), ("restored", True)):
                recovery[stage] = {"engine": engine, "run_id": "run-pool", "stage": stage, "reader": POOL.READERS[1],
                                   "source_identity": source, "configured_password_accepted": restored,
                                   "alternative_password_accepted": not restored}
                recovery["online" if restored else "offline"] = {"engine_version": 7,
                    "connection_status": "online" if restored else "offline", "probe_success": restored}
            case["recovery"] = recovery
            concurrency = {"source_identity": source,
                "configuration": {**deepcopy(case["changes"][-1]), "before_version": 7, "after_version": 8,
                                  "phase": "concurrent", "max_idle": 1},
                "old_id": 14, "new_id": 15, "old_execution_id": f"{engine}-concurrent-old",
                "new_execution_id": f"{engine}-concurrent-new", "query_active_after": [15],
                "manager_new_ids": [16], "manager_active_after": [15, 16], "rows": {"old": 1, "new": 1, "manager": 1}}
            concurrency["configuration"].pop("consumers")
            for stage, operation, held, waiters in (("acquired", "acquire", True, []),
                    ("old_blocked", "observe", True, [{"id": 14, "phase": "old"}]),
                    ("both_blocked", "observe", True, [{"id": 14, "phase": "old"}, {"id": 15, "phase": "new"}]),
                    ("released", "release", False, [])):
                concurrency[stage] = {"engine": engine, "run_id": "run-pool", "source_identity": source,
                                      "stage": operation, "holder_id": 99, "held": held, "waiters": waiters}
            case["concurrency"] = concurrency
            anchors = {"engine": engine, "run_id": "run-pool", "source_identity": source}
            queue = {**anchors, "holder_id": 101, "stage": "acquire", "held": True, "waiters": []}
            holders = {**queue, "stage": "observe", "waiters": [{"id": 102, "phase": "holder"}, {"id": 103, "phase": "manager"}]}
            native = {**holders, "holder_id": 104, "waiters": [{"id": 105, "phase": "native"}]}
            case["saturation"] = {
                "configuration": {**concurrency["configuration"], "before_version": 8, "after_version": 9,
                                  "phase": "saturation", "changed_fields": ["pool_max_open_conns"], "max_open": 1},
                "queue": queue, "holders": holders, "queue_terminal": {
                    **holders, "waiters": deepcopy(holders["waiters"][:1]),
                },
                "released": {**queue, "stage": "release", "held": False},
                "queued": {"execution_id": f"{engine}-queued", "status": "timeout", "reason": "connection_acquisition_timeout",
                           "elapsed_ms": 120_000, "during": deepcopy(holders), "heading": "获取数据库连接超时。"},
                "native": {"execution_id": f"{engine}-native", "status": "timeout", "reason": "sql_execution_timeout",
                           "elapsed_ms": 120_000, "during": native, "heading": "数据库 SQL 执行超时。"},
                "manager_queued": {"http_status": 504, "elapsed_ms": 55_000, "code": "preview_connection_acquisition_timeout",
                                   "heading": "获取数据库连接超时。", "during": deepcopy(holders)},
                "manager_native": {"http_status": 504, "elapsed_ms": 55_000, "code": "preview_sql_execution_timeout", "heading": "数据库 SQL 执行超时。"},
                "engine_status": "online",
                "holder_execution_id": f"{engine}-holder", "recovered_execution_id": f"{engine}-recovered",
                "recovered_manager_rows": 1,
            }
            case["idle"] = {"configuration": {
                "before_version": 9, "after_version": 10, "before_idle_seconds": 0, "idle_seconds": 20, "max_open": 1, "max_idle": 1,
            }, "final_version": 10, "consumers": {}}
            for owner, old, new in (("manager", 106, 107), ("develop", 108, 109)):
                case["idle"]["consumers"][owner] = {
                    "old_id": old, "new_id": new, "reuse_ms": 1200, "expired_ms": 20_500,
                    "before": {"active_ids": [], "counts": {}},
                    "first": {"active_ids": [old], "counts": {str(old): 1}},
                    "repeated": {"active_ids": [old], "counts": {str(old): 2}},
                    "expired": {"active_ids": [], "counts": {str(old): 2}},
                    "recovered": {"active_ids": [new], "counts": {str(old): 2, str(new): 1}},
                    "executions": [f"{engine}-idle-{index}" for index in range(3)] if owner == "develop" else [],
                }
            case["lifetime"] = {"configuration": {
                "before_version": 10, "after_version": 11, "before_lifetime_seconds": 3600,
                "lifetime_seconds": 30, "idle_seconds": 20, "max_open": 1, "max_idle": 1,
            }, "final_version": 11, "consumers": {}}
            for owner, old, new in (("manager", 110, 111), ("develop", 112, 113)):
                reads = []
                for index, start in enumerate((0, 7_000, 14_000, 21_000, 28_000, 35_000)):
                    pid = new if index == 5 else old
                    counts = {str(old): min(index + 1, 5)}
                    if pid == new:
                        counts[str(new)] = 1
                    reads.append({"id": pid, "start_ms": start, "observed_ms": start + 1000,
                                  "snapshot": {"active_ids": [pid], "counts": counts},
                                  "execution": f"{engine}-lifetime-{index}" if owner == "develop" else None})
                case["lifetime"]["consumers"][owner] = {"before": {"active_ids": [], "counts": {}}, "reads": reads}
            old, new, holder = 113, 116, 117
            barrier = {**anchors, "holder_id": holder, "held": True}
            waiting = {**barrier, "stage": "observe", "waiters": [{"id": old, "phase": "native"}]}
            case["in_flight_lifetime"] = {"final_version": 11, "develop": {
                "acquired": {**barrier, "stage": "acquire", "waiters": []},
                "first_blocked": waiting, "still_blocked": deepcopy(waiting),
                "released": {**barrier, "stage": "release", "held": False, "waiters": []},
                "wait_ms": 32_000, "old_id": old, "new_id": new,
                "before": {"active_ids": [old], "counts": {str(old): 1}},
                "completed": {"active_ids": [], "counts": {str(old): 2}},
                "subsequent": {"active_ids": [new], "counts": {str(old): 2, str(new): 1}},
                "rows": [1, 1], "executions": [f"{engine}-in-flight-{i}" for i in range(2)],
            }}
            manager = deepcopy(case["in_flight_lifetime"]["develop"])
            del manager["executions"]
            manager.update(wait_ms=14_000, meta_response=f"/api/v1/meta/items/{engine_id + 20}/spatial")
            case["manager_in_flight_lifetime"] = {"final_version": 12, "manager": manager, "configuration": {
                "before_version": 11, "after_version": 12, "before_lifetime_seconds": 30,
                "lifetime_seconds": 12, "idle_seconds": 20, "max_open": 1, "max_idle": 1,
            }}
            evidence["cases"].append(case)
        return evidence, expected

    def test_idle_expiry_requires_same_session_reuse_quiet_retirement_and_new_read(self):
        evidence, expected = self.connection_evidence()
        POOL.validate_browser(evidence, expected)
        for fault in ("version", "reuse", "busy_idle", "early_close", "still_active", "no_recovery"):
            with self.subTest(fault=fault):
                bad = deepcopy(evidence)
                idle = bad["cases"][0]["idle"]
                manager = idle["consumers"]["manager"]
                if fault == "version":
                    idle["final_version"] += 1
                elif fault == "reuse":
                    manager["repeated"]["counts"]["106"] = 1
                elif fault == "busy_idle":
                    manager["expired"]["counts"]["106"] += 1
                elif fault == "early_close":
                    manager["expired_ms"] = 3_000
                elif fault == "still_active":
                    manager["expired"]["active_ids"].append(106)
                else:
                    del manager["recovered"]["counts"]["107"]
                with self.assertRaises(POOL.SUPPORT.SuiteError):
                    POOL.validate_browser(bad, expected)

    def test_browser_evidence_rejects_source_drift_and_unproven_configuration_phases(self):
        evidence, expected = self.connection_evidence()
        POOL.validate_browser(evidence, expected)
        mutations = [
            lambda c: c["changes"].pop(),
            lambda c: c["source_identity"].update(native_id="different-source"),
            lambda c: c["changes"][0].update(database="another-database"),
            lambda c: c["changes"][0].update(same_engine_confirmed=False),
            lambda c: c["changes"][1].update(before_version=1),
            lambda c: c["changes"][1].update(password="must-not-be-in-artifacts"),
            lambda c: c["changes"][2]["password_proof"].update(old_password_rejected=False),
            lambda c: c["changes"][2].pop("password_proof"),
        ]
        for mutation in mutations:
            invalid = deepcopy(evidence)
            mutation(invalid["cases"][0])
            with self.assertRaises(POOL.SUPPORT.SuiteError):
                POOL.validate_browser(invalid, expected)
        with self.assertRaisesRegex(POOL.SUPPORT.SuiteError, "registration user"):
            POOL.validate_browser({**evidence, "operator_principal_id": "7"}, expected)

    def test_cold_start_rejects_early_reads_missing_sessions_and_fresh_business_connections(self):
        evidence, expected = self.connection_evidence()
        for mutation in (
            lambda p: p["before"].update(validated_idle_ids=[77]),
            lambda p: p.update(requests_before=1),
            lambda p: p["before"].update(idle_ids=[77]),
            lambda p: p["before"].update(statement_counts={"77": 1}),
            lambda p: p["after"].update(statement_counts={"79": 1}),
            lambda p: p["after"].update(statement_counts={}),
        ):
            invalid = deepcopy(evidence)
            mutation(invalid["cases"][0]["cold_start"])
            with self.assertRaises(POOL.SUPPORT.SuiteError):
                POOL.validate_browser(invalid, expected)

    def test_prewarm_requires_two_prior_idle_sessions_and_actual_reuse(self):
        evidence, expected = self.connection_evidence()
        for mutation in (
            lambda proof: proof["before"].update(validated_idle_ids=[99, 100]),
            lambda proof: proof["cold"].update(active_ids=[81]),
            lambda proof: proof["before"].update(active_ids=[95, 96], idle_ids=[95, 95]),
            lambda proof: proof["before"].update(statement_counts={"95": 1}),
            lambda proof: proof.update(requests_before=1),
            lambda proof: proof["after"].update(statement_counts={"97": 1}),
            lambda proof: proof["after"].update(statement_counts={}),
        ):
            invalid = deepcopy(evidence)
            mutation(invalid["cases"][0]["prewarm"])
            with self.assertRaises(POOL.SUPPORT.SuiteError):
                POOL.validate_browser(invalid, expected)

    def test_manager_capacity_requires_pending_pages_bounded_sessions_and_recovery(self):
        evidence, expected = self.connection_evidence()
        for change in (
            lambda cap: cap["snapshots"].pop(),
            lambda cap: cap["snapshots"][1].update(active_ids=[95, 96, 97]),
            lambda cap: cap["snapshots"][2]["lock"].update(holder_id=102),
            lambda cap: cap["snapshots"][3].update(sent=[1, 1, 1, 0]),
            lambda cap: cap["snapshots"][3].update(elapsed_ms=3001),
            lambda cap: cap.update(rows=[4, 4, 3, 4]),
            lambda cap: cap.update(recovery_rows=0),
            lambda cap: cap["final"]["statement_counts"].update({"97": 1, "95": 8}),
            lambda cap: cap["final"]["statement_counts"].update({"95": 8}),
        ):
            invalid = deepcopy(evidence)
            change(invalid["cases"][0]["prewarm"]["capacity"])
            with self.assertRaises(POOL.SUPPORT.SuiteError):
                POOL.validate_browser(invalid, expected)

    def test_manager_capacity_allows_content_to_reuse_one_of_two_observed_waiters(self):
        evidence, expected = self.connection_evidence()
        capacity = evidence["cases"][0]["prewarm"]["capacity"]
        capacity["final"]["statement_counts"] = {"78": 1, "95": 17, "96": 1}
        POOL.validate_browser(evidence, expected)

    def test_lifetime_expiry_requires_continuous_physical_reuse_and_a_fresh_session(self):
        evidence, expected = self.connection_evidence()
        POOL.validate_browser(evidence, expected)
        for fault in ("version", "idle_limit", "already_open", "no_reuse", "idle_gap", "early_swap", "late_swap",
                      "old_still_open", "reused_execution"):
            with self.subTest(fault=fault):
                bad = deepcopy(evidence)
                proof = bad["cases"][0]["lifetime"]
                manager = proof["consumers"]["manager"]
                reads = manager["reads"]
                if fault == "version":
                    proof["final_version"] += 1
                elif fault == "idle_limit":
                    proof["configuration"]["idle_seconds"] = 0
                elif fault == "already_open":
                    manager["before"]["active_ids"].append(110)
                elif fault == "no_reuse":
                    reads[1]["snapshot"]["counts"]["110"] = 1
                elif fault == "idle_gap":
                    del reads[1:3]
                elif fault == "early_swap":
                    reads[-1].update(start_ms=29_000, observed_ms=29_500)
                elif fault == "late_swap":
                    for read in reads[1:]:
                        read["start_ms"] = read["start_ms"] * 3 // 2
                        read["observed_ms"] = read["start_ms"] + 1000
                elif fault == "old_still_open":
                    reads[-1]["snapshot"]["active_ids"].append(110)
                else:
                    proof["consumers"]["develop"]["reads"][-1]["execution"] = "postgresql-idle-0"
                with self.assertRaises(POOL.SUPPORT.SuiteError):
                    POOL.validate_browser(bad, expected)

    def test_in_flight_lifetime_requires_original_completion_then_retirement(self):
        evidence, expected = self.connection_evidence()
        POOL.validate_browser(evidence, expected)
        for fault in (
            lambda row: row.update(wait_ms=30_999),
            lambda row: row["still_blocked"]["waiters"][0].update(id=999),
            lambda row: row["completed"]["counts"].update({"113": 1}),
            lambda row: row["completed"]["active_ids"].append(113),
            lambda row: row["subsequent"]["counts"].pop("116"),
            lambda row: row["rows"].__setitem__(0, 0),
        ):
            bad = deepcopy(evidence)
            fault(bad["cases"][0]["in_flight_lifetime"]["develop"])
            with self.assertRaises(POOL.SUPPORT.SuiteError):
                POOL.validate_browser(bad, expected)

    def test_manager_lifetime_requires_exact_metadata_gate_and_retirement(self):
        evidence, expected = self.connection_evidence()
        for fault in (
            lambda proof: proof["manager"].update(meta_response="/api/v1/meta/items/99/spatial"),
            lambda proof: proof["manager"].update(wait_ms=12_999),
            lambda proof: proof["manager"]["completed"]["active_ids"].append(113),
            lambda proof: proof["configuration"].update(lifetime_seconds=10),
        ):
            invalid = deepcopy(evidence)
            fault(invalid["cases"][0]["manager_in_flight_lifetime"])
            with self.assertRaises(POOL.SUPPORT.SuiteError):
                POOL.validate_browser(invalid, expected)

    def test_browser_evidence_rejects_cross_reader_or_reused_physical_sessions(self):
        evidence, expected = self.connection_evidence()
        for phase, scope, field, replacement in [
            (0, "manager", "new_ids", []), (0, "manager", "after_rows", 2),
            (0, "manager", "old_active_after", [1]), (0, "manager", "active_after", []),
            (1, "manager", "old_ids", [90]), (1, "manager", "old_reader", "pool_reader_next"),
            (1, "develop", "reader", "pool_reader"), (2, "develop", "new_ids", [7]),
            (3, "develop", "active_after", [10]), (1, "develop", "execution_ids", ["wrong", "wrong"]),
        ]:
            with self.subTest(phase=phase, scope=scope, field=field):
                invalid = deepcopy(evidence)
                invalid["cases"][0]["changes"][phase]["consumers"][scope][field] = replacement
                with self.assertRaises(POOL.SUPPORT.SuiteError):
                    POOL.validate_browser(invalid, expected)

    def test_password_rotation_requires_authentication_denial_not_network_failure(self):
        for engine in POOL.PROFILES:
            for outcome in ("authentication", "network", "trusted"):
                with self.subTest(engine=engine, outcome=outcome), tempfile.TemporaryDirectory() as tmp:
                    private = Path(tmp)
                    credentials = {"initial": "0" * 48, "account": "a" * 48, "rotated": "b" * 48}
                    (private / f"{engine}-credentials.json").write_text(json.dumps(credentials))
                    denied = "password authentication failed" if engine == "postgresql" else "ERROR 1045 (28000)"
                    replies = [POOL.subprocess.CompletedProcess([], 0 if outcome == "trusted" else 2,
                               stdout="1\n" if outcome == "trusted" else "", stderr=denied if outcome == "authentication" else "network failed"),
                               POOL.subprocess.CompletedProcess([], 0, stdout="1\n", stderr="")]
                    output = StringIO()
                    with patch.object(POOL, "fixture_identity", return_value={"native_id": "same"}), \
                         patch.object(POOL, "sql", return_value=POOL.subprocess.CompletedProcess([], 0, stdout="[]")), \
                         patch.dict(POOL.os.environ, {"ADDP_ONLINE_ARTIFACT_DIR": tmp}), \
                         patch.object(POOL, "docker", side_effect=replies), redirect_stdout(output):
                        if outcome == "authentication":
                            POOL.rotate_password(engine, private, private, "run-pool")
                            proof = json.loads(output.getvalue())
                            self.assertTrue(proof["old_password_rejected"])
                            self.assertFalse(any(value in output.getvalue() for value in credentials.values()))
                            self.assertEqual(json.loads((private / "sql-pool-password-probes.jsonl").read_text()), proof)
                            with self.assertRaisesRegex(POOL.SUPPORT.SuiteError, "cannot be repeated"):
                                POOL.rotate_password(engine, private, private, "run-pool")
                        else:
                            with self.assertRaisesRegex(POOL.SUPPORT.SuiteError, "authentication proof failed"):
                                POOL.rotate_password(engine, private, private, "run-pool")
                            self.assertFalse((private / "sql-pool-password-probes.jsonl").exists())
                        diagnostic = json.loads((private / "sql-pool-auth-observations.jsonl").read_text())
                        self.assertEqual(diagnostic["rejected_attempt"]["authentication_denied"], outcome == "authentication")
                        self.assertEqual(diagnostic["rejected_attempt"]["returned_one"], outcome == "trusted")

    def test_recovery_requires_both_ui_states_unchanged_authorization_and_fresh_reads(self):
        evidence, expected = self.connection_evidence()
        mutations = [
            lambda r: r["source_identity"].update(native_id="other"),
            lambda r: r["invalidated"].update(configured_password_accepted=True),
            lambda r: r["restored"].update(stage="invalidated"),
            lambda r: r["offline"].update(engine_version=6),
            lambda r: r["online"].update(probe_success=False),
            lambda r: r["manager_unavailable"].update(stale_rows_visible=True),
            lambda r: r["manager_unavailable"].update(preview_requests=1),
            lambda r: r["develop_unavailable"].update(disabled=False),
            lambda r: r["develop_unavailable"].update(source_read_status=403),
            lambda r: r["develop_unavailable"].update(submitted_executions=1),
            lambda r: r.update(failed_read_ids=[77]),
            lambda r: r.update(restored_read_status=403),
            lambda r: r["consumers"]["manager"].update(before_ids=[9]),
            lambda r: r["consumers"]["manager"].update(new_ids=[]),
            lambda r: r["consumers"]["develop"].update(active_after=[13]),
            lambda r: r["consumers"]["develop"].update(new_ids=[12]),
            lambda r: r["consumers"]["develop"].update(previous_execution_id="another"),
            lambda r: r["consumers"]["develop"].update(execution_id="postgresql-pool"),
            lambda r: r.update(password="must-not-be-exported"),
        ]
        for index, mutation in enumerate(mutations):
            with self.subTest(index=index):
                invalid = deepcopy(evidence)
                mutation(invalid["cases"][0]["recovery"])
                with self.assertRaises(POOL.SUPPORT.SuiteError):
                    POOL.validate_browser(invalid, expected)
        for mutate in (lambda e: e.update(schema_version="addp.sql-pool-console/v2"),
                       lambda e: e["cases"][0].pop("recovery")):
            invalid = deepcopy(evidence)
            mutate(invalid)
            with self.assertRaises(POOL.SUPPORT.SuiteError):
                POOL.validate_browser(invalid, expected)

    def test_native_credential_fault_is_one_shot_ordered_and_never_exports_secrets(self):
        for engine in POOL.PROFILES:
            with self.subTest(engine=engine), tempfile.TemporaryDirectory() as tmp:
                private = Path(tmp)
                credentials = {"rotated": "b" * 48, "invalidated": "c" * 48}
                (private / f"{engine}-credentials.json").write_text(json.dumps(credentials))
                source = {"native_id": "same"}
                output = StringIO()
                with patch.object(POOL, "fixture_identity", return_value=source), \
                     patch.object(POOL, "set_reader_password") as set_password, \
                     patch.object(POOL, "verify_native_passwords") as verify, redirect_stdout(output):
                    with self.assertRaisesRegex(POOL.SUPPORT.SuiteError, "completed rotation"):
                        POOL.credential_fault(engine, private, private, "run-pool", False)
                    (private / f"{engine}-password-rotated").touch()
                    with self.assertRaisesRegex(POOL.SUPPORT.SuiteError, "transition"):
                        POOL.credential_fault(engine, private, private, "run-pool", True)
                    for restore in (False, True):
                        POOL.credential_fault(engine, private, private, "run-pool", restore)
                        accepted, rejected = (credentials["rotated"], credentials["invalidated"]) if restore else (
                            credentials["invalidated"], credentials["rotated"])
                        set_password.assert_called_with(engine, accepted)
                        verify.assert_called_with(engine, "run-pool", rejected, accepted, "restored" if restore else "invalidated")
                        with self.assertRaisesRegex(POOL.SUPPORT.SuiteError, "transition"):
                            POOL.credential_fault(engine, private, private, "run-pool", restore)
                    proofs = [json.loads(line) for line in output.getvalue().splitlines()]
                    self.assertEqual([p["configured_password_accepted"] for p in proofs], [False, True])
                    self.assertEqual([json.loads(line) for line in (private / "sql-pool-recovery-probes.jsonl").read_text().splitlines()], proofs)
                    self.assertFalse(any(secret in output.getvalue() for secret in credentials.values()))

    def test_concurrency_requires_native_overlap_two_executions_and_retired_connection_close(self):
        evidence, expected = self.connection_evidence()
        POOL.validate_browser(evidence, expected)
        mutations = [
            lambda p: p["configuration"].update(before_version=4),
            lambda p: p["configuration"].update(max_idle=0),
            lambda p: p["acquired"].update(held=False),
            lambda p: p["both_blocked"].update(waiters=[{"id": 15, "phase": "new"}]),
            lambda p: p["both_blocked"]["waiters"][0].update(id=17),
            lambda p: p["released"].update(held=True),
            lambda p: p.update(old_id=13),
            lambda p: p.update(query_active_after=[14, 15]),
            lambda p: p.update(query_active_after=[]),
            lambda p: p.update(manager_new_ids=[15]),
            lambda p: p.update(manager_active_after=[16]),
            lambda p: p["rows"].update(old=0),
            lambda p: p.update(old_execution_id="postgresql-restored"),
            lambda p: p.update(new_execution_id="postgresql-concurrent-old"),
            lambda p: p.update(sql="must-not-be-exported"),
        ]
        for index, mutation in enumerate(mutations):
            with self.subTest(index=index):
                invalid = deepcopy(evidence)
                mutation(invalid["cases"][0]["concurrency"])
                with self.assertRaises(POOL.SUPPORT.SuiteError):
                    POOL.validate_browser(invalid, expected)
        for mutation in (lambda e: e.update(schema_version="addp.sql-pool-console/v3"),
                         lambda e: e["cases"][0].pop("concurrency")):
            invalid = deepcopy(evidence)
            mutation(invalid)
            with self.assertRaises(POOL.SUPPORT.SuiteError):
                POOL.validate_browser(invalid, expected)

    def test_saturation_requires_distinct_native_waits_and_browser_timeouts(self):
        evidence, expected = self.connection_evidence()
        POOL.validate_browser(evidence, expected)
        for mutation in (
            lambda p: p["configuration"].update(max_open=2),
            lambda p: p.update(engine_status="offline"),
            lambda p: p["queue_terminal"]["waiters"].pop(),
            lambda p: p["queue_terminal"].update(waiters=deepcopy(p["holders"]["waiters"])),
            lambda p: p["queue_terminal"]["waiters"][0].update(id=110),
            lambda p: p["queue_terminal"]["waiters"].append({"id": 110, "phase": "manager"}),
            lambda p: p["queued"]["during"]["waiters"].append({"id": 110, "phase": "queued"}),
            lambda p: p["native"]["during"].update(waiters=[]),
            lambda p: p["manager_native"].update(elapsed_ms=300),
            lambda p: p["manager_queued"].update(code="preview_sql_execution_timeout"),
            lambda p: p["manager_queued"]["during"]["waiters"].pop(),
            lambda p: p["manager_native"].update(code="preview_connection_acquisition_timeout"),
            lambda p: p["queued"].update(reason="sql_execution_timeout"),
            lambda p: p["native"].update(execution_id=p["queued"]["execution_id"]),
            lambda p: p["released"].update(held=True),
        ):
            invalid = deepcopy(evidence)
            mutation(invalid["cases"][0]["saturation"])
            with self.assertRaises(POOL.SUPPORT.SuiteError):
                POOL.validate_browser(invalid, expected)

    def test_native_barrier_only_releases_its_owned_connection_and_records_no_sql(self):
        for engine in POOL.PROFILES:
            with self.subTest(engine=engine), tempfile.TemporaryDirectory() as tmp:
                directory = Path(tmp)
                source = {"container_id": "owned", "database": POOL.DATABASE, "native_id": "same"}
                both = [{"id": 12, "phase": "old"}, {"id": 13, "phase": "new"}]
                snapshots = iter([{"holder_id": None, "waiters": []}, {"holder_id": 11, "waiters": []},
                                  {"holder_id": 11, "waiters": both[:1]}, {"holder_id": 11, "waiters": both},
                                  {"holder_id": 11, "waiters": both}, {"holder_id": None, "waiters": []}])
                calls = []

                def native(_, statement):
                    calls.append(statement)
                    kill = statement.startswith(("SELECT pg_terminate_backend", "KILL CONNECTION"))
                    return POOL.subprocess.CompletedProcess([], 0, stdout="" if kill else json.dumps(next(snapshots)))

                output = StringIO()
                with patch.object(POOL, "fixture_identity", return_value=source), patch.object(POOL, "docker") as docker, \
                     patch.object(POOL, "sql", side_effect=native), patch.object(POOL.time, "sleep"), redirect_stdout(output):
                    for operation in ("acquire", "observe", "observe", "release"):
                        POOL.concurrency_barrier(engine, directory, directory, "run-pool", operation)
                    with self.assertRaisesRegex(POOL.SUPPORT.SuiteError, "cannot be repeated"):
                        POOL.concurrency_barrier(engine, directory, directory, "run-pool", "acquire")
                    expected = "SELECT pg_terminate_backend(11);" if engine == "postgresql" else "KILL CONNECTION 11;"
                    self.assertIn(expected, calls)
                    statement = docker.call_args.args[-1]
                    self.assertIn("LOCK TABLE", statement)
                    self.assertIn(POOL.TABLE, statement)
                    proofs = [json.loads(line) for line in output.getvalue().splitlines()]
                    self.assertEqual([p["held"] for p in proofs], [True, True, True, False])
                    self.assertEqual(proofs[2]["waiters"], both)
                    self.assertEqual([json.loads(line) for line in (directory / "sql-pool-concurrency-barriers.jsonl").read_text().splitlines()], proofs)
                    self.assertNotIn("SELECT", output.getvalue())
                for actual_source, holder in (({**source, "native_id": "other"}, 11), (source, 22)):
                    with patch.object(POOL, "fixture_identity", return_value=actual_source), \
                         patch.object(POOL, "sql", return_value=POOL.subprocess.CompletedProcess([], 0, stdout=json.dumps({"holder_id": holder, "waiters": []}))) as query:
                        with self.assertRaises(POOL.SUPPORT.SuiteError):
                            POOL.concurrency_barrier(engine, directory, directory, "run-pool", "release")
                        self.assertFalse(any("terminate" in call.args[1] or "KILL" in call.args[1] for call in query.call_args_list))

    def test_postgres_queue_observes_manager_table_facts_on_the_exact_blocked_relation(self):
        with tempfile.TemporaryDirectory() as tmp:
            directory = Path(tmp)
            source = {"container_id": "owned", "database": POOL.DATABASE, "native_id": "same"}
            for purpose in ("queue", "native"):
                (directory / f"postgresql-{purpose}-barrier.json").write_text(
                    json.dumps({"holder_id": 11, "source_identity": source}))
                result = POOL.subprocess.CompletedProcess([], 0, stdout='{"holder_id":11,"waiters":[]}')
                with patch.object(POOL, "fixture_identity", return_value=source), \
                     patch.object(POOL, "sql", return_value=result) as query, redirect_stdout(StringIO()):
                    POOL.concurrency_barrier("postgresql", directory, directory, "run-pool", "observe", purpose)
                statement = query.call_args.args[1]
                self.assertIn("pg_blocking_pids", statement)
                self.assertIn("l.relation='public.pool_source'::regclass AND NOT l.granted", statement)
                self.assertIn("wait_event_type='Lock'", statement)
