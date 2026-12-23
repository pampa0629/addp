"""Fresh local installs only. PostgreSQL fixtures are rolled back in their entirety."""

import os
import secrets
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import httpx
import psycopg
from provision import install_database, install_search, provision
from search import SearchIndex


class TestInstaller(unittest.IsolatedAsyncioTestCase):
    @unittest.skipUnless(os.getenv("KNOWLEDGE_POSTGRES_TEST_DSN"), "requires disposable PostgreSQL")
    def test_private_tables_and_runtime_grants(self):
        with psycopg.connect(os.environ["KNOWLEDGE_POSTGRES_TEST_DSN"], autocommit=True) as db:
            with db.transaction(force_rollback=True):
                install_database(db, secrets.token_hex(32))
                with self.assertRaises(psycopg.errors.DuplicateObject), db.transaction():
                    install_database(db, secrets.token_hex(32))
                db.execute("SET LOCAL ROLE addp_knowledge")
                self.assertEqual(db.execute("SELECT current_schema()").fetchone(), ("knowledge",))
                db.execute("INSERT INTO library(tenant,name,owner_membership) VALUES (1,'test',7)")
                self.assertEqual(db.execute("SELECT id FROM library").fetchone(), (1,))
                db.execute("INSERT INTO library_member VALUES (1,1,8)")
                db.execute("DELETE FROM library_member WHERE membership=8")
                db.execute("UPDATE pdf_generation SET state='retired' WHERE false")
                for query in ("DELETE FROM library", "CREATE TABLE knowledge.forbidden(i int)",
                              "ALTER TABLE knowledge.library ADD forbidden int"):
                    with self.assertRaises(psycopg.errors.InsufficientPrivilege), db.transaction():
                        db.execute(query)
            self.assertEqual(db.execute(
                "SELECT to_regnamespace('knowledge'),to_regrole('addp_knowledge')"
            ).fetchone(), (None, None))

    async def test_config_collision_before_connect(self):
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, {
            k: secrets.token_hex(16) for k in ("POSTGRES_USER", "POSTGRES_PASSWORD", "MEILISEARCH_MASTER_KEY")
        }), patch("provision.psycopg.connect") as connect:
            target = Path(directory, "runtime.env")
            target.write_text("existing")
            with self.assertRaises(FileExistsError):
                await provision(1234, 5678, target)
            connect.assert_not_called()
            self.assertEqual(target.read_text(), "existing")

    async def test_existing_key_or_index_never_reconfigured(self):
        for exists in (True, False):
            def handle(req):
                if req.url.path.startswith("/keys/"):
                    return httpx.Response(200) if exists else httpx.Response(404, json={"code": "api_key_not_found"})
                if req.method == "POST" and req.url.path == "/indexes":
                    return httpx.Response(202, json={"taskUid": 42})
                if req.url.path == "/tasks/42":
                    return httpx.Response(200, json={"status": "failed", "error": {"code": "index_already_exists"}})
                self.fail("installer tried to update existing resources")

            admin = SearchIndex("http://search.invalid", secrets.token_hex(16), 0)
            async with admin.client:
                with patch.object(httpx.AsyncHTTPTransport, "handle_async_request",
                                  new=httpx.MockTransport(handle).handle_async_request):
                    with self.assertRaises(RuntimeError):
                        await install_search(admin)
