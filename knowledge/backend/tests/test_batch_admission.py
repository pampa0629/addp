"""One-shot confirmation, using real child pipes and no database or live credentials."""

import asyncio
from datetime import UTC, datetime, timedelta
import json
import os
from pathlib import Path
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch
from uuid import uuid4

from batch_admission import admit_batch
from batch_authorization import BatchGrant
from batch_worker import BatchWorkerConflict


class TestAdmissionProcess(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.directory = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.executable = self.directory / "admit"
        self.execution = uuid4()
        self.batch = uuid4()
        self.access = SimpleNamespace(settings=SimpleNamespace(dsn="private"), _token="synthetic-user-token")
        self.enterContext(patch.dict(os.environ, KNOWLEDGE_SEARCH_KEY="index", KNOWLEDGE_SERVICE_CLIENT_SECRET="service"))
        record = SimpleNamespace(tenant=7, plan=SimpleNamespace(entries=[]))
        self.confirm = self.enterContext(patch("batch_admission.confirm_sources", return_value=(b'{"v":1}', record, {})))
        self.enterContext(patch("batch_admission._manifest", return_value=("digest", [])))
        self.enterContext(patch("batch_admission._current_facts", return_value=b'{"actor":7}'))
        grant = BatchGrant(31, 7, 1, self.execution, "digest", datetime.now(UTC) + timedelta(minutes=5))
        self.issue = self.enterContext(patch("batch_admission.issue_batch_grant", return_value=grant))

    async def run_helper(self, finish):
        self.executable.write_text(f"""#!{sys.executable}
import json, os, sys, time
assert len(sys.argv) == 1 and os.environ["KNOWLEDGE_DSN"] == "private"
assert "KNOWLEDGE_SERVICE_CLIENT_SECRET" not in os.environ and "KNOWLEDGE_SEARCH_KEY" not in os.environ
assert json.loads(input()) == {{"actor":7}} and json.loads(input()) == {{"v":1}}
print(json.dumps({{"execution_id":"{self.execution}","config_digest":"digest"}}), flush=True)
assert json.loads(input()) == {{"actor":7}}
ref = json.loads(input())
assert ref["execution_id"] == "{self.execution}" and ref["authorization_id"] == 31
{finish}
""")
        self.executable.chmod(0o700)
        return await admit_batch(self.access, 1, self.batch, executable=self.executable)

    async def test_exact_commit_ack_survives_nonzero_exit(self):
        execution = await self.run_helper('print(json.dumps({"bound":ref["execution_id"]}), flush=True); sys.exit(3)')
        self.assertEqual(execution, self.execution)
        self.issue.assert_awaited_once()

    async def test_missing_wrong_or_oversized_ack_never_reissues(self):
        for finish in ('sys.exit(0)', 'print("{}")', 'print("x"*100000)'):
            with self.subTest(finish=finish), self.assertRaises(BatchWorkerConflict):
                async with asyncio.timeout(5):
                    await self.run_helper(finish)
            self.issue.assert_awaited_once()
            self.issue.reset_mock()

    async def test_cancel_reaps_child_waiting_for_ack(self):
        marker = self.directory / "waiting"
        task = asyncio.create_task(self.run_helper(
            f'with open({str(marker)!r},"w") as f: f.write(str(os.getpid()))\ntime.sleep(60)'
        ))
        try:
            async with asyncio.timeout(5):
                while not marker.exists() or not marker.stat().st_size:
                    await asyncio.sleep(0.01)
        finally:
            task.cancel()
            with self.assertRaises(asyncio.CancelledError):
                await task
        with self.assertRaises(ProcessLookupError):
            os.kill(int(marker.read_text()), 0)
        self.issue.assert_awaited_once()

    async def test_missing_inputs_refused_before_reading_sources(self):
        with self.assertRaises(BatchWorkerConflict):
            await admit_batch(self.access, 1, self.batch, executable=Path("relative"))
        with self.assertRaises(BatchWorkerConflict):
            await admit_batch(self.access, 1, self.batch, executable=self.executable)
        self.executable.touch(mode=0o700)
        self.access.settings.dsn = ""
        with self.assertRaises(BatchWorkerConflict):
            await admit_batch(self.access, 1, self.batch, executable=self.executable)
        self.confirm.assert_not_awaited()
