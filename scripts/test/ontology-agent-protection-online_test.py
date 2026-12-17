"""Bounded protocol and evidence checks; these doubles do not claim T4."""

import copy
import importlib
import io
import json
import tempfile
from pathlib import Path
import unittest
import urllib.error
import urllib.request
from unittest.mock import Mock, call, patch

ONLINE = importlib.import_module("scripts.test.ontology-agent-protection-online")
PIN = {"ontology_id": "test_ontology", "revision": 2, "generation": "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee",
       "activation_version": 3, "digest": "a" * 64}


class AgentResponse(io.BytesIO):
    status = 200

    def __init__(self, events):
        super().__init__(b"".join(b"data: " + json.dumps(e).encode() + b"\n\n" for e in events))
        from email.message import Message
        self.headers = Message()
        self.headers["Content-Type"] = "text/event-stream"


class AgentClient:
    base_url = "http://127.0.0.1:8000"
    token = "fixture-only"

    def __init__(self, defect=None):
        self.defect = defect

    def request(self, method, path, expected, body=None):
        self.last_request = body
        if path.endswith("/sessions"):
            value = {"id": 1}
        elif path.endswith("/runs"):
            value = {"data": [{"id": "run"}]}
        else:
            value = {"status": "waiting" if self.defect == "waiting" else "completed",
                     "skill_name": "ontology-exploration", "error_code": None, "id": "run",
                     "steps": [{"step_type": "tool_call", "tool_name": name, "status": "completed", "error_code": None}
                               for name in ONLINE.TOOLS]}
        return ONLINE.API.Response(200, value)


def trace(outcome="unknown"):
    return [
        *[{"type": "TOOL_CALL_START", "toolCallName": name} for name in ONLINE.TOOLS],
        {"type": "TOOL_CALL_RESULT", "content": json.dumps({**PIN, "rule_id": ONLINE.RULE, "outcome": outcome})},
        {"type": "TEXT_MESSAGE_CONTENT", "delta": (
            "现有业务证据不足，无法判断该记录是否符合规则。依据本体 test_ontology 的修订 2，规则 eligible_record。"
            if outcome == "unknown" else "该记录符合规则。依据本体 test_ontology 的修订 2，规则 eligible_record。")},
        {"type": "RUN_FINISHED"},
    ]


