"""Exercise the production child on isolated PostgreSQL with synthetic remote endpoints."""

import asyncio
import json
import os
import re
import sys
from unittest.mock import patch
from uuid import UUID

import httpx
import psycopg
from psycopg.conninfo import make_conninfo

from batch_child import publish
from batch_store import BatchStore


async def main():
    schema, phase = sys.argv[1:]
    if not re.fullmatch(r"kb_exec_[a-f0-9]{32}", schema):
        raise ValueError
    dsn = make_conninfo(os.environ["KNOWLEDGE_POSTGRES_TEST_DSN"], options="-csearch_path=" + schema)
    config = {
        "SYSTEM_URL": "https://system.invalid", "META_URL": "https://meta.invalid",
        "KNOWLEDGE_DSN": dsn, "MEILISEARCH_URL": "https://index.invalid",
        "KNOWLEDGE_SEARCH_KEY": "synthetic", "KNOWLEDGE_SERVICE_CLIENT_SECRET": "s" * 32,
    }
    operations = []
    task = {}

    async def remote(request):
        path = request.url.path
        if path == "/api/v1/system/oauth/token":
            assert b"tenant_id=7" in request.content
            return httpx.Response(200, json={"access_token": "addp_at_test", "token_type": "Bearer", "expires_in": 120})
        if path.endswith("/knowledge-document-accesses"):
            assert request.headers["Authorization"] == "Bearer addp_at_test"
            body = json.loads(request.content)
            operations.append(body["operation"])
            if body["operation"] == "read":
                if phase == "cancel":
                    async with await psycopg.AsyncConnection.connect(dsn, autocommit=True) as db:
                        store = BatchStore(db, 7, 1)
                        await store.cancel(await store.get(UUID(body["batch_id"])), member=1)
                if phase in {"deny", "deny-first"} or (phase == "deny-second" and body["item_id"] == 911):
                    return httpx.Response(403)
                return httpx.Response(200, content=f"document {body['item_id']}".encode(),
                                      headers={"Content-Type": "application/octet-stream"})
            return httpx.Response(204)
        if path == "/indexes/knowledge_pdf/documents":
            assert operations == ["read", "check", "verify", "check"]
            part, = json.loads(request.content)
            assert part["text"] == f"document {part['item']}"
            operations.append("write")
            task.update(indexUid="knowledge_pdf", type="documentAdditionOrUpdate",
                        customMetadata=request.url.params["customMetadata"], enqueuedAt="2027-01-01T00:00:00Z")
            return httpx.Response(202, json={**task, "taskUid": 0})
        if path == "/tasks/0":
            if phase == "lost":
                raise httpx.ReadTimeout("synthetic timeout")
            return httpx.Response(200, json={**task, "uid": 0, "status": "succeeded"})
        raise AssertionError("unexpected endpoint")

    with patch.dict(os.environ, config, clear=True), patch.object(
        httpx.AsyncHTTPTransport, "handle_async_request", new=httpx.MockTransport(remote).handle_async_request
    ):
        await publish(sys.stdin.buffer, sys.stdout.buffer)
    if phase == "after-commit":
        sys.exit(1)


if __name__ == "__main__":
    asyncio.run(main())
