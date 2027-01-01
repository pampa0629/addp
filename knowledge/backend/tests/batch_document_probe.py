"""Go executor PostgreSQL probe. Synthetic System and index HTTP, protection disabled."""

import asyncio
import json
import os
import re
import sys
from unittest.mock import AsyncMock, patch
from uuid import UUID

import httpx
import psycopg

from batch_document import prepare_from_executor, recover_from_executor
from flow import Document, parse_index_parts
from index_delivery import recover_writes
from batch_store import BatchStore
from batch_worker import BatchClaim, BatchWorkerConflict
from protection import ProjectionStore
from search import SearchIndex


async def recover(db, record, *, expired):
    item, = record.plan.entries
    doc = Document(record.tenant, record.library, 4, item.item)
    generation, = await (await db.execute(
        "SELECT generation FROM pdf_generation JOIN knowledge_index_delivery USING(generation) "
        "WHERE (tenant,library,engine,item)=(%s,%s,%s,%s) AND operation='write' AND task_uid=0", doc.key,
    )).fetchone()
    operations = []

    def transport(request):
        path = request.url.path
        operations.append((request.method, path))
        identity = {"indexUid": "knowledge_pdf", "customMetadata": str(generation),
                    "enqueuedAt": "2027-01-01T00:00:00.123456789Z"}
        if path == "/tasks/0":
            return httpx.Response(200, json={**identity, "uid": 0, "type": "documentAdditionOrUpdate",
                                             "status": "succeeded"})
        identity["type"] = "documentDeletion"
        if path == "/indexes/knowledge_pdf/documents/delete":
            if (json.loads(request.content) != {"filter": f'generation = "{generation.hex}"'}
                    or request.url.params["customMetadata"] != str(generation)):
                raise AssertionError("wrong version removed")
            return httpx.Response(202, json={**identity, "taskUid": 1})
        if path == "/tasks/1":
            return httpx.Response(200, json={**identity, "uid": 1, "status": "succeeded"})
        raise AssertionError("unexpected recovery call")

    index = SearchIndex("https://index.invalid", "synthetic", 0)
    async with index.client:
        with patch.object(httpx.AsyncHTTPTransport, "handle_async_request",
                          new=httpx.MockTransport(transport).handle_async_request):
            if expired:
                await recover_from_executor(sys.stdin.buffer, db=db, index=index)
            else:
                await recover_writes(db, index, doc)
                await recover_writes(db, index, doc)
    if operations != [("GET", "/tasks/0"), ("POST", "/indexes/knowledge_pdf/documents/delete"), ("GET", "/tasks/1")]:
        raise AssertionError("missing receipt or repeated cleanup")