class SourceProtectionOptionsTests(unittest.TestCase):
    def test_initial_fact_refusal_is_recorded_and_never_retried(self):
        client = Mock()
        refusal = {"error_code": "data_protection_required", "error": "safe localized reason"}
        client.request.side_effect = [ONLINE.API.Response(403, refusal), ONLINE.API.Response(200, {"data": []})]
        report, checkpoint = {}, Mock()
        with self.assertRaisesRegex(ONLINE.API.SuiteError, "returned HTTP 403"):
            ONLINE.read_initial_fact(client, "/api/query/fixed/query", {"parameters": {}}, report, checkpoint)
        client.request.assert_called_once_with("POST", "/api/query/fixed/query", (200, 403), {"parameters": {}})
        self.assertEqual(report["unprotected_fact_refusal"]["error_code"], "data_protection_required")
        self.assertEqual(len(report["unprotected_fact_refusal"]["message_sha256"]), 64)
        self.assertNotIn(refusal["error"], json.dumps(report))
        checkpoint.assert_called_once()

    def test_initial_fact_success_is_returned_after_one_request(self):
        client = Mock()
        data = {"data": [{"record_id": "synthetic", "status": "published"}], "page": {"has_more": False}}
        client.request.return_value = ONLINE.API.Response(200, data)
        report = {}
        self.assertIs(ONLINE.read_initial_fact(client, "/api/query/fixed/query", {}, report, lambda: None), data)
        self.assertEqual(client.request.call_count, 1)
        self.assertNotIn("unprotected_fact_refusal", report)

    def test_waits_on_configuration_only_and_records_safe_first_refusal(self):
        client = Mock()
        error = {"error_code": "data_protection_required", "error": "projection not ready"}
        client.request.side_effect = [ONLINE.API.Response(403, error), ONLINE.API.Response(200, {"fields": []})]
        report, snapshots = {}, []
        with patch.object(ONLINE.time, "monotonic", return_value=0), patch.object(ONLINE.time, "sleep"):
            ONLINE.wait_source_protection_options(client, "exact-locator", 1, report,
                                                  lambda: snapshots.append(copy.deepcopy(report)))
        expected = call("POST", "/api/v1/service/query-protection-options", (200, 403),
                        {"config_type": "table", "target_locator": "exact-locator"})
        self.assertEqual(client.request.call_args_list, [expected, expected])
        self.assertEqual(snapshots[0]["source_protection_options"]["status"], "pending")
        observed = report["source_protection_options"]
        self.assertEqual(observed["status"], "ready")
        self.assertEqual(observed["field_count"], 0)
        self.assertEqual(observed["observations"], 2)
        self.assertEqual(len(observed["first_refusal"]["message_sha256"]), 64)
        self.assertNotIn(error["error"], json.dumps(report))

    def test_unready_deadline_never_becomes_a_ready_report(self):
        client = Mock()
        client.request.return_value = ONLINE.API.Response(403, {"error_code": "data_protection_required", "error": "pending"})
        report = {}
        with patch.object(ONLINE.time, "monotonic", side_effect=[0, 2]), patch.object(ONLINE.time, "sleep"):
            with self.assertRaisesRegex(ONLINE.API.SuiteError, "did not become ready"):
                ONLINE.wait_source_protection_options(client, "exact-locator", 1, report, lambda: None)
        self.assertEqual(report["source_protection_options"]["status"], "pending")
        self.assertEqual(client.request.call_count, 1)

    def test_permission_refusals_and_nonempty_or_missing_options_fail_without_polling(self):
        for response in (ONLINE.API.Response(403, {"error_code": "permission_denied", "error": "denied"}),
                         ONLINE.API.Response(200, {"fields": [{"component_key": "private"}]}),
                         ONLINE.API.Response(200, {})):
            with self.subTest(status=response.status, payload=response.payload):
                client = Mock()
                client.request.return_value = response
                with patch.object(ONLINE.time, "monotonic", return_value=0), patch.object(ONLINE.time, "sleep") as sleep:
                    with self.assertRaises(ONLINE.API.SuiteError):
                        ONLINE.wait_source_protection_options(client, "exact-locator", 1, {}, lambda: None)
                sleep.assert_not_called()
                self.assertEqual(client.request.call_count, 1)


