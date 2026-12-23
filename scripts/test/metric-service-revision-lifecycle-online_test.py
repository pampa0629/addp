import copy
import importlib
import json
import os
import re
import sqlite3
import subprocess
import sys
import unittest
from contextlib import closing
from decimal import Decimal, localcontext
from pathlib import Path
from unittest.mock import patch

_API = importlib.import_module("scripts.utils.online-api")
Response, SuiteError = _API.Response, _API.SuiteError

ONLINE = importlib.import_module("scripts.test.metric-service-revision-lifecycle-online")
QUERY = {"parameters": {"subject_id": "fixture", "start_date": "2026-01-01",
                        "end_date": "2027-01-01", "grain": "total"},
         "select": ["value"], "page": {"limit": 10}}
DATA = [{"value": 10}]


def postgres_initial_seed_sql(source):
    blocks = re.findall(r"(?ms)<<'SQL'\n(.*?)^SQL$", source)
    seeds = [block for block in blocks if block.startswith("CREATE TABLE metric_people (")]
    if len(seeds) != 1:
        raise AssertionError("one PostgreSQL initialization seed block is required")
    parts = seeds[0].split("\nCREATE ROLE metric_reader ", 1)
    if len(parts) != 2:
        raise AssertionError("the initialization seed must end at its reader role setup")
    return parts[0]


class FixtureGateway:
    """Owner contract double enforces approval, review and aggregate versions."""
    def __init__(self):
        self.tables = {}
        self.fields = {}
        self.requests = []
        self.serial = 10
        self.definition_versions = {}
        self.contracts = []

    def request(self, method, path, expected, body=None):
        self.requests.append((method, path, copy.deepcopy(body)))
        self.serial += 1
        identity = {"id": self.serial, "tenant_id": 42, "version": 1}
        if path.endswith("/dw-layers"):
            assert len(body["layer_code"]) <= 20
            return Response(201, identity)
        if path == "/api/v1/standard/metrics":
            assert body["effective_from"] == "2020-01-01T00:00:00Z"
            self.definition_versions[identity["id"]] = 1
            return Response(201, dict(identity, draft_revision={"id": 7}))
        if path.startswith("/api/v1/standard/metrics/"):
            definition_id = int(path.split("/")[5])
            assert body["version"] == self.definition_versions[definition_id]
            self.definition_versions[definition_id] += 1
            return Response(200, {"version": self.definition_versions[definition_id],
                                  "current_revision": {"status": "published"}})
        if path.endswith("/logical-tables"):
            self.tables[identity["id"]] = dict(identity, **body, status="draft", fields=[])
            return Response(201, copy.deepcopy(self.tables[identity["id"]]))
        if "/logical-tables/" in path:
            table = self.tables[int(path.split("/")[-2])]
            assert body["version"] == table["version"]
            assert table["status"] == "draft"
            table["version"] += 1
            if path.endswith("/fields"):
                field = dict(body, id=self.serial)
                table["fields"].append(field)
                self.fields[self.serial] = field
                return Response(201, {"field": field, "version": table["version"]})
            if path.endswith("/dimension-relations"):
                assert self.tables[body["target_table"]]["status"] == "approved"
                assert self.fields[body["target_field"]]["is_pk"]
                return Response(201, {"relation": {"id": self.serial}, "version": table["version"]})
            assert path.endswith("/approve")
            assert any(field["is_pk"] for field in table["fields"])
            table["status"] = "approved"
            return Response(200, table)
        if path == ONLINE.MODEL:
            assert self.tables[body["fact_table_id"]]["status"] == "approved"
            return Response(201, identity)
        if path.endswith("/draft"):
            self.contract = body["contract"]
            self.contracts.append(self.contract)
            if self.contract["operation"] == "sum_decimal_by_group":
                assert self.fields[self.contract["group"]["field_id"]]["data_type"] == "string"
                assert self.fields[self.contract["measure"]["field_id"]]["data_type"] == "decimal"
            else:
                assert self.fields[self.contract["time"]["field_id"]]["data_type"] == "date"
            return Response(200, {"version": 2, "revisions": [{"id": 99, "status": "draft"}]})
        if path.endswith("/99/publish"):
            return Response(200, {})
        raise AssertionError(path)


