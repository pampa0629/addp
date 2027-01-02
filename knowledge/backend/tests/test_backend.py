"""Exercise real HTTP handlers and owner tables against disposable PostgreSQL."""

import asyncio
import json
import os
import secrets
import subprocess
import sys
import tempfile
import unittest
from contextlib import contextmanager
from dataclasses import replace
from datetime import UTC, datetime, timedelta
from hashlib import sha256
from pathlib import Path
from unittest.mock import AsyncMock, patch
from urllib.parse import quote
from uuid import UUID, uuid4

import httpx
import psycopg
from access import RequestAccess, authenticate, pdf_target, require_library_member, visible_meta_items
from authorization_permissions_generated import PERMISSION_KEYS
from batch_authorization import BatchLease, access_batch_document, issue_batch_grant
from batch_snapshot import freeze_batch_config
from batch_store import BatchStore
from batch_worker import BatchWorkerConflict
from flow import Document, Knowledge, PARSER_VERSION, NORMALIZATION_PROFILE
from protection import ProjectionStore, snapshot_hash
from index_delivery import Delivery, recover_writes
from main import app
from source import InternalSourceReader
from migrations import migrate_database
from psycopg import sql
from psycopg.conninfo import make_conninfo

BASE = "/api/v1/knowledge/libraries"
PATH = "水利/库区 #1.pdf"
PATH_2 = "水利/库区 #2.pdf"
TEXT_PATH = "水利/库区 #3.md"
GIT_PATH = "org/repo/main/README.md"
TEXT_DATA = b"# Markdown\nSaturday from NFS"


def context(member, tenant, permissions, organization=None):
    start = "2026-01-01T00:00:00Z"
    return {
        "schema_version": "addp.auth_context/v1",
        "principal": {"type": "user", "id": str(member + 10)},
        "context": {"type": "tenant", "tenant_id": str(tenant), "tenant_membership_id": str(member)},
        "authentication": {
            "methods": ["password"],
            "assurance_level": "aal1",
            "authenticated_at": start,
            "step_up_expires_at": None,
        },
        "client": {"client_id": None, "audiences": ["addp.api"], "scope_mode": "unrestricted", "scopes": []},
        "organization": organization or {"departments": [], "project_groups": []},
        "authorization": {
            "authorization_version": "3",
            "role_assignments": [
                {
                    "assignment_id": "9",
                    "role_key": "tenant.test",
                    "scope": {"type": "tenant", "tenant_id": str(tenant)},
                    "permissions": list(permissions),
                    "source_type": "manual",
                    "valid_from": start,
                    "valid_until": None,
                }
            ],
        },
        "token": {
            "type": "first_party_access_token",
            "issued_at": start,
            "expires_at": "2099-01-01T00:00:00Z",
        },
        "delegation": None,
    }


def item(item_id=7, item_type="object"):
    path = PATH if item_id == 7 else PATH_2
    return {
        "id": item_id,
        "tenant_id": 1,
        "engine_id": 4,
        "item_type": item_type,
        "full_name": path,
        "fingerprint": sha256(f"4:{path}".encode()).hexdigest(),
        "attributes": {
            "schema_version": 1,
            "item": {"format": "pdf", "layout": "single", "data_type": "document"},
        },
    }


def markdown_file_item():
    return {
        "id": 9,
        "tenant_id": 1,
        "engine_id": 4,
        "item_type": "file",
        "full_name": TEXT_PATH,
        "fingerprint": sha256(f"4:{TEXT_PATH}".encode()).hexdigest(),
        "attributes": {
            "schema_version": 1,
            "item": {"format": "markdown", "layout": "single", "data_type": "document"},
        },
    }


class TestSource(unittest.TestCase):
    def test_metadata_binds_exact_item_and_escapes_path(self):
        doc = Document(1, 5, 4, 7)
        target = pdf_target(doc, item())
        self.assertEqual(target["storage_ref"], PATH)
        self.assertEqual(
            target["locator"],
            "addp://engine/4/path/%E6%B0%B4%E5%88%A9/%E5%BA%93%E5%8C%BA%20%231.pdf?type=object&item_id=7",
        )
        for change in [
            {"id": 8},
            {"engine_id": 9},
            {"tenant_id": 2},
            {"tenant_id": True},
            {"item_type": "table"},
            {"full_name": "bucket/../sibling"},
            {"attributes": {"item": {"layout": "multi", "format": "pdf"}}},
        ]:
            with self.subTest(change=change), self.assertRaises(PermissionError):
                pdf_target(doc, item() | change)