class SourcePreparationTests(unittest.TestCase):
    def test_exact_grant_and_deep_refresh_precede_service_contract(self):
        preparer, reader, authorizer, configuration = (Mock() for _ in range(4))
        basic = {"id": 17, "full_name": ONLINE.SOURCE, "item_type": "table",
                 "attributes": {"type_info": {"table": {}}}}
        deep = copy.deepcopy(basic)
        deep["attributes"]["type_info"]["table"]["fields"] = [
            {"name": name, "type": "string"} for name in ("value_a", "value_b")]
        events = Mock()
        with patch.object(ONLINE.SECURITY.REGISTRATION, "source_grant_participants") as participants, \
                patch.object(ONLINE.SECURITY.REGISTRATION, "initialize_exact_record_read_grants") as grant, \
                patch.object(ONLINE.SECURITY, "wait_for_scan") as scan, \
                patch.object(ONLINE.SECURITY, "find_item", side_effect=[basic, deep]) as find, \
                patch.object(ONLINE.SECURITY, "build_item_locator", return_value="exact-locator"), \
                patch.object(ONLINE, "wait_source_protection_options") as options, \
                patch.object(ONLINE, "create_service", side_effect=RuntimeError("stop at service contract")) as create:
            for name, action in (("participants", participants), ("grant", grant), ("scan", scan),
                                 ("find", find), ("options", options), ("create", create)):
                events.attach_mock(action, name)
            with self.assertRaisesRegex(RuntimeError, "stop at service contract"):
                ONLINE.run_suite(preparer, reader, authorizer, 2, 3, "fixture", {}, lambda: None,
                                 configuration=configuration)
        self.assertEqual([event[0] for event in events.mock_calls],
                         ["participants", "scan", "grant", "find", "scan", "find", "options", "create"])
        self.assertEqual(options.call_args.args[:2], (preparer, "exact-locator"))
        self.assertEqual(scan.call_args_list[0].args[:2], (authorizer, 3))
        self.assertEqual(scan.call_args_list[0].kwargs, {"scan_depth": "basic"})
        self.assertEqual(scan.call_args_list[1].args[:2], (preparer, 3))
        self.assertEqual(scan.call_args_list[1].kwargs, {"item_id": 17})
        grant.assert_called_once_with(authorizer, preparer, 2,
                                      [(3, "schema", "addp_online_security", "spatial_algorithm_source")],
                                      scan_preparation=True)
        self.assertEqual(find.call_args_list, [call(preparer, 3, ONLINE.SOURCE, "table")] * 2)
        self.assertEqual(create.call_args.args[2], deep)

    def test_failed_exact_refresh_never_constructs_service_or_model(self):
        preparer, reader, authorizer, configuration = (Mock() for _ in range(4))
        source = {"id": 17, "full_name": ONLINE.SOURCE, "item_type": "table"}
        def scan(*args, **kwargs):
            if "item_id" in kwargs:
                raise ONLINE.API.SuiteError("exact deep refresh failed")
        with patch.object(ONLINE.SECURITY.REGISTRATION, "source_grant_participants"), \
                patch.object(ONLINE.SECURITY.REGISTRATION, "initialize_exact_record_read_grants"), \
                patch.object(ONLINE.SECURITY, "wait_for_scan", side_effect=scan), \
                patch.object(ONLINE.SECURITY, "find_item", return_value=source), \
                patch.object(ONLINE, "create_service") as create, \
                patch.object(ONLINE, "model_server") as model:
            with self.assertRaisesRegex(ONLINE.API.SuiteError, "exact deep refresh failed"):
                ONLINE.run_suite(preparer, reader, authorizer, 2, 3, "fixture", {}, lambda: None,
                                 configuration=configuration)
        create.assert_not_called()
        model.assert_not_called()

    def test_configuration_not_ready_stops_service_and_model_creation(self):
        preparer, reader, authorizer, configuration = (Mock() for _ in range(4))
        source = {"id": 17, "full_name": ONLINE.SOURCE, "item_type": "table"}
        with patch.object(ONLINE.SECURITY.REGISTRATION, "source_grant_participants"), \
                patch.object(ONLINE.SECURITY.REGISTRATION, "initialize_exact_record_read_grants"), \
                patch.object(ONLINE.SECURITY, "wait_for_scan"), \
                patch.object(ONLINE.SECURITY, "find_item", return_value=source), \
                patch.object(ONLINE.SECURITY, "build_item_locator", return_value="exact-locator"), \
                patch.object(ONLINE, "wait_source_protection_options",
                             side_effect=ONLINE.API.SuiteError("configuration not ready")), \
                patch.object(ONLINE, "create_service") as create, \
                patch.object(ONLINE, "model_server") as model:
            with self.assertRaisesRegex(ONLINE.API.SuiteError, "configuration not ready"):
                ONLINE.run_suite(preparer, reader, authorizer, 2, 3, "fixture", {}, lambda: None,
                                 configuration=configuration)
        create.assert_not_called()
        model.assert_not_called()


