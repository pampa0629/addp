"""Synthetic lifecycle contract for Knowledge generations.

The tests exercise the existing ``pdf_generation`` state transitions with an
in-memory database and index.  They intentionally avoid PostgreSQL, Reader,
Inference and business storage so that late writes, retry behavior and cleanup
remain deterministic.
"""

import hashlib
import unittest
from contextlib import asynccontextmanager
from unittest.mock import patch
from types import SimpleNamespace
from uuid import UUID

import httpx
from psycopg.pq import TransactionStatus
from addp_common.auth import AuthorizationContext

from flow import Document, Knowledge
from source import InternalSourceReader


PDF = b"%PDF-1.7\nlifecycle contract"
LOCATOR = "addp://engine/4/path/bucket/lifecycle.pdf?type=object&item_id=7"
STORAGE_REF = "bucket/lifecycle.pdf"


class _Result:
    def __init__(self, row=None, rows=(), rowcount=0):
        self._row = row
        self._rows = rows
        self.rowcount = rowcount

    async def fetchone(self):
        return self._row

    async def fetchall(self):
        return list(self._rows)


class _MemoryDatabase:
    autocommit = True
    info = SimpleNamespace(transaction_status=TransactionStatus.IDLE)

    def __init__(self):
        self.rows = {}

    @asynccontextmanager
    async def transaction(self):
        yield self

    def retire_building(self):
        for row in self.rows.values():
            if row["state"] == "building":
                row["state"] = "retired"
                row["parts"] = None

    async def execute(self, statement, params=()):
        if statement.startswith("INSERT INTO knowledge_index_delivery"):
            return _Result(rowcount=1)
        if statement.startswith("SELECT generation FROM pdf_generation") and "index_write_unknown" in statement:
            return _Result(rows=())
        if statement.startswith("INSERT INTO pdf_generation"):
            tenant, library, engine, item, generation, digest, source_format, profile, git_blob, git_link, predecessor = params
            self.rows[generation] = {
                "key": (tenant, library, engine, item),
                "generation": generation,
                "digest": digest,
                "source_format": source_format,
                "git_blob": git_blob,
                "git_link": git_link,
                "git_predecessor": predecessor,
                "profile": profile,
                "model_version": None,
                "deployment": None,
                "state": "building",
                "parts": None,
                "writer_open": True,
                "failure_code": None,
            }
            return _Result(rowcount=1)

        if statement.startswith("UPDATE pdf_generation SET state='retired',parts=NULL"):
            generation = params[-1]
            row = self.rows.get(generation)
            if row and row["state"] == "active":
                row["state"] = "retired"
                row["parts"] = None
                return _Result(rowcount=1)
            return _Result(rowcount=0)

        if statement.startswith("UPDATE pdf_generation SET state='active'"):
            model_version, deployment, parts, generation = params[:4]
            parts = getattr(parts, "obj", parts)
            row = self.rows[generation]
            if row["state"] != "building":
                return _Result(rowcount=0)
            row.update(state="active", model_version=model_version, deployment=deployment, parts=parts)
            return _Result(rowcount=1)

        if statement.startswith("UPDATE pdf_generation SET writer_open=false"):
            generation = params[0]
            row = self.rows[generation]
            row["writer_open"] = False
            if row["state"] == "building":
                row["state"] = "failed"
                row["failure_code"] = row["failure_code"] or "publication_failed"
            return _Result(rowcount=1)

        if statement.startswith("SELECT generation,digest,source_format,profile,model_version,deployment"):
            key = params
            for row in self.rows.values():
                if row["key"] == key and row["state"] == "active":
                    return _Result(
                        (
                            row["generation"],
                            row["digest"],
                            row["source_format"],
                            row["profile"],
                            row["model_version"],
                            row["deployment"],
                        )
                    )
            return _Result()

        if statement.startswith("SELECT parts FROM pdf_generation"):
            key = params[:4]
            generation = params[4]
            row = self.rows.get(generation)
            if row and row["key"] == key and row["state"] == "active":
                return _Result((row["parts"],))
            return _Result()

        if statement.startswith("SELECT 1 FROM pdf_generation"):
            key = params[:4]
            generation, state = params[4], params[5]
            row = self.rows.get(generation)
            if row and row["key"] == key and row["state"] == state:
                return _Result((1,))
            return _Result()

        if statement.startswith("SELECT generation FROM pdf_generation"):
            key = params
            return _Result(
                rows=tuple(
                    (generation,)
                    for generation, row in self.rows.items()
                    if row["key"] == key and row["state"] in {"failed", "retired"} and not row["writer_open"]
                )
            )

        if statement.startswith("DELETE FROM pdf_generation"):
            generation = params[0]
            row = self.rows.get(generation)
            if row and row["state"] == "retired":
                del self.rows[generation]
            return _Result(rowcount=1 if row else 0)

        raise AssertionError(f"unexpected SQL in lifecycle contract: {statement}")


class _MemoryIndex:
    dimensions = 0

    def __init__(self, db, *, retire_after_write=False):
        self.db = db
        self.retire_after_write = retire_after_write
        self.documents = {}
        self.removed = []

    endpoint_hash = "a" * 64

    async def write(self, doc, generation, parts, vectors, *, submitted):
        self.documents[generation] = [f"{generation.hex}_{i}" for i in range(len(parts))]
        if self.retire_after_write:
            self.db.retire_building()

    async def search(self, doc, generation, query, vector):
        return list(self.documents.get(generation, ())) if query else []

    async def search_library(self, tenant, library, query, limit=20, offset=0):
        return []

    async def remove(self, generation):
        self.removed.append(generation)
        self.documents.pop(generation, None)


