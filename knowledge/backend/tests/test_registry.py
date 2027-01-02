"""Exercise the shared System client without contacting a deployed System."""

import asyncio
import json
import os
import secrets
import unittest
from pathlib import Path
from unittest.mock import AsyncMock, Mock, patch
from urllib.parse import parse_qs
from uuid import uuid4

import httpx
import psycopg
from main import app
from migrations import migrate_database
from psycopg import sql
from psycopg.conninfo import make_conninfo


TEST_DSN = os.getenv("KNOWLEDGE_POSTGRES_TEST_DSN")


class TestRegistration(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        self.enterContext(patch.dict(os.environ, {
            "SYSTEM_URL": "https://system.invalid",
            "META_URL": "https://meta.invalid",
            "KNOWLEDGE_DSN": "unused",
            "MEILISEARCH_URL": "https://search.invalid",
            "KNOWLEDGE_SEARCH_KEY": secrets.token_hex(24),
            "KNOWLEDGE_BACKEND_PORT": "8196",
            "SERVICE_HOST": "knowledge-backend",
        }, clear=True))
        self.client = await self.enterAsyncContext(
            httpx.AsyncClient(transport=httpx.ASGITransport(app=app), base_url="https://knowledge.invalid")
        )

    async def test_registry_requires_runtime_secret_and_never_accepts_publisher(self):
        os.environ["KNOWLEDGE_PUBLISHER_SECRET"] = secrets.token_hex(24)
        with self.assertRaisesRegex(RuntimeError, "missing Knowledge dependencies"):
            async with app.router.lifespan_context(app):
                self.fail("must not start without a runtime credential")

    async def test_standalone_does_not_register_or_request_model_tokens(self):
        del os.environ["KNOWLEDGE_BACKEND_PORT"]
        with patch("main.OAuthServiceTokenSource") as tokens:
            async with app.router.lifespan_context(app):
                tokens.assert_not_called()
                self.assertIsNone(app.state.inference)
                self.assertEqual((await self.client.get("/health/live")).json()["module"], "knowledge")
                ready = await self.client.get("/health/ready")
                self.assertEqual(ready.status_code, 503)
                self.assertEqual(ready.json()["status"], "not_ready")
                self.assertIn("build_id", ready.json())

    @unittest.skipUnless(TEST_DSN, "requires isolated Knowledge test database")
    async def test_platform_only_registration_and_shutdown(self):
        db = await self.enterAsyncContext(await psycopg.AsyncConnection.connect(TEST_DSN, autocommit=True))
        schema = "kb_registry_" + uuid4().hex
        ident = sql.Identifier(schema)
        await db.execute(sql.SQL("CREATE SCHEMA {}").format(ident))
        self.addAsyncCleanup(db.execute, sql.SQL("DROP SCHEMA {} CASCADE").format(ident))
        await db.execute(sql.SQL("SET search_path TO {}").format(ident))
        os.environ["KNOWLEDGE_DSN"] = make_conninfo(TEST_DSN, options="-csearch_path=" + schema)
        os.environ["KNOWLEDGE_SERVICE_CLIENT_SECRET"] = secrets.token_hex(24)
        requests = []
        registered = asyncio.Event()
        token = "addp_at_" + secrets.token_hex(16)

        def remote(request):
            requests.append(request)
            if request.url.path == "/api/v1/system/oauth/token":
                return httpx.Response(200, json={"access_token": token, "token_type": "Bearer", "expires_in": 120})
            if request.method == "POST":
                registered.set()
            return httpx.Response(204)

        self.enterContext(patch.object(httpx.AsyncHTTPTransport, "handle_async_request",
                                      new=httpx.MockTransport(remote).handle_async_request))
        listener = self.enterContext(patch("asyncio.open_connection", new_callable=AsyncMock))
        listener.return_value = (None, AsyncMock())
        listener.return_value[1].close = Mock()
        with self.assertRaises(psycopg.errors.UndefinedTable):
            async with app.router.lifespan_context(app):
                self.fail("missing schema was advertised")
        self.assertFalse(requests)
        await db.execute(Path("schema.sql").read_text())
        # The original tables alone cannot support paged search. Registration
        # must fail before contacting System, without installing missing tables.
        with self.assertRaisesRegex(psycopg.errors.UndefinedTable, "knowledge_search_cursor"):
            async with app.router.lifespan_context(app):
                self.fail("schema without cursor storage was advertised")
        self.assertFalse(requests)
        listener.assert_not_awaited()
        with psycopg.connect(TEST_DSN) as owner:
            migrate_database(owner, schema=schema)
        # In the isolated schema simulate deployments missing migrations 8 through 11.
        for rename, restore, error, missing in (
            ("ALTER TABLE pdf_generation RENAME COLUMN git_predecessor TO unavailable_predecessor",
             "ALTER TABLE pdf_generation RENAME COLUMN unavailable_predecessor TO git_predecessor",
             psycopg.errors.UndefinedColumn, "git_predecessor"),
            ("ALTER TABLE knowledge_git_publication RENAME TO unavailable_publication",
             "ALTER TABLE unavailable_publication RENAME TO knowledge_git_publication",
             psycopg.errors.UndefinedTable, "knowledge_git_publication"),
            ("ALTER TABLE pdf_generation RENAME COLUMN git_link TO unavailable_link",
             "ALTER TABLE pdf_generation RENAME COLUMN unavailable_link TO git_link",
             psycopg.errors.UndefinedColumn, "git_link"),
            ("ALTER TABLE knowledge_index_delivery RENAME TO unavailable_delivery",
             "ALTER TABLE unavailable_delivery RENAME TO knowledge_index_delivery",
             psycopg.errors.UndefinedTable, "knowledge_index_delivery"),
            ("ALTER TABLE pdf_generation RENAME COLUMN git_blob TO unavailable_blob",
             "ALTER TABLE pdf_generation RENAME COLUMN unavailable_blob TO git_blob",
             psycopg.errors.UndefinedColumn, "git_blob"),
        ):
            await db.execute(rename)
            with self.assertRaisesRegex(error, missing):
                async with app.router.lifespan_context(app):
                    self.fail("incomplete schema was advertised")
            self.assertFalse(requests)
            listener.assert_not_awaited()
            await db.execute(restore)
        async with app.router.lifespan_context(app):
            await asyncio.wait_for(registered.wait(), timeout=3)
            listener.assert_awaited_once_with("127.0.0.1", 8196)
            self.assertIsNone(app.state.inference)
            ready = await self.client.get("/health/ready")
            self.assertEqual(ready.status_code, 200)
            self.assertEqual(ready.json()["registration_state"], "registered")
            instance = ready.json()["instance_id"]
        self.assertEqual([(r.method, r.url.host, r.url.path) for r in requests], [
            ("POST", "system.invalid", "/api/v1/system/oauth/token"),
            ("POST", "system.invalid", "/api/v1/system/runtime/modules"),
            ("DELETE", "system.invalid", f"/api/v1/system/runtime/modules/knowledge/instances/{instance}"),
        ])
        form = parse_qs(requests[0].content.decode())
        self.assertEqual(form["context_type"], ["platform"])
        self.assertNotIn("tenant_id", form)
        for request in requests[1:]:
            self.assertEqual(request.headers["authorization"], "Bearer " + token)
        payload = json.loads(requests[1].content)
        self.assertEqual(payload["module_name"], "knowledge")
        self.assertEqual(payload["role"], "backend")
        self.assertEqual(payload["module_url"], "http://knowledge-backend:8196")
        self.assertEqual(payload["health_check_url"], payload["module_url"] + "/health/ready")
        self.assertEqual(payload["instance_id"], instance)
        self.assertEqual((await self.client.get("/health/ready")).status_code, 503)