class Gateway:
    def __init__(self, defect=None, data=None):
        self.defect = defect
        self.data = DATA if data is None else data
        self.calls = []
        self.template = {"id": 10, "version": 4, "tenant_id": 42, "fact_table_id": 5,
                         "metric_definition_id": 6, "revisions": [{"id": 100, "status": "published",
                         "metric_definition_revision_id": 60, "contract": {"operation": "count_distinct"}}]}
        self.item = None
        self.service = None
        self.queries = 0

    def request(self, method, path, expected, body=None):
        self.calls.append((method, path, copy.deepcopy(body)))
        status, payload = self.respond(method, path, body)
        if status not in expected:
            raise SuiteError(f"unexpected HTTP {status}")
        return Response(status, copy.deepcopy(payload))

    def respond(self, method, path, body):
        if method == "GET" and path == ONLINE.MODEL + "/10":
            return 200, self.template
        if path == ONLINE.MODEL + "/10/revisions/100/plan":
            return 200, {}
        if method == "POST" and path == ONLINE.MODEL:
            self.item = dict(body, id=11, tenant_id=42, version=1, revisions=[])
            return 201, self.item
        if path == ONLINE.MODEL + "/11/draft":
            assert body["version"] == self.item["version"]
            self.item["version"] += 1
            self.item["revisions"].append(dict(body, id=101 + len(self.item["revisions"]), status="draft"))
            return 200, self.item
        if path == ONLINE.SERVICE + "/22/draft/review":
            assert body == {"version": 1, "revision": "candidate"}
            return 200, {"expanded": True, "public": False, "members": 0, "applications": int(self.defect == "unexpected_app"), "token": "review"}
        if path == ONLINE.SERVICE + "/22/draft/publish":
            assert body == {"version": 1, "revision": "candidate", "token": "review", "confirm_scope": True}
            draft = self.service.pop("draft")
            if self.defect != "ignore_rebind":
                self.service["data_config"]["source_snapshot"]["metric_source"] = draft["metric_source"]
                self.service.update(version=2, service_version="v2")
            return 204, {}
        if path.endswith(("/publish", "/withdraw")):
            assert body["version"] == self.item["version"]
            revision_id = int(path.split("/")[-2])
            revision = next(r for r in self.item["revisions"] if r["id"] == revision_id)
            revision["status"] = "published" if path.endswith("/publish") else "withdrawn"
            self.item["version"] += 1
            if self.defect == "auto_bind" and revision_id == 102:
                self.service["data_config"]["source_snapshot"]["metric_source"]["revision_id"] = 102
            return 200, self.item
        if path.endswith("/101/plan"):
            return 409, {"error_code": "metric_implementation_state_conflict"}
        if method == "POST" and path == ONLINE.SERVICE:
            self.service = dict(body, id=22, version=1, tenant_id=42, status="active", service_version="v1",
                                data_config={"source_snapshot": {"metric_source": body["metric_source"]}})
            return 201, self.service
        if path == ONLINE.SERVICE + "/22" and method == "GET":
            return (200, self.service) if self.service else (404, {})
        if path.endswith("/metric-source"):
            assert body["version"] == self.service["version"]
            self.service["draft"] = dict(body, revision="candidate")
            return 200, self.service
        if path == ONLINE.SERVICE + "/22" and method == "DELETE":
            assert body["version"] == self.service["version"]
            if self.defect == "cleanup":
                raise SuiteError("forced cleanup failure")
            self.service = None
            return 200, {}
        if path.startswith("/api/query/"):
            self.queries += 1
            if self.defect == "interrupt":
                raise KeyboardInterrupt()
            if self.defect == "query_fail":
                raise SuiteError("forced query failure")
            bound = self.service["data_config"]["source_snapshot"]["metric_source"]["revision_id"]
            revision = next(r for r in self.item["revisions"] if r["id"] == bound)
            if revision["status"] == "withdrawn" and self.defect != "executes_withdrawn":
                return 500, {"error_code": "wrong" if self.defect == "wrong_error" else "query_execution_failed"}
            data = [{"value": 999}] if self.defect == "wrong_data" else self.data
            return 200, {"data": data, "page": {"has_more": self.defect == "partial"},
                         "service_version": self.service["service_version"]}
        raise AssertionError(f"unexpected request {method} {path}")