@unittest.skipUnless(os.getenv("KNOWLEDGE_POSTGRES_TEST_DSN"), "requires isolated Knowledge test database")
class TestBackend(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        self.db = await psycopg.AsyncConnection.connect(
            os.environ["KNOWLEDGE_POSTGRES_TEST_DSN"], autocommit=True
        )
        self.addAsyncCleanup(self.db.close)
        schema = "kb_test_" + uuid4().hex
        ident = sql.Identifier(schema)
        await self.db.execute(sql.SQL("CREATE SCHEMA {}").format(ident))
        self.addAsyncCleanup(self.db.execute, sql.SQL("DROP SCHEMA {} CASCADE").format(ident))
        await self.db.execute(sql.SQL("SET search_path TO {}").format(ident))
        await self.db.execute(Path("schema.sql").read_text())
        with psycopg.connect(os.environ["KNOWLEDGE_POSTGRES_TEST_DSN"]) as owner:
            migrate_database(owner, schema=schema)
        self.permissions = {
            1: set(PERMISSION_KEYS) | {"iam.tenant_membership.read", "meta.catalog.read"},
            2: set(PERMISSION_KEYS) | {"meta.catalog.read"},
        }
        self.organization = {}
        self.tenant = 1
        self.allowed = {1}
        self.denied_refs = set()
        self.git = None
        self.data = b"%PDF-1.4\nFriday"
        self.sent = []
        self.manager_requests = 0
        self.source_requests = 0
        self.queries = []
        self.index = {}
        self.reads = 0
        self.unavailable = False
        self.revoke_on_retry = False
        self.lose_maintenance = False
        self.revoke_on_search = False
        self.fail_parse = False
        self.final_meta_status = None
        self.meta_item_status = {}
        self.meta_item_requests = 0
        self.tokens = {f"Bearer addp_at_{secrets.token_hex(16)}": i for i in (1, 2)}
        self.service_token = "addp_at_" + secrets.token_hex(16)
        self.enterContext(
            patch.dict(
                os.environ,
                {
                    "SYSTEM_URL": "https://system.invalid",
                    "MANAGER_URL": "https://manager.invalid",
                    "META_URL": "https://meta.invalid",
                    "KNOWLEDGE_DSN": make_conninfo(
                        os.environ["KNOWLEDGE_POSTGRES_TEST_DSN"], options="-csearch_path=" + schema
                    ),
                    "KNOWLEDGE_MODEL_PROFILE": "profile",
                    "KNOWLEDGE_DIMENSIONS": "2",
                    "MEILISEARCH_URL": "https://search.invalid",
                    "KNOWLEDGE_SEARCH_KEY": secrets.token_hex(20),
                    "KNOWLEDGE_SERVICE_CLIENT_SECRET": secrets.token_hex(24),
                    "KNOWLEDGE_READER": str(Path("venv/bin/python").resolve()),
                    "KNOWLEDGE_DOCREADER_PORT": "1",
                },
            )
        )
        os.environ.pop("KNOWLEDGE_BACKEND_PORT", None)
        self.enterContext(
            patch.object(
                httpx.AsyncHTTPTransport,
                "handle_async_request",
                new=httpx.MockTransport(self.remote).handle_async_request,
            )
        )
        await self.enterAsyncContext(app.router.lifespan_context(app))
        app.state.parser = self.parse
        self.client = await self.enterAsyncContext(
            httpx.AsyncClient(transport=httpx.ASGITransport(app=app), base_url="https://knowledge.invalid")
        )
        response = await self.call(1, "POST", BASE, 201, json={"name": "测试库"})
        self.library = BASE + "/" + response.json()["id"]
        self.path = self.library + "/engines/4/items/7"

    async def parse(self, check, read, digest):
        await check()
        if self.fail_parse:
            raise ValueError("synthetic parser failure")
        data = await read()
        self.assertEqual(sha256(data).hexdigest(), digest)
        if self.lose_maintenance:
            self.permissions[1].remove("knowledge.library.update")
        return [
            {
                "text": data.splitlines()[-1].decode(),
                "location": {"page": 1, "bbox": [0, 0, 1, 1], "source_hash": digest, "type": "pdf"},
            }
        ]

    async def test_publication_rejects_downgrade_after_last_source_check(self):
        await self.call(1, "PUT", self.library + "/members/2", 204, json={"role": "editor"})
        self.allowed.add(2)
        original = Knowledge._require
        changed = False

        async def downgrade(service, *args, **kwargs):
            nonlocal changed
            await original(service, *args, **kwargs)
            if self.index and not changed:
                changed = True
                await self.call(1, "PUT", self.library + "/members/2", 204, json={"role": "viewer"})

        with patch.object(Knowledge, "_require", downgrade):
            await self.call(2, "POST", self.path, 403)
        self.assertTrue(changed)
        self.assertFalse(self.index)
        self.assertEqual(await (await self.db.execute(
            "SELECT state,parts,writer_open FROM pdf_generation"
        )).fetchall(), [("failed", None, False)])

    async def test_publication_holds_editor_role_until_commit(self):
        await self.call(1, "PUT", self.library + "/members/2", 204, json={"role": "editor"})
        self.allowed.add(2)
        original = RequestAccess.lock_publication
        observed = []
        query = "SELECT role FROM library_member WHERE membership=2 FOR UPDATE NOWAIT"

        async def observe(access, db, doc):
            await original(access, db, doc)
            with self.assertRaises(psycopg.errors.LockNotAvailable):
                await self.db.execute(query)
            observed.append(await (await self.db.execute("SELECT state FROM pdf_generation")).fetchone())

        with patch.object(RequestAccess, "lock_publication", observe):
            await self.call(2, "POST", self.path, 201)
        self.assertEqual(observed, [("building",)])
        self.assertEqual(await (await self.db.execute(query)).fetchone(), ("editor",))
        self.assertEqual(await (await self.db.execute("SELECT state FROM pdf_generation")).fetchone(), ("active",))

    async def projection_feed(self, pages):
        calls = []
        tokens = AsyncMock()
        tokens.token.return_value = "synthetic"
        store = ProjectionStore(self.db, "https://security.invalid", tokens, True)

        async def remote(request):
            if request.url.host != "security.invalid":
                return self.remote(request)
            self.assertEqual(request.headers["authorization"], "Bearer synthetic")
            if request.method == "POST":
                self.assertEqual(request.url.path, "/api/v1/security/runtime/protection-projection-acknowledgements")
                calls.append(("ack", json.loads(request.content)["applied_cursor"]))
                return httpx.Response(204)
            self.assertEqual(request.url.path, "/api/v1/security/runtime/protection-projections/changes")
            self.assertEqual(request.url.params["limit"], "200")
            calls.append(("get", request.url.params.get("after_cursor")))
            page = pages.pop(0)
            return await page() if callable(page) else httpx.Response(200, json=page)

        self.enterContext(patch.object(httpx.AsyncHTTPTransport, "handle_async_request",
                                       new=httpx.MockTransport(remote).handle_async_request))
        return store, calls

    @staticmethod
    def protection_page(cursor, *changes, more=False):
        return {"schema_version": "security.protection_projection_changes/v1", "changes": list(changes),
                "next_cursor": cursor, "has_more": more}

    @staticmethod
    def projection_change(number=1, *, release=False):
        target = {"owner_module": "meta", "resource_type": "data_item",
                  "resource_identity": item()["fingerprint"] if number == 1 else sha256(str(number).encode()).hexdigest()}
        identity = {"target": target, "projection_id": str(UUID(int=number))}
        if release:
            return {"change_id": "release", "operation": "release",
                    "release": dict(identity, revision="00000000000000000002")}
        return {"change_id": str(number), "operation": "upsert", "projection": {
            **identity, "revision": "00000000000000000001", "consumer_owner": "knowledge",
            "schema_version": "addp.protection_projection/v5", "state": "active",
            "target_engine_id": 4, "valid_from": "2020-01-01T00:00:00Z",
            "source_snapshot_hash": snapshot_hash("Friday", False, PARSER_VERSION, NORMALIZATION_PROFILE),
            "rules": [{"action": "index", "component": {"key": "$document.text"}, "decision": {"effect": "allow"}}],
        }}

    async def test_batch_policy_detects_release_between_source_checks(self):
        store, calls = await self.projection_feed([
            self.protection_page("active", self.projection_change()),
            self.protection_page("end", self.projection_change(release=True)),
        ])
        projection = await store.require_index_policy(1, item()["fingerprint"], 4)
        self.assertEqual(projection.state, "active")
        with self.assertRaises(PermissionError):
            await store.require_index_policy(1, item()["fingerprint"], 4)
        self.assertEqual(calls, [("get", None), ("ack", "active"), ("get", "active"), ("ack", "end")])

    async def test_security_release_after_first_200_blocks_document(self):
        pages = [
            self.protection_page("first", *(self.projection_change(i) for i in range(1, 201)), more=True),
            self.protection_page("last", self.projection_change(release=True)),
        ]
        store, calls = await self.projection_feed(pages)
        with self.assertRaises(PermissionError):
            await store.require(1, item()["fingerprint"], "Friday", False, PARSER_VERSION, NORMALIZATION_PROFILE)
        self.assertEqual(calls, [("get", None), ("get", "first"), ("ack", "last")])
        self.assertEqual(await (await self.db.execute(
            "SELECT count(*) FROM knowledge_protection_projection WHERE tenant=1"
        )).fetchone(), (199,))

    async def test_security_sync_resumes_from_committed_page_without_early_ack(self):
        pages = [self.protection_page("first", self.projection_change(), more=True),
                 self.protection_page("first", self.projection_change(release=True), more=True)]
        store, calls = await self.projection_feed(pages)
        with self.assertRaises(PermissionError):
            await store.sync(1)
        self.assertEqual(calls, [("get", None), ("get", "first")])
        pages.append(self.protection_page("last", self.projection_change(release=True)))
        await store.sync(1)
        self.assertEqual(calls[-2:], [("get", "first"), ("ack", "last")])
        pages.append(self.protection_page("last"))
        await store.sync(1)
        self.assertEqual(calls[-2:], [("get", "last"), ("ack", "last")])
        self.assertFalse(await (await self.db.execute("SELECT 1 FROM knowledge_protection_projection")).fetchall())

    async def test_security_invalid_page_rolls_back_projection_and_checkpoint(self):
        pages = []
        store, calls = await self.projection_feed(pages)
        wrong_owner = self.projection_change(2)
        wrong_owner["projection"]["consumer_owner"] = "manager"
        conflicting = self.projection_change()
        conflicting["projection"]["state"] = "enrolling"
        wrong_target = self.projection_change(release=True)
        wrong_target["release"]["target"]["resource_identity"] = "other"
        for invalid in (wrong_owner, conflicting, wrong_target, {"change_id": "3", "operation": "unknown"}):
            pages.append(self.protection_page("bad", self.projection_change(), invalid))
            with self.subTest(change=invalid["change_id"]), self.assertRaises(PermissionError):
                await store.sync(1)
            self.assertFalse(await (await self.db.execute("SELECT 1 FROM knowledge_protection_checkpoint")).fetchall())
            self.assertFalse(await (await self.db.execute("SELECT 1 FROM knowledge_protection_projection")).fetchall())
        self.assertEqual(calls, [("get", None)] * 4)

    async def test_security_delayed_response_cannot_restore_released_projection(self):
        async def delayed():
            # A second consumer finishes while the first HTTP request is outstanding.
            await store.sync(1)
            return httpx.Response(200, json=self.protection_page("stale", self.projection_change()))

        for initial in ("", "previous"):
            if initial:
                await self.db.execute("UPDATE knowledge_protection_checkpoint SET cursor=%s", (initial,))
            pages = [delayed, self.protection_page("new", self.projection_change(), self.projection_change(release=True))]
            store, calls = await self.projection_feed(pages)
            with self.subTest(initial=initial), self.assertRaises(PermissionError):
                await store.sync(1)
            self.assertEqual(calls, [("get", initial or None), ("get", initial or None), ("ack", "new")])
            self.assertEqual(await (await self.db.execute(
                "SELECT cursor FROM knowledge_protection_checkpoint WHERE tenant=1"
            )).fetchone(), ("new",))
            self.assertFalse(await (await self.db.execute("SELECT 1 FROM knowledge_protection_projection")).fetchall())

    async def test_security_empty_response_cannot_confirm_concurrent_page(self):
        async def empty():
            await store.sync(1)
            return httpx.Response(200, json=self.protection_page(""))

        store, calls = await self.projection_feed([empty, self.protection_page("new", self.projection_change())])
        with self.assertRaises(PermissionError):
            await store.sync(1)
        self.assertEqual(calls, [("get", None), ("get", None), ("ack", "new")])

    async def test_security_ack_waits_for_published_document(self):
        store, calls = await self.projection_feed([
            self.protection_page("active", self.projection_change()),
            self.protection_page("active"), self.protection_page("active"),
        ])
        self.enterContext(patch.object(app.state, "settings", replace(
            app.state.settings, security_enabled=True, security_url=store.security_url,
        )))
        self.enterContext(patch.object(app.state, "security_tokens", store.token_source))
        await self.call(1, "POST", self.path, 201)
        self.assertEqual(calls, [("get", None), ("get", "active")])
        self.assertEqual(await (await self.db.execute(
            "SELECT state,writer_open FROM pdf_generation"
        )).fetchall(), [("active", False)])
        await store.sync(1)
        self.assertEqual(calls[-2:], [("get", "active"), ("ack", "active")])

    async def test_release_during_index_write_prevents_publication(self):
        async def release():
            self.assertTrue(self.index)
            return httpx.Response(200, json=self.protection_page("removed", self.projection_change(release=True)))

        store, calls = await self.projection_feed([self.protection_page("active", self.projection_change()), release])
        self.enterContext(patch.object(app.state, "settings", replace(
            app.state.settings, security_enabled=True, security_url=store.security_url,
        )))
        self.enterContext(patch.object(app.state, "security_tokens", store.token_source))
        await self.call(1, "POST", self.path, 403)
        self.assertEqual(calls, [("get", None), ("get", "active")])
        self.assertFalse(self.index)
        self.assertFalse(await (await self.db.execute("SELECT 1 FROM knowledge_generation_protection")).fetchall())
        self.assertEqual(await (await self.db.execute(
            "SELECT state,parts,writer_open FROM pdf_generation"
        )).fetchall(), [("failed", None, False)])

    async def seed_pdf_projection(self):
        snapshot = snapshot_hash("Friday", False, PARSER_VERSION, NORMALIZATION_PROFILE)
        payload = {
            "projection_id": "p", "revision": "r1", "source_snapshot_hash": snapshot, "state": "active",
            "rules": [{"action": "index", "component": {"key": "$document.text"}, "decision": {"effect": "allow"}}],
        }
        await self.db.execute(
            "INSERT INTO knowledge_protection_projection "
            "(tenant,fingerprint,projection_id,revision,state,source_snapshot_hash,payload) "
            "VALUES (1,%s,'p','r1','active',%s,%s)", (item()["fingerprint"], snapshot, json.dumps(payload)),
        )
        self.enterContext(patch.object(app.state, "settings", replace(app.state.settings, security_enabled=True)))
        self.enterContext(patch.object(ProjectionStore, "sync", AsyncMock()))

    async def test_delivery_rejects_new_snapshot_under_unchanged_projection_id_and_revision(self):
        await self.seed_pdf_projection()
        await self.call(1, "POST", self.path, 201)
        reads = self.reads

        async def visible(expected):
            docs = await self.call(1, "GET", self.library + "/documents", 200)
            hits = await self.call(1, "POST", self.library + "/search", 200, json={"query": "Friday"})
            with self.subTest(endpoint="documents", expected=expected):
                self.assertEqual(len(docs.json()["data"]), expected)
            with self.subTest(endpoint="library_search", expected=expected):
                self.assertEqual(len(hits.json()), expected)
            self.assertEqual(self.reads, reads)

        await visible(1)
        changed = snapshot_hash("Saturday", False, PARSER_VERSION, NORMALIZATION_PROFILE)
        await self.db.execute(
            "UPDATE knowledge_protection_projection SET source_snapshot_hash=%s,"
            "payload=jsonb_set(payload,'{source_snapshot_hash}',to_jsonb(%s::text))", (changed, changed),
        )
        await visible(0)
        await self.call(1, "POST", self.path + "/search", 403, json={"query": "Friday"})

    async def test_publication_rejects_projection_change_after_index_write(self):
        await self.seed_pdf_projection()
        snapshot = snapshot_hash("Friday", False, PARSER_VERSION, NORMALIZATION_PROFILE)
        original = Knowledge._require

        async def tighten(service, *args, **kwargs):
            await original(service, *args, **kwargs)
            if self.index:
                await self.db.execute(change)

        for change in (
            "UPDATE knowledge_protection_projection SET revision='r2'",
            "UPDATE knowledge_protection_projection SET state='releasing'",
            "UPDATE knowledge_protection_projection SET expires_at=clock_timestamp()",
            "UPDATE knowledge_protection_projection SET source_snapshot_hash='different'",
        ):
            with self.subTest(change=change), patch.object(Knowledge, "_require", tighten):
                await self.call(1, "POST", self.path, 403)
                self.assertFalse(self.index)
                self.assertFalse(await (await self.db.execute(
                    "SELECT generation FROM knowledge_generation_protection"
                )).fetchall())
                self.assertFalse(await (await self.db.execute(
                    "SELECT generation FROM pdf_generation WHERE state='active' OR parts IS NOT NULL"
                )).fetchall())
            await self.db.execute(
                "UPDATE knowledge_protection_projection SET revision='r1',state='active',"
                "expires_at=NULL,source_snapshot_hash=%s", (snapshot,),
            )
        await self.call(1, "POST", self.path, 201)
        self.assertEqual(await (await self.db.execute(
            "SELECT protection_revision FROM knowledge_generation_protection"
        )).fetchall(), [("r1",)])

    async def test_index_timeout_keeps_writer_isolated_until_remote_outcome_is_known(self):
        store, calls = await self.projection_feed([self.protection_page("active", self.projection_change())])
        remote = self.remote
        deletes = []

        def timeout(request):
            if request.url.host == "search.invalid":
                if request.url.path == "/tasks/1":
                    raise httpx.ReadTimeout("lost task response")
                if request.url.path.endswith("/documents/delete"):
                    deletes.append(request)
            return remote(request)

        with patch.object(httpx.AsyncHTTPTransport, "handle_async_request",
                          new=httpx.MockTransport(timeout).handle_async_request):
            await self.call(1, "POST", self.path, 503)

        self.assertEqual(len(deletes), 0)
        self.assertTrue(self.index)
        self.assertEqual(await (await self.db.execute(
            "SELECT state,parts,writer_open,failure_code FROM pdf_generation"
        )).fetchall(), [("failed", None, True, "index_write_unknown")])
        await store.sync(1)
        self.assertEqual(calls, [("get", None)])
        # Late external hits are not a published generation.
        response = await self.call(1, "POST", self.library + "/search", 200, json={"query": "Friday"})
        self.assertEqual(response.json(), [])

    async def test_recover_lost_submission_and_lost_cleanup_without_resending(self):
        doc = Document(1, 1, 4, 7)
        sent = []
        tasks = {}
        pending = True

        def meili(request):
            if request.url.host != "search.invalid":
                return self.remote(request)
            if request.method == "POST":
                self.remote(request)
                sent.append(request.url.path)
                uid = len(sent) - 1
                tasks[uid] = {"uid": uid, "status": "succeeded", **self.search_task}
                raise httpx.ReadTimeout("lost acknowledgement")
            if request.url.path == "/tasks":
                self.assertEqual(request.url.params["indexUids"], "knowledge_pdf")
                rows = [t for t in tasks.values() if t["type"] == request.url.params["types"]]
                return httpx.Response(200, json={"total": len(rows), "results": rows, "next": None})
            uid = int(request.url.path.rsplit("/", 1)[1])
            return httpx.Response(200, json={**tasks[uid], "status": "processing" if pending else "succeeded"})

        async def check(open_writer, receipts):
            self.assertEqual(await (await self.db.execute(
                "SELECT writer_open,state,parts FROM pdf_generation"
            )).fetchall(), [(open_writer, "failed", None)])
            self.assertEqual(await (await self.db.execute(
                "SELECT operation,task_uid FROM knowledge_index_delivery ORDER BY operation DESC"
            )).fetchall(), receipts)

        with patch.object(httpx.AsyncHTTPTransport, "handle_async_request",
                          new=httpx.MockTransport(meili).handle_async_request):
            await self.call(1, "POST", self.path, 503)
            await check(True, [("write", None)])
            await recover_writes(self.db, app.state.index, replace(doc, tenant=2))
            with patch.object(app.state.index, "endpoint_hash", "0" * 64):
                await recover_writes(self.db, app.state.index, doc)
            await check(True, [("write", None)])
            await recover_writes(self.db, app.state.index, doc)
            await check(True, [("write", 0)])
            self.assertEqual(len(sent), 1)
            pending = False
            await recover_writes(self.db, app.state.index, doc)
            await check(True, [("write", 0), ("cleanup", None)])
            await recover_writes(self.db, app.state.index, doc)
            await check(False, [("write", 0), ("cleanup", 1)])
            await recover_writes(self.db, app.state.index, doc)
            await Knowledge(self.db, None, None, "", app.state.index).collect(doc)
            self.assertEqual(sent, ["/indexes/knowledge_pdf/documents", "/indexes/knowledge_pdf/documents/delete"])
            self.assertFalse(self.index)

    async def test_late_registration_cannot_follow_expired_generation(self):
        doc, generation = Document(1, 1, 4, 7), uuid4()
        await self.db.execute(
            "INSERT INTO pdf_generation(tenant,library,engine,item,generation,digest,state,profile) "
            "VALUES(1,1,4,7,%s,repeat('a',64),'building','')", (generation,),
        )
        async with await psycopg.AsyncConnection.connect(os.environ["KNOWLEDGE_DSN"], autocommit=True) as peer:
            async with self.db.transaction():
                # The expired-attempt owner locks this version before checking receipts.
                await self.db.execute("SELECT generation FROM pdf_generation WHERE generation=%s FOR UPDATE", (generation,))
                pending = asyncio.create_task(Delivery(peer, app.state.index, generation, "write").reserve(doc))
                async with asyncio.timeout(3):
                    while not (await (await self.db.execute(
                        "SELECT pg_backend_pid() = ANY(pg_blocking_pids(%s))", (peer.info.backend_pid,),
                    )).fetchone())[0]:
                        if pending.done():
                            self.fail("registration did not wait for generation lock")
                        await asyncio.sleep(0.01)
                await self.db.execute(
                    "UPDATE pdf_generation SET state='failed',writer_open=false,failure_code='publication_failed' "
                    "WHERE generation=%s", (generation,),
                )
            self.assertFalse(await pending)
        self.assertEqual(await (await self.db.execute("SELECT count(*) FROM knowledge_index_delivery")).fetchone(), (0,))

    async def test_concurrent_recovery_elects_one_sender_and_rechecks_cleanup_identity(self):
        doc = Document(1, 1, 4, 7)
        index = app.state.index
        async with self.db.transaction():
            with self.assertRaisesRegex(RuntimeError, "independent commit"):
                await Delivery(self.db, index, uuid4(), "write").reserve(doc)
        with patch.object(index, "wait", side_effect=httpx.ReadTimeout("lost poll")):
            await self.call(1, "POST", self.path, 503)
        generation = UUID(self.search_task["customMetadata"])
        cleanup_sent = asyncio.Event()
        release = asyncio.Event()

        async def remove(target, *, submitted):
            self.assertEqual(target, generation)
            await submitted(2, self.search_task["enqueuedAt"])
            cleanup_sent.set()
            await release.wait()
            raise httpx.ReadTimeout("lost cleanup poll")

        def receipt(request):
            if request.url.path == "/tasks/2":
                return httpx.Response(200, json={**self.search_task, "type": "documentDeletion",
                    "customMetadata": str(uuid4()), "uid": 2, "status": "succeeded"})
            return self.remote(request)

        async with await psycopg.AsyncConnection.connect(os.environ["KNOWLEDGE_DSN"], autocommit=True) as peer:
            with patch.object(index, "remove", side_effect=remove) as delete, patch.object(
                httpx.AsyncHTTPTransport, "handle_async_request", new=httpx.MockTransport(receipt).handle_async_request
            ):
                first = asyncio.create_task(recover_writes(self.db, index, doc))
                try:
                    await asyncio.wait_for(cleanup_sent.wait(), timeout=2)
                    await recover_writes(peer, index, doc)
                    delete.assert_awaited_once()
                finally:
                    release.set()
                    await first
        self.assertEqual(await (await self.db.execute(
            "SELECT state,writer_open,failure_code FROM pdf_generation"
        )).fetchall(), [("failed", True, "index_write_unknown")])

    async def test_next_link_recovers_only_confirmed_original_without_history_scan(self):
        dispatches = []
        failed = False
        def transport(request):
            nonlocal failed
            if request.url.host == "search.invalid":
                self.assertNotEqual(request.url.path, "/tasks")
                if request.method == "POST":
                    dispatches.append(request.url.path)
                if request.url.path == "/tasks/1" and not failed:
                    failed = True
                    raise httpx.ReadTimeout("lost poll")
            return self.remote(request)
        with patch.object(httpx.AsyncHTTPTransport, "handle_async_request",
                          new=httpx.MockTransport(transport).handle_async_request):
            await self.call(1, "POST", self.path, 503)
            await self.call(1, "POST", self.path, 201)
        self.assertEqual(dispatches, ["/indexes/knowledge_pdf/documents", "/indexes/knowledge_pdf/documents/delete",
                                       "/indexes/knowledge_pdf/documents"])
        self.assertEqual(await (await self.db.execute(
            "SELECT writer_open,state,failure_code FROM pdf_generation ORDER BY state"
        )).fetchall(), [(False, "active", None), (False, "failed", "index_write_reconciled")])

    async def test_index_failure_and_unknown_receipts_are_distinct(self):
        cases = (
            ({"uid": True}, True), ({"uid": 2}, True), ({"indexUid": "other"}, True),
            ({"type": "documentDeletion"}, True), ({"customMetadata": str(uuid4())}, True),
            ({"enqueuedAt": "2026-01-01T12:00:00.123456788Z"}, True), ({"status": "unexpected"}, True),
            ({"status": "failed", "uid": 2}, True),
            ({"status": "failed"}, False), ({"status": "canceled"}, False),
        )
        for changes, unknown in cases:
            with self.subTest(changes=changes):
                def receipt(request):
                    response = self.remote(request)
                    if (request.url.host == "search.invalid" and request.url.path == "/tasks/1"
                            and self.search_task["type"] == "documentAdditionOrUpdate"):
                        return httpx.Response(200, json=response.json() | changes)
                    return response

                with patch.object(httpx.AsyncHTTPTransport, "handle_async_request",
                                  new=httpx.MockTransport(receipt).handle_async_request):
                    await self.call(1, "POST", self.path, 503)

                generation = UUID(self.search_task["customMetadata"])
                row = await (await self.db.execute(
                    "SELECT state,parts,writer_open FROM pdf_generation WHERE generation=%s", (generation,)
                )).fetchone()
                self.assertEqual(row, ("failed", None, unknown))
                self.assertEqual(generation.hex + "_0" in self.index, unknown)

    async def test_connect_failure_only_closes_writer_before_dispatch(self):
        for path, unknown in (("/indexes/knowledge_pdf/documents", False), ("/tasks/1", True)):
            with self.subTest(path=path):
                def disconnected(request):
                    if request.url.host == "search.invalid" and request.url.path == path:
                        raise httpx.ConnectError("synthetic connection refused")
                    return self.remote(request)

                with patch.object(httpx.AsyncHTTPTransport, "handle_async_request",
                                  new=httpx.MockTransport(disconnected).handle_async_request):
                    await self.call(1, "POST", self.path, 503)
                self.assertEqual(await (await self.db.execute(
                    "SELECT count(*) FROM pdf_generation WHERE writer_open"
                )).fetchone(), (int(unknown),))

    async def test_failed_generation_is_recorded_and_can_retry(self):
        self.fail_parse = True
        response = await self.call(1, "POST", self.path, 503)
        self.assertEqual(response.json()["error_code"], "unavailable")
        failed = await (
            await self.db.execute(
                "SELECT state,failure_code,writer_open FROM pdf_generation "
                "WHERE tenant=%s AND library=%s AND engine=%s AND item=%s",
                (self.tenant, int(self.library.rsplit("/", 1)[-1]), 4, 7),
            )
        ).fetchall()
        self.assertEqual(len(failed), 1)
        self.assertEqual(failed[0], ("failed", "publication_failed", False))

        self.fail_parse = False
        retried = await self.call(1, "POST", self.path, 201)
        active = await (
            await self.db.execute(
                "SELECT state FROM pdf_generation WHERE tenant=%s AND library=%s AND engine=%s AND item=%s",
                (self.tenant, int(self.library.rsplit("/", 1)[-1]), 4, 7),
            )
        ).fetchall()
        self.assertEqual(sorted(row[0] for row in active), ["active", "failed"])
        self.assertNotEqual(retried.json()["generation"], response.json().get("generation"))

    def remote(self, request):
        path = request.url.path
        host = request.url.host
        auth = request.headers.get("authorization")
        if path == "/api/v1/system/oauth/token":
            import base64

            self.assertEqual(host, "system.invalid")
            self.assertTrue(base64.b64decode(auth.split(" ")[1]).startswith(b"addp-knowledge:"))
            self.assertIn(b"tenant_id=1", request.content)
            return httpx.Response(
                200, json={"access_token": self.service_token, "token_type": "Bearer", "expires_in": 120}
            )
        if path == "/api/v1/system/knowledge/git-source-checks":
            self.assertEqual(host, "system.invalid")
            self.assertEqual(auth, "Bearer " + self.service_token)
            self.assertEqual(json.loads(request.content), self.git_approval)
            return httpx.Response(self.git_approval_status)
        if path == "/api/v1/system/runtime/engine-descriptors":
            self.assertEqual(auth, "Bearer " + self.service_token)
            return httpx.Response(
                200,
                json={
                    "total": 1,
                    "data": [
                        {
                            "engine_type": "inference_runtime",
                            "is_builtin": True,
                            "lifecycle_state": "active",
                            "capabilities": {
                                "schema_version": "engine.capabilities/v1",
                                "compute": {
                                    "inference": {"supported": True, "runtime_api": "addp.inference/v1"}
                                },
                            },
                            "runtime_endpoint": {
                                "protocol": "https",
                                "host": "inference.invalid",
                                "port": 443,
                            },
                        }
                    ],
                },
            )
        if host == "inference.invalid":
            self.assertEqual(auth, "Bearer " + self.service_token)
            self.assertEqual(path, "/api/v1/inference/internal/embeddings")
            self.sent.append(json.loads(request.content)["inputs"][0]["text"])
            if self.revoke_on_retry:
                self.allowed.clear()
                return httpx.Response(401)
            return httpx.Response(
                200,
                json={
                    "schema_version": "addp.inference/v1",
                    "dimension": 2,
                    "profile_version": 1,
                    "deployment_id": "deploy",
                    "vectors": [[1, 0]],
                    "usage": {},
                },
            )
        if host == "search.invalid":
            self.assertEqual(auth, "Bearer " + os.environ["KNOWLEDGE_SEARCH_KEY"])
            if path == "/tasks/1":
                return httpx.Response(200, json={"uid": 1, "status": "succeeded", **self.search_task})
            data = json.loads(request.content)
            if path == "/indexes/knowledge_pdf/search":
                self.queries.append(data)
                self.assertEqual(data["attributesToRetrieve"], ["id"])
                if self.revoke_on_search:
                    self.allowed.clear()
                scope = data["filter"]
                offset = data.get("offset", 0)
                return httpx.Response(
                    200,
                    json={
                        "hits": [
                            {"id": key}
                            for key in self.index
                            if self.git is None or data["q"] in self.index[key]["text"]
                            if (
                                self.index[key]["generation"] in scope
                                if "generation =" in scope
                                else self.index[key]["tenant"] == 1 and self.index[key]["library"] == 1
                            )
                        ][offset:offset + data["limit"]]
                    },
                )
            if path == "/indexes/knowledge_pdf/documents":
                self.index.update({part["id"]: part for part in data})
            elif path == "/indexes/knowledge_pdf/documents/delete":
                self.index = {k: v for k, v in self.index.items() if v["generation"] not in data["filter"]}
            else:
                self.fail(path)
            generation = data[0]["generation"] if isinstance(data, list) else data["filter"].split('"')[1]
            correlation = request.url.params.get("customMetadata")
            self.assertEqual(correlation, str(UUID(generation)))
            self.search_task = {
                "indexUid": "knowledge_pdf", "enqueuedAt": "2026-01-01T12:00:00.123456789Z",
                "type": "documentAdditionOrUpdate" if isinstance(data, list) else "documentDeletion",
                "customMetadata": correlation,
            }
            return httpx.Response(202, json={"taskUid": 1, **self.search_task})
        member = self.tokens[auth]
        if (host, path) == ("system.invalid", "/api/v1/system/auth/context"):
            return httpx.Response(
                200,
                json=context(member, self.tenant, self.permissions[member], self.organization.get(member)),
            )
        if host == "system.invalid" and path.startswith("/api/v1/system/tenant/memberships/"):
            self.assertEqual(member, 1)
            if path.endswith("/2"):
                return httpx.Response(
                    200,
                    json={
                        "id": "2",
                        "principal_type": "user",
                        "principal_status": "active",
                        "status": "active",
                        "ended_at": None,
                        "expires_at": None,
                    },
                )
            return httpx.Response(404)
        system_stream = (host, path) == ("system.invalid", "/api/v1/system/knowledge/source-stream")
        manager_stream = (host, path) == ("manager.invalid", "/api/v1/manager/storage-stream")
        if system_stream or manager_stream:
            if manager_stream:
                self.manager_requests += 1
                self.assertEqual(request.method, "GET")
            self.assertIn(request.method, ("HEAD", "GET"))
            self.assertEqual(set(request.url.params), {"storage_ref", "locator"})
            ref = request.url.params["storage_ref"]
            sources = {
                PATH: (7, "object", self.data),
                PATH_2: (8, "file", b"%PDF-1.4\nSaturday"),
                TEXT_PATH: (9, "file", TEXT_DATA),
            }
            if self.git is not None:
                sources[GIT_PATH] = (9, "file", None)
            self.assertIn(ref, sources)
            item_id, kind, data = sources[ref]
            locator = f"addp://engine/4/path/{quote(ref)}?type={kind}&item_id={item_id}"
            if ref == GIT_PATH:
                self.assertTrue(request.url.params["locator"].startswith(locator + "&catalog_path="))
            else:
                self.assertEqual(request.url.params["locator"], locator)
            if self.unavailable:
                return httpx.Response(503)
            if member not in self.allowed or ref in self.denied_refs:
                if request.method == "HEAD":
                    return httpx.Response(403, headers={"X-ADDP-Error-Code": "source_authorization_required"})
                return httpx.Response(403)
            if ref == GIT_PATH:
                entry = self.git("ls-tree", "main", "--", "README.md").split()
                if request.method == "HEAD":
                    self.assertEqual(request.headers.get("X-ADDP-Git-Blob"), "check")
                    if not entry:
                        return httpx.Response(409, headers={"X-ADDP-Error-Code": "source_version_changed"})
                    return httpx.Response(204, headers={"X-ADDP-Git-Blob": entry[2].decode()})
                if not entry:
                    # Both adapters report a stream failure for a missing Git file.
                    return httpx.Response(500 if manager_stream else 503)
                data = self.git("cat-file", "blob", entry[2])
            if request.method == "HEAD":
                self.assertNotIn("X-ADDP-Git-Blob", request.headers)
                return httpx.Response(204)
            if system_stream:
                self.source_requests += 1
            self.reads += 1
            return httpx.Response(200, content=data)
        if host == "meta.invalid" and path == "/api/v1/meta/items/batch":
            self.meta_item_requests += 1
            if self.final_meta_status is not None and self.meta_item_requests > 1:
                # Meta omits hidden items, but rejects the entire batch on catalog denial.
                return httpx.Response(self.final_meta_status, json=[])
            item_ids = json.loads(request.content).get("item_ids", [])
            rows = []
            for item_id in item_ids:
                if self.meta_item_status.get(item_id) == 404:
                    continue
                if item_id in (7, 8):
                    rows.append(item(item_id, "file" if item_id == 8 else "object"))
                elif item_id == 9:
                    rows.append(markdown_file_item())
            return httpx.Response(200, json=rows)
        if host == "meta.invalid" and path.startswith("/api/v1/meta/items/"):
            item_id = int(path.rsplit("/", 1)[-1])
            self.meta_item_requests += 1
            if item_id in self.meta_item_status:
                return httpx.Response(self.meta_item_status[item_id])
            if item_id in (7, 8):
                return httpx.Response(200, json=item(item_id, "file" if item_id == 8 else "object"))
            if item_id == 9:
                return httpx.Response(200, json=markdown_file_item())
            return httpx.Response(404)
        if (host, path) == ("manager.invalid", "/api/v1/manager/engines"):
            self.manager_requests += 1
            return httpx.Response(200, json={"data": [{"id": 4, "engine_type": "rustfs"}]})
        self.fail(path)

    async def call(self, member, method, path, status, **kwargs):
        token = next(k for k, v in self.tokens.items() if v == member)
        response = await self.client.request(method, path, headers={"Authorization": token}, **kwargs)
        self.assertEqual(response.status_code, status, (path, response.status_code))
        self.assertEqual(response.headers["cache-control"], "no-store")
        return response

    async def test_visible_libraries_page_only_current_memberships(self):
        empty = {"data": [], "total": 0, "page": 1, "page_size": 20, "total_pages": 0}
        self.assertEqual((await self.call(2, "GET", BASE, 200)).json(), empty)
        second = (await self.call(1, "POST", BASE, 201, json={"name": "第二库"})).json()
        self.assertEqual((await self.call(1, "GET", BASE + "/" + second["id"], 200)).json(), second)
        await self.call(2, "GET", BASE + "/" + second["id"], 403)
        page = (await self.call(1, "GET", BASE + "?page_size=1", 200)).json()
        self.assertEqual(page, {"data": [second], "total": 2, "page": 1, "page_size": 1, "total_pages": 2})
        off_end = (await self.call(1, "GET", BASE + "?page=3&page_size=1", 200)).json()
        self.assertEqual(off_end, dict(page, page=3, data=[]))
        await self.call(1, "GET", BASE + "?page_size=101", 400)
        await self.call(1, "PUT", self.library + "/readers/2", 204)
        visible = (await self.call(2, "GET", BASE, 200)).json()
        self.assertEqual(visible["data"], [{"id": self.library.split("/")[-1], "name": "测试库"}])
        self.assertEqual(visible["total"], 1)
        self.tenant = 2
        for member in (1, 2):
            self.assertEqual((await self.call(member, "GET", BASE, 200)).json(), empty)
        self.tenant = 1
        await self.call(1, "DELETE", self.library + "/readers/2", 204)
        self.assertEqual((await self.call(2, "GET", BASE, 200)).json(), empty)
        self.permissions[1].remove("knowledge.library.read")
        await self.call(1, "GET", BASE, 403)
        self.assertEqual(self.reads, 0)

    async def test_library_name_can_be_renamed_by_owner_or_editor(self):
        renamed = await self.call(1, "PATCH", self.library, 200, json={"name": "汛期档案"})
        self.assertEqual(renamed.json(), {"id": self.library.rsplit("/", 1)[-1], "name": "汛期档案"})
        await self.call(2, "PATCH", self.library, 403, json={"name": "未授权名称"})
        await self.call(1, "PUT", self.library + "/members/2", 204, json={"role": "editor"})
        edited = await self.call(2, "PATCH", self.library, 200, json={"name": "编辑后的档案"})
        self.assertEqual(edited.json()["name"], "编辑后的档案")
        self.assertEqual((await self.call(1, "GET", self.library, 200)).json()["name"], "编辑后的档案")
        await self.call(2, "PATCH", self.library, 400, json={"name": "   "})

    async def test_join_request_is_reviewed_by_library_owner(self):
        await self.call(2, "POST", self.library + "/join-requests", 201)
        await self.call(2, "GET", self.library + "/join-requests", 403)
        requests = await self.call(1, "GET", self.library + "/join-requests", 200)
        self.assertEqual(requests.json(), [{"membership": "2", "status": "pending"}])
        await self.call(1, "PUT", self.library + "/join-requests/2", 200, json={"status": "approved"})
        self.assertEqual((await self.call(2, "GET", BASE, 200)).json()["total"], 1)
        self.assertEqual((await self.call(1, "GET", self.library + "/join-requests", 200)).json(), [])
        # An owner or existing member cannot create a redundant pending request.
        await self.call(1, "POST", self.library + "/join-requests", 403)
        await self.call(2, "POST", self.library + "/join-requests", 403)

    async def test_organization_facts_do_not_bypass_explicit_membership(self):
        organization = {
            "departments": [{"id": "71", "name": "同一部门"}],
            "project_groups": [{"id": "81", "name": "同一项目组"}],
        }
        self.organization = {1: organization, 2: organization}
        empty = {"data": [], "total": 0, "page": 1, "page_size": 20, "total_pages": 0}

        # Sharing System organization facts does not create a Knowledge
        # membership. The account must use the explicit join workflow first.
        self.assertEqual((await self.call(2, "GET", BASE, 200)).json(), empty)
        await self.call(2, "POST", self.library + "/join-requests", 201)
        self.assertEqual((await self.call(2, "GET", BASE, 200)).json(), empty)

        await self.call(1, "PUT", self.library + "/join-requests/2", 200, json={"status": "approved"})
        self.assertEqual((await self.call(2, "GET", BASE, 200)).json()["total"], 1)

    async def test_library_editor_role_and_directory_tree(self):
        await self.call(2, "GET", self.library + "/directories", 403)
        await self.call(2, "POST", self.library + "/directories", 403, json={"name": "未授权"})
        await self.call(1, "PUT", self.library + "/members/2", 204, json={"role": "editor"})
        self.assertEqual(
            (await self.call(1, "GET", self.library + "/members", 200)).json(),
            [{"membership": "1", "role": "owner"}, {"membership": "2", "role": "editor"}],
        )
        await self.call(2, "POST", self.library + "/directories", 201, json={"name": "资料"})
        root = (await self.call(2, "GET", self.library + "/directories", 200)).json()
        self.assertEqual(len(root), 1)
        renamed = await self.call(
            2,
            "PATCH",
            self.library + "/directories/" + root[0]["id"],
            200,
            json={"name": "项目资料"},
        )
        self.assertEqual(
            (renamed.json()["id"], renamed.json()["name"], renamed.json()["parent"]),
            (root[0]["id"], "项目资料", None),
        )
        self.assertEqual((await self.call(1, "GET", self.library + "/directories", 200)).json()[0]["name"], "项目资料")
        await self.call(2, "PATCH", self.library + "/directories/999999", 403, json={"name": "越权"})
        other = (await self.call(1, "POST", BASE, 201, json={"name": "另一个知识库"})).json()
        other_library = BASE + "/" + other["id"]
        # Directory ids are scoped by tenant and library. Reusing a parent
        # from another library must fail closed instead of creating a
        # cross-library tree edge.
        await self.call(
            1,
            "POST",
            other_library + "/directories",
            403,
            json={"name": "越库目录", "parent": int(root[0]["id"])},
        )
        child = await self.call(2, "POST", self.library + "/directories", 201, json={"name": "2026", "parent": int(root[0]["id"])})
        self.assertEqual(child.json()["parent"], root[0]["id"])
        await self.call(2, "DELETE", self.library + "/directories/" + root[0]["id"], 409)
        await self.call(1, "DELETE", self.library + "/directories/" + child.json()["id"], 204)
        await self.call(1, "DELETE", self.library + "/directories/" + root[0]["id"], 204)

    async def test_document_list_rechecks_meta_visibility_without_reading_original(self):
        await self.call(1, "POST", self.path, 201)
        directory = (
            await self.call(1, "POST", self.library + "/directories", 201, json={"name": "资料"})
        ).json()
        binding = await self.call(
            1,
            "PUT",
            self.path + "/directory",
            200,
            json={"directory": int(directory["id"])},
        )
        self.assertEqual(binding.json(), {"directory": directory["id"]})
        reads = self.reads
        page = await self.call(1, "GET", self.library + "/documents?limit=1", 200)
        row = page.json()["data"][0]
        self.assertEqual((row["engine_id"], row["item_id"], row["name"], row["status"]), (4, 7, "库区 #1.pdf", "active"))
        self.assertEqual((row["directory"], row["directory_name"]), (directory["id"], "资料"))
        self.assertTrue(row["generation"])
        self.assertFalse(row["git_source"])
        await self.call(1, "POST", self.path + "/generations/" + row["generation"] + "/refresh?if_git_changed=true", 403)
        self.assertEqual(page.json()["page"], {"limit": 1, "has_more": False, "next_cursor": None})
        self.assertEqual(self.reads, reads)
        await self.call(1, "DELETE", self.library + "/directories/" + directory["id"], 409)
        await self.call(1, "DELETE", self.path + "/directory", 204)
        await self.call(1, "DELETE", self.library + "/directories/" + directory["id"], 204)
        await self.call(1, "PUT", self.library + "/readers/2", 204)
        reader = await self.call(2, "GET", self.library + "/documents?limit=1", 200)
        self.assertIsNone(reader.json()["data"][0]["generation"])
        await self.call(2, "GET", self.library + "/documents?limit=1&cursor=invalid", 400)

    async def create_test_batch(self, *items):
        response = await self.call(1, "POST", self.library + "/batches", 201, json={
            "entries": [{"item": n, "source_digest": str(n) * 64, "relative_path": f"test/{n}.pdf"}
                        for n in items],
        })
        return response.json()["batch"]

    async def test_background_submission_requires_capability_and_complete_visible_selection(self):
        path = self.library + "/background-indexing"
        self.permissions[1].add("manager.data_item.read")
        entry = {"engine_id": 4, "item": 7, "relative_path": PATH.split("/")[-1]}
        body = {"batch": str(uuid4()), "entries": [entry]}
        with patch.dict(os.environ, KNOWLEDGE_BATCH_EXECUTOR_DIR=""):
            self.assertEqual((await self.call(1, "GET", path, 200)).json(), {"enabled": False, "pdf": False})
            await self.call(1, "POST", path, 503, json=body)
        await self.call(1, "PUT", self.library + "/readers/2", 204)
        self.permissions[2].add("manager.data_item.read")
        with patch("main.available_executor") as available:
            for method in ("GET", "POST"):
                await self.call(2, method, path, 403, **({"json": body} if method == "POST" else {}))
            self.permissions[1].remove("manager.data_item.read")
            await self.call(1, "POST", path, 403, json=body)
            available.assert_not_awaited()
        self.permissions[1].add("manager.data_item.read")
        for entries in ([], [entry, entry], [entry, dict(entry, item=8)], [dict(entry, source_digest="0"*64)],
                        [dict(entry, relative_path="../doc")], [dict(entry, relative_path="sub/doc")]):
            await self.call(1, "POST", path, 400, json=dict(body, entries=entries))
        with patch("main.available_executor", return_value=self.background_executor(pdf=False)) as available:
            await self.call(1, "POST", path, 409, json=body)
            available.return_value.pdf = True
            await self.call(1, "POST", path, 409, json=dict(body, entries=[dict(entry, engine_id=5)]))
            self.meta_item_status[8] = 404
            await self.call(1, "POST", path, 403, json=dict(body, entries=[entry, dict(entry, item=8, relative_path="hidden")]))
            self.denied_refs.add(PATH)
            await self.call(1, "POST", path, 403, json=body)
            available.return_value.dispatch.assert_not_awaited()
        self.assertEqual(self.reads, 0)
        self.assertEqual((await self.call(1, "GET", self.library + "/batches", 200)).json()["data"], [])

    def background_executor(self, *, pdf):
        from types import SimpleNamespace
        return SimpleNamespace(admission=Path(sys.executable), pdf=pdf, dispatch=AsyncMock())

    async def test_background_submission_rechecks_membership_before_persisting_or_signing(self):
        await self.call(1, "PUT", self.library + "/members/2", 204, json={"role": "editor"})
        self.permissions[2].add("manager.data_item.read")
        self.allowed.add(2)
        batch = str(uuid4())
        body = {"batch": batch, "entries": [
            {"engine_id": 4, "item": 7, "relative_path": PATH.split("/")[-1]},
        ]}
        runner = self.background_executor(pdf=True)
        insert = BatchStore._insert

        async def downgrade(store, *args, **options):
            record = await insert(store, *args, **options)
            self.assertEqual(str(record.batch), batch)
            await self.call(1, "PUT", self.library + "/members/2", 204, json={"role": "viewer"})
            return record

        with patch("main.available_executor", return_value=runner), patch.object(BatchStore, "_insert", downgrade), \
                patch("batch_admission.issue_batch_grant") as sign:
            await self.call(2, "POST", self.library + "/background-indexing", 403, json=body)
            sign.assert_not_awaited()
            runner.dispatch.assert_not_awaited()
        self.assertEqual(self.reads, 1)
        self.assertEqual((await self.call(1, "GET", self.library + "/batches", 200)).json()["data"], [])

    async def test_background_submission_only_dispatches_after_binding_and_does_not_replay(self):
        path = self.library + "/background-indexing"
        self.permissions[1].add("manager.data_item.read")
        execution = uuid4()
        runner = self.background_executor(pdf=True)
        body = {"batch": str(uuid4()), "entries": [
            {"engine_id": 4, "item": 9, "relative_path": TEXT_PATH.split("/")[-1]},
            {"engine_id": 4, "item": 7, "relative_path": PATH.split("/")[-1]},
        ]}
        from contextlib import asynccontextmanager
        from batch_authorization import BatchGrant
        from common_json import common_json_digest

        @asynccontextmanager
        async def helper(executable, dsn):
            reader, writer = AsyncMock(), AsyncMock()

            def pending(frames):
                facts, _, payload, _ = frames
                self.assertEqual(json.loads(facts)["context"]["tenant_id"], "1")
                payload = json.loads(payload)
                if "entries" in payload:
                    self.assertEqual([entry["item_id"] for entry in payload["entries"]], [7, 9])
                    self.assertEqual([entry["source_digest"] for entry in payload["entries"]],
                                     [sha256(self.data).hexdigest(), sha256(TEXT_DATA).hexdigest()])
                    reply = {"execution_id": str(execution), "config_digest": common_json_digest(payload, sort_keys=True)}
                else:
                    self.assertEqual(payload["execution_id"], str(execution))
                    reply = {"bound": str(execution)}
                reader.readline.return_value = json.dumps(reply).encode() + b"\n"

            writer.writelines = pending
            yield reader, writer

        async def issue(access, pending, record, config, **kwargs):
            self.assertEqual(pending, execution)
            self.assertEqual(record.batch, UUID(body["batch"]))
            runner.dispatch.assert_not_awaited()
            digest = common_json_digest(json.loads(config), sort_keys=True)
            return BatchGrant(31, 1, 1, execution, digest, datetime.now(UTC) + timedelta(minutes=5))

        with patch("main.available_executor", return_value=runner), patch("batch_admission._helper", helper), \
                patch("batch_admission.issue_batch_grant", side_effect=issue) as sign:
            response = await self.call(1, "POST", path, 202, json=body)
            self.assertEqual(response.json(), {"batch": body["batch"], "execution_id": str(execution)})
            await self.call(1, "POST", path, 409, json=body)
            sign.assert_awaited_once()
            runner.dispatch.assert_awaited_once_with(1, execution)
        self.assertEqual(self.reads, 2)
        self.assertFalse(self.index)
        detail = await self.call(1, "GET", self.library + "/batches/" + body["batch"], 200)
        self.assertEqual(detail.json()["state"], "planned")

    async def test_batch_freeze_preserves_plan_and_rejects_existing_link_and_cancel(self):
        library = int(self.library.split("/")[-1])
        response = await self.call(1, "POST", self.library + "/batches", 201, json={
            "entries": [
                {"item": 7, "source_digest": sha256(self.data).hexdigest(), "relative_path": "a.pdf"},
                {"item": 9, "source_digest": sha256(TEXT_DATA).hexdigest(), "relative_path": "b.md"},
            ],
        })
        batch = UUID(response.json()["batch"])
        token = next(key.split()[1] for key, member in self.tokens.items() if member == 1)
        settings = app.state.settings
        actor = await authenticate(settings.system_url, token)
        access = RequestAccess(self.db, settings, token, actor, InternalSourceReader(settings.system_url))
        store = BatchStore(self.db, self.tenant, library)
        initial = await store.get(batch)
        raw = await freeze_batch_config(access, library, batch)
        self.assertEqual([e["item_id"] for e in json.loads(raw)["entries"]], [7, 9])
        self.assertEqual((self.source_requests, self.reads), (2, 2))
        self.assertEqual(await store.get(batch), initial)
        self.assertNotIn(token.encode(), raw)
        self.assertFalse(self.index)
        self.assertFalse(self.sent)

        await self.call(1, "POST", self.path, 201)
        reads = self.reads
        with self.assertRaises(BatchWorkerConflict):
            await freeze_batch_config(access, library, batch)
        self.assertEqual(self.reads, reads)
        await store.require_new_item(initial, 4, 9)
        await store.cancel(initial, member=actor.tenant_membership_id)
        with self.assertRaises(BatchWorkerConflict):
            await store.require_new_item(initial, 4, 9)
        self.assertEqual(self.reads, reads)

    async def test_batch_confirmation_requires_same_target_directories_before_and_after_read(self):
        library = int(self.library.split("/")[-1])
        response = await self.call(1, "POST", self.library + "/batches", 201, json={
            "entries": [
                {"item": 7, "source_digest": sha256(self.data).hexdigest(), "relative_path": "a.pdf"},
                {"item": 9, "source_digest": sha256(TEXT_DATA).hexdigest(), "relative_path": "资料/归档/b.md"},
            ],
        })
        batch = UUID(response.json()["batch"])
        token = next(key.split()[1] for key, member in self.tokens.items() if member == 1)
        settings = app.state.settings
        actor = await authenticate(settings.system_url, token)
        access = RequestAccess(self.db, settings, token, actor, InternalSourceReader(settings.system_url))
        path = self.library + "/directories"

        async def directory(name, parent=None):
            data = {"name": name}
            if parent is not None:
                data["parent"] = int(parent)
            return (await self.call(1, "POST", path, 201, json=data)).json()["id"]

        root = await directory("资料")
        await directory("归档")  # Same name under a different parent.
        with self.assertRaisesRegex(BatchWorkerConflict, "directory missing"):
            await freeze_batch_config(access, library, batch)
        self.assertEqual((self.source_requests, self.reads), (0, 0))

        child = await directory("归档", root)
        original = access.batch_source_digest

        async def replace_after_read(doc, metadata, source_format):
            digest = await original(doc, metadata, source_format)
            if doc.item == 9:
                await self.call(1, "DELETE", path + "/" + child, 204)
                self.assertNotEqual(await directory("归档", root), child)
            return digest

        with patch.object(access, "batch_source_digest", side_effect=replace_after_read):
            with self.assertRaisesRegex(BatchWorkerConflict, "directories changed"):
                await freeze_batch_config(access, library, batch)
        self.assertEqual((self.source_requests, self.reads), (2, 2))
        raw = await freeze_batch_config(access, library, batch)
        self.assertEqual([entry["item_id"] for entry in json.loads(raw)["entries"]], [7, 9])
        self.assertEqual((self.source_requests, self.reads), (4, 4))
        self.assertFalse(self.index)

    async def test_batch_authorization_drops_late_document_after_editor_downgrade(self):
        library = int(self.library.split("/")[-1])
        await self.call(1, "PUT", self.library + "/members/2", 204, json={"role": "editor"})
        self.allowed.add(2)
        created = await self.call(2, "POST", self.library + "/batches", 201, json={
            "entries": [{"item": 7, "source_digest": sha256(self.data).hexdigest(), "relative_path": "a.pdf"}],
        })
        batch = UUID(created.json()["batch"])
        token = next(key.split()[1] for key, member in self.tokens.items() if member == 2)
        settings = app.state.settings
        actor = await authenticate(settings.system_url, token)
        access = RequestAccess(self.db, settings, token, actor, InternalSourceReader(settings.system_url))
        store = BatchStore(self.db, self.tenant, library)
        record = await store.get(batch)
        raw = await freeze_batch_config(access, library, batch)
        canonical = json.dumps(json.loads(raw), ensure_ascii=False, sort_keys=True, separators=(",", ":"))
        lease = BatchLease(uuid4(), 1, uuid4())
        machine = AsyncMock()
        machine.token.return_value = self.service_token
        guard = AsyncMock()
        reads = []

        async def remote(request):
            if request.url.path == "/api/v1/system/auth/execution-authorizations/knowledge-batches":
                self.assertEqual(request.headers["authorization"], "Bearer " + token)
                return httpx.Response(201, json={
                    "id": "31", "execution_id": str(lease.execution), "audience": "knowledge",
                    "tenant_id": "1", "config_digest": sha256(canonical.encode()).hexdigest(),
                    "expires_at": (datetime.now(UTC) + timedelta(minutes=15)).isoformat(),
                })
            if request.url.path == "/api/v1/system/execution-authorizations/31/knowledge-document-accesses":
                reads.append(request.url.path)
                self.assertEqual(request.headers["authorization"], "Bearer " + self.service_token)
                await self.call(1, "PUT", self.library + "/members/2", 204, json={"role": "viewer"})
                return httpx.Response(200, content=self.data, headers={"Content-Type": "application/octet-stream"})
            return self.remote(request)

        with patch.object(httpx.AsyncHTTPTransport, "handle_async_request",
                          new=httpx.MockTransport(remote).handle_async_request):
            grant = await issue_batch_grant(access, lease.execution, record, raw)
            claim = await store.claim(record, record.plan.entries[0].idempotency_key)
            # Reject the in-flight delivery and the next request before sending it.
            for _ in range(2):
                with self.assertRaises(PermissionError):
                    await access_batch_document(settings.system_url, machine, grant, lease, claim, raw,
                                                "read", db=self.db, require_current=guard)
            self.assertEqual(len(reads), 1)
            self.assertEqual(await store.get(batch), claim.record)
            self.assertFalse(self.index)
            self.assertFalse(self.sent)

    async def test_batch_claim_is_atomic_and_retry_does_not_replay_success(self):
        batch = UUID(await self.create_test_batch(7, 8))
        store = BatchStore(self.db, self.tenant, int(self.library.split("/")[-1]))
        other_db = await psycopg.AsyncConnection.connect(os.environ["KNOWLEDGE_DSN"], autocommit=True)
        self.addAsyncCleanup(other_db.close)
        other = BatchStore(other_db, store.tenant, store.library)
        plan = await store.get(batch)
        first, second = (entry.idempotency_key for entry in plan.plan.entries)
        attempts = await asyncio.gather(
            store.claim(plan, first), other.claim(plan, first), return_exceptions=True,
        )
        self.assertEqual(sum(isinstance(result, BatchWorkerConflict) for result in attempts), 1)
        claim = next(result for result in attempts if not isinstance(result, Exception))
        await other.complete(claim, "succeeded", remote_write_state="confirmed")
        # A stale caller must use the latest locked states, never its old snapshot.
        next_claim = await store.claim(plan, second)
        failed = await other.complete(next_claim, "failed", remote_write_state="confirmed")
        self.assertEqual(failed.state, "partial_failed")
        self.assertEqual(failed.item_states, {first: "succeeded", second: "failed"})
        replay = await store.complete(next_claim, "failed", remote_write_state="confirmed")
        self.assertEqual(replay, failed)
        with self.assertRaises(BatchWorkerConflict):
            await other.complete(next_claim, "succeeded", remote_write_state="confirmed")

        child, duplicate = await asyncio.gather(store.retry(failed), other.retry(failed))
        self.assertEqual(child.batch, duplicate.batch)
        self.assertNotEqual(child.batch, batch)
        self.assertEqual(child.item_states, {second: "pending"})
        await store.claim(child, second)
        self.assertEqual((await other.retry(failed)).item_states, {second: "building"})
        self.assertEqual(await store.get(batch), failed)
        self.assertEqual(self.reads, 0)

    async def test_cancel_during_batch_item_keeps_uncertainty_and_stops_dispatch(self):
        batch = UUID(await self.create_test_batch(7, 8))
        store = BatchStore(self.db, self.tenant, int(self.library.split("/")[-1]))
        initial = await store.get(batch)
        first, second = (entry.idempotency_key for entry in initial.plan.entries)
        claim = await store.claim(initial, first)
        path = self.library + "/batches/" + str(batch)
        result = (await self.call(1, "POST", path + "/cancel", 200)).json()
        self.assertEqual(result["item_states"], {first: "building", second: "canceled"})
        self.assertTrue(result["unknown_remote_writes"])
        self.assertTrue(result["cancel_requested"])
        with self.assertRaises(BatchWorkerConflict):
            await store.claim(initial, second)
        before_completion = await store.get(batch)
        with self.assertRaises(BatchWorkerConflict):
            await store.settle_reconciled(before_completion)
        late = await store.complete(claim, "succeeded", remote_write_state="confirmed")
        self.assertEqual(late.state, "running")
        self.assertTrue(late.cancel_requested)
        self.assertTrue(late.unknown_remote_writes)
        self.assertEqual(late.item_states, {first: "succeeded", second: "canceled"})
        self.assertEqual((await self.call(1, "GET", path, 200)).json(), late.to_payload())
        with self.assertRaises(BatchWorkerConflict):
            await store.retry(late)
        with self.assertRaises(BatchWorkerConflict):
            await store.settle_reconciled(before_completion)
        settled = await store.settle_reconciled(late)
        self.assertEqual(settled.state, "canceled")
        self.assertFalse(settled.unknown_remote_writes)
        await self.call(1, "POST", path + "/cancel", 409)
        self.assertEqual(self.reads, 0)

    async def test_batch_store_checks_scope_plan_and_unknown_write_barrier(self):
        batch = UUID(await self.create_test_batch(7, 8))
        store = BatchStore(self.db, self.tenant, int(self.library.split("/")[-1]))
        initial = await store.get(batch)
        first, second = (entry.idempotency_key for entry in initial.plan.entries)
        for tenant, library in [(2, store.library), (store.tenant, store.library + 1)]:
            foreign = BatchStore(self.db, tenant, library)
            with self.assertRaises(PermissionError):
                await foreign.get(batch)
            with self.assertRaises(PermissionError):
                await foreign.create(initial.plan, member=1)
            with self.assertRaises(PermissionError):
                await foreign.claim(initial, first)
        different = await store.get(UUID(await self.create_test_batch(7)))
        with self.assertRaises(PermissionError):
            await store.claim(replace(initial, batch=different.batch), first)
        claim = await store.claim(initial, first)
        uncertain = await store.complete(claim, "failed", remote_write_state="unknown")
        self.assertTrue(uncertain.unknown_remote_writes)
        with self.assertRaises(BatchWorkerConflict):
            await store.claim(initial, second)
        with self.assertRaises(BatchWorkerConflict):
            await store.retry(uncertain)
        self.assertEqual(self.reads, 0)

    async def test_batch_plan_filters_hidden_items_without_leaking_partial_plans(self):
        await self.call(1, "PUT", self.library + "/readers/2", 204)
        path = self.library + "/batches"
        mixed = await self.create_test_batch(7, 8)
        visible = await self.create_test_batch(8)
        await self.call(2, "GET", path + "/" + mixed, 200)
        self.meta_item_status[7] = 404
        self.meta_item_requests = 0
        response = await self.call(2, "GET", path, 200)
        self.assertEqual([entry["batch"] for entry in response.json()["data"]], [visible])
        self.assertEqual(self.meta_item_requests, 1)
        self.assertNotIn("test/7.pdf", response.text)
        self.assertNotIn("7" * 64, response.text)
        await self.call(2, "GET", path + "/" + mixed, 403)
        await self.call(1, "POST", path + "/" + mixed + "/cancel", 403)
        self.meta_item_status.clear()
        detail = await self.call(1, "GET", path + "/" + mixed, 200)
        self.assertEqual(detail.json()["state"], "planned")
        canceled = await self.call(1, "POST", path + "/" + mixed + "/cancel", 200)
        self.assertEqual(canceled.json()["state"], "canceled")
        self.assertEqual(self.reads, 0)

    async def test_batch_plans_require_current_catalog_permission_and_membership(self):
        path = self.library + "/batches"
        batch = await self.create_test_batch(7)
        self.permissions[1].remove("meta.catalog.read")
        await self.call(1, "GET", path, 403)
        await self.call(1, "GET", path + "/" + batch, 403)
        await self.call(1, "POST", path + "/" + batch + "/cancel", 403)
        self.permissions[1].add("meta.catalog.read")
        self.meta_item_requests = 0
        await self.call(1, "GET", path, 200)
        for status in (403, 503):
            self.final_meta_status = status
            await self.call(1, "GET", path, status)
        with patch.object(RequestAccess, "library", side_effect=[None, PermissionError()]):
            self.final_meta_status = None
            await self.call(1, "GET", path + "/" + batch, 403)
        self.assertEqual(self.reads, 0)

    async def test_batch_delivery_rejects_member_removed_during_final_catalog_check(self):
        path = self.library + "/batches"
        batch = await self.create_test_batch(7)
        original = RequestAccess.require_permission
        for url in (path, path + "/" + batch):
            with self.subTest(url=url):
                await self.call(1, "PUT", self.library + "/readers/2", 204)
                self.meta_item_requests = 0

                async def revoke(access, *permissions):
                    current = await original(access, *permissions)
                    if "meta.catalog.read" in permissions and self.meta_item_requests:
                        await self.call(1, "DELETE", self.library + "/readers/2", 204)
                    return current

                with patch.object(RequestAccess, "require_permission", revoke):
                    result = await self.call(2, "GET", url, 403)
                self.assertNotIn("test/7.pdf", result.text)
                self.assertNotIn("7" * 64, result.text)
        self.assertEqual(self.reads, 0)

    async def test_batch_mutations_roll_back_on_editor_downgrade_before_commit(self):
        path = self.library + "/batches"
        batch = await self.create_test_batch(7)
        before = (await self.call(1, "GET", path, 200)).json()
        body = {"entries": [{"item": 8, "source_digest": "8" * 64, "relative_path": "b.pdf"}]}
        for action, url, kwargs in (("_insert", path, {"json": body}),
                                    ("_save", path + "/" + batch + "/cancel", {})):
            with self.subTest(action=action):
                await self.call(1, "PUT", self.library + "/members/2", 204, json={"role": "editor"})
                original = getattr(BatchStore, action)

                async def downgrade(store, *args, **options):
                    result = await original(store, *args, **options)
                    await self.call(1, "PUT", self.library + "/members/2", 204, json={"role": "viewer"})
                    return result

                with patch.object(BatchStore, action, downgrade):
                    await self.call(2, "POST", url, 403, **kwargs)
                self.assertEqual((await self.call(1, "GET", path, 200)).json(), before)
        self.assertEqual(self.reads, 0)

    async def test_batch_create_and_cancel_hold_member_lock_through_commit(self):
        await self.call(1, "PUT", self.library + "/members/2", 204, json={"role": "editor"})
        path = self.library + "/batches"
        lock = "SELECT role FROM library_member WHERE membership=2 FOR UPDATE NOWAIT"
        visible = []

        async def observe(*args, **kwargs):
            await require_library_member(*args, **kwargs)
            with self.assertRaises(psycopg.errors.LockNotAvailable):
                await self.db.execute(lock)
            visible.append(await (await self.db.execute("SELECT state FROM knowledge_batch")).fetchall())

        with patch("batch_store.require_library_member", observe):
            response = await self.call(2, "POST", path, 201, json={
                "entries": [{"item": 7, "source_digest": "7" * 64, "relative_path": "a.pdf"}],
            })
            await self.call(2, "POST", path + "/" + response.json()["batch"] + "/cancel", 200)
        self.assertEqual(visible, [[], [("planned",)]])
        self.assertEqual(await (await self.db.execute(lock)).fetchone(), ("editor",))
        self.assertEqual(await (await self.db.execute("SELECT state FROM knowledge_batch")).fetchone(), ("canceled",))

    async def test_batch_catalog_checks_are_bounded_and_reject_unrequested_items(self):
        path = self.library + "/batches"
        requests = []

        async def catalog(_, ids):
            requests.append(ids)
            return [item(n) for n in ids]

        with patch("main.MetaClient.get_items_by_ids", catalog):
            for start in (1, 51):
                await self.call(1, "POST", path, 201, json={
                    "entries": [
                        {"item": n, "source_digest": f"{n:064x}", "relative_path": f"{n}.pdf"}
                        for n in range(start, start + 100)
                    ],
                })
            requests.clear()
            response = await self.call(1, "GET", path, 200)
            self.assertEqual(len(response.json()["data"]), 2)
            self.assertEqual([len(group) for group in requests], [100, 50])
            self.assertCountEqual(requests[0] + requests[1], range(1, 151))
        for response in ([item(151)], [item(51), item(51)]):
            with patch("main.MetaClient.get_items_by_ids", return_value=response):
                await self.call(1, "GET", path, 403)
        self.assertEqual(self.reads, 0)

    async def test_document_list_requires_metadata_permission(self):
        await self.call(1, "POST", self.path, 201)
        reads = self.reads
        self.permissions[1].discard("meta.catalog.read")
        response = await self.call(1, "GET", self.library + "/documents?limit=1", 403)
        self.assertEqual(response.json()["error_code"], "forbidden")
        self.assertEqual(self.reads, reads)

    async def test_document_list_drops_meta_revocation_before_delivery(self):
        await self.call(1, "POST", self.path, 201)
        self.meta_item_requests = 0
        reads = self.reads
        self.final_meta_status = 200
        page = await self.call(1, "GET", self.library + "/documents?limit=1", 200)
        self.assertEqual(page.json()["data"], [])
        self.assertGreaterEqual(self.meta_item_requests, 2)
        self.assertEqual(self.reads, reads)

    async def test_document_list_rejects_batch_permission_loss_before_delivery(self):
        await self.call(1, "POST", self.path, 201)
        reads = self.reads
        self.meta_item_requests = 0
        self.final_meta_status = 403
        response = await self.call(1, "GET", self.library + "/documents?limit=1", 403)
        self.assertEqual(response.json()["error_code"], "forbidden")
        self.assertEqual(self.meta_item_requests, 2)
        self.assertEqual(self.reads, reads)

    async def test_document_list_hides_generation_when_editor_downgraded_during_final_meta_check(self):
        await self.call(1, "POST", self.path, 201)
        await self.call(1, "PUT", self.library + "/members/2", 204, json={"role": "editor"})
        self.meta_item_requests = 0
        reads = self.reads

        async def downgrade(meta, items):
            rows = await visible_meta_items(meta, items)
            if self.meta_item_requests == 2:
                await self.call(1, "PUT", self.library + "/members/2", 204, json={"role": "viewer"})
            return rows

        with patch("main.visible_meta_items", downgrade):
            response = await self.call(2, "GET", self.library + "/documents", 200)
        self.assertEqual(self.meta_item_requests, 2)
        self.assertIsNone(response.json()["data"][0]["generation"])
        self.assertEqual(self.reads, reads)

    async def test_document_list_rechecks_library_membership_before_delivery(self):
        await self.call(1, "POST", self.path, 201)
        original = RequestAccess.library
        calls = 0

        async def revoke_before_delivery(access, library, write, *additional):
            nonlocal calls
            calls += 1
            if calls >= 2:
                raise PermissionError("library membership revoked")
            return await original(access, library, write, *additional)

        with patch.object(RequestAccess, "library", new=revoke_before_delivery):
            await self.call(1, "GET", self.library + "/documents?limit=1", 403)
        self.assertEqual(calls, 2)

    async def classic(self, *, source=True):
        for name in ("KNOWLEDGE_MODEL_PROFILE", "KNOWLEDGE_DIMENSIONS", "KNOWLEDGE_SERVICE_CLIENT_SECRET"):
            os.environ.pop(name)
        if not source:
            os.environ.pop("MANAGER_URL")
            os.environ.pop("KNOWLEDGE_READER")
            os.environ.pop("KNOWLEDGE_DOCREADER_PORT")
        with patch("main.OAuthServiceTokenSource", side_effect=AssertionError("unexpected service identity")):
            await self.enterAsyncContext(app.router.lifespan_context(app))
        self.assertIsNone(app.state.inference)
        if source:
            app.state.parser = self.parse
        else:
            self.assertIsNone(app.state.parser)

    async def system_source_only(self):
        """Use the System source-stream without Manager or Inference."""
        for name in (
            "KNOWLEDGE_MODEL_PROFILE",
            "KNOWLEDGE_DIMENSIONS",
            "KNOWLEDGE_SERVICE_CLIENT_SECRET",
            "MANAGER_URL",
        ):
            os.environ.pop(name, None)
        os.environ["KNOWLEDGE_SOURCE_URL"] = "https://system.invalid"
        # Lifespan validates the reader configuration before the deterministic
        # parser is installed for this HTTP contract test.
        os.environ["KNOWLEDGE_READER"] = sys.executable
        os.environ["KNOWLEDGE_DOCREADER_PORT"] = "1"
        with patch("main.OAuthServiceTokenSource", side_effect=AssertionError("unexpected service identity")):
            await self.enterAsyncContext(app.router.lifespan_context(app))
        self.assertIsNone(app.state.inference)
        app.state.parser = self.parse

    async def test_incomplete_model_settings_rejected(self):
        for key in ("KNOWLEDGE_MODEL_PROFILE", "KNOWLEDGE_SERVICE_CLIENT_SECRET", "KNOWLEDGE_DIMENSIONS"):
            with self.subTest(key=key), patch.dict(os.environ):
                os.environ.pop(key)
                with self.assertRaises(RuntimeError):
                    async with app.router.lifespan_context(app):
                        self.fail("incomplete model configuration accepted")

    async def test_library_only_without_manager(self):
        link = await self.call(1, "POST", self.path, 201)
        generation = self.path + "/generations/" + link.json()["generation"]
        reads = self.reads
        await self.classic(source=False)
        await self.call(1, "POST", BASE, 201, json={"name": "独立知识库"})
        self.assertEqual((await self.call(1, "GET", BASE, 200)).json()["total"], 2)
        await self.call(1, "POST", self.path, 503)
        await self.call(1, "POST", self.path + "/search", 503, json={"query": "Friday"})
        await self.call(1, "GET", generation + "/citations/0", 503)
        await self.call(1, "DELETE", generation, 204)
        self.assertFalse(self.index)
        self.assertEqual(self.reads, reads)

    async def test_keyword_index_search_citation_and_revoke(self):
        await self.classic()
        link = await self.call(1, "POST", self.path, 201)
        generation = self.path + "/generations/" + link.json()["generation"]
        self.assertEqual(next(iter(self.index.values()))["_vectors"], {"pdf": None})
        query = {"query": "Friday"}
        hits = (await self.call(1, "POST", self.path + "/search", 200, json=query)).json()
        self.assertEqual(hits[0]["text"], "Friday")
        self.assertEqual(hits[0]["generation"], link.json()["generation"])
        self.assertEqual(set(self.queries[0]), {"q", "filter", "attributesToRetrieve", "limit"})
        cite = generation + "/citations/0"
        self.assertEqual((await self.call(1, "GET", cite, 200)).content, self.data)
        self.revoke_on_search = True
        await self.call(1, "POST", self.path + "/search", 403, json=query)
        await self.call(1, "GET", cite, 403)
        await self.call(1, "DELETE", generation, 204)
        self.assertFalse(self.index)
        self.assertFalse(self.sent)

    async def test_keyword_index_search_without_manager_or_inference_via_system_source(self):
        await self.system_source_only()
        link = await self.call(1, "POST", self.path, 201)
        self.assertEqual(self.manager_requests, 0)
        self.assertGreater(self.source_requests, 0)
        self.assertFalse(self.sent)
        generation = self.path + "/generations/" + link.json()["generation"]
        hits = (await self.call(1, "POST", self.path + "/search", 200, json={"query": "Friday"})).json()
        self.assertEqual(hits[0]["text"], "Friday")
        cite = generation + "/citations/0"
        self.assertEqual((await self.call(1, "GET", cite, 200)).content, self.data)
        await self.call(1, "DELETE", generation, 204)
        self.assertFalse(self.index)

    async def test_library_keyword_search_returns_document_identity(self):
        link = await self.call(1, "POST", self.path, 201)
        hits = (await self.call(1, "POST", self.library + "/search", 200, json={"query": "Friday"})).json()
        self.assertEqual(len(hits), 1)
        self.assertEqual(
            (hits[0]["engine_id"], hits[0]["item_id"], hits[0]["text"], hits[0]["generation"]),
            (4, 7, "Friday", link.json()["generation"]),
        )
        self.assertIn("tenant = 1 AND library = 1", self.queries[-1]["filter"])
        # Library search is scoped by the selected library only.  Selecting a
        # document in the Console must never add an item predicate and shrink
        # the search range to that document.
        self.assertNotIn("item =", self.queries[-1]["filter"])

    async def test_library_search_covers_all_linked_documents_for_member(self):
        first = await self.call(1, "POST", self.path, 201)
        second_path = self.library + "/engines/4/items/8"
        second = await self.call(1, "POST", second_path, 201)
        await self.call(1, "PUT", self.library + "/readers/2", 204)

        self.allowed.add(2)
        hits = (await self.call(2, "POST", self.library + "/search", 200, json={"query": "day"})).json()
        self.assertEqual({(hit["engine_id"], hit["item_id"], hit["text"]) for hit in hits}, {(4, 7, "Friday"), (4, 8, "Saturday")})
        self.assertEqual({hit["generation"] for hit in hits}, {first.json()["generation"], second.json()["generation"]})

        reads = self.reads
        self.denied_refs.add(PATH_2)
        visible = await self.call(2, "POST", self.library + "/search", 200, json={"query": "day"})
        self.assertEqual([(hit["item_id"], hit["text"]) for hit in visible.json()], [(7, "Friday")])
        self.assertEqual(self.reads, reads)

        await self.call(1, "DELETE", self.library + "/readers/2", 204)
        revoked = await self.call(2, "POST", self.library + "/search", 403, json={"query": "day"})
        self.assertEqual(revoked.json()["error_code"], "forbidden")

    async def test_search_skips_hidden_meta_items_but_not_catalog_failures(self):
        await self.call(1, "POST", self.path, 201)
        await self.call(1, "POST", self.library + "/engines/4/items/8", 201)
        await self.call(1, "PUT", self.library + "/readers/2", 204)
        self.allowed.add(2)
        reads = self.reads
        for path in (self.library + "/search/page", BASE + "/search/page"):
            with self.subTest(path=path):
                self.meta_item_status = {7: 404}
                visible = await self.call(2, "POST", path, 200, json={"query": "day"})
                self.assertEqual([(hit["item_id"], hit["text"]) for hit in visible.json()["data"]], [(8, "Saturday")])
                self.meta_item_status[8] = 404
                hidden = await self.call(2, "POST", path, 200, json={"query": "day"})
                self.assertEqual(hidden.json()["data"], [])
                self.assertFalse(hidden.json()["page"]["has_more"])
                for status in (403, 503):
                    self.meta_item_status = {8: status}
                    denied = await self.call(2, "POST", path, status, json={"query": "day"})
                    self.assertNotIn("data", denied.json())
        self.assertEqual(self.reads, reads)

    async def test_paged_search_rechecks_source_after_cursor_issuance(self):
        await self.call(1, "POST", self.path, 201)
        await self.call(1, "POST", self.library + "/engines/4/items/8", 201)
        await self.call(1, "PUT", self.library + "/readers/2", 204)
        self.allowed.add(2)
        reads = self.reads
        path = self.library + "/search/page"
        query = {"query": "day", "limit": 1}
        first = (await self.call(2, "POST", path, 200, json=query)).json()
        self.assertEqual([row["item_id"] for row in first["data"]], [7])
        self.assertTrue(first["page"]["has_more"])
        cursor = first["page"]["next_cursor"]
        self.assertTrue(cursor)

        self.denied_refs.add(PATH_2)
        denied = await self.call(2, "POST", path, 403, json={**query, "cursor": cursor})
        self.assertEqual(denied.json()["error_code"], "source_authorization_required")
        # The revoked candidate is skipped, then search probes for another visible hit.
        self.assertEqual([query["offset"] for query in self.queries], [0, 1, 2])
        self.assertEqual(self.reads, reads)

    async def test_library_search_offers_source_read_request_without_reopening_original(self):
        link = await self.call(1, "POST", self.path, 201)
        await self.call(1, "PUT", self.library + "/readers/2", 204)
        before = self.reads
        response = await self.call(2, "POST", self.library + "/search", 403, json={"query": "Friday"})
        self.assertEqual(response.json()["error_code"], "source_authorization_required")
        # The authorization-only HEAD probe is enough to distinguish a missing
        # source Grant. Search must not reopen Business bytes just to decide
        # whether the indexed passage can be delivered.
        self.assertEqual(self.reads, before)

    async def test_file_storage_uses_library_and_source_permissions(self):
        file_path = self.library + "/engines/4/items/8"
        link = await self.call(1, "POST", file_path, 201)
        generation = file_path + "/generations/" + link.json()["generation"]

        await self.call(1, "PUT", self.library + "/readers/2", 204)
        self.allowed.add(2)
        hits = (await self.call(2, "POST", self.library + "/search", 200, json={"query": "Saturday"})).json()
        self.assertEqual(
            {(hit["engine_id"], hit["item_id"], hit["text"]) for hit in hits},
            {(4, 8, "Saturday")},
        )
        self.assertEqual((await self.call(2, "GET", generation + "/citations/0", 200)).content, b"%PDF-1.4\nSaturday")

        self.allowed.remove(2)
        await self.call(2, "GET", generation + "/citations/0", 403)

    @contextmanager
    def git_readme(self):
        metadata = markdown_file_item()
        metadata.update(name="README.md", full_name=GIT_PATH)
        metadata["attributes"]["storage"] = {"catalog_path": {
            "version": "catalog.path/v1", "engine_id": 4, "segments": [
                {"term": "service", "kind": "service", "name": ""},
                {"term": "namespace", "kind": "namespace", "name": "org"},
                {"term": "repository", "kind": "repository", "name": "repo"},
                {"term": "ref", "kind": "branch", "name": "main"},
                {"term": "file", "kind": "file", "name": "README.md"},
            ],
        }}
        with patch(__name__ + ".markdown_file_item", return_value=metadata):
            repo = Path(self.enterContext(tempfile.TemporaryDirectory()))

            def git(*args):
                return subprocess.check_output(
                    ["git", *args], cwd=repo,
                    env={"PATH": os.environ["PATH"], "HOME": str(repo), "GIT_CONFIG_NOSYSTEM": "1"},
                )

            def commit(content):
                file = repo / "README.md"
                if content is None:
                    file.unlink()
                else:
                    file.write_bytes(content)
                git("add", "-A")
                git("commit", "-qm", "update README")

            self.git = git
            git("init", "-q", "-b", "main")
            git("config", "user.name", "Knowledge Test")
            git("config", "user.email", "test@example.invalid")
            commit(b"# Markdown old")
            yield commit

    async def test_git_background_notify_commit_rollback_and_coalescing(self):
        from git_sync import scan_hints

        async with await psycopg.AsyncConnection.connect(app.state.settings.dsn, autocommit=True) as db:
            await db.execute("LISTEN addp_meta_git_scan")
            async with self.db.transaction(force_rollback=True):
                await self.db.execute("SELECT pg_notify('addp_meta_git_scan','1/87')")
            for hint in ("1/4", "1/4", "1/5", "invalid"):
                await self.db.execute("SELECT pg_notify('addp_meta_git_scan',%s)", (hint,))
            self.assertEqual(await scan_hints(db, 2), {(1, 4), (1, 5)})

    async def test_git_background_follow_service_and_fences(self):
        import git_sync_fixture as fixture
        from git_sync import GitRun, follow, sweep

        await fixture.install(self.db)

        async def remote(request):
            if request.url.path == "/api/v1/system/knowledge/git-sync-accesses":
                return await fixture.access(self, request)
            return self.remote(request)

        self.enterContext(patch.object(
            httpx.AsyncHTTPTransport, "handle_async_request",
            new=httpx.MockTransport(remote).handle_async_request,
        ))

        async def publish(library, member=1):
            path = library + "/engines/4/items/9"
            old = (await self.call(1, "POST", path + "/text-link", 201)).json()["generation"]
            pub = await self.call(member, "POST", path + "/generations/" + old + "/git-publication", 201)
            return old, pub.json()["revision"]

        async def active():
            return await (await self.db.execute(
                "SELECT generation::text FROM pdf_generation WHERE state='active' ORDER BY library"
            )).fetchall()

        async def claim(rev):
            return (await (await self.db.execute(
                "SELECT claim_git_sync(%s,%s,'scheduled')", (rev, uuid4())
            )).fetchone())[0]

        with self.git_readme() as commit:
            peer = BASE + "/" + (await self.call(1, "POST", BASE, 201, json={"name": "peer"})).json()["id"]
            self.allowed.add(2)
            await self.call(1, "PUT", self.library + "/members/2", 204, json={"role": "editor"})
            old, revision = await publish(self.library, 2)
            other, sibling = await publish(peer)
            await self.call(1, "DELETE", self.library + "/readers/2", 204)
            self.permissions[2].clear()
            self.allowed.remove(2)
            self.tokens = {key: value for key, value in self.tokens.items() if value != 2}
            commit(b"# Markdown replacement")
            self.assertIsNone(await claim(revision))
            await fixture.approve(self.db, revision)
            self.assertIsNone(await claim(sibling))
            await sweep(app.state, uuid4(), {(2, 4), (1, 5)})
            self.assertEqual(await active(), [(old,), (other,)])
            async with self.db.transaction():
                await self.db.execute("SELECT 1 FROM knowledge_git_publication WHERE revision=%s FOR UPDATE", (revision,))
                async with await psycopg.AsyncConnection.connect(app.state.settings.dsn, autocommit=True) as competitor:
                    conflict = await competitor.execute("SELECT claim_git_sync(%s,%s,'event')", (revision, uuid4()))
                    self.assertIsNone((await conflict.fetchone())[0])
            # Let the real listener establish a subscription and finish its
            # startup sweep before the notification. No originating page.
            started, finished = asyncio.Event(), asyncio.Event()

            async def observe(state, worker, targets=None):
                if targets is None:
                    started.set()
                    return
                await sweep(state, worker, targets)
                finished.set()

            with patch("git_sync.sweep", side_effect=observe):
                task = asyncio.create_task(follow(app.state))
                try:
                    async with asyncio.timeout(15):
                        await started.wait()
                        await self.db.execute("SELECT pg_notify('addp_meta_git_scan','1/4')")
                        await finished.wait()
                finally:
                    task.cancel()
                    with self.assertRaises(asyncio.CancelledError):
                        await task
            (new,), (peer_version,) = await active()
            self.assertNotEqual(new, old)
            self.assertEqual(peer_version, other)
            runs = "/engines/4/items/9/git-publication/" + revision + "/executions"
            await self.call(1, "GET", peer + runs, 409)
            self.assertEqual((await self.call(1, "GET", peer + runs.replace(revision, sibling), 200)).json()["items"], [])
            with patch.object(app.state, "git_sync_enabled", True):
                history = (await self.call(1, "GET", self.library + runs, 200)).json()
            self.assertTrue(history["enabled"])
            record, = history["items"]
            self.assertEqual(set(record), {"execution_id", "trigger_type", "status", "result", "started_at", "duration_ms"})
            self.assertEqual((record["execution_id"], record["trigger_type"], record["status"], record["result"]),
                             (new, "event", "success", "published"))
            path = self.library + "/engines/4/items/9/text-generations/"
            await self.call(1, "GET", path + old + "/citations/0", 409)
            cite = path + new + "/citations/0"
            self.assertEqual((await self.call(1, "GET", cite, 200)).json()["text"], "# Markdown replacement")
            hits = await self.call(1, "POST", self.library + "/search", 200, json={"query": "Markdown"})
            self.assertEqual([row["text"] for row in hits.json()], ["# Markdown replacement"])
            self.allowed.remove(1)
            await self.call(1, "GET", cite, 403)
            await sweep(app.state, uuid4())
            self.assertEqual(await active(), [(new,), (other,)])
            rows = await (await self.db.execute(
                "SELECT trigger_type,status,metadata->>'result' FROM task_executions ORDER BY created_at"
            )).fetchall()
            self.assertEqual(rows, [("event", "success", "published"), ("scheduled", "success", "unchanged")])

            # Race an idle publication on independent sessions. A losing
            # worker must see NULL even if the winner has already committed.
            barrier = asyncio.Barrier(8)

            async def compete():
                async with await psycopg.AsyncConnection.connect(app.state.settings.dsn, autocommit=True) as worker:
                    await barrier.wait()
                    row = await worker.execute("SELECT claim_git_sync(%s,%s,'scheduled')", (revision, uuid4()))
                    return (await row.fetchone())[0]

            async with asyncio.timeout(10):
                claims = await asyncio.gather(*(compete() for _ in range(barrier.parties)))
            self.assertEqual(claims.count(None), barrier.parties - 1)
            winner, = (scope for scope in claims if scope is not None)

            # A dead worker's authorization and lease cannot follow a replacement execution.
            abandoned = GitRun(app.state, self.db, winner)
            await abandoned.request("issue")
            await abandoned.step(self.db, "renew")
            await abandoned.request("read")
            await self.db.execute(
                """INSERT INTO pdf_generation(tenant,library,engine,item,generation,digest,source_format,
                       state,profile,git_blob,git_link,git_predecessor)
                   SELECT tenant,library,engine,item,%s,digest,source_format,'building',profile,git_blob,git_link,generation
                   FROM pdf_generation WHERE generation=%s""", (abandoned.job, new)
            )
            await self.db.execute(
                "INSERT INTO knowledge_index_delivery(generation,operation,endpoint_hash) VALUES (%s,'write',%s)",
                (abandoned.job, "b" * 64),
            )
            self.assertIsNone(await claim(revision))
            async with await psycopg.AsyncConnection.connect(app.state.settings.dsn, autocommit=True) as waiter:
                async with self.db.transaction():
                    await self.db.execute(
                        "UPDATE task_executions SET lease_expires_at=clock_timestamp()+interval '150 milliseconds' "
                        "WHERE status='running'"
                    )
                    renewal = asyncio.create_task(abandoned.step(waiter, "renew"))
                    async with asyncio.timeout(3):
                        while not (await (await self.db.execute(
                            "SELECT cardinality(pg_blocking_pids(%s))>0", (waiter.info.backend_pid,)
                        )).fetchone())[0]:
                            await asyncio.sleep(0.01)
                    await asyncio.sleep(0.16)
                with self.assertRaises(PermissionError):
                    await renewal
            await self.db.execute("SELECT expire_git_sync()")
            self.assertEqual(await (await self.db.execute(
                "SELECT state,writer_open,failure_code FROM pdf_generation WHERE generation=%s", (abandoned.job,)
            )).fetchone(), ("failed", True, "index_write_unknown"))
            with self.assertRaises(PermissionError):
                await abandoned.step(self.db, "renew")
            with self.assertRaises(PermissionError):
                await abandoned.request("probe")
            commit(b"# Markdown revoked")
            run = GitRun(app.state, self.db, await claim(revision))
            saved = run.step

            async def revoke(db, op):
                # Withdraw after writing the candidate and probing its current
                # blob, just before taking the final transaction's locks.
                if op == "reserve" and await (await db.execute(
                    "SELECT 1 FROM knowledge_index_delivery WHERE generation=%s", (run.job,)
                )).fetchone():
                    async with await psycopg.AsyncConnection.connect(app.state.settings.dsn, autocommit=True) as other_db:
                        await other_db.execute(
                            "UPDATE knowledge_git_sources SET revoked_at=clock_timestamp(),revoked_by=100,"
                            "revoke_reason='test' WHERE revision=%s", (revision,)
                        )
                await saved(db, op)

            run.step = revoke
            before = dict(self.index)
            with patch.object(app.state.index, "remove", wraps=app.state.index.remove) as remove:
                with self.assertRaises(ExceptionGroup) as denied:
                    await run.execute()
                remove.assert_awaited_once_with(run.job)
            self.assertIsNone(denied.exception.split(PermissionError)[1])
            self.assertEqual(self.index, before)
            self.assertEqual(await (await self.db.execute(
                "SELECT status FROM task_executions WHERE execution_id=%s", (str(run.job),)
            )).fetchone(), ("failed",))
            self.assertIsNone(await claim(revision))
            self.assertEqual(await active(), [(new,), (other,)])
            await fixture.approve(self.db, sibling)
            await sweep(app.state, uuid4())
            (unchanged,), (replacement,) = await active()
            self.assertEqual(unchanged, new)
            self.assertNotEqual(replacement, other)
            await self.db.execute(
                "UPDATE knowledge_git_sources SET expires_at=clock_timestamp()+interval '100 milliseconds' "
                "WHERE revision=%s", (sibling,)
            )
            await asyncio.sleep(0.15)
            self.assertIsNone(await claim(sibling))
            # Retain the failed attempt after source revocation. Stopping the
            # publication also closes the history endpoint for its old ID.
            latest = (await self.call(1, "GET", self.library + runs, 200)).json()["items"][0]
            self.assertEqual((latest["execution_id"], latest["status"]), (str(run.job), "failed"))
            await self.call(1, "DELETE", self.library + runs.removesuffix("/executions"), 204)
            await self.call(1, "GET", self.library + runs, 409)

    async def test_git_publication_belongs_to_link_not_editor_or_path(self):
        with self.git_readme() as commit:
            path = self.library + "/engines/4/items/9"
            current = path + "/git-publication"
            linked = (await self.call(1, "POST", path + "/text-link", 201)).json()["generation"]
            publish = path + "/generations/" + linked + "/git-publication"
            await self.call(1, "PUT", self.library + "/members/2", 204, json={"role": "viewer"})
            self.allowed.add(2)
            await self.call(2, "POST", publish, 403)
            await self.call(2, "GET", current, 403)
            first = (await self.call(1, "POST", publish, 201)).json()
            runs = current + "/" + first["revision"] + "/executions"
            await self.call(2, "GET", runs, 403)
            self.assertEqual((await self.call(1, "GET", runs, 200)).json(), {"enabled": False, "items": None})
            self.git_approval = first
            check = current + "/" + first["revision"] + "/check"
            self.git_approval_status = 403
            await self.call(1, "POST", check, 403)
            self.assertEqual(first["initial_generation"], linked)
            self.assertEqual(first["source_format"], "markdown")
            await self.call(1, "POST", publish, 409)
            await self.call(2, "DELETE", current + "/" + first["revision"], 403)
            await self.call(1, "PUT", self.library + "/members/2", 204, json={"role": "editor"})
            self.allowed.remove(1)
            self.permissions[1].clear()
            self.assertEqual((await self.call(2, "GET", current, 200)).json(), first)
            self.git_approval_status = 204
            self.allowed.remove(2)
            reads = self.reads
            await self.call(2, "POST", check, 204)
            self.assertEqual(self.reads, reads)
            self.allowed.add(2)
            commit(b"# Markdown new")
            await self.call(2, "POST", publish, 409)
            fresh = (await self.call(2, "POST", path + "/text-generations/" + linked + "/refresh", 200)).json()
            self.assertEqual((await self.call(2, "GET", current, 200)).json(), first)
            await self.call(2, "DELETE", path + "/text-generations/" + fresh["generation"], 204)
            self.assertIsNone((await self.call(2, "GET", current, 200)).json())
            relinked = (await self.call(2, "POST", path + "/text-link", 201)).json()["generation"]
            self.assertIsNone((await self.call(2, "GET", current, 200)).json())
            republish = path + "/generations/" + relinked + "/git-publication"
            new = (await self.call(2, "POST", republish, 201)).json()
            self.assertNotEqual(first["revision"], new["revision"])
            await self.call(2, "POST", check, 409)
            await self.call(2, "GET", runs, 409)
            await self.call(2, "DELETE", current + "/" + first["revision"], 204)
            self.assertEqual((await self.call(2, "GET", current, 200)).json(), new)
            self.allowed.remove(2)
            await self.call(2, "DELETE", current + "/" + new["revision"], 204)
            self.assertIsNone((await self.call(2, "GET", current, 200)).json())
            await self.call(2, "POST", republish, 403)

    async def test_git_refresh_keeps_publication_on_failure_and_retries_same_link(self):
        with self.git_readme() as commit:
            path = self.library + "/engines/4/items/9"
            old = (await self.call(1, "POST", path + "/text-link", 201)).json()["generation"]
            current = path + "/git-publication"
            publication = (await self.call(1, "POST", path + "/generations/" + old + "/git-publication", 201)).json()
            base = path + "/text-generations/" + old
            commit(b"# Markdown updated")
            with patch("flow.parse_index_parts", side_effect=ValueError("parser failed")):
                await self.call(1, "POST", base + "/refresh?if_git_changed=true", 503)
            self.assertEqual((await self.call(1, "GET", current, 200)).json(), publication)
            self.assertEqual((await self.call(1, "GET", self.library + "/documents", 200)).json()["data"][0]["generation"], old)
            await self.call(1, "GET", base + "/citations/0", 409)
            page = await self.call(1, "POST", self.library + "/search/page", 200, json={"query": "Markdown"})
            self.assertEqual(page.json()["data"], [])
            self.assertTrue(page.json()["page"]["stale_index"])
            self.allowed.remove(1)
            await self.call(1, "GET", base + "/citations/0", 403)
            self.allowed.add(1)
            new = (await self.call(1, "POST", base + "/refresh?if_git_changed=true", 200)).json()["generation"]
            self.assertNotEqual(new, old)
            self.assertEqual((await self.call(1, "GET", current, 200)).json(), publication)
            self.assertEqual([entry["text"] for entry in self.index.values()], ["# Markdown updated"])

    async def test_git_refresh_late_writer_cannot_replace_a_relinked_file(self):
        with self.git_readme() as commit:
            path = self.library + "/engines/4/items/9"
            old = (await self.call(1, "POST", path + "/text-link", 201)).json()["generation"]
            base = path + "/text-generations/" + old
            commit(b"# Markdown updated")
            original = app.state.index.write
            new = None

            async def after_write(*args, **kwargs):
                nonlocal new
                await original(*args, **kwargs)
                with patch.object(app.state.index, "write", original):
                    rows = (await self.call(1, "GET", self.library + "/documents", 200)).json()["data"]
                    self.assertEqual([(r["status"], r["generation"]) for r in rows], [("active", old)])
                    await self.call(1, "DELETE", base, 204)
                    new = (await self.call(1, "POST", path + "/text-link", 201)).json()["generation"]

            with patch.object(app.state.index, "write", after_write):
                await self.call(1, "POST", base + "/refresh", 409)
            self.assertIsNotNone(new)
            await self.call(1, "GET", path + "/text-generations/" + new + "/citations/0", 200)
            self.assertEqual([entry["generation"] for entry in self.index.values()], [new.replace("-", "")])

    async def test_git_refresh_competing_publish_and_late_unlink_preserve_winner(self):
        with self.git_readme() as commit:
            path = self.library + "/engines/4/items/9"
            old = (await self.call(1, "POST", path + "/text-link", 201)).json()["generation"]
            directory = (await self.call(1, "POST", self.library + "/directories", 201, json={"name": "docs"})).json()
            await self.call(1, "PUT", path + "/directory", 200, json={"directory": int(directory["id"])})
            base = path + "/text-generations/" + old
            commit(b"# Markdown updated")
            original = app.state.index.write
            winner = None

            async def after_write(*args, **kwargs):
                nonlocal winner
                await original(*args, **kwargs)
                with patch.object(app.state.index, "write", original):
                    winner = (await self.call(1, "POST", base + "/refresh", 200)).json()["generation"]

            with patch.object(app.state.index, "write", after_write):
                await self.call(1, "POST", base + "/refresh", 409)
            self.assertIsNotNone(winner)
            await self.call(1, "DELETE", base, 204)
            rows = (await self.call(1, "GET", self.library + "/documents", 200)).json()["data"]
            self.assertEqual([(r["generation"], r["directory"]) for r in rows], [(winner, directory["id"])])
            self.assertEqual([entry["generation"] for entry in self.index.values()], [winner.replace("-", "")])
            await self.call(1, "DELETE", path + "/text-generations/" + winner, 204)
            await self.call(1, "DELETE", self.library + "/directories/" + directory["id"], 204)

    async def test_git_refresh_final_denial_rolls_back_both_generations(self):
        with self.git_readme() as commit:
            path = self.library + "/engines/4/items/9"
            old = (await self.call(1, "POST", path + "/text-link", 201)).json()["generation"]
            base = path + "/text-generations/" + old
            commit(b"# Markdown updated")
            with patch.object(RequestAccess, "lock_publication", side_effect=PermissionError) as lock:
                await self.call(1, "POST", base + "/refresh", 403)
            lock.assert_awaited_once()
            rows = await (await self.db.execute(
                "SELECT generation,state,parts IS NULL,writer_open FROM pdf_generation ORDER BY state"
            )).fetchall()
            self.assertEqual(len(rows), 2)
            self.assertEqual(rows[0], (UUID(old), "active", False, False))
            self.assertEqual(rows[1][1:], ("failed", True, False))
            self.assertEqual([entry["generation"] for entry in self.index.values()], [old.replace("-", "")])
            await self.call(1, "GET", base + "/citations/0", 409)

    async def test_git_editor_refresh_survives_original_maintainer_permission_loss(self):
        with self.git_readme() as commit:
            path = self.library + "/engines/4/items/9"
            linked = (await self.call(1, "POST", path + "/text-link", 201)).json()
            await self.call(1, "PUT", self.library + "/members/2", 204, json={"role": "editor"})
            self.allowed.remove(1)
            self.permissions[1].clear()
            commit(b"# Markdown updated")
            reads = self.reads
            documents = self.library + "/documents"
            row = (await self.call(2, "GET", documents, 200)).json()["data"][0]
            self.assertEqual(row["generation"], linked["generation"])
            refresh = path + "/text-generations/" + row["generation"] + "/refresh?if_git_changed=true"
            await self.call(2, "POST", refresh, 403)
            self.assertEqual(self.reads, reads)
            self.allowed.add(2)
            updated = (await self.call(2, "POST", refresh, 200)).json()
            self.assertNotEqual(updated, linked)
            active = path + "/text-generations/" + updated["generation"]
            citation = active + "/citations/0"
            self.assertEqual((await self.call(2, "GET", citation, 200)).json()["text"], "# Markdown updated")
            self.permissions[2].remove("knowledge.library.update")
            row = (await self.call(2, "GET", documents, 200)).json()["data"][0]
            self.assertIsNone(row["generation"])
            await self.call(2, "POST", active + "/refresh", 403)

    async def test_git_search_and_citation_recheck_version_and_current_grant(self):
        with self.git_readme() as commit:
            path = self.library + "/engines/4/items/9"
            link = await self.call(1, "POST", path + "/text-link", 201)
            generation = path + "/text-generations/" + link.json()["generation"]
            cite = generation + "/citations/0"
            await self.call(1, "PUT", self.library + "/readers/2", 204)
            self.allowed.add(2)
            conditional = generation + "/refresh?if_git_changed=true"
            reads = self.reads
            listed = await self.call(1, "GET", self.library + "/documents", 200)
            self.assertTrue(listed.json()["data"][0]["git_source"])
            await self.call(2, "POST", conditional, 403)
            unchanged = await self.call(1, "POST", conditional, 200)
            self.assertEqual(unchanged.json(), link.json())
            self.assertEqual(self.reads, reads)
            self.allowed.remove(1)
            await self.call(1, "POST", conditional, 403)
            self.allowed.add(1)
            query = {"query": "Markdown"}
            search = self.library + "/search"
            before = (await self.call(2, "POST", search + "/page", 200, json=query)).json()
            self.assertEqual(before["data"][0]["text"], "# Markdown old")
            self.assertFalse(before["page"]["stale_index"])
            await self.call(2, "GET", cite, 200)
            self.unavailable = True
            await self.call(2, "GET", cite, 503)
            self.unavailable = False
            # A transient download error with a valid version is not a deletion.
            with patch.object(type(app.state.source_reader), "read", new=AsyncMock()) as read:
                read.side_effect = httpx.HTTPStatusError(
                    "stream failed", request=httpx.Request("GET", "https://manager.invalid"),
                    response=httpx.Response(500),
                )
                await self.call(2, "GET", cite, 503)
                self.allowed.remove(2)
                await self.call(2, "GET", cite, 403)
                self.assertEqual(read.await_count, 2)
                self.allowed.add(2)
            stages = (("modify", b"# Markdown alt"), ("delete", None), ("recreate", b"# Markdown new"))
            for stage, content in stages:
                with self.subTest(stage=stage):
                    commit(content)
                    reads = self.reads
                    for url in (search, BASE + "/search"):
                        page = (await self.call(2, "POST", url + "/page", 200, json=query)).json()
                        self.assertEqual(page["data"], [])
                        self.assertTrue(page["page"]["stale_index"])
                        self.assertEqual((await self.call(2, "POST", url, 200, json=query)).json(), [])
                    self.assertEqual(self.reads, reads)
                    changed = await self.call(2, "GET", cite, 409)
                    self.assertEqual(changed.json()["error_code"], "source_version_changed")
                    if stage == "delete":
                        await self.call(1, "POST", conditional, 409)
                        reader = InternalSourceReader("https://system.invalid")
                        with patch.object(app.state, "source_reader", reader):
                            await self.call(2, "GET", cite, 409)
                        self.allowed.remove(2)
                        await self.call(2, "GET", cite, 403)
                        self.allowed.add(2)
            self.allowed.remove(2)
            await self.call(2, "GET", cite, 403)
            await self.call(2, "POST", search, 403, json=query)
            snapshot = RequestAccess.index_snapshot

            async def moved_between_probe_and_download(access, doc, source_format):
                commit(b"# Markdown raced")
                return await snapshot(access, doc, source_format)

            with patch.object(RequestAccess, "index_snapshot", moved_between_probe_and_download):
                await self.call(1, "POST", conditional, 409)
            listed = await self.call(1, "GET", self.library + "/documents", 200)
            self.assertEqual(listed.json()["data"][0]["generation"], link.json()["generation"])
            commit(b"# Markdown new")
            refresh = await self.call(1, "POST", conditional, 200)
            self.assertNotEqual(refresh.json(), link.json())
            await self.call(1, "POST", conditional, 409)
            await self.call(2, "GET", cite, 403)
            self.allowed.add(2)
            await self.call(2, "GET", cite, 409)
            current = path + "/text-generations/" + refresh.json()["generation"] + "/citations/0"
            self.assertEqual((await self.call(2, "GET", current, 200)).json()["text"], "# Markdown new")
            refreshed = (await self.call(2, "POST", search, 200, json=query)).json()
            self.assertEqual([hit["text"] for hit in refreshed], ["# Markdown new"])
            # An index migrated without a trusted Git version must be rebuilt
            # even if the original bytes match its previous digest.
            await self.db.execute("UPDATE pdf_generation SET git_blob=NULL WHERE generation=%s", (refresh.json()["generation"],))
            unbound = (await self.call(2, "POST", search + "/page", 200, json=query)).json()
            self.assertTrue(unbound["page"]["stale_index"])
            self.assertEqual(unbound["data"], [])
            base = path + "/text-generations/" + refresh.json()["generation"]
            rebound = await self.call(1, "POST", base + "/refresh?if_git_changed=true", 200)
            self.assertNotEqual(rebound.json(), refresh.json())
            self.assertEqual((await self.call(2, "POST", search, 200, json=query)).json()[0]["generation"], rebound.json()["generation"])
            await self.call(2, "GET", current, 409)
            current = path + "/text-generations/" + rebound.json()["generation"] + "/citations/0"
            await self.call(2, "GET", current, 200)
            for scope in (search, BASE + "/search"):
                result = await self.call(2, "POST", scope, 200, json={"query": "old"})
                self.assertEqual(result.json(), [])
            self.allowed.remove(2)
            await self.call(2, "GET", current, 403)
            await self.call(2, "GET", cite, 403)
            await self.call(2, "POST", search, 403, json=query)

    async def test_file_storage_markdown_uses_library_search_and_source_permissions(self):
        text_source = self.library + "/engines/4/items/9/text-link"
        link = await self.call(1, "POST", text_source, 201)
        generation = self.library + "/engines/4/items/9/text-generations/" + link.json()["generation"]

        await self.call(1, "PUT", self.library + "/readers/2", 204)
        self.allowed.add(2)
        hits = (await self.call(2, "POST", self.library + "/search", 200, json={"query": "Markdown"})).json()
        self.assertEqual(
            {(hit["engine_id"], hit["item_id"], hit["text"], hit["format"]) for hit in hits},
            {(4, 9, TEXT_DATA.decode(), "markdown")},
        )
        citation = await self.call(2, "GET", generation + "/citations/0", 200)
        self.assertEqual(citation.json()["text"], TEXT_DATA.decode())
        self.allowed.remove(2)
        denied = await self.call(2, "POST", self.library + "/search", 403, json={"query": "Markdown"})
        self.assertEqual(denied.json()["error_code"], "source_authorization_required")
        await self.call(2, "GET", generation + "/citations/0", 403)

    async def test_empty_candidates_skip_plaintext_and_recheck_source(self):
        await self.classic()
        await self.call(1, "POST", self.path, 201)
        self.index.clear()  # Active generation in PostgreSQL, no search candidates.
        query = {"query": "Monday"}
        before = self.reads
        with patch.object(Knowledge, "_parts", autospec=True, side_effect=Knowledge._parts) as load_parts:
            response = await self.call(1, "POST", self.path + "/search", 200, json=query)
            self.assertEqual(response.json(), [])
            self.assertEqual(self.reads - before, 2)
            self.revoke_on_search = True
            await self.call(1, "POST", self.path + "/search", 403, json=query)
            load_parts.assert_not_called()
        self.assertEqual(len(self.queries), 2)

    async def test_mode_switch_does_not_mix_embedding_spaces(self):
        await self.call(1, "POST", self.path, 201)
        query = {"query": "Friday"}
        await self.call(1, "POST", self.path + "/search", 200, json=query)
        self.assertIn("hybrid", self.queries[-1])
        self.assertIn("_vectors", next(iter(self.index.values())))
        await self.classic()
        hit = (await self.call(1, "POST", self.path + "/search", 200, json=query)).json()[0]
        self.assertNotIn("vector", self.queries[-1])
        self.assertEqual(hit["text"], "Friday")
        self.assertEqual(len(self.sent), 2)

    async def test_keyword_generation_remains_text_until_refresh(self):
        with patch.dict(os.environ):
            await self.classic()
            link = await self.call(1, "POST", self.path, 201)
        await self.enterAsyncContext(app.router.lifespan_context(app))
        app.state.parser = self.parse
        query = {"query": "Friday"}
        await self.call(1, "POST", self.path + "/search", 200, json=query)
        self.assertNotIn("hybrid", self.queries[-1])
        self.assertFalse(self.sent)
        await self.call(1, "POST", self.path + "/generations/" + link.json()["generation"] + "/refresh", 200)
        await self.call(1, "POST", self.path + "/search", 200, json=query)
        self.assertIn("hybrid", self.queries[-1])
        self.assertEqual(len(self.sent), 2)

    async def test_membership_source_and_revocation(self):
        link = await self.call(1, "POST", self.path, 201)
        generation = self.path + "/generations/" + link.json()["generation"]
        cite = generation + "/citations/0"
        query = {"query": "which day?"}
        reads = self.reads
        await self.call(2, "POST", self.path + "/search", 403, json=query)
        await self.call(1, "PUT", self.library + "/readers/2", 204)
        await self.call(2, "GET", cite, 403)
        self.assertEqual(self.reads, reads)
        self.allowed = {2}
        await self.call(2, "POST", generation + "/refresh", 403)
        await self.call(2, "DELETE", generation, 403)
        self.assertEqual((await self.call(2, "GET", cite, 200)).content, self.data)
        hit = (await self.call(2, "POST", self.path + "/search", 200, json=query)).json()[0]
        self.assertEqual((hit["text"], hit["page"]), ("Friday", 1))
        self.revoke_on_search = True
        await self.call(2, "POST", self.path + "/search", 403, json=query)
        await self.call(2, "GET", cite, 403)
        self.allowed.add(2)
        await self.call(1, "DELETE", self.library + "/readers/2", 204)
        await self.call(2, "GET", cite, 403)
        self.tenant = 2
        await self.call(1, "GET", cite, 403)
        self.tenant = 1
        await self.call(1, "DELETE", generation, 204)
        self.assertFalse(self.index)

    async def test_membership_must_exist_and_be_visible_to_maintainer(self):
        await self.call(1, "PUT", self.library + "/readers/999999", 403)
        self.permissions[1].remove("iam.tenant_membership.read")
        await self.call(1, "PUT", self.library + "/readers/2", 403)
        self.assertEqual(
            (await (await self.db.execute("SELECT count(*) FROM library_member")).fetchone())[0], 0
        )

    async def test_cleanup_retries_only_authorized_document(self):
        link = await self.call(1, "POST", self.path, 201)
        generation = self.path + "/generations/" + link.json()["generation"]
        with patch.object(app.state.index, "remove", side_effect=TimeoutError):
            await self.call(1, "DELETE", generation, 204)
        self.assertTrue(self.index)
        await self.call(2, "POST", self.path, 403)
        await self.call(1, "DELETE", generation.replace("/items/7/", "/items/8/"), 204)
        self.assertTrue(self.index)
        await self.call(1, "GET", generation + "/citations/0", 403)
        await self.call(1, "DELETE", generation, 204)
        self.assertFalse(self.index)

    async def test_retry_rechecks_before_second_model_request(self):
        self.revoke_on_retry = True
        await self.call(1, "POST", self.path, 403)
        self.assertEqual(self.sent, ["Friday"])
        self.assertFalse(self.index)

    async def test_lost_maintenance_before_embedding(self):
        self.lose_maintenance = True
        await self.call(1, "POST", self.path, 403)
        self.assertFalse(self.sent)
        self.assertFalse(self.index)

    async def test_conditional_pdf_refresh_cleans_retired_index_on_parser_failure(self):
        # Simulate the Git provider boundary for PDF. Markdown exercises
        # the same path against a real Git worktree.
        link = await self.call(1, "POST", self.path, 201)
        old = self.path + "/generations/" + link.json()["generation"]
        self.data = b"%PDF-1.4\nMonday"
        self.fail_parse = True
        with (
            patch.object(RequestAccess, "check_source_read", return_value="a" * 40),
            patch.object(RequestAccess, "index_snapshot", return_value=(self.data, "a" * 40)),
        ):
            await self.call(1, "POST", old + "/refresh?if_git_changed=true", 503)
        self.assertFalse(self.index)
        await self.call(1, "GET", old + "/citations/0", 403)

    async def test_refresh_only_current_generation(self):
        link = await self.call(1, "POST", self.path, 201)
        old = self.path + "/generations/" + link.json()["generation"]
        self.unavailable = True
        await self.call(1, "GET", old + "/citations/0", 503)
        self.unavailable = False
        self.data = b"%PDF-1.4\nMonday"
        changed = await self.call(1, "GET", old + "/citations/0", 409)
        self.assertEqual(changed.json()["error_code"], "source_version_changed")
        new = await self.call(1, "POST", old + "/refresh", 200)
        await self.call(1, "DELETE", old, 204)
        current = self.path + "/generations/" + new.json()["generation"]
        self.assertEqual((await self.call(1, "GET", current + "/citations/0", 200)).content, self.data)
        self.assertEqual(len(self.index), 1)

    async def test_refuse_identity_and_permission_overrides(self):
        self.assertEqual((await self.client.post(self.path)).status_code, 401)
        await self.call(1, "POST", BASE, 400, json={"name": "x", "tenant_id": 2})
        self.permissions[1] = {"meta.catalog.read"}
        await self.call(1, "POST", self.path, 403)
        await self.call(1, "POST", BASE, 403, json={"name": "forbidden"})
        self.assertEqual(self.reads, 0)
