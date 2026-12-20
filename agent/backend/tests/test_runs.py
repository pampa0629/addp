import json
import unittest
from unittest.mock import AsyncMock, patch

from services.runs import (
    AgentRunStateError,
    ERROR_MESSAGE_MAX_LENGTH,
    STEP_FACTS_MAX_BYTES,
    attach_step_facts,
    complete_run_step,
    resume_agent_run,
    retry_agent_run,
    set_run_status,
    summarize_tool_result,
)


class AgentRunTests(unittest.TestCase):
    def test_tool_summary_does_not_persist_preview_rows(self):
        content = json.dumps(
            {
                "preview_type": "table",
                "data": {"rows": [{"secret_sample": "must-not-persist"}], "total": 166},
                "metadata": {"locator": "addp://engine/8/path/public/railway"},
            },
            ensure_ascii=False,
        )

        summary = summarize_tool_result(content)

        self.assertIn('"preview_type":"table"', summary)
        self.assertIn("result_size_bytes", summary)
        self.assertNotIn("secret_sample", summary)
        self.assertNotIn("locator", summary)

    def test_tool_summary_records_list_count_only(self):
        summary = summarize_tool_result('[{"id":1},{"id":2}]')

        self.assertEqual(json.loads(summary), {"item_count": 2})

    def test_tool_summary_does_not_persist_truncated_json_prefix(self):
        content = (
            '{"results":[{"locator":"addp://engine/8/path/public/railway",'
            '"secret_sample":"must-not-persist"}]'
            "\n...[结果过长已截断]"
        )

        summary = summarize_tool_result(content)

        self.assertEqual(
            json.loads(summary),
            {
                "value_type": "text",
                "result_size_bytes": len(content.encode("utf-8")),
            },
        )
        self.assertNotIn("locator", summary)
        self.assertNotIn("secret_sample", summary)


class _Result:
    def __init__(self, value):
        self.value = value

    def scalar_one_or_none(self):
        return self.value


class _DB:
    def __init__(self, run):
        self.run = run
        self.flush_count = 0

    async def execute(self, _statement):
        return _Result(self.run)

    async def flush(self):
        self.flush_count += 1


class _EntityDB:
    def __init__(self, entity):
        self.entity = entity
        self.flush_count = 0

    async def get(self, _model, _entity_id):
        return self.entity

    async def flush(self):
        self.flush_count += 1


class _RunCollectionDB:
    def __init__(self, runs):
        self.runs = runs
        self.flush_count = 0

    async def execute(self, _statement):
        class Result:
            def __init__(self, runs):
                self.runs = runs

            def scalars(self):
                return self

            def all(self):
                return self.runs

        return Result(self.runs)

    async def flush(self):
        self.flush_count += 1