class MetricSourceGateway:
    def __init__(self, initializer, state, *, defect=None):
        self.initializer, self.state, self.defect = initializer, state, defect
        self.calls = []

    def request(self, method, path, expected, body=None):
        self.calls.append((method, path, copy.deepcopy(body)))
        if path == "/api/v1/system/auth/context":
            permissions = (ONLINE.FIXTURE.REGISTRATION.SOURCE_INITIALIZER_PERMISSIONS |
                           {"meta.scan_task.execute", "meta.scan_task.read"}) if self.initializer else ONLINE.REQUIRED_PERMISSIONS | ONLINE.FIXTURE.REQUIRED_PERMISSIONS
            return Response(200, {"principal": {"id": "71" if self.initializer else "72", "type": "user"},
                                  "context": {"type": "tenant", "tenant_id": "42"},
                                  "authorization": {"role_assignments": [{"role_key": ONLINE.FIXTURE.REGISTRATION.SOURCE_INITIALIZER_ROLE if self.initializer else "consumer", "permissions": sorted(permissions)}]}})
        if path == "/api/v1/meta/executions/scan-1":
            if not self.initializer:
                assert expected == (403,)
                return Response(403, {"error_code": "permission_denied"})
            return Response(200, {"status": "success", "triggered_by": 72 if self.defect == "scan_actor" else 71})
        if path == "/api/v1/system/engine-access/metadata-checks/meta-query":
            assert not self.initializer
            target = body["targets"][0]
            visible = any(row["catalog_path"] == target for row in self.state.values())
            return Response(200, {"observed_at": "now", "targets": [dict(target=target, visible=visible)]})
        if path.endswith("/access_grants"):
            assert self.initializer and body["action"] == "read"
            receipt = dict(body, engine_id="8", approval_mode="independent", operator_principal_id="71",
                           boundary_hash=body["expected_boundary_hash"], revocation=None, expires_at=None)
            self.state[body["request_id"]] = receipt
            if self.defect == "uncertain_grant":
                raise SuiteError("response lost after accepted grant")
            return Response(201, receipt)
        if path.endswith("/revoke"):
            assert self.initializer
            if self.defect == "cleanup":
                raise SuiteError("revoke failed")
            self.state.pop(path.split("/")[-2])
            return Response(200, {})
        raise AssertionError((method, path))