class ManagerDiagnosticTests(unittest.TestCase):
    def test_only_safe_matching_categories_are_persisted(self):
        with tempfile.TemporaryDirectory() as directory:
            source, target = Path(directory)/"manager", Path(directory)/"report.json"
            segment = source/"process-instance"/"0001.jsonl"
            segment.parent.mkdir(parents=True)
            lines = ("unrelated secret-business-value\n"
                "Protection projection sync delayed for tenant 2: permission denied token=private-token\n"
                "Protection projection sync delayed for tenant 3: private-other-tenant\n"
                "Protection projection sync delayed for tenant 2: private-unknown\n"
                "Protection projection tenant discovery delayed: context deadline exceeded\n")
            segment.write_text("".join(json.dumps({"timestamp": "2026-12-17T00:00:00Z", "module_name": "manager",
                "role": "backend", "instance_id": "process-instance", "channel": "stderr",
                "message": line.replace("private-token", "[REDACTED]")}) + "\n" for line in lines.splitlines()))
            rotated = source/"process-instance"/"0002.jsonl"
            rotated.write_text("malformed json\n" + json.dumps({"module_name": "service", "role": "backend",
                "message": "Protection projection sync delayed for tenant 2: permission denied"}) + "\n")
            ONLINE.manager_sync_diagnostics(source, target, 2)
            raw = target.read_text()
            report = json.loads(raw)
            self.assertEqual(report["matched_lines"], 3)
            self.assertEqual(report["segments_scanned"], 2)
            self.assertEqual(report["invalid_entries"], 1)
            self.assertEqual(report["counts"]["tenant_sync:permission_denied"], 1)
            self.assertEqual(report["counts"]["tenant_discovery:timeout"], 1)
            self.assertEqual(len(report["unknown_error_digests"]), 1)
            for private in ("private-token", "private-unknown", "private-other-tenant", "secret-business-value"):
                self.assertNotIn(private, raw)

    def test_no_matching_or_missing_log_remains_explicit(self):
        with tempfile.TemporaryDirectory() as directory:
            source, target = Path(directory)/"manager", Path(directory)/"report.json"
            for exists in (False, True):
                if exists:
                    segment = source/"instance"/"0001.jsonl"
                    segment.parent.mkdir(parents=True)
                    segment.write_text(json.dumps({"module_name": "manager", "role": "backend", "message": "unrelated line"}) + "\n")
                ONLINE.manager_sync_diagnostics(source, target, 2)
                report = json.loads(target.read_text())
                self.assertEqual(report["source_present"], exists)
                self.assertEqual(report["matched_lines"], 0)
                self.assertEqual(report["counts"], {})


class ProjectionVersionTests(unittest.TestCase):
    def test_snapshot_version_is_not_used_after_activation(self):
        progress = {"consumer_owner": "service", "projection_id": "p", "revision": "1",
                    "published_cursor": "c", "projection_state": "active", "acknowledged": True}
        client, report = Mock(), {}
        snapshot = {"state": "enrolling", "version": 2, "latest_source_snapshot_hash": "snapshot",
                    "owner_progress": [progress]}
        active = dict(snapshot, state="active", version=3)
        client.request.side_effect = [ONLINE.API.Response(200, snapshot), ONLINE.API.Response(200, active)]
        with patch.object(ONLINE.time, "monotonic", return_value=0), patch.object(ONLINE.time, "sleep"):
            enrollment, observed = ONLINE.wait_service_projection(client, "enrollment", 120,
                report=report, checkpoint=lambda: None, phase="enrollment_active")
        self.assertIs(enrollment, active)
        self.assertEqual(enrollment["version"], 3)
        self.assertIs(observed, progress)
        self.assertEqual(report["projection_waits"][0]["confirmed_owners"], ["service"])
        self.assertEqual(report["projection_waits"][0]["observations"], 2)
        self.assertEqual(report["projection_waits"][0]["status"], "ready")

    def test_zero_findings_can_be_assessed_before_active(self):
        progress = {"consumer_owner": "service", "projection_id": "p", "revision": "1",
                    "published_cursor": "c", "projection_state": "enrolling", "acknowledged": False}
        enrollment = {"state": "enrolling", "version": 2, "latest_source_snapshot_hash": "snapshot",
                      "owner_progress": [progress]}
        client, report = Mock(), {}
        client.request.return_value = ONLINE.API.Response(200, enrollment)
        with patch.object(ONLINE.time, "monotonic", side_effect=[0, 0, 0, 121]):
            current, baseline = ONLINE.wait_service_projection(client, "enrollment", 120,
                before_assessment=True, report=report, phase="enrollment_snapshot")
        self.assertEqual(current["version"], 2)
        self.assertIs(baseline, progress)
        self.assertEqual(client.request.call_count, 1)
        updated = dict(progress, revision="2", published_cursor="next", projection_state="active", acknowledged=True)
        client.request.return_value = ONLINE.API.Response(200, dict(enrollment, state="active", version=3, owner_progress=[updated]))
        with patch.object(ONLINE.time, "monotonic", return_value=0):
            active, observed = ONLINE.wait_service_projection(client, "enrollment", 120, baseline)
        self.assertEqual(active["version"], 3)
        self.assertIs(observed, updated)

    def test_same_projection_does_not_satisfy_a_new_publication(self):
        progress = {"consumer_owner": "service", "projection_id": "p", "revision": "1",
                    "published_cursor": "c", "projection_state": "active", "acknowledged": True}
        client, report = Mock(), {}
        client.request.return_value = ONLINE.API.Response(200, {"state": "active", "version": 3,
            "latest_source_snapshot_hash": "snapshot", "owner_progress": [progress]})
        with patch.object(ONLINE.time, "monotonic", side_effect=[0, 0, 0, 121]), patch.object(ONLINE.time, "sleep"):
            with self.assertRaisesRegex(ONLINE.API.SuiteError, "did not acknowledge"):
                ONLINE.wait_service_projection(client, "enrollment", 120, progress,
                                               report=report, phase="assessment_projection")
        self.assertEqual(client.request.call_count, 1)
        self.assertEqual(report["projection_waits"][0]["status"], "pending")