async def main():
    schema, batch, phase, *outcomes = sys.argv[1:]
    if not re.fullmatch(r"kb_exec_[a-f0-9]{32}", schema):
        raise ValueError
    async with await psycopg.AsyncConnection.connect(
        os.environ["KNOWLEDGE_POSTGRES_TEST_DSN"], autocommit=True, options="-csearch_path=" + schema,
    ) as db:
        store = BatchStore(db, 7, 1)
        record = await store.get(UUID(batch))
        if phase in ("recover", "expired-cleanup"):
            await recover(db, record, expired=phase == "expired-cleanup")
            return
        if phase == "settle-recovered":
            # This fixture contains exactly one reserved generation.
            settled, = await (await db.execute(
                "SELECT count(*)=1 AND bool_and(NOT writer_open AND failure_code='index_write_reconciled') "
                "FROM pdf_generation",
            )).fetchone()
            if not settled or (await store.settle_reconciled(record)).state != "failed":
                raise AssertionError("unverified cleanup")
            return
        if phase == "settle":
            for entry, outcome in zip(record.plan.entries, outcomes, strict=True):
                claim = await store.claim(record, entry.idempotency_key)
                record = await store.complete(claim, outcome, remote_write_state="confirmed")
            return
        key = record.plan.entries[0].idempotency_key
        if phase == "claim":
            await store.claim(record, key)
            return
        claim = BatchClaim(record, key)
        operations = []
        tokens = AsyncMock()
        tokens.token.return_value = "synthetic-machine"
        expected = {}

        class Input:
            def readline(self, size):
                line = sys.stdin.buffer.readline(size)
                if not expected:
                    expected.update(json.loads(line))
                return line

        publishing = phase in ("stage-publish", "stage-ack-lost", "stage-no-directory")
        staging = phase.startswith("stage")
        index = SearchIndex("https://index.invalid", "synthetic", 0) if staging else None

        def system(request):
            if request.url.host == "index.invalid":
                generation = expected["generation"]
                identity = {"type": "documentAdditionOrUpdate", "indexUid": "knowledge_pdf",
                            "customMetadata": generation, "enqueuedAt": "2027-01-01T00:00:00.123456789Z"}
                if request.method == "POST" and request.url.path == "/indexes/knowledge_pdf/documents":
                    part, = json.loads(request.content)
                    if (part["text"] != "synthetic text" or part["generation"] != UUID(generation).hex
                            or part["_vectors"] != {"pdf": None} or request.url.params["customMetadata"] != generation):
                        raise AssertionError("wrong staged document")
                    operations.append("write")
                    return httpx.Response(202, json={**identity, "taskUid": 0})
                if request.method != "GET" or request.url.path != "/tasks/0":
                    raise AssertionError("unexpected index operation")
                if phase == "stage-lost":
                    raise httpx.ReadTimeout("unconfirmed write")
                return httpx.Response(200, json={**identity, "uid": 0, "status": "succeeded"})

            body = json.loads(request.content)
            if (body["item_id"] != 9007199254740993 or body["batch_id"] != batch
                    or body["lease_token"] != expected["lease_token"]
                    or body["execution_id"] != expected["execution_id"]
                    or request.headers["authorization"] != "Bearer synthetic-machine"):
                raise AssertionError("wrong operation identity")
            operations.append(body["operation"])
            if body["operation"] == "read":
                return httpx.Response(200, content=b"synthetic text", headers={"Content-Type": "application/octet-stream"})
            if phase == "stage-denied" and "write" in operations and body["operation"] == "verify":
                return httpx.Response(403)
            return httpx.Response(204)

        with (
            patch.object(httpx.AsyncHTTPTransport, "handle_async_request",
                         new=httpx.MockTransport(system).handle_async_request),
            patch("batch_document.parse_index_parts", wraps=parse_index_parts) as parse,
        ):
            try:
                result = await prepare_from_executor(
                    Input(), sys.stdout.buffer, claim, db=db, origin="https://system.invalid", tokens=tokens,
                    parser=None, protection=ProjectionStore(db, "", None, False), index=index, publish=publishing,
                )
            except BatchWorkerConflict:
                if phase == "stage-no-directory" and not operations and await store.get(record.batch) == record:
                    parse.assert_not_awaited()
                    return
                if (phase == "stage-ack-lost" and operations == ["read", "check", "verify", "check", "write", "verify"]
                        and (await store.get(record.batch)).state == "succeeded"):
                    return
                raise
            except httpx.ReadTimeout:
                if phase == "stage-lost" and operations == ["read", "check", "verify", "check", "write"]:
                    return
                raise
            except PermissionError:
                if phase == "stage-expired" and operations == ["read", "check", "verify", "check", "write"]:
                    return
                if phase == "stage-denied" and operations == ["read", "check", "verify", "check", "write", "verify"]:
                    return
                if phase == "stop-after-read" and operations == ["read"] and await store.get(record.batch) == record:
                    parse.assert_not_awaited()
                    return
                raise
            finally:
                if index:
                    await index.client.aclose()
        parse.assert_awaited_once()
        expected_ops = ["read", "check", "verify"] + (["check", "write", "verify"] if staging else [])
        saved = await store.get(record.batch)
        if publishing:
            if saved.state != "succeeded" or saved.item_states[key] != "succeeded":
                raise AssertionError("publication acknowledged before commit")
        elif saved != record:
            raise AssertionError("unexpected item transition")
        if (phase not in ("prepare", "stage", "stage-publish") or operations != expected_ops
                or result.document.key != (7, 1, 4, 9007199254740993)
                or result.parts[0]["text"] != "synthetic text"
                or result.parts[0]["location"]["line_start"] != 1):
            raise AssertionError("invalid document handoff")


if __name__ == "__main__":
    asyncio.run(main())