class MetricSourcePreparationTest(unittest.TestCase):
    def context(self, initializer, consumer, report, engine_type="postgresql"):
        return ONLINE.FIXTURE.source_access(initializer, consumer, 8, 42, engine_type, report, lambda: None)

    def facts(self, initializer, target):
        self.assertTrue(initializer.initializer)
        return {"item_fingerprint": "a" * 64, "boundary_hash": "b" * 64}

    def test_separate_scan_and_four_exact_grants_are_revoked_for_both_engines(self):
        for engine_type, (namespace, term) in ONLINE.FIXTURE.NAMESPACES.items():
            with self.subTest(engine_type=engine_type):
                state, report = {}, {}
                initializer, consumer = MetricSourceGateway(True, state), MetricSourceGateway(False, state)
                with patch.object(ONLINE.FIXTURE.SCAN, "wait_for_scan", return_value="scan-1") as scan, patch.object(ONLINE.FIXTURE.REGISTRATION, "read_exact_record_authorization_facts", side_effect=self.facts):
                    with self.context(initializer, consumer, report, engine_type):
                        self.assertEqual(len(state), 4)
                        for row in state.values():
                            self.assertEqual(row["catalog_path"]["segments"][1], {"name": namespace, "term": term, "kind": "namespace"})
                            self.assertEqual(row["recipient_id"], "72")
                            self.assertEqual(row["action"], "read")
                            self.assertEqual(row["operator_principal_id"], "71")
                        self.assertIs(scan.call_args.args[0], initializer)
                        self.assertEqual(len(scan.call_args.kwargs["targets"]), 4)
                        self.assertTrue(report["source_preparation"]["consumer_scan_hidden"])
                self.assertEqual(state, {})
                self.assertEqual(report["source_grants"], [])
                self.assertEqual(report["source_cleanup"], {"grants_revoked": True, "metadata_hidden": True})
                self.assertFalse(any(path.endswith("/manager-preview") or path.endswith("/manager-search") for _, path, _ in consumer.calls))

    def test_scan_failure_or_wrong_actor_never_enters_business_or_issues_grants(self):
        for defect in ("scan_failed", "scan_actor"):
            state, report = {}, {}
            initializer, consumer = MetricSourceGateway(True, state, defect=defect), MetricSourceGateway(False, state)
            with patch.object(ONLINE.FIXTURE.SCAN, "wait_for_scan", **({"side_effect": SuiteError("scan failed")} if defect == "scan_failed" else {"return_value": "scan-1"})):
                with self.assertRaises(SuiteError):
                    with self.context(initializer, consumer, report):
                        self.fail("invalid scan reached business")
            self.assertEqual(state, {})
            self.assertFalse(any(path.endswith("/access_grants") for _, path, _ in initializer.calls))

    def test_same_initializer_and_consumer_identity_is_rejected_before_scan(self):
        state = {}
        initializer = MetricSourceGateway(True, state)
        with patch.object(ONLINE.FIXTURE.SCAN, "wait_for_scan") as scan:
            with self.assertRaises(ONLINE.FIXTURE.REGISTRATION.RegistrationError):
                with self.context(initializer, initializer, {}):
                    self.fail("same actor accepted")
            scan.assert_not_called()

    def test_uncertain_grant_is_checkpointed_before_post_and_revoked(self):
        state, report, pending = {}, {}, []
        initializer, consumer = MetricSourceGateway(True, state, defect="uncertain_grant"), MetricSourceGateway(False, state)
        def checkpoint():
            pending.append(copy.deepcopy(report.get("source_grants", [])))
        with patch.object(ONLINE.FIXTURE.SCAN, "wait_for_scan", return_value="scan-1"), patch.object(ONLINE.FIXTURE.REGISTRATION, "read_exact_record_authorization_facts", side_effect=self.facts):
            with self.assertRaises(SuiteError):
                with ONLINE.FIXTURE.source_access(initializer, consumer, 8, 42, "postgresql", report, checkpoint):
                    self.fail("uncertain grant reached business")
        self.assertTrue(any(rows and not rows[0]["confirmed"] for rows in pending))
        self.assertEqual(state, {})

    def test_business_failure_and_interrupt_still_revoke_but_cleanup_failure_stays_failed(self):
        for defect in ("business", "interrupt", "cleanup"):
            state, report = {}, {}
            initializer, consumer = MetricSourceGateway(True, state, defect=defect), MetricSourceGateway(False, state)
            expected = KeyboardInterrupt if defect == "interrupt" else SuiteError if defect == "business" else ONLINE.FIXTURE.REGISTRATION.MetadataGrantError
            with patch.object(ONLINE.FIXTURE.SCAN, "wait_for_scan", return_value="scan-1"), patch.object(ONLINE.FIXTURE.REGISTRATION, "read_exact_record_authorization_facts", side_effect=self.facts):
                with self.assertRaises(expected):
                    with self.context(initializer, consumer, report):
                        if defect == "interrupt":
                            raise KeyboardInterrupt()
                        if defect == "business":
                            raise SuiteError("business failed")
            self.assertEqual(bool(state), defect == "cleanup")
            if defect == "cleanup":
                self.assertEqual(report["source_cleanup"], "failed")