class RetirementTests(unittest.TestCase):
    def test_cleanup_preserves_primary_and_attempts_remaining_resources(self):
        client, report = Mock(), {}
        original = ONLINE.API.SuiteError("original protection failure")
        cleanup_error = ONLINE.API.SuiteError("private cleanup detail")
        client.request.side_effect = cleanup_error
        with self.assertRaisesRegex(ONLINE.API.SuiteError, "original protection failure"), patch.object(ONLINE.SECURITY, "cleanup_service", side_effect=cleanup_error) as cleanup:
            try:
                raise original
            finally:
                ONLINE.retire_resources(client, "ontology", 1, "policy", report, lambda: None, original)
                cleanup.assert_called_once_with(client, 1)
                self.assertEqual([f["resource"] for f in report["retirement_failures"]],
                                 ["policy", "ontology", "service"])
                self.assertFalse(report["owned_resources_retired"])
                self.assertNotIn("private cleanup detail", json.dumps(report))

    def test_cleanup_uses_current_versions_and_fails_without_primary(self):
        client, report = Mock(), {}
        client.request.side_effect = [
            ONLINE.API.Response(200, {"state": "active", "version": 7}),
            ONLINE.API.Response(200, {}),
            ONLINE.API.Response(200, {"state": "revoked"}),
            ONLINE.API.Response(200, {"version": 4}), ONLINE.API.Response(200, {}),
            ONLINE.API.Response(200, {"version": "current-service-version"}),
            ONLINE.API.Response(200, {}), ONLINE.API.Response(404, {}),
        ]
        ONLINE.retire_resources(client, "ontology", 1, "policy", report, lambda: None)
        deletes = [c for c in client.request.call_args_list if c.args[0] == "DELETE"]
        self.assertEqual(deletes[0].args[3]["version"], 7)
        self.assertEqual(deletes[1].args[3], {"version": "current-service-version"})
        self.assertTrue(report["owned_resources_retired"])
        client.request.side_effect = ONLINE.API.SuiteError("cleanup failed")
        with patch.object(ONLINE.SECURITY, "cleanup_service"), self.assertRaisesRegex(ONLINE.API.SuiteError, "cleanup failed"):
            ONLINE.retire_resources(client, "ontology", 1, None, {}, lambda: None)