class AgentRunLifecycleTests(unittest.IsolatedAsyncioTestCase):
    async def test_reconcile_marks_only_runs_owned_by_an_old_runtime_instance(self):
        import uuid
        from agents.checkpoint import new_checkpoint
        from models.run import AgentRun
        from services.runs import reconcile_orphaned_agent_runs

        old_checkpoint = new_checkpoint()
        old_checkpoint["runtime_instance_id"] = "runtime-old"
        running = AgentRun(id=uuid.uuid4(), session_id=12, user_id=3, tenant_id=5,
                           initial_protocol_run_id="running", status="running",
                           checkpoint=old_checkpoint)
        waiting = AgentRun(id=uuid.uuid4(), session_id=12, user_id=3, tenant_id=5,
                           initial_protocol_run_id="waiting", status="waiting",
                           checkpoint=old_checkpoint)
        legacy = AgentRun(id=uuid.uuid4(), session_id=12, user_id=3, tenant_id=5,
                          initial_protocol_run_id="legacy", status="running",
                          checkpoint=new_checkpoint())
        db = _RunCollectionDB([running, waiting, legacy])

        with patch("services.run_events.append_run_event", new=AsyncMock()) as append_event:
            count = await reconcile_orphaned_agent_runs(db, runtime_instance_id="runtime-new")

        self.assertEqual(count, 1)
        self.assertEqual(running.status, "failed")
        self.assertEqual(running.error_code, "runtime_process_lost")
        self.assertEqual(waiting.status, "waiting")
        self.assertEqual(legacy.status, "running")
        self.assertEqual(append_event.await_count, 2)
        self.assertEqual(
            append_event.await_args_list[-1].kwargs["event_payload"]["code"],
            "runtime_process_lost",
        )

    async def test_text_resume_keeps_run_and_skill_but_invalidates_operation_reviews(self):
        import uuid
        from agents.checkpoint import new_checkpoint
        from models.interaction import Interaction
        from models.run import AgentRun

        checkpoint = new_checkpoint()
        review = {"tool": "transfer.task.create", "fingerprint": "previous-review"}
        for section in ("observed", "confirmed"):
            checkpoint[section]["operation_reviews"]["transfer.task.create"] = review
        run = AgentRun(id=uuid.uuid4(), session_id=12, user_id=3, tenant_id=5,
                       initial_protocol_run_id="initial", skill_name="transfer-generation",
                       status="waiting", checkpoint=checkpoint)
        interaction = Interaction(agent_run_id=run.id, kind="clarification", status="completed",
                                  answer={"text": "把目标表名改成 outdoor_new"})
        resumed = await resume_agent_run(_DB(run), interactions=[interaction],
                                        session_id=12, user_id=3, tenant_id=5)
        self.assertIs(resumed, run)
        self.assertEqual(resumed.skill_name, "transfer-generation")
        self.assertEqual(resumed.status, "running")
        self.assertEqual(resumed.checkpoint["observed"]["operation_reviews"], {})
        self.assertEqual(resumed.checkpoint["confirmed"]["operation_reviews"], {})
        self.assertEqual(resumed.checkpoint["confirmed"]["resources"], {})

    async def test_owner_approval_resumes_the_same_waiting_agent_run(self):
        import uuid

        from models.interaction import Interaction
        from models.run import AgentRun

        run = AgentRun(
            session_id=12,
            user_id=3,
            tenant_id=5,
            initial_protocol_run_id="initial-1",
            status="waiting",
            checkpoint={},
        )
        run.id = uuid.uuid4()
        interaction = Interaction(
            session_id=12,
            user_id=3,
            tenant_id=5,
            agent_run_id=run.id,
            kind="owner_approval",
            owner="develop",
            status="completed",
            prompt="需要审批",
            answer={
                "status": "approved",
                "approval_id": str(uuid.uuid4()),
                "request_fingerprint": "a" * 64,
            },
        )
        db = _DB(run)

        resumed = await resume_agent_run(
            db,
            interactions=[interaction],
            session_id=12,
            user_id=3,
            tenant_id=5,
        )

        self.assertIs(resumed, run)
        self.assertEqual(resumed.id, interaction.agent_run_id)
        self.assertEqual(resumed.status, "running")

    async def test_retry_reuses_failed_agent_run(self):
        from services.runtime import current_runtime_instance_id
        from models.run import AgentRun

        run = AgentRun(
            session_id=12,
            user_id=3,
            tenant_id=5,
            initial_protocol_run_id="initial-1",
            status="failed",
            checkpoint={"schema": "addp.agent-checkpoint/v1", "submitted_message_id": "user-message-1",
                        "runtime_instance_id": "old-process"},
            error_source="client",
            error_code="client_disconnected",
            error_message="断线",
        )
        run.id = __import__("uuid").uuid4()
        db = _DB(run)

        retried = await retry_agent_run(
            db,
            agent_run_id=run.id,
            session_id=12,
            user_id=3,
            tenant_id=5,
        )

        self.assertIs(retried, run)
        self.assertEqual(run.checkpoint["submitted_message_id"], "user-message-1")
        self.assertEqual(run.checkpoint["runtime_instance_id"], current_runtime_instance_id())
        self.assertEqual(run.status, "running")
        self.assertIsNone(run.error_source)
        self.assertIsNone(run.error_code)
        self.assertEqual(db.flush_count, 1)

    async def test_retry_rejects_legacy_run_without_original_message_binding(self):
        from models.run import AgentRun

        run = AgentRun(
            session_id=12,
            user_id=3,
            tenant_id=5,
            initial_protocol_run_id="initial-legacy",
            status="failed",
            checkpoint={},
        )
        run.id = __import__("uuid").uuid4()

        with self.assertRaisesRegex(AgentRunStateError, "缺少原始用户消息"):
            await retry_agent_run(
                _DB(run),
                agent_run_id=run.id,
                session_id=12,
                user_id=3,
                tenant_id=5,
            )

    async def test_run_error_message_is_limited_at_persistence_boundary(self):
        from models.run import AgentRun

        run = AgentRun(
            session_id=12,
            user_id=3,
            tenant_id=5,
            initial_protocol_run_id="initial-1",
            status="running",
            checkpoint={},
        )
        run.id = __import__("uuid").uuid4()
        db = _EntityDB(run)

        await set_run_status(
            db,
            agent_run_id=run.id,
            status="failed",
            error_source="runtime",
            error_code="runtime_exception",
            error_message="x" * (ERROR_MESSAGE_MAX_LENGTH + 200),
        )

        self.assertEqual(len(run.error_message), ERROR_MESSAGE_MAX_LENGTH)
        self.assertEqual(db.flush_count, 1)

    async def test_step_error_message_is_limited_at_persistence_boundary(self):
        from models.run_step import AgentRunStep

        step = AgentRunStep(
            agent_run_id=__import__("uuid").uuid4(),
            sequence=1,
            step_type="tool_call",
            status="running",
            protocol_invocation_id="initial-1",
        )
        step.id = __import__("uuid").uuid4()
        db = _EntityDB(step)

        await complete_run_step(
            db,
            step_id=step.id,
            status="failed",
            error_source="owner",
            error_code="owner_api_error",
            error_message="x" * (ERROR_MESSAGE_MAX_LENGTH + 200),
        )

        self.assertEqual(len(step.error_message), ERROR_MESSAGE_MAX_LENGTH)
        self.assertEqual(db.flush_count, 1)

    async def test_step_facts_reject_total_payload_over_byte_limit(self):
        from models.run_step import AgentRunStep

        step = AgentRunStep(
            agent_run_id=__import__("uuid").uuid4(),
            sequence=1,
            step_type="tool_call",
            status="running",
            protocol_invocation_id="initial-1",
        )
        step.id = __import__("uuid").uuid4()
        db = _EntityDB(step)

        with self.assertRaisesRegex(ValueError, "step facts exceed"):
            await attach_step_facts(
                db,
                step_id=step.id,
                facts={"resources": [{"name": "x" * STEP_FACTS_MAX_BYTES}]},
            )

        self.assertEqual(db.flush_count, 0)


if __name__ == "__main__":
    unittest.main()