class _Access:
    def __init__(self, reader):
        self.reader = reader
        self.digest = hashlib.sha256(PDF).hexdigest()
        self.read_calls = 0
        self.user = AuthorizationContext(principal_id=11, tenant_id=1, tenant_membership_id=21)

    async def index_snapshot(self, doc, source_format):
        return await self.read(doc, "index"), None

    async def lock_publication(self, db, doc):
        await self.require_library(doc, "index")

    async def require_library(self, doc, operation):
        return None

    async def current_digest(self, doc, operation):
        return self.digest

    async def read(self, doc, operation="read"):
        self.read_calls += 1
        return await self.reader.read(
            token="synthetic-user", locator=LOCATOR, storage_ref=STORAGE_REF, source_format="pdf"
        )

    async def require_unlink(self, doc):
        return None


class TestGenerationLifecycleContract(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.db = _MemoryDatabase()
        self.doc = Document(1, 9, 4, 7)
        self.reader = InternalSourceReader("https://system.invalid")
        self.access = _Access(self.reader)
        self.parser_failed = False

    def parser(self, check, read, digest):
        async def parse():
            await check()
            if self.parser_failed:
                raise ValueError("synthetic parser failure")
            data = await read()
            self.assertEqual(hashlib.sha256(data).hexdigest(), digest)
            return [
                {
                    "text": "lifecycle contract",
                    "location": {
                        "type": "pdf",
                        "page": 1,
                        "bbox": [0, 0, 1, 1],
                        "source_hash": digest,
                    },
                }
            ]

        return parse()

    async def _link(self, index):
        async def parser(check, read, digest):
            return await self.parser(check, read, digest)

        return await Knowledge(self.db, parser, None, "", index).link(self.access, self.doc)

    def _reader_transport(self):
        def remote(request):
            return httpx.Response(200, headers={"content-length": str(len(PDF))}, content=PDF)

        return patch.object(
            httpx.AsyncHTTPTransport,
            "handle_async_request",
            new=httpx.MockTransport(remote).handle_async_request,
        )

    async def test_parser_reuses_one_authorized_source_snapshot(self):
        index = _MemoryIndex(self.db)

        async def parser(check, read, digest):
            await check()
            first = await read()
            second = await read()
            self.assertEqual(first, second)
            self.assertEqual(hashlib.sha256(first).hexdigest(), digest)
            return [
                {
                    "text": "single source snapshot",
                    "location": {
                        "type": "pdf",
                        "page": 1,
                        "bbox": [0, 0, 1, 1],
                        "source_hash": digest,
                    },
                }
            ]

        with self._reader_transport():
            await Knowledge(self.db, parser, None, "", index).link(self.access, self.doc)
        self.assertEqual(self.access.read_calls, 1)

    async def test_failed_generation_is_retained_and_retry_publishes_new_active_generation(self):
        index = _MemoryIndex(self.db)
        with self._reader_transport():
            self.parser_failed = True
            with self.assertRaises(ValueError):
                await self._link(index)

            failed = next(iter(self.db.rows.values()))
            self.assertEqual(
                (failed["state"], failed["failure_code"], failed["writer_open"]),
                ("failed", "publication_failed", False),
            )

            self.parser_failed = False
            retried = await self._link(index)
        states = sorted(row["state"] for row in self.db.rows.values())
        self.assertEqual(states, ["active", "failed"])
        self.assertNotEqual(retried, failed["generation"])
        self.assertEqual(list(index.documents), [retried])

    async def test_late_index_receipt_cannot_revive_retired_generation(self):
        index = _MemoryIndex(self.db, retire_after_write=True)
        with self._reader_transport(), self.assertRaises(PermissionError):
            await self._link(index)

        row = next(iter(self.db.rows.values()))
        self.assertEqual((row["state"], row["writer_open"]), ("retired", False))
        self.assertEqual(len(index.documents), 1)

        knowledge = Knowledge(self.db, self.parser, None, "", index)
        await knowledge.collect(self.doc)
        await knowledge.collect(self.doc)
        self.assertEqual(index.removed, [row["generation"]])
        self.assertEqual(self.db.rows, {})

    async def test_page_only_pdf_locator_is_published_without_fabricating_bbox(self):
        index = _MemoryIndex(self.db)

        async def page_only_parser(check, read, digest):
            await check()
            data = await read()
            self.assertEqual(hashlib.sha256(data).hexdigest(), digest)
            return [
                {
                    "text": "page-only citation",
                    "location": {"type": "pdf", "page": 1, "source_hash": digest},
                }
            ]

        with self._reader_transport():
            generation = await Knowledge(self.db, page_only_parser, None, "", index).link(
                self.access, self.doc
            )

        row = self.db.rows[generation]
        self.assertEqual(row["state"], "active")
        self.assertNotIn("bbox", row["parts"][0]["location"])
        hits = await Knowledge(self.db, page_only_parser, None, "", index).search(
            self.access, self.doc, "query"
        )
        self.assertEqual(hits[0].page, 1)
        self.assertIsNone(hits[0].bbox)

    async def test_replacement_requires_current_active_generation(self):
        index = _MemoryIndex(self.db)
        with self._reader_transport():
            current = await self._link(index)
        await Knowledge(self.db, self.parser, None, "", index).unlink(self.access, self.doc, current)

        with self._reader_transport(), self.assertRaises(PermissionError):
            await Knowledge(self.db, self.parser, None, "", index).link(
                self.access, self.doc, replacing=current
            )
        self.assertEqual(self.db.rows[current]["state"], "retired")


if __name__ == "__main__":
    unittest.main()