class ControlledModelTests(unittest.TestCase):
    def tools(self, *names):
        return [{"type": "function", "function": {"name": n, "parameters": {}}} for n in names]

    def test_model_copies_observed_binding_and_never_evaluates(self):
        model = ONLINE.ControlledModel("test_ontology")
        offered = self.tools("ontology__classes__list", "ontology__class__context", "ontology__rule__evaluate")
        messages = []
        result = model.reply({"tools": offered, "messages": messages})
        self.assertEqual(result["tool_calls"][0]["function"]["name"], "ontology__classes__list")
        messages.append({"role": "tool", "content": json.dumps({**PIN, "classes": [{"id": "record"}]})})
        result = model.reply({"tools": offered, "messages": messages})
        call = result["tool_calls"][0]["function"]
        args = json.loads(call["arguments"])
        self.assertEqual(call["name"], "ontology__class__context")
        self.assertEqual(args["generation"], PIN["generation"])
        messages.append({"role": "tool", "content": json.dumps({
            **PIN, "class": {"id": "record"}, "rules": [{"id": ONLINE.RULE, "business_evaluable": True}],
        })})
        result = model.reply({"tools": offered, "messages": messages})
        call = result["tool_calls"][0]["function"]
        self.assertEqual(call["name"], "ontology__rule__evaluate")
        self.assertEqual(json.loads(call["arguments"]), {
            **{k: PIN[k] for k in ("ontology_id", "revision", "generation", "activation_version")},
            "rule_id": ONLINE.RULE, "object_id": ONLINE.OBJECT_ID,
        })
        self.assertIsNone(result["content"])

    def test_model_refuses_foreign_or_non_evaluable_context(self):
        offered = self.tools("ontology__rule__evaluate")
        for context in (
            {**PIN, "ontology_id": "other", "class": {}, "rules": [{"id": ONLINE.RULE, "business_evaluable": True}]},
            {**PIN, "class": {}, "rules": [{"id": ONLINE.RULE}]},
        ):
            with self.subTest(context=context):
                with self.assertRaises(ONLINE.API.SuiteError):
                    ONLINE.ControlledModel("test_ontology").reply({
                        "tools": offered, "messages": [{"role": "tool", "content": json.dumps(context)}],
                    })

    def test_provider_requires_its_ephemeral_credential(self):
        model = ONLINE.ControlledModel("test_ontology")
        with ONLINE.model_server(model) as (endpoint, credential):
            body = json.dumps({"model": "controlled-ontology", "tools": self.tools("RouteDecision")}).encode()
            req = urllib.request.Request(endpoint + "/chat/completions", data=body, method="POST",
                                         headers={"Content-Type": "application/json"})
            with self.assertRaises(urllib.error.HTTPError) as failed:
                urllib.request.urlopen(req, timeout=2)
            self.assertEqual(failed.exception.code, 403)
            failed.exception.close()
            self.assertEqual(model.calls, [])
            req.add_header("Authorization", "Bearer " + credential)
            with urllib.request.urlopen(req, timeout=2) as response:
                value = json.load(response)
            args = json.loads(value["choices"][0]["message"]["tool_calls"][0]["function"]["arguments"])
            self.assertEqual(args["skill"], "ontology-exploration")


