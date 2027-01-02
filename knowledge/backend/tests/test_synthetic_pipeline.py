"""Synthetic cross-layer contract for source admission, publication and withdrawal.

This test deliberately uses a mocked System source-stream response and in-memory
database/index doubles. It proves the request and generation contracts without
starting shared services or reading a business object.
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


PDF = b"%PDF-1.7\nsynthetic knowledge"
LOCATOR = "addp://engine/4/path/bucket/doc.pdf?type=object&item_id=7"
STORAGE_REF = "bucket/doc.pdf"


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
            model_version, deployment, parts, generation = params[0], params[1], params[2], params[3]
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
                row["state"] = "retired"
            return _Result(rowcount=1)
        if statement.startswith("SELECT generation,digest,source_format,profile,model_version,deployment"):
            key = params
            for row in self.rows.values():
                if row["key"] == key and row["state"] == "active":
                    return _Result(
                        (
                            row["generation"], row["digest"], row["source_format"], row["profile"],
                            row["model_version"], row["deployment"]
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
        if statement.startswith("SELECT generation,engine,item,git_blob,source_format FROM pdf_generation"):
            tenant, library, *requested = params
            requested = {value for value in requested if isinstance(value, UUID)}
            format_filter = params[-1] if "source_format=%s" in statement else None
            return _Result(
                rows=tuple(
                    (row["generation"], row["key"][2], row["key"][3], row["git_blob"], row["source_format"])
                    for row in self.rows.values()
                    if row["key"][:2] == (tenant, library)
                    and row["state"] == "active"
                    and (not requested or row["generation"] in requested)
                    and (format_filter is None or row["source_format"] == format_filter)
                )
            )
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
        raise AssertionError(f"unexpected SQL in synthetic contract: {statement}")


class _MemoryIndex:
    dimensions = 0

    def __init__(self):
        self.documents = {}
        self.doc_keys = {}
        self.vectors = {}
        self.removed = []
        self.search_result = None

    endpoint_hash = "a" * 64

    async def write(self, doc, generation, parts, vectors, *, submitted):
        self.documents[generation] = [f"{generation.hex}_{i}" for i in range(len(parts))]
        self.doc_keys[generation] = (doc.tenant, doc.library)
        self.vectors[generation] = vectors

    async def search(self, doc, generation, query, vector):
        if self.search_result is not None:
            return list(self.search_result)
        return list(self.documents.get(generation, ())) if query else []

    async def remove(self, generation):
        self.removed.append(generation)
        self.documents.pop(generation, None)
        self.doc_keys.pop(generation, None)

    async def search_library(self, tenant, library, query, limit=20, offset=0):
        if not query:
            return []
        return [
            candidate
            for generation, candidates in self.documents.items()
            if self.doc_keys.get(generation) == (tenant, library)
            for candidate in candidates
        ]


class _Access:
    def __init__(self, reader):
        self.reader = reader
        self.digest = hashlib.sha256(PDF).hexdigest()
        self.revoked = False
        self.user = AuthorizationContext(principal_id=11, tenant_id=1, tenant_membership_id=21)

    async def index_snapshot(self, doc, source_format):
        return await self.read(doc, "index"), None

    async def lock_publication(self, db, doc):
        await self.require_library(doc, "index")

    async def require_library(self, doc, operation):
        return None

    async def authorize_document(self, doc, allowed_formats):
        if self.revoked:
            raise PermissionError("source revoked")
        return "pdf"

    async def check_source_read(self, doc, source_format):
        if self.revoked:
            raise PermissionError("source revoked")

    async def current_digest(self, doc, operation):
        if self.revoked:
            raise PermissionError("source revoked")
        return self.digest

    async def read(self, doc, operation="read"):
        if self.revoked:
            raise PermissionError("source revoked")
        return await self.reader.read(token="synthetic-user", locator=LOCATOR, storage_ref=STORAGE_REF, source_format="pdf")

    async def require_unlink(self, doc):
        return None


class TestSyntheticPipeline(unittest.IsolatedAsyncioTestCase):
    async def test_source_to_generation_to_search_and_revoke(self):
        seen = []

        def remote(request):
            seen.append((request.url.path, request.headers["authorization"]))
            return httpx.Response(200, headers={"content-length": str(len(PDF))}, content=PDF)

        with patch.object(
            httpx.AsyncHTTPTransport,
            "handle_async_request",
            new=httpx.MockTransport(remote).handle_async_request,
        ):
            reader = InternalSourceReader("https://system.invalid")
            access = _Access(reader)
            db = _MemoryDatabase()
            index = _MemoryIndex()
            doc = Document(1, 9, 4, 7)

            async def parser(check, read, digest):
                await check()
                content = await read()
                self.assertEqual(hashlib.sha256(content).hexdigest(), digest)
                return [
                    {
                        "text": content.decode().splitlines()[-1],
                        "location": {
                            "type": "pdf",
                            "page": 1,
                            "bbox": [0, 0, 1, 1],
                            "source_hash": digest,
                        },
                    }
                ]

            knowledge = Knowledge(db, parser, None, "", index)
            self.assertIsNone(knowledge.inference)
            self.assertEqual(knowledge.profile, "")
            generation = await knowledge.link(access, doc)
            self.assertIsInstance(generation, UUID)
            self.assertEqual(len(index.documents[generation]), 1)
            self.assertIsNone(index.vectors[generation])

            hits = await knowledge.search(access, doc, "synthetic")
            self.assertEqual(len(hits), 1)
            self.assertEqual(hits[0].citation.generation, generation)
            self.assertEqual(hits[0].text, "synthetic knowledge")
            self.assertEqual(seen, [("/api/v1/system/knowledge/source-stream", "Bearer synthetic-user")])

            # Withdrawal must clear the external index before a later search can
            # observe a stale generation. This remains a synthetic source only.
            await knowledge.unlink(access, doc, generation)
            await knowledge.collect(doc)
            self.assertEqual(index.removed, [generation])
            self.assertEqual(await knowledge.search(access, doc, "synthetic"), [])
            self.assertEqual(seen, [("/api/v1/system/knowledge/source-stream", "Bearer synthetic-user")])

            access.revoked = True
            self.assertEqual(await knowledge.search(access, doc, "synthetic"), [])

    async def test_library_search_uses_keyword_index_without_inference(self):
        seen = []

        def remote(request):
            seen.append(request.url.path)
            return httpx.Response(200, headers={"content-length": str(len(PDF))}, content=PDF)

        with patch.object(
            httpx.AsyncHTTPTransport,
            "handle_async_request",
            new=httpx.MockTransport(remote).handle_async_request,
        ):
            reader = InternalSourceReader("https://system.invalid")
            access = _Access(reader)
            db = _MemoryDatabase()
            index = _MemoryIndex()

            async def parser(check, read, digest):
                await check()
                content = await read()
                return [{
                    "text": content.decode().splitlines()[-1],
                    "location": {
                        "type": "pdf",
                        "page": 1,
                        "bbox": [0, 0, 1, 1],
                        "source_hash": digest,
                    },
                }]

            knowledge = Knowledge(db, parser, None, "", index)
            first = await knowledge.link(access, Document(1, 9, 4, 7))
            second = await knowledge.link(access, Document(1, 9, 4, 8))

            self.assertIsNone(knowledge.inference)
            # Keep both generations in the index, but make the second one a
            # different canonical source format. The SQL generation filter
            # must remove it before indexed parts are loaded.
            db.rows[second]["source_format"] = "markdown"
            hits = await knowledge.search_library(access, 1, 9, "synthetic", source_format="pdf")

            self.assertEqual(
                {(hit.citation.document.item, hit.citation.generation) for hit in hits},
                {(7, first)},
            )
            self.assertEqual([hit.text for hit in hits], ["synthetic knowledge"])
            # A library search is scoped to every active generation in the
            # library, while a withdrawn source must fail closed before any
            # indexed plaintext is delivered. It must not reopen the source
            # object merely to perform this request-bound permission check.
            self.assertEqual(
                seen,
                [
                    "/api/v1/system/knowledge/source-stream",
                    "/api/v1/system/knowledge/source-stream",
                ],
            )
            access.revoked = True
            self.assertEqual(
                await knowledge.search_library(access, 1, 9, "synthetic", source_format="pdf"),
                [],
            )
            self.assertEqual(
                seen,
                [
                    "/api/v1/system/knowledge/source-stream",
                    "/api/v1/system/knowledge/source-stream",
                ],
            )

    async def test_search_rejects_unbound_candidate_before_loading_plaintext(self):
        seen = []

        def remote(request):
            seen.append(request.url.path)
            return httpx.Response(200, headers={"content-length": str(len(PDF))}, content=PDF)

        with patch.object(
            httpx.AsyncHTTPTransport,
            "handle_async_request",
            new=httpx.MockTransport(remote).handle_async_request,
        ):
            reader = InternalSourceReader("https://system.invalid")
            access = _Access(reader)
            db = _MemoryDatabase()
            index = _MemoryIndex()
            doc = Document(1, 9, 4, 7)

            async def parser(check, read, digest):
                await check()
                content = await read()
                return [
                    {
                        "text": content.decode().splitlines()[-1],
                        "location": {
                            "type": "pdf",
                            "page": 1,
                            "bbox": [0, 0, 1, 1],
                            "source_hash": digest,
                        },
                    }
                ]

            knowledge = Knowledge(db, parser, None, "", index)
            await knowledge.link(access, doc)
            reads_before_search = len(seen)
            index.search_result = ["unrelated-generation_0"]

            with self.assertRaises(PermissionError):
                await knowledge.search(access, doc, "synthetic")

            # The current digest check is represented by the synthetic access
            # object without opening the source. An unbound candidate must
            # still fail before active parts or source content are loaded.
            self.assertEqual(len(seen), reads_before_search)
