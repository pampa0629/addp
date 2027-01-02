"""Online Knowledge handler with simulated System and Meta on the executor test schema."""

import asyncio
from contextlib import asynccontextmanager
from datetime import UTC, datetime, timedelta
from hashlib import sha256
import json
import os
from pathlib import Path
import re
import sys
from types import SimpleNamespace
from unittest.mock import patch
from uuid import UUID

import httpx
import psycopg

from access import RequestAccess, authenticate
from batch_admission import admit_batch
from batch_authorization import issue_batch_grant
from batch_store import BatchStore
from batch_worker import BatchWorkerConflict
from source import InternalSourceReader
from tests.test_backend import context


async def main():
    schema, batch, phase, digest = sys.argv[1:]
    if not re.fullmatch(r"kb_exec_[a-f0-9]{32}", schema):
        raise ValueError
    settings = SimpleNamespace(system_url="https://system.invalid", meta_url="https://meta.invalid", security_enabled=False, dsn="test")
    token = "addp_at_synthetic_online"
    issued = None
    reads = []
    async with await psycopg.AsyncConnection.connect(
        os.environ["KNOWLEDGE_POSTGRES_TEST_DSN"], autocommit=True, options="-csearch_path=" + schema,
    ) as db:
        async def remote(request):
            nonlocal issued
            assert request.headers["authorization"] == "Bearer " + token
            path = request.url.path
            if path == "/api/v1/system/auth/context":
                facts = context(1, 7, ["knowledge.library.update", "manager.data_item.read", "meta.catalog.read"])
                facts["client"]["client_id"] = "addp-web"
                if issued and phase == "version":
                    facts["authorization"]["authorization_version"] = "4"
                if issued and phase == "change-user":
                    facts["principal"]["id"] = "33"
                if issued and phase == "revoke":
                    facts["authorization"]["role_assignments"][0]["permissions"].remove("manager.data_item.read")
                return httpx.Response(200, json=facts)
            if path == "/api/v1/meta/items/batch":
                return httpx.Response(200, json=[{
                    "id": n, "tenant_id": 7, "engine_id": 4, "item_type": "file", "full_name": f"docs/{n}.txt",
                    "fingerprint": sha256(f"4:docs/{n}.txt".encode()).hexdigest(),
                    "attributes": {"item": {"layout": "single", "format": "text", "data_type": "document"}},
                } for n in (910, 911)])
            if path == "/api/v1/system/knowledge/source-stream":
                item = int(request.url.params["storage_ref"].split("/")[-1].split(".")[0])
                reads.append(item)
                return httpx.Response(200, content=f"document {item}".encode())
            if path == "/api/v1/system/auth/execution-authorizations/knowledge-batches":
                assert reads == [910, 911] and not issued
                issued = json.loads(request.content)["execution_id"]
                row = await (await db.execute(
                    "SELECT execution_id FROM common.knowledge_task_executions WHERE source_task_id=%s "
                    "AND status='pending' AND execution_authorization_id IS NULL FOR SHARE NOWAIT", (batch,),
                )).fetchone()
                assert row and str(row[0]) == issued
                if phase == "cancel":
                    store = BatchStore(db, 7, 1)
                    await store.cancel(await store.get(UUID(batch)), member=1)
                if phase == "deny":
                    return httpx.Response(403)
                return httpx.Response(201, json={
                    "id": "31", "tenant_id": "7", "audience": "knowledge", "execution_id": issued,
                    "config_digest": "0" * 64 if phase == "digest" else digest,
                    "expires_at": (datetime.now(UTC) + timedelta(minutes=10)).isoformat(),
                })
            raise AssertionError("unexpected request")

        async def issue(*args, **kwargs):
            grant = await issue_batch_grant(*args, **kwargs)
            if phase == "replace-directory":
                # The online post-issuance checks have finished, but Bind has not begun.
                await db.execute("DELETE FROM library_directory WHERE tenant=7 AND library=1")
                await db.execute("INSERT INTO library_directory(tenant,library,name) VALUES(7,1,'资料')")
            return grant

        @asynccontextmanager
        async def helper(*_):
            loop = asyncio.get_running_loop()
            reader = asyncio.StreamReader(limit=1024)
            await loop.connect_read_pipe(lambda: asyncio.StreamReaderProtocol(reader), sys.stdin.buffer)
            transport, protocol = await loop.connect_write_pipe(asyncio.streams.FlowControlMixin, sys.stdout.buffer)
            writer = asyncio.StreamWriter(transport, protocol, None, loop)
            try:
                yield reader, writer
            finally:
                writer.close()

        with (
            patch("batch_admission._helper", helper),
            patch.object(httpx.AsyncHTTPTransport, "handle_async_request",
                         new=httpx.MockTransport(remote).handle_async_request),
            patch("batch_admission.issue_batch_grant", issue),
        ):
            user = await authenticate(settings.system_url, token)
            access = RequestAccess(db, settings, token, user, InternalSourceReader(settings.system_url))
            try:
                bound = await admit_batch(access, 1, UUID(batch), executable=Path(sys.executable))
            except (PermissionError, BatchWorkerConflict):
                if not issued or phase == "success":
                    raise
            else:
                assert phase == "success" and str(bound) == issued


if __name__ == "__main__":
    asyncio.run(main())