class AgentEvidenceTests(unittest.TestCase):
    def test_report_rejects_incomplete_or_reused_evidence(self):
        cases = [{**PIN, "session_id": i, "agent_run_id": f"run-{i}", "outcome": outcome, "tools": ONLINE.TOOLS,
                  "persisted_completed": True, "raw_values_absent": True}
                 for i, outcome in enumerate(("matched", "unknown"), 1)]
        report = {"schema_version": "addp.ontology-agent-protection/v1", "suite": ONLINE.SUITE,
                  "run_id": "test-run", "result": "passed", "model_mode": "controlled_openai_compatible",
                  "typed_mask_observed": True, "unknown_fact_read_empty": True,
                  "source_protection_options": {"status": "ready", "field_count": 0},
                  "owned_resources_retired": True, "cases": cases,
                  "model_calls": ["ontology__rule__evaluate"] * 2,
                  "service_binding": {"service_id": 42, "service_name": "private-fixture", "service_version": "a" * 64}}
        ONLINE.validate_report(report, "test-run")
        refused = copy.deepcopy(report)
        refused["unprotected_fact_refusal"] = {"error_code": "data_protection_required"}
        with self.assertRaises(ONLINE.API.SuiteError):
            ONLINE.validate_report(refused, "test-run")
        for defect in ("run_id", "typed_mask_observed", "unknown_fact_read_empty", "owned_resources_retired", "source_protection_options",
                       "session_id", "agent_run_id", "revision", "digest", "tools", "model_calls", "service_binding"):
            with self.subTest(defect=defect):
                invalid = copy.deepcopy(report)
                if defect in ("session_id", "agent_run_id"):
                    invalid["cases"][1][defect] = invalid["cases"][0][defect]
                elif defect in ("revision", "digest", "tools"):
                    invalid["cases"][1][defect] = None
                else:
                    invalid.pop(defect)
                with self.assertRaises(ONLINE.API.SuiteError):
                    ONLINE.validate_report(invalid, "test-run")

    def test_prepare_ontology_uses_confirmed_activation_version(self):
        client = Mock()
        client.request.side_effect = [
            ONLINE.API.Response(404, {}),
            ONLINE.API.Response(201, {"version": 1, "digest": PIN["digest"]}),
            ONLINE.API.Response(200, {"version": 2}),
            ONLINE.API.Response(202, {"generation": PIN["generation"]}),
        ]
        head = {"active_revision": 1, "active_generation": PIN["generation"], "activation_version": 2}
        with patch.object(ONLINE.LIFECYCLE, "wait_active", return_value=head):
            binding = ONLINE.prepare_ontology(client, "test_ontology", {})
        self.assertEqual(binding, {"revision": 1, "generation": PIN["generation"],
                                   "activation_version": 2, "digest": PIN["digest"]})

    def test_unknown_requires_formal_result_version_and_persisted_steps(self):
        with patch.object(ONLINE.urllib.request, "urlopen", return_value=AgentResponse(trace())):
            receipt = ONLINE.run_agent(AgentClient(), "test_ontology", "unknown", PIN)
        self.assertEqual(receipt["outcome"], "unknown")
        self.assertTrue(receipt["persisted_completed"])

    def test_failed_decision_records_only_safe_comparison_facts(self):
        report, snapshots = {}, []
        events = trace("unknown")
        with patch.object(ONLINE.urllib.request, "urlopen", return_value=AgentResponse(events)):
            with self.assertRaises(ONLINE.API.SuiteError):
                ONLINE.run_agent(AgentClient(), "test_ontology", "matched", PIN,
                                 report=report, checkpoint=lambda: snapshots.append(copy.deepcopy(report)))
        check = report["agent_result_check"]
        self.assertFalse(check["outcome_matches"])
        self.assertTrue(check["rule_matches"] and check["ontology_matches"])
        self.assertTrue(all(check["binding_matches"].values()))
        self.assertEqual(check["session_id"], 1)
        self.assertEqual(snapshots, [report])
        self.assertNotIn(ONLINE.OBJECT_ID, json.dumps(report))

    def test_finished_sse_does_not_replace_owner_or_persistence_evidence(self):
        for defect in ("missing_result", "wrong_ontology", "wrong_revision", "wrong_digest", "wrong_activation", "matched", "raw_value", "waiting", "extra_tool"):
            with self.subTest(defect=defect):
                events = copy.deepcopy(trace())
                if defect == "missing_result":
                    events = [e for e in events if e["type"] != "TOOL_CALL_RESULT"]
                elif defect in ("wrong_ontology", "wrong_revision", "wrong_digest", "wrong_activation", "matched"):
                    result = json.loads(events[3]["content"])
                    key, value = {"wrong_ontology": ("ontology_id", "other"), "wrong_revision": ("revision", 9), "wrong_digest": ("digest", "b" * 64),
                                  "wrong_activation": ("activation_version", 1), "matched": ("outcome", "matched")}[defect]
                    result[key] = value
                    events[3]["content"] = json.dumps(result)
                elif defect == "raw_value":
                    events[4]["delta"] += ONLINE.OBJECT_ID
                elif defect == "extra_tool":
                    events.insert(0, {"type": "TOOL_CALL_START", "toolCallName": "data.preview"})
                with patch.object(ONLINE.urllib.request, "urlopen", return_value=AgentResponse(events)):
                    with self.assertRaises(ONLINE.API.SuiteError):
                        ONLINE.run_agent(AgentClient(defect), "test_ontology", "unknown", PIN)

    def test_rule_binding_has_no_hypothetical_inputs_or_credentials(self):
        d = ONLINE.definition({"id": 42, "service_name": "private-fixture"}, "a" * 64)
        binding = d["rules"][0]["service_binding"]
        self.assertEqual(binding["service_id"], 42)
        self.assertEqual(binding["service_version"], "a" * 64)
        self.assertEqual(binding["inputs"], [{"variable": "status", "field": "status", "conversion": "string"}])
        self.assertNotIn("scope", d)


if __name__ == "__main__":
    unittest.main()
