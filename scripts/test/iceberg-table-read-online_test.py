import hashlib
import importlib
import io
import json
import os
from pathlib import Path
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))
runner = importlib.import_module("scripts.test.iceberg-table-read-online")


class IcebergHostedTest(unittest.TestCase):
    def test_fixture_actions_do_not_export_preparer_or_warehouse_login_to_each_other(self):
        with tempfile.TemporaryDirectory() as folder, patch.dict(os.environ, {
            "ADDP_ONLINE_SECRET_DIR": folder, "ADDP_ONLINE_ICEBERG_AUTHORIZER_PASSWORD": "login",
        }, clear=True), patch.object(runner.subprocess, "run", return_value=SimpleNamespace(returncode=0)) as run:
            runner.private("identity.env").write_text(
                "export ADDP_ONLINE_TEST_USER_ACCESS_TOKEN='reader'\n"
                "export ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN='issuer'\n"
                "export ADDP_ONLINE_ICEBERG_REVIEWER_TOKEN='reviewer'\n"
                "export ADDP_ONLINE_ICEBERG_APPLICANT_TOKEN='applicant'\n"
                "export ADDP_ONLINE_ICEBERG_POLICY_TOKEN='policy'\n"
            )
            self.assertNotEqual(runner.private("identity.env").parent, runner.browser_directory())
            self.assertEqual(runner.private("cutover.json").parent, runner.browser_directory())
            for action in ("cleanup", "complete-binding -1", "issue-node unknown", "revoke; cleanup"):
                self.assertFalse(runner.browser_action(action))
            run.assert_not_called()
            self.assertTrue(runner.browser_action("complete-binding 12"))
            self.assertEqual(run.call_args.args[0][-2:], ["complete-binding", "12"])
            self.assertEqual(run.call_args.kwargs["env"], {
                "ADDP_ONLINE_SECRET_DIR": folder, "ADDP_ONLINE_TEST_USER_ACCESS_TOKEN": "reader",
                "ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN": "issuer",
            })

    def test_field_protection_rejects_wrong_denial_or_masked_delivery(self):
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, ADDP_ONLINE_SECRET_DIR=directory):
            counter = runner.private("lease-count")
            counter.touch()
            def request(method, path, statuses):
                with counter.open("ab") as file:
                    file.write(b"1")
                return SimpleNamespace(payload=payload, status=statuses[0])

            user = SimpleNamespace(request=request)
            denial = dict(error="review", error_code="security_protection_required")
            for payload in (dict(denial, error_code="source_authorization_required"), dict(denial, data={"rows": []})):
                with self.assertRaisesRegex(RuntimeError, "content-free Security denial"):
                    runner.protected_preview(user, "locator")
            payload = denial
            self.assertEqual(runner.protected_preview(user, "locator")["leases"], 1)
            expected = {"mobile": "mask", "telephone": "other mask"}
            for rows in ([], [dict(expected, mobile="raw")], [dict(expected, telephone="mask", mobile="other mask")]):
                payload = dict(preview_type="table", data=dict(columns=list(expected), rows=rows, has_more=False))
                with self.assertRaisesRegex(RuntimeError, "unexpected protected Manager page"):
                    runner.protected_preview(user, "locator", expected)
            payload["data"]["rows"] = [expected]
            self.assertEqual(runner.protected_preview(user, "locator", expected)["rows"], 1)

    def test_develop_requires_both_refusals_and_no_storage_lease(self):
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, ADDP_ONLINE_SECRET_DIR=directory):
            counter = runner.private("lease-count")
            counter.touch()
            sample = {"duck": 8, "cluster": 17}
            denial = dict(execution_id="exec", status="failed", error_details={
                "diagnostic": dict(stage="preparation", reason="protection_operation_unsupported")})
            calls = []

            def execute(user, engine, locator, deadline, sql, language):
                calls.append((engine, sql))
                return history

            def get(method, path, expected):
                self.assertEqual((method, path, expected), ("GET", f"/api/v1/develop/executions/{history['execution_id']}/result", (200,)))
                return SimpleNamespace(payload=current)

            security = SimpleNamespace(DEVELOP=SimpleNamespace(develop_execution=execute))
            user = SimpleNamespace(request=get)
            history = current = denial
            report = runner.probe_develop(security, user, sample)
            self.assertEqual(calls, [(8, 'SELECT * FROM "IcebergLake"."science"."contacts" LIMIT 1'),
                                     (17, 'SELECT * FROM `IcebergLake`.`science`.`contacts` LIMIT 1')])
            self.assertEqual(set(report), {"duckdb", "spark"})
            runner.probe_develop(security, user, sample, direct={}, exception_filter=True)
            self.assertIn('SELECT "telephone" AS "contact"', calls[-2][1])
            self.assertIn('WHERE "mobile" IS NOT NULL', calls[-2][1])
            self.assertIn('WHERE `mobile` IS NOT NULL', calls[-1][1])
            runner.probe_develop(security, user, sample, direct={}, exception_filter=True, conjunction=True)
            self.assertIn('WHERE "telephone" IS NOT NULL AND "mobile" IS NOT NULL', calls[-2][1])
            self.assertIn('WHERE `telephone` IS NOT NULL AND `mobile` IS NOT NULL', calls[-1][1])
            runner.probe_develop(security, user, sample, direct={}, exception_filter=True, grouped=True)
            self.assertIn('WHERE "mobile" IS NOT NULL GROUP BY "telephone"', calls[-2][1])
            self.assertIn('WHERE `mobile` IS NOT NULL GROUP BY `telephone`', calls[-1][1])
            runner.probe_develop(security, user, sample, direct={}, exception_filter=True, conjunction=True, aggregate=True)
            self.assertIn('COUNT(*) AS "total"', calls[-2][1])
            self.assertIn('COUNT(*) AS `total`', calls[-1][1])
            self.assertIn('SUM("reading") AS "s", AVG("reading") AS "a"', calls[-2][1])
            self.assertIn('SUM(`reading`) AS `s`, AVG(`reading`) AS `a`', calls[-1][1])
            self.assertNotIn("LIMIT", calls[-1][1])
            for wrong in (dict(denial, execution_id="other"), dict(denial, status="success"),
                          dict(denial, metadata={"result": {}}), dict(denial, payload="13711112222"),
                          dict(denial, error_details={"diagnostic": dict(stage="authorization", reason="permission_denied")})):
                for history, current in ((wrong, denial), (denial, wrong)):
                    with self.assertRaises(RuntimeError):
                        runner.probe_develop(security, user, sample)
            history = current = denial
            def lease(*args):
                counter.write_bytes(b"1")
                return denial
            security.DEVELOP.develop_execution = lease
            with self.assertRaisesRegex(RuntimeError, "storage lease"):
                runner.probe_develop(security, user, sample)

    def test_direct_projection_requires_exact_columns_and_native_identities(self):
        live = {"table_uuid": "table", "fields": {"phone": 1, "telephone": 2}}
        for empty in (True, False):
            names = ["other", "contact"] if empty else ["contact"]
            rows = [] if empty else [{"contact": runner.FIELD_VALUES["phone"]}]
            fields = [dict(name=name, iceberg=dict(table_uuid="table", field_id=2 if name == "other" else 1))
                      for name in names]
            data = dict(columns=names, fields=fields, rows_count=len(rows), summary=dict(preview_rows=rows))
            def verify(value):
                return runner.verify_direct_result(dict(execution_id="id", status="success", metadata={"result": value}),
                                                   "id", live, empty)
            self.assertEqual(verify(data)["rows"], len(rows))
            for wrong in (dict(data, fields=fields[:-1]), dict(data, columns=["phone"]),
                          dict(data, extra=runner.FIELD_VALUES["telephone"]),
                          dict(data, summary={"preview_rows": [runner.FIELD_VALUES]})):
                with self.assertRaises(RuntimeError):
                    verify(wrong)
            fields[0]["iceberg"]["field_id"] += 1
            with self.assertRaises(RuntimeError):
                verify(data)

    def test_prior_execution_must_keep_audit_and_deny_delivery(self):
        def get(method, path, expected):
            result = path.endswith("/result")
            self.assertEqual(expected, (403,) if result else (200,))
            return SimpleNamespace(status=expected[0], payload=current if result else history)

        user = SimpleNamespace(request=get)
        baseline = {"duckdb": {"execution": "id"}}
        audit = dict(execution_id="id", status="success")
        refusal = dict(error_code="data_protection_required")
        history, current = audit, refusal
        report = runner.observe_prior_results(user, baseline)
        self.assertEqual(report["duckdb"], {"history": dict(http=200, original_visible=False),
                                           "current": dict(http=403, original_visible=False)})
        for history, current in ((dict(audit, metadata={"result": {}}), refusal),
                                 (dict(audit, execution_id="other"), refusal), (audit, audit),
                                 (audit, dict(refusal, rows=[runner.FIELD_VALUES]))):
            with self.assertRaises(RuntimeError):
                runner.observe_prior_results(user, baseline)

    def test_projection_rejection_is_not_an_arbitrary_gateway_failure(self):
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, ADDP_ONLINE_SECRET_DIR=directory):
            runner.private("lease-count").touch()
            def post(method, path, expected, body):
                return SimpleNamespace(status=422, payload=payload)
            sample = {"duck": 8, "cluster": 17}
            user = SimpleNamespace(request=post)
            payload = {"error": "Iceberg queries currently support only a single table", "error_code": "iceberg_query_unsupported"}
            self.assertEqual(len(runner.observe_field_projections(user, sample)), 2)
            for bad in ({"error": "service unavailable", "error_code": "service_unavailable"}, dict(payload, execution_id="unexpected")):
                def bad_post(method, path, expected, body, bad=bad):
                    return SimpleNamespace(status=422, payload=bad)
                user = SimpleNamespace(request=bad_post)
                with self.assertRaises(RuntimeError):
                    runner.observe_field_projections(user, sample)

    def test_evolution_requires_the_expected_native_ids_and_snapshot(self):
        base = dict(table_uuid="same", schema_id=1, snapshot_id="12", fields={"phone": 1, "telephone": 2, "reading": 3})
        rename = dict(base, schema_id=2, fields={"mobile": 1, "telephone": 2, "reading": 3})
        recreated = dict(rename, schema_id=4, snapshot_id="13", fields={"mobile": 4, "telephone": 2, "reading": 3})
        swap = dict(recreated, schema_id=7, fields={"telephone": 4, "mobile": 2, "reading": 3})
        with patch.object(runner, "write_iceberg_fixture"), patch.object(runner, "polaris_lifecycle"), \
                patch.object(runner, "read") as read:
            for phase, prior, live, bad in (
                ("rename", base, rename, dict(rename, snapshot_id="14")),
                ("recreate", rename, recreated, dict(recreated, fields=rename["fields"])),
                ("swap", recreated, swap, dict(swap, fields=recreated["fields"])),
            ):
                read.return_value = live
                self.assertEqual(runner.catalog_fields(phase, prior), live)
                for read.return_value in (bad, dict(live, table_uuid="other"), dict(live, fields=dict(live["fields"], reading=5))):
                    with self.assertRaises(RuntimeError):
                        runner.catalog_fields(phase, prior)

    def test_field_revoke_uses_private_clients_and_requires_the_actual_recipient_denial(self):
        target = {"engine_id": 7, "segments": [{"kind": "table", "name": "contacts"}]}
        calls = []
        def issuer(method, path, statuses, body):
            calls.append((path, statuses))
            return SimpleNamespace(payload={"request_id": "owned", "revoked_request_ids": revoked})

        def applicant(method, path, statuses, body):
            self.assertEqual(body, {"targets": [target]})
            calls.append((path, statuses))
            return SimpleNamespace(status=403)

        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, {"ADDP_ONLINE_SECRET_DIR": directory}, clear=True):
            runner.write(runner.FIELD_GRANT, dict(engine=7, request="owned", target=target))
            clients = dict(admin=SimpleNamespace(request=issuer), consumer=SimpleNamespace(request=applicant))
            revoked = ["other"]
            with self.assertRaisesRegex(RuntimeError, "missing revocation receipt"):
                runner.revoke(file=runner.FIELD_GRANT, **clients)
            self.assertTrue(runner.private(runner.FIELD_GRANT).exists())
            revoked = ["owned"]
            self.assertEqual(runner.revoke(file=runner.FIELD_GRANT, **clients), 403)
            self.assertFalse(runner.private(runner.FIELD_GRANT).exists())
            self.assertEqual(calls, [("/api/v1/system/engines/7/access_grants/owned/revoke", (200,))] * 2 +
                             [(runner.CHECK_PATH, (403,))])

    def test_old_exception_must_be_superseded_while_unexpired(self):
        future = runner.datetime.now(runner.timezone.utc) + runner.timedelta(minutes=5)
        current = dict(assessment_revision=2, source_request_id="request", expires_at=future.isoformat())
        grant = dict(assessment_id="assessment", effective_state="superseded", subject_id="11",
                     consumer_owner="manager", action="preview", current=current)
        reviewer = SimpleNamespace(request=lambda *args: SimpleNamespace(payload=grant))
        args = (reviewer, "11", dict(id="assessment", current_revision=2), "request", "grant", future,
                "superseded", ("manager", "preview"))
        runner.verify_exception(*args)
        grant.update(consumer_owner="develop", action="query")
        with self.assertRaises(RuntimeError):
            runner.verify_exception(*args)
        args = (*args[:-1], ("develop", "query"))
        runner.verify_exception(*args)
        for grant["current"] in (dict(current, source_request_id="other"), dict(current, assessment_revision=3),
                                 dict(current, expires_at="2000-01-01T00:00:00Z")):
            with self.assertRaises(RuntimeError):
                runner.verify_exception(*args)
        grant.update(current=current, effective_state="active")
        with self.assertRaises(RuntimeError):
            runner.verify_exception(*args)

    def test_storage_preparation_records_the_launcher_project(self):
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, {
                "ADDP_ONLINE_SECRET_DIR": directory, "POLARIS_TEST_URI": "http://127.0.0.1:8111",
                "POLARIS_BOOTSTRAP_SECRET": "private", "POLARIS_TEST_STORAGE_ENDPOINT": "http://127.0.0.1:9000",
                "POLARIS_STORAGE_ACCESS_KEY": "writer", "POLARIS_STORAGE_SECRET_KEY": "private",
                "ADDP_ONLINE_ICEBERG_STORAGE": "rustfs"}, clear=True):
            with patch.object(sys, "argv", ["runner", "storage", "isolated-iceberg"]), patch.object(os, "umask"):
                runner.main()
            self.assertEqual(runner.read("catalog-control.json")["project"], "isolated-iceberg")
            self.assertEqual(runner.read("storage.json")["provider"], "rustfs")

    def test_lifecycle_seed_uses_owned_project_from_fixture_record(self):
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, {"ADDP_ONLINE_SECRET_DIR": directory}, clear=True):
            runner.write("storage.json", {"connection": {"endpoint": "127.0.0.1:9000", "access_key": "writer", "secret_key": "private"}})
            runner.write("catalog-control.json", {"uri": "http://127.0.0.1:8111", "secret": "private", "project": "isolated-iceberg"})
            with patch.object(runner.subprocess, "run", return_value=SimpleNamespace(returncode=0)) as docker, \
                    patch.object(runner, "polaris_lifecycle", side_effect=RuntimeError("stop after seed")):
                with self.assertRaisesRegex(RuntimeError, "stop after seed"):
                    runner.stage_lifecycle()
            self.assertEqual(docker.call_args.args[0][:4], ["docker", "compose", "-p", "isolated-iceberg"])
            self.assertEqual(docker.call_args.kwargs["env"]["POLARIS_TEST_URI"], "http://127.0.0.1:8111")

    def test_disposable_business_services(self):
        services = {k: {"image": k, "container_name": "shared", "profiles": ["polaris"], "ports": ["8181:8181"]}
                    for k in ("minio", "rustfs", "polaris-db", "polaris-bootstrap", "polaris", "spark-master", "unrelated")}
        for provider in ("minio", "rustfs"):
            with self.subTest(provider=provider), tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, {
                    "ADDP_ONLINE_SECRET_DIR": directory, "ADDP_ONLINE_ICEBERG_STORAGE": provider}):
                with patch.object(sys, "stdin", io.StringIO(json.dumps({"services": services}))):
                    runner.compose()
                compose = runner.read("compose.json")
                self.assertEqual(set(compose["services"]), {provider, "polaris-db", "polaris-bootstrap", "polaris", "spark-master", "spark-worker"})
                self.assertEqual(set(compose["volumes"]), {"polaris_data", f"{provider}_data"})
                self.assertEqual(compose["services"]["polaris"]["ports"], ["127.0.0.1::8181"])
                self.assertNotIn("ports", compose["services"][provider])
                self.assertIn("org.apache.spark.deploy.worker.Worker", compose["services"]["spark-worker"]["command"])
                for service in compose["services"].values():
                    self.assertNotIn("container_name", service)

    def test_append_requires_the_original_data_item_and_grant(self):
        spark = importlib.import_module("scripts.test.spark-online-evidence")
        app = {"id": "app-20261203031149-0000", "name": "ADDP Iceberg table read", "state": "FINISHED"}
        for change in ({}, {"id": 8}, {"scanned_at": "new"}, {"fingerprint": "other"}):
            with self.subTest(change=change), tempfile.TemporaryDirectory() as directory, \
                    patch.dict(os.environ, ADDP_ONLINE_SECRET_DIR=directory), \
                    patch.object(spark, "application_snapshot", return_value={"completedapps": [app]}), \
                    patch.object(runner, "write_iceberg_fixture") as seed, patch.object(runner, "polaris_lifecycle"), \
                    patch.object(runner, "client") as user, patch.object(runner.API, "find_item", return_value={
                        "id": 7, "fingerprint": "fp", "scanned_at": "original", **change}):
                runner.write("spark-before.json", [])
                runner.write("case.json", {"engine": 3, "item_id": 7, "item_fingerprint": "fp", "uuid": "uuid",
                                           "scanned_at": "original", "grant": "read"})
                runner.write("append-versions.json", {"table_uuid": "uuid"})
                runner.write("grant.json", {"request": "read", "target": {"engine_id": 3}})
                if change:
                    with self.assertRaisesRegex(RuntimeError, "append changed"):
                        runner.append_iceberg()
                    user.return_value.request.assert_not_called()
                else:
                    runner.append_iceberg()
                    user.return_value.request.assert_called_once_with("POST", runner.CHECK_PATH, (200,),
                                                                     {"targets": [{"engine_id": 3}]})
                seed.assert_called_once_with("append")

    def test_metadata_only_rejects_even_one_catalog_vending_request(self):
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, ADDP_ONLINE_SECRET_DIR=directory), \
                patch.object(sys, "argv", ["runner", "finish-metadata-only"]), patch.object(os, "umask"), \
                patch.object(runner, "revoke") as revoke:
            runner.private("metadata-only-active").touch()
            runner.private("unexpected-vending").touch()
            with self.assertRaisesRegex(RuntimeError, "Catalog storage credentials"):
                runner.main()
            revoke.assert_not_called()

    def test_scanned_nested_table_requires_full_path_and_current_uuid(self):
        name = "science/nested/observations"
        target = {"engine_id": 7, "version": "catalog.path/v1", "segments": [
            dict(term=k, kind=k, name=v) for k, v in (("server", ""), ("namespace", "science"),
                                                       ("namespace", "nested"), ("table", "observations"))]}
        facts = dict(full_name=name, item_type="table", item_fingerprint=hashlib.sha256(f"7:{name}".encode()).hexdigest(),
                     engine_id="7", table_uuid="current", basis_state="complete",
                     boundary=dict(layout="single", native_target=target))
        admin = SimpleNamespace(request=lambda *args: SimpleNamespace(payload=facts))
        self.assertEqual(runner.scanned_table(admin, 7, name, "current"), facts)
        with self.assertRaisesRegex(RuntimeError, "differs from Polaris"):
            runner.scanned_table(admin, 7, name, "previous")
        target["segments"].pop(2)
        with self.assertRaisesRegex(RuntimeError, "differs from Polaris"):
            runner.scanned_table(admin, 7, name, "current")

    def test_issue_node_checks_scope_and_owns_cleanup_before_post(self):
        target = dict(engine_id=7, segments=[dict(name=n) for n in ("", "science", "nested", "observations")])
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, ADDP_ONLINE_SECRET_DIR=directory):
            runner.write("case.json", dict(engine=7, principal="19"))
            runner.write("cutover.json", dict(issuer="17"))
            runner.write("namespace-future.json", {"science/nested/observations": "nested-id", "outside/observations": "outside-id"})
            def request(method, path, statuses, body):
                if path == runner.CHECK_PATH:
                    self.assertEqual(body, {"targets": [target]})
                    return
                self.assertEqual(path, "/api/v1/system/engines/7/access_grants")
                self.assertEqual(runner.read(runner.NODE_GRANT)["request"], body["request_id"])
                self.assertEqual(body["catalog_path"]["segments"], target["segments"][:2])
                self.assertIs(body["node_recursive"], True)
                self.assertNotIn("item_fingerprint", body)
                self.assertNotIn("expected_boundary_hash", body)
                payload = dict(body, engine_id="7", operator_principal_id="17", approval_mode="independent")
                if drift:
                    payload["catalog_path"] = dict(target, segments=target["segments"][:1])
                return SimpleNamespace(payload=payload)

            with patch.object(runner, "client", return_value=SimpleNamespace(request=request)), \
                    patch.object(runner, "scanned_table", return_value={"boundary": {"native_target": target}}):
                drift = True
                with self.assertRaisesRegex(RuntimeError, "unexpected Iceberg recursive"):
                    runner.issue_node("recursive")
                self.assertEqual(runner.read(runner.NODE_GRANT)["target"], target)
                with self.assertRaises(FileExistsError):
                    runner.issue_node("recursive")
                runner.private(runner.NODE_GRANT).unlink()
                drift = False
                runner.issue_node("recursive")
                self.assertEqual(runner.read("node-recursive.json")["table_uuid"], "nested-id")

    def test_expiry_requires_denial_before_revocation_and_server_clock(self):
        for clock, code, valid in [("00:00:00", "engine_access_grant_expired", False),
                                   ("00:00:02", "other_conflict", False),
                                   ("00:00:02", "engine_access_grant_expired", True)]:
            with self.subTest(clock=clock, code=code), tempfile.TemporaryDirectory() as directory, \
                    patch.dict(os.environ, ADDP_ONLINE_SECRET_DIR=directory):
                events = []
                runner.write(runner.NODE_GRANT, dict(phase="root", request="grant", engine=7, target={"engine_id": 7},
                                                     expires_at="2020-01-01T00:00:01+00:00"))
                def request(method, path, statuses, body):
                    events.append(path.split("/")[-1])
                    if path == runner.CHECK_PATH:
                        self.assertEqual(statuses, (403,))
                        return SimpleNamespace(status=403)
                    if path.endswith("/revoke"):
                        self.assertEqual(statuses, (409,))
                        return SimpleNamespace(status=409, payload=dict(error_code=code))
                    return SimpleNamespace(payload=dict(observed_at=f"2020-01-01T{clock}+00:00",
                                                        targets=[dict(target={"engine_id": 7}, visible=False)]))

                with patch.object(runner, "client", return_value=SimpleNamespace(request=request)):
                    if valid:
                        runner.finish_node("root")
                        self.assertEqual(events, ["current-source", "revoke", "meta-query", "current-source"])
                        self.assertTrue(runner.read("node-root-end.json")["expired"])
                    else:
                        with self.assertRaisesRegex(RuntimeError, "missing System expiry proof"):
                            runner.finish_node("root")
                    self.assertEqual(runner.private(runner.NODE_GRANT).exists(), not valid)

    def test_interrupted_node_cleanup_keeps_failure_and_attempts_independent_grants(self):
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, ADDP_ONLINE_SECRET_DIR=directory), \
                patch.object(sys, "argv", ["runner", "cleanup"]), patch.object(os, "umask"), \
                patch.object(runner, "client") as client, patch.object(runner, "revoke") as revoke:
            runner.write(runner.NODE_GRANT, dict(engine=7, phase="root", request="root", target={"engine_id": 7},
                                                 expires_at="2099-01-01T00:00:00+00:00"))
            runner.write(runner.NEIGHBOR_GRANT, {"request": "neighbor"})
            client.return_value.request.side_effect = RuntimeError("lost response")
            with self.assertRaisesRegex(RuntimeError, "Iceberg Grant cleanup incomplete"):
                runner.main()
            self.assertEqual(client.return_value.request.call_args.args[1:3],
                             ("/api/v1/system/engines/7/access_grants/root/revoke", (200, 404, 409)))
            self.assertTrue(runner.private(runner.NODE_GRANT).exists())
            revoke.assert_called_once_with(cleanup=True, file=runner.NEIGHBOR_GRANT)

    def test_browser_receipt_is_the_final_dispatcher_report(self):
        dispatcher = importlib.import_module("scripts.test.online-gate")
        spark = importlib.import_module("scripts.test.spark-online-evidence")
        app = {"id": "app-20261203031149-0000", "name": "ADDP Iceberg table read", "state": "FINISHED"}
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, ADDP_ONLINE_ARTIFACT_DIR=directory,
                                                                   ADDP_ONLINE_SECRET_DIR=directory, ADDP_ONLINE_ICEBERG_STORAGE="minio"):
            runner.write("parquet-scan.json", {"iceberg_data_items": 1})
            for kind, prior in (("empty", "multi"), ("multi", "single"), ("single", "empty")):
                runner.write(f"spark-before-group-{kind}.json", {"id": prior, "apps": [prior]})
            runner.write("spark-before-aggregate-empty.json", {"id": "bounded", "apps": ["bounded"]})
            runner.write("spark-before-aggregate-and.json", {"id": "all", "apps": ["all"]})
            runner.write("spark-before-aggregate-all.json", {"id": "conjunction", "apps": ["conjunction"]})
            runner.write("spark-before-conjunction.json", {"id": "node", "apps": ["baseline", "append", "filter", "node"]})
            runner.write("spark-before-node.json", {"id": "filter", "apps": ["baseline", "append", "filter"]})
            runner.write("spark-before-filter.json", {"id": "append", "apps": ["baseline", "append"]})
            runner.write("spark-baseline.json", {"id": "baseline", "apps": ["baseline"]})
            evidence = Path(directory, "iceberg-browser.json")
            evidence.write_text(json.dumps({"result": "passed", "spark": {"rows": 41}, "next_page_http": 403,
                                            "warehouse_binding": {"conflict_http": 409, "edit_conflict": {"result": "passed"}},
                                            "metadata_only": {"result": "passed"},
                                            "append": {"result": "passed", "spark": {"rows": 61}},
                                            "filter": {"result": "passed", "spark": {"rows": 1}},
                                            "parquet_dataset": {"result": "passed"},
                                            "snapshot_lifecycle": {"result": "passed"},
                                            "node_grants": {"result": "passed", "recursive": {"nested": {"spark": {"rows": 1}},
                                                                                           "table_uuid": "table", "directory": {"item_id": 9},
                                                                                           "grouping": {"result": "passed", "item_id": 9, "table_uuid": "table",
                                                                                                        **{k: {"spark": {}} for k in ("single", "multi", "empty")}},
                                                                                           "aggregate": {"result": "passed", "item_id": 9, "table_uuid": "table",
                                                                                                         **{k: {"spark": {}} for k in ("all", "and", "empty")}},
                                                                                           "conjunction": {"result": "passed", "spark": {"rows": 2}}}},
                                            "geoparquet_ticket": {"result": "passed", "storage_stream": {"result": "passed"},
                                                                  "geojson": {"result": "passed"},
                                                                  "metadata_only": {"result": "passed"}}}))

            def browser(*args, **kwargs):
                env = kwargs["env"]
                self.assertNotIn("ADDP_ONLINE_SECRET_DIR", env)
                self.assertNotIn("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN", env)
                self.assertTrue(Path(env["ADDP_ONLINE_FIXTURE_CONTROL"]).is_socket())
                self.assertEqual(Path(env["ADDP_ONLINE_ICEBERG_BROWSER_DIR"]), runner.browser_directory())
                print("1 passed")

            def security(fields):
                checkpoint = json.loads(evidence.read_text())
                self.assertEqual(checkpoint["result"], "incomplete")
                self.assertEqual(checkpoint["field_security"]["result"], "incomplete")
                groups = checkpoint["node_grants"]["recursive"]["grouping"]
                self.assertEqual([groups[k]["spark"]["application_id"] for k in ("single", "multi", "empty")],
                                 ["single", "multi", app["id"]])
                fields.update(result="passed")

            with patch.object(sys, "argv", ["runner", "browser"]), patch.object(os, "umask"), \
                    patch.object(runner.subprocess, "run", side_effect=browser), \
                    patch.object(runner, "exercise_field_security", side_effect=security), \
                    patch.object(spark, "application_snapshot", side_effect=[{}, {"completedapps": [app]}]), \
                    patch.object(sys, "stdout", new_callable=io.StringIO) as output:
                runner.main()
            report = dispatcher._parse_stage_report("scenario", output.getvalue())
            self.assertEqual(report["result"], "passed")
            self.assertEqual(report, json.loads(evidence.read_text()))
            self.assertEqual(report["spark"], {"rows": 41, "application_id": "baseline"})
            self.assertEqual(report["append"]["spark"], {"rows": 61, "application_id": "append"})
            self.assertEqual(report["filter"]["spark"], {"rows": 1, "application_id": "filter"})
            self.assertEqual(report["node_grants"]["recursive"]["nested"]["spark"], {"rows": 1, "application_id": "node"})
            self.assertEqual(report["node_grants"]["recursive"]["conjunction"]["spark"], {"rows": 2, "application_id": "conjunction"})
            aggregate = report["node_grants"]["recursive"]["aggregate"]
            self.assertEqual([aggregate[k]["spark"]["application_id"] for k in ("all", "and", "empty")],
                             ["all", "bounded", "empty"])
            grouping = report["node_grants"]["recursive"]["grouping"]
            self.assertEqual([grouping[k]["spark"]["application_id"] for k in ("single", "multi", "empty")],
                             ["single", "multi", app["id"]])
            self.assertEqual(report["field_security"], {"result": "passed", "via": "gateway"})
            self.assertEqual(report["parquet_scan"], {"iceberg_data_items": 1})

    def test_rustfs_requires_the_shared_snapshot_lifecycle_receipt(self):
        spark = importlib.import_module("scripts.test.spark-online-evidence")
        app = {"id": "app-20261203031149-0000", "name": "ADDP Iceberg table read", "state": "FINISHED"}
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, ADDP_ONLINE_ARTIFACT_DIR=directory,
                                                                   ADDP_ONLINE_SECRET_DIR=directory, ADDP_ONLINE_ICEBERG_STORAGE="rustfs"):
            evidence = Path(directory, "iceberg-browser.json")
            base = {"metadata_only": {"result": "passed"}, "append": {"result": "passed", "spark": {"rows": 61}},
                    "result": "passed", "spark": {"rows": 41}, "next_page_http": 403,
                    "warehouse_binding": {"storage_provider": "rustfs", "conflict_http": 409,
                                          "edit_conflict": {"result": "passed"}}}
            for outcome in ({}, {"snapshot_lifecycle": {"result": "incomplete"}}, {"snapshot_lifecycle": {"result": "passed"}}):
                runner.private("spark-before.json").unlink(missing_ok=True)
                runner.private("spark-baseline.json").write_text(json.dumps({"id": "baseline", "apps": ["baseline"]}))
                with self.subTest(outcome=outcome), patch.object(sys, "argv", ["runner", "browser"]), patch.object(os, "umask"), \
                        patch.object(runner.subprocess, "run"), patch.object(sys, "stdout", new_callable=io.StringIO), \
                        patch.object(spark, "application_snapshot", side_effect=[{}, {"completedapps": [app]}]):
                    evidence.write_text(json.dumps({**base, **outcome}))
                    if outcome == {"snapshot_lifecycle": {"result": "passed"}}:
                        runner.main()
                    else:
                        with self.assertRaisesRegex(RuntimeError, "Iceberg pinned read and table generation assertion failed"):
                            runner.main()
            receipt = json.loads(evidence.read_text())
            self.assertEqual(receipt["spark"], {"rows": 41, "application_id": "baseline"})
            self.assertEqual(receipt["append"]["spark"], {"rows": 61, "application_id": app["id"]})
            self.assertEqual(receipt["next_page_http"], 403)
            self.assertEqual(receipt["warehouse_binding"]["edit_conflict"]["result"], "passed")
            self.assertEqual(receipt["snapshot_lifecycle"]["result"], "passed")
            self.assertNotIn("parquet_scan", receipt)

    def test_dataset_grant_uses_whole_read_boundary_and_records_refusal(self):
        fingerprint = "whole-dataset"
        full_name = f"{runner.BUCKET}/{runner.DATASET}"
        root = {"engine_id": 3, "segments": [{"term": "prefix", "kind": "prefix", "name": runner.DATASET}]}
        facts = {"boundary": {"metadata_target": {"target": root}}, "boundary_hash": "metadata-hash",
                 "whole_table_read": {"item_fingerprint": fingerprint, "boundary_hash": "whole-hash",
                                      "scope": {"format": "parquet", "root": root}}}
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, ADDP_ONLINE_SECRET_DIR=directory):
            runner.write("cutover.json", {"recipient": "16"})
            runner.write("parquet-scan.json", {
                "minio_engine_id": 3, "minio_scan": "scan-id", "objects": {"dataset_parts": sorted(runner.PARTS)},
                "minio_data_items": [{"full_name": full_name, "layout": "whole", "format": "parquet", "fingerprint": fingerprint}],
            })

            def request(method, path, expected, body=None):
                if method == "GET":
                    self.assertEqual(path, f"/api/v1/system/engines/3/data-items/{fingerprint}/authorization-facts")
                    return SimpleNamespace(payload=facts)
                self.assertEqual(path, "/api/v1/system/engines/3/access_grants")
                self.assertEqual(body["catalog_path"], root)
                self.assertEqual(body["expected_boundary_hash"], "whole-hash")
                self.assertEqual(body["item_fingerprint"], fingerprint)
                self.assertEqual(body["action"], "read")
                self.assertNotIn("node_recursive", body)
                return SimpleNamespace(status=400, payload={"error_code": "invalid_request"})

            with patch.object(runner, "client", return_value=SimpleNamespace(request=request)):
                runner.prepare_parquet_dataset()
            case = runner.read("parquet-dataset-case.json")
            self.assertEqual(case["grant_http"], 400)
            self.assertEqual(case["grant_error_code"], "invalid_request")
            self.assertNotIn("locator", case)

    def test_geoparquet_revoke_keeps_the_exact_metadata_grant(self):
        target = {"engine_id": 3}
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, ADDP_ONLINE_SECRET_DIR=directory):
            runner.write(runner.GEOPARQUET_GRANT, {"engine": 3, "request": "read-grant", "target": target})
            runner.write(runner.GEOPARQUET_METADATA_GRANT, {"engine": 3, "request": "metadata-grant", "target": target})
            runner.write("cutover.json", {"recipient": "16"})
            runner.write("geoparquet-case.json", {"fingerprint": "geo-item"})
            records = [
                {"request_id": "read-grant", "item_fingerprint": "geo-item", "action": "read", "revocation": {}},
                {"request_id": "metadata-grant", "item_fingerprint": "geo-item", "action": "metadata_read", "revocation": None},
            ]

            def request(method, path, expected, body=None):
                if path.endswith("/read-grant/revoke"):
                    self.assertEqual((method, expected), ("POST", (200,)))
                    return SimpleNamespace(payload={"request_id": "read-grant", "revoked_request_ids": ["read-grant"]})
                if path == runner.CHECK_PATH:
                    self.assertEqual((method, expected, body), ("POST", (403,), {"targets": [target]}))
                    return SimpleNamespace(status=403)
                self.assertTrue(path.startswith("/api/v1/system/engines/3/access_grants/history?"))
                self.assertEqual((method, expected), ("GET", (200,)))
                return SimpleNamespace(payload={"data": records})

            with patch.object(runner, "client", return_value=SimpleNamespace(request=request)), \
                    patch.object(sys, "argv", ["runner", "revoke-geoparquet"]), patch.object(os, "umask"):
                runner.main()
            self.assertFalse(runner.private(runner.GEOPARQUET_GRANT).is_file())
            self.assertTrue(runner.private(runner.GEOPARQUET_METADATA_GRANT).is_file())
            self.assertEqual(runner.read("geoparquet-revocation.json"), {
                "metadata_grant": "metadata-grant", "revoked_grant": "read-grant", "system_after_revoke_http": 403,
            })

    def test_scan_rejects_any_extra_storage_data_item(self):
        bucket = runner.BUCKET
        independent = sorted(runner.SINGLE_FILES)
        dataset = f"{bucket}/{runner.DATASET}"
        expected_names = [f"{bucket}/{key}" for key in independent] + [dataset, f"{bucket}/{runner.GEOPARQUET}"]
        warehouse_member = "warehouse/science/observations/data/fixture.parquet"
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, ADDP_ONLINE_SECRET_DIR=directory):
            runner.write("table.json", {"metadata": f"s3://{bucket}/warehouse/science/observations/metadata/test.json"})
            source = runner.SINGLE_FILES | runner.PARTS | {warehouse_member, runner.GEOPARQUET}
            listing = '\n'.join(json.dumps({"key": name, "status": "success", "size": 150}) for name in source)
            with patch.object(sys, "stdin", io.StringIO(listing)):
                runner.parquet_inventory()
            for duplicate in [None, f"{bucket}/{warehouse_member}", f"{bucket}/{min(runner.PARTS)}"]:
                with self.subTest(duplicate=duplicate):
                    names = expected_names + ([duplicate] if duplicate else [])
                    data = [{"full_name": name, "item_type": "object",
                             "item_fingerprint": hashlib.sha256(f"17:{name}".encode()).hexdigest()} for name in names]

                    def request(_method, path, _status):
                        if path.endswith("/17/data-items"):
                            return SimpleNamespace(payload={"total": len(data), "data": data})
                        if path.endswith("/22/data-items"):
                            return SimpleNamespace(payload={"total": 1, "data": [
                                {"full_name": runner.FULL_NAME, "item_type": "table"}]})
                        item = next(item for item in data if f"/{item['item_fingerprint']}/" in path)
                        name = item["full_name"]
                        boundary = {"layout": "whole" if name == dataset else "single"}
                        facts = {"full_name": name, "basis_state": "complete", "boundary": boundary,
                                 "native_object_format": "parquet"}
                        if name == dataset:
                            boundary["metadata_target"] = {"data_type": "table", "format": "parquet"}
                            scope = {"format": "parquet", "root": {"segments": [
                                {"term": "prefix", "kind": "prefix", "name": runner.DATASET}]}}
                            facts["whole_table_read"] = {"scope": scope}
                        return SimpleNamespace(payload=facts)

                    with patch.object(runner.API, "wait_for_scan", return_value="minio-scan"):
                        if duplicate:
                            with self.assertRaisesRegex(RuntimeError, "unexpected MinIO DataItem identities"):
                                runner.scan_parquet(SimpleNamespace(request=request), 17, 22, "iceberg-scan")
                        else:
                            runner.scan_parquet(SimpleNamespace(request=request), 17, 22, "iceberg-scan")
                            evidence = runner.read("parquet-scan.json")
                            self.assertEqual(len(evidence["minio_data_items"]), 4)
                            self.assertEqual(evidence["objects"]["iceberg_data_files"], [warehouse_member])

    def test_rustfs_inventory_uses_the_physical_data_shard_and_neighbor(self):
        shard = "warehouse/science/observations/data/sample.parquet"
        neighbor = runner.NEIGHBOR.removeprefix(f"{runner.BUCKET}/")
        listing = f"""<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">
          <IsTruncated>false</IsTruncated>
          <Contents><Key>{shard}</Key><Size>1200</Size></Contents>
          <Contents><Key>{neighbor}</Key><Size>440</Size></Contents>
          <Contents><Key>warehouse/science/observations/metadata/v1.json</Key><Size>800</Size></Contents>
        </ListBucketResult>"""
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, {
                "ADDP_ONLINE_SECRET_DIR": directory, "ADDP_ONLINE_ICEBERG_STORAGE": "rustfs"}):
            runner.write("table.json", {"metadata": f"s3://{runner.BUCKET}/warehouse/science/observations/metadata/v1.json"})
            with patch.object(sys, "stdin", io.StringIO(listing.replace("<IsTruncated>false", "<IsTruncated>true"))):
                with self.assertRaisesRegex(RuntimeError, "RustFS fixture inventory was truncated"):
                    runner.parquet_inventory()
            with patch.object(sys, "stdin", io.StringIO(listing)):
                runner.parquet_inventory()
            self.assertEqual(runner.read("parquet-inventory.json"), {
                "independent": [neighbor], "iceberg_data_files": [shard], "decimal_data_files": [],
            })

    def test_resolve_conflict_observes_original_read_before_explicit_revoke(self):
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, ADDP_ONLINE_SECRET_DIR=directory):
            source = {"locator": "addp://engine/3/path/lake-fixture/warehouse/data/shard.parquet?type=object",
                      "grant": "physical-grant", "fingerprint": "physical-fingerprint", "neighbor_locator": "neighbor-locator"}
            runner.write("cutover.json", {"source": source, "recipient": "17"})
            runner.write("grant.json", {"request": source["grant"], "engine": 3, "target": {"engine_id": 3}})
            events = []

            def request(method, path, expected, body=None):
                if path.endswith("engine_type=iceberg_rest"):
                    events.append("no catalog")
                    return SimpleNamespace(payload=[])
                if path.startswith("/api/v1/system/engines/3/access_grants/history?"):
                    self.assertEqual((method, expected), ("GET", (200,)))
                    events.append("original Grant retained")
                    return SimpleNamespace(payload={"total": 1, "data": [{
                        "request_id": source["grant"], "action": "read",
                        "item_fingerprint": source["fingerprint"], "revocation": None,
                    }]})
                if path == runner.CHECK_PATH:
                    self.assertEqual((method, expected, body), ("POST", (200,), {"targets": [{"engine_id": 3}]}))
                    events.append("System original read allowed")
                    return SimpleNamespace(status=200)
                events.append("observe original preview")
                self.assertEqual(expected, (404,))
                return SimpleNamespace(status=404, payload={})

            def preview(_user, locator, expected=runner.EXPECTED_STATIONS):
                if locator == source["neighbor_locator"]:
                    self.assertEqual(expected, ["sample-sales"])
                    events.append("independent neighbor allowed")
                    return 1
                self.assertEqual(locator, source["locator"])
                events.append("original preview allowed")
                return 41

            with patch.object(runner, "client", return_value=SimpleNamespace(request=request)), \
                    patch.object(runner, "preview_shard", side_effect=preview), \
                    patch.object(runner, "revoke", side_effect=lambda: events.append("revoke")):
                runner.resolve_conflict()
            self.assertEqual(events, ["no catalog", "original preview allowed", "original Grant retained",
                                      "System original read allowed", "revoke", "observe original preview",
                                      "independent neighbor allowed"])
            self.assertEqual(runner.read("resolved-conflict.json"), {
                "rows_after_conflict": 41, "no_catalog_after_registration_conflict": True,
                "physical_grant_after_conflict_http": 200,
                "revoked_physical_grant": source["grant"],
                "physical_grant_check_http": 403,
                "physical_preview_after_revoke_http": 404,
                "neighbor_after_revoke_rows": 1,
            })

    def test_manual_dispatch_registration(self):
        registry = importlib.import_module("scripts.test.online-gate")
        suite = registry.SUITES[runner.SUITE]
        self.assertFalse(suite.nightly)
        self.assertEqual(set(dict(suite.services)), {"gateway", "system", "meta", "security", "manager", "develop"})
        self.assertEqual(suite.command[-2:], ("scripts.test.iceberg-table-read-online", "browser"))
        self.assertIs(registry.SUITES["iceberg-rustfs-table-read"], suite)
        yaml = (ROOT / ".github/workflows/online-t4-gates.yml").read_text()
        self.assertIn("github.event_name == 'workflow_dispatch' && (inputs.suite == 'iceberg-table-read' || inputs.suite == 'iceberg-rustfs-table-read')", yaml)
        self.assertIn("inputs.suite != 'iceberg-rustfs-table-read'", yaml)


if __name__ == "__main__":
    unittest.main()
