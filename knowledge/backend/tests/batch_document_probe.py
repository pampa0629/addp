"""Go executor PostgreSQL probe. Only System transport and live protection are replaced."""

import asyncio
import json
import os
import re
import sys
from unittest.mock import AsyncMock, patch
from uuid import UUID

import httpx
import psycopg

from batch_document import prepare_batch_document
from batch_store import BatchStore
from batch_worker import BatchClaim
from protection import ProjectionStore


async def main():
    schema, batch, phase = sys.argv[1:]
    if not re.fullmatch(r"kb_exec_[a-f0-9]{32}", schema):
        raise ValueError
    async with await psycopg.AsyncConnection.connect(
        os.environ["KNOWLEDGE_POSTGRES_TEST_DSN"], autocommit=True, options="-csearch_path=" + schema,
    ) as db:
        store = BatchStore(db, 7, 1)
        record = await store.get(UUID(batch))
        key = record.plan.entries[0].idempotency_key
        if phase == "claim":
            await store.claim(record, key)
            return
        claim = BatchClaim(record, key)
        operations = []
        tokens, guard = AsyncMock(), AsyncMock()
        tokens.token.return_value = "synthetic-machine"
        raw = sys.stdin.buffer.read()
        expected = json.loads(raw)

        def system(request):
            body = json.loads(request.content)
            if (body["item_id"] != 9007199254740993 or body["batch_id"] != batch
                    or body["lease_token"] != expected["lease_token"]
                    or body["execution_id"] != expected["execution_id"]
                    or request.headers["authorization"] != "Bearer synthetic-machine"):
                raise AssertionError("wrong operation identity")
            operations.append(body["operation"])
            if body["operation"] == "read":
                return httpx.Response(200, content=b"synthetic text", headers={"Content-Type": "application/octet-stream"})
            return httpx.Response(204)

        with patch.object(httpx.AsyncHTTPTransport, "handle_async_request",
                          new=httpx.MockTransport(system).handle_async_request):
            result = await prepare_batch_document(
                raw, claim, db=db, origin="https://system.invalid", tokens=tokens, parser=None,
                require_current=guard, protection=ProjectionStore(db, "", None, False),
            )
        if (operations != ["read", "check", "verify"] or guard.await_count != 6
                or result.document.key != (7, 1, 4, 9007199254740993)
                or result.parts[0]["text"] != "synthetic text"
                or result.parts[0]["location"]["line_start"] != 1
                or await store.get(record.batch) != record):
            raise AssertionError("invalid document handoff")


if __name__ == "__main__":
    asyncio.run(main())