class MetricLifecycleTest(unittest.TestCase):
    def test_hosted_fixture_uses_reviewed_definition_and_approved_related_tables(self):
        client, report = FixtureGateway(), {}
        with patch.object(ONLINE.FIXTURE.SCAN, "wait_for_scan", return_value="scan-1"):
            implementation, revision = ONLINE.FIXTURE.prepare(client, 8, 42, "postgresql", report, lambda: None)
        self.assertGreater(implementation, 0)
        self.assertEqual(revision, 99)
        self.assertEqual(len(client.tables), 4)
        self.assertEqual(len(report["fixture_resources"]), 9)
        self.assertTrue(all(table["status"] == "approved" for table in client.tables.values()))
        self.assertEqual([contract["operation"] for contract in client.contracts],
                         ["count_distinct", "sum_decimal_by_group"])
        self.assertEqual(client.contracts[0]["filters"][0]["value"], True)
        self.assertGreater(report["grouped_fixture"]["implementation_id"], 0)
        self.assertNotIn("DELETE", [method for method, _, _ in client.requests])

    def test_tidb_fixture_uses_database_namespace_and_same_metric_contract(self):
        client, report = FixtureGateway(), {}
        with patch.object(ONLINE.FIXTURE.SCAN, "wait_for_scan", return_value="scan-1"):
            ONLINE.FIXTURE.prepare(client, 8, 42, "tidb", report, lambda: None)
        self.assertEqual(len(client.tables), 4)
        self.assertTrue(all(table["materialization"]["target_parent_locator"] ==
                            "addp://engine/8/path/metric_fixture?type=database"
                            for table in client.tables.values()))
        self.assertEqual([contract["operation"] for contract in client.contracts],
                         ["count_distinct", "sum_decimal_by_group"])
        self.assertEqual(client.contracts[0]["filters"][0]["value"], True)

    def test_physical_seed_has_a_nontrivial_deterministic_expected_count(self):
        source = (Path(__file__).parents[2] / "business/scripts/online-metric-postgres-fixture.sh").read_text()
        sql = postgres_initial_seed_sql(source)
        # This checks the fixture's data contract, not the PostgreSQL runtime/compiler.
        with closing(sqlite3.connect(":memory:")) as connection:
            connection.executescript(sql)
            value = connection.execute("""SELECT count(DISTINCT f.event_id)
                FROM metric_facts f JOIN metric_events e USING(event_id)
                WHERE person_id='A' AND leader=true
                  AND event_date >= '2026-01-01' AND event_date < '2027-01-01'""").fetchone()[0]
            self.assertEqual(ONLINE.FIXTURE.EXPECTED_DATA, [{"value": value}])
            self.assertEqual(value, 2)
            self.assertGreater(connection.execute("SELECT count(*) FROM metric_facts WHERE person_id='A'").fetchone()[0], value)

        tidb_source = (Path(__file__).parents[2] / "scripts/test/online-hosted-metric-gate.sh").read_text()
        tidb_sql = tidb_source.split("<<SQL\n", 1)[1].split("\nSQL\n", 1)[0]
        tidb_sql = "\n".join(line.replace("metric_fixture.", "") for line in tidb_sql.splitlines()
                             if not line.startswith(("CREATE DATABASE", "CREATE USER", "GRANT ")))
        with closing(sqlite3.connect(":memory:")) as connection:
            connection.executescript(tidb_sql)
            value = connection.execute("""SELECT count(DISTINCT f.event_id)
                FROM metric_facts f JOIN metric_events e USING(event_id)
                WHERE person_id='A' AND leader=1
                  AND event_date >= '2026-01-01' AND event_date < '2027-01-01'""").fetchone()[0]
            self.assertEqual(ONLINE.FIXTURE.EXPECTED_DATA, [{"value": value}])

        pg_area_insert = next(line for line in sql.splitlines() if line.startswith("INSERT INTO metric_areas "))
        tidb_area_insert = next(line.replace("metric_fixture.", "") for line in tidb_sql.splitlines()
                                if line.startswith("INSERT INTO metric_areas "))
        self.assertEqual(pg_area_insert, tidb_area_insert)
        self.assertIn("(5,NULL,9.000000000000000000)", pg_area_insert)
        totals = {}
        with localcontext() as context:
            context.prec = 60
            for city, value in re.findall(r"\(\d+,'([^']*)',([0-9.]+)\)", pg_area_insert):
                totals[city] = totals.get(city, Decimal(0)) + Decimal(value)
        self.assertEqual({row["group_key"]: row["value"] for row in ONLINE.FIXTURE.GROUPED_EXPECTED_DATA},
                         {city: format(value, ".18f") for city, value in totals.items()})

    def test_postgres_seed_selection_is_unique_and_ignores_preceding_content_transactions(self):
        source = (Path(__file__).parents[2] / "business/scripts/online-metric-postgres-fixture.sh").read_text()
        blocks = re.findall(r"(?ms)<<'SQL'\n(.*?)^SQL$", source)
        self.assertTrue(any(block.startswith("BEGIN;\nSET LOCAL") for block in blocks))
        seed = postgres_initial_seed_sql(source)
        self.assertTrue(seed.startswith("CREATE TABLE metric_people ("))
        self.assertIn("INSERT INTO metric_facts ", seed)
        # Selection is by the initialization block, never a heredoc's ordinal
        # position or removal of PostgreSQL statements from a mutation block.
        preceding = "psql <<'SQL'\nBEGIN;\nSET LOCAL lock_timeout = '3s';\nCOMMIT;\nSQL\n"
        self.assertEqual(postgres_initial_seed_sql(preceding + source), seed)
        initialization = next(block for block in blocks if block.startswith("CREATE TABLE metric_people ("))
        with self.assertRaises(AssertionError):
            postgres_initial_seed_sql(preceding)
        with self.assertRaises(AssertionError):
            postgres_initial_seed_sql("psql <<'SQL'\n" + seed + "\nSQL\n")
        with self.assertRaises(AssertionError):
            postgres_initial_seed_sql(source + "\npsql <<'SQL'\n" + initialization + "SQL\n")

    def run_scenario(self, gateway, report):
        return ONLINE.run_suite(gateway, gateway, 42, "run-42", 10, 100, QUERY, DATA, report)

    def test_exact_binding_withdrawal_rebind_and_cleanup_preserve_history(self):
        client, report = Gateway(), {}
        original = copy.deepcopy(client.template)
        self.run_scenario(client, report)
        self.assertEqual(report["result"], "passed")
        self.assertEqual(report["checks"], ["initial_query", "no_automatic_rebinding",
                         "withdrawn_query_rejected", "explicit_rebinding_restores_query"])
        self.assertEqual(report["retained_history"], {"implementation_id": 11, "revision_ids": [101, 102]})
        self.assertEqual(report["temporary_residual_resources"], 0)
        self.assertIsNone(client.service)
        self.assertEqual(client.template, original)
        self.assertEqual([r["status"] for r in client.item["revisions"]], ["withdrawn", "published"])
        self.assertEqual([c[1] for c in client.calls if c[0] == "DELETE"], [ONLINE.SERVICE + "/22"])
        # Cleanup uses the new service aggregate version, not its pre-rebind version.
        self.assertIn(("DELETE", ONLINE.SERVICE + "/22", {"version": 2}), client.calls)
        self.assertNotIn("parameters", json.dumps(report))

    def test_parameterless_grouped_decimal_lifecycle_checks_exact_values(self):
        expected = ONLINE.FIXTURE.GROUPED_EXPECTED_DATA
        client, report = Gateway(data=list(reversed(expected))), {}
        client.template["revisions"][0]["contract"] = {
            "operation": "sum_decimal_by_group", "group": {"field_id": 21},
            "measure": {"field_id": 22},
        }
        ONLINE.run_suite(client, client, 42, "run-42-area", 10, 100,
                         ONLINE.FIXTURE.GROUPED_QUERY, expected, report)
        self.assertEqual(report["result"], "passed")
        self.assertEqual(report["row_count"], 3)
        self.assertIsNone(client.service)
        self.assertTrue(all("parameters" not in body for method, path, body in client.calls
                            if path.startswith("/api/query/") and method == "POST"))

        wrong = [dict(row) for row in expected]
        wrong[1]["value"] = "9043526590.462176100000000011"
        client = Gateway(data=wrong)
        client.template["revisions"][0]["contract"] = {
            "operation": "sum_decimal_by_group", "group": {"field_id": 21},
            "measure": {"field_id": 22},
        }
        with self.assertRaisesRegex(SuiteError, "complete expected data"):
            ONLINE.run_suite(client, client, 42, "run-42-area", 10, 100,
                             ONLINE.FIXTURE.GROUPED_QUERY, expected, {})
        self.assertIsNone(client.service)

    def test_business_defects_fail_and_still_clean_service(self):
        for defect in ("auto_bind", "unexpected_app", "ignore_rebind", "executes_withdrawn", "wrong_error",
                       "query_fail", "wrong_data", "partial"):
            with self.subTest(defect=defect):
                client, report = Gateway(defect), {}
                with self.assertRaises(SuiteError):
                    self.run_scenario(client, report)
                self.assertIsNone(client.service)
                self.assertEqual(report["cleanup"], "passed")
                self.assertEqual(report["result"], "failed")
                self.assertEqual(report["retained_history"]["implementation_id"], 11)

    def test_interruption_still_cleans_service_and_retains_history(self):
        client, report = Gateway("interrupt"), {}
        with self.assertRaises(KeyboardInterrupt):
            self.run_scenario(client, report)
        self.assertIsNone(client.service)
        self.assertEqual(report["cleanup"], "passed")
        self.assertEqual(report["result"], "failed")

    def test_cleanup_failure_never_reports_success_or_zero_residual(self):
        client, report = Gateway("cleanup"), {}
        with self.assertRaisesRegex(SuiteError, "cleanup failed"):
            self.run_scenario(client, report)
        self.assertEqual(report["result"], "failed")
        self.assertEqual(report["cleanup"], "failed")
        self.assertNotIn("temporary_residual_resources", report)
        self.assertIsNotNone(client.service)

    def test_invalid_fixture_cannot_create_history(self):
        for change in ("wrong_tenant", "wrong_revision", "withdrawn"):
            client = Gateway()
            if change == "wrong_tenant":
                client.template["tenant_id"] = 7
            elif change == "wrong_revision":
                client.template["revisions"][0]["id"] = 200
            else:
                client.template["revisions"][0]["status"] = "withdrawn"
            with self.assertRaises(SuiteError):
                self.run_scenario(client, {})
            self.assertIsNone(client.item)

    def test_query_requires_nonempty_expected_complete_bounded_data(self):
        for query, data in ((QUERY, []), (dict(QUERY, page={"limit": 101}), DATA),
                            (dict(QUERY, page={"limit": True}), DATA),
                            (dict(QUERY, page={"limit": 10, "cursor": "old"}), DATA),
                            (dict(QUERY, parameters={}), DATA),
                            (QUERY, [{"unexpected": 10}]), (dict(QUERY, sql="SELECT 1"), DATA)):
            with self.assertRaises(SuiteError):
                ONLINE.validate_fixture_query(query, data)

    def test_module_entry_fails_closed_without_dedicated_configuration(self):
        result = subprocess.run([sys.executable, "-m", "scripts.test.metric-service-revision-lifecycle-online"],
                                env={"PATH": os.environ["PATH"]}, text=True, capture_output=True)
        self.assertEqual(result.returncode, 1)
        self.assertIn("dedicated addp_online", result.stderr)
        self.assertNotIn("Traceback", result.stderr)

    def test_permission_preflight_requires_offline_rebind_and_execution(self):
        assignments = [{"role_key": "tenant.online_metric", "permissions": sorted(ONLINE.REQUIRED_PERMISSIONS)}]
        payload = {"principal": {"type": "user"}, "context": {"type": "tenant", "tenant_id": "42"},
                   "token": {"type": "first_party_access_token"}, "authorization": {"role_assignments": assignments}}
        class System:
            def request(self, *args):
                return Response(200, payload)
        ONLINE.validate_user_identity(System(), 42, ONLINE.REQUIRED_PERMISSIONS)
        for permission in ("model.metric_implementation.offline", "service.definition.update", "service.definition.publish", "service.data_read.execute"):
            with patch.dict(assignments[0], permissions=sorted(ONLINE.REQUIRED_PERMISSIONS - {permission})):
                with self.assertRaisesRegex(SuiteError, "missing required permissions"):
                    ONLINE.validate_user_identity(System(), 42, ONLINE.REQUIRED_PERMISSIONS)


if __name__ == "__main__":
    unittest.main()
