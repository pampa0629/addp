import unittest
from unittest.mock import AsyncMock
from contextlib import asynccontextmanager
from types import SimpleNamespace
from uuid import UUID

from psycopg.pq import TransactionStatus
from addp_common.auth import AuthorizationContext
from flow import Document, Knowledge
from main import DocumentSummary, LibraryPassage, app


class _Result:
    def __init__(self, row=None, rows=(), rowcount=1):
        self._row = row
        self._rows = rows
        self.rowcount = rowcount

    async def fetchone(self):
        return self._row

    async def fetchall(self):
        return list(self._rows)


class _Database:
    autocommit = True
    info = SimpleNamespace(transaction_status=TransactionStatus.IDLE)

    def __init__(self):
        self.row = None
        self.parts = None

    @asynccontextmanager
    async def transaction(self):
        yield self

    async def execute(self, statement, params=()):
        if statement.startswith("INSERT INTO knowledge_index_delivery"):
            return _Result(rowcount=1)
        if statement.startswith("SELECT generation FROM pdf_generation") and "index_write_unknown" in statement:
            return _Result(rows=())
        if statement.startswith("INSERT INTO pdf_generation"):
            *key, generation, digest, source_format, profile, git_blob, git_link, predecessor = params
            self.row = {
                "key": tuple(key),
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
        if statement.startswith("UPDATE pdf_generation SET state='active'"):
            model_version, deployment, parts, generation = params
            self.row.update(
                state="active",
                model_version=model_version,
                deployment=deployment,
                parts=getattr(parts, "obj", parts),
            )
            return _Result(rowcount=1)
        if statement.startswith("UPDATE pdf_generation SET writer_open=false"):
            self.row["writer_open"] = False
            return _Result(rowcount=1)
        if statement.startswith("INSERT INTO knowledge_generation_protection"):
            return _Result(rowcount=1)
        if statement.startswith("SELECT generation,digest,source_format,profile,model_version,deployment"):
            if self.row and self.row["state"] == "active":
                return _Result(
                    (
                        self.row["generation"], self.row["digest"], self.row["source_format"],
                        self.row["profile"], self.row["model_version"], self.row["deployment"],
                    )
                )
            return _Result()
        if statement.startswith("SELECT parts FROM pdf_generation"):
            if self.row and self.row["state"] == "active":
                return _Result((self.row["parts"],))
            return _Result()
        if statement.startswith("SELECT 1 FROM pdf_generation"):
            return _Result((1,) if self.row and self.row["state"] == params[5] else None)
        if statement.startswith("SELECT generation FROM pdf_generation"):
            return _Result(rows=())
        raise AssertionError(statement)


class _Access:
    def __init__(self, data=b"first line\n\nsecond line\n"):
        self.user = AuthorizationContext(principal_id=11, tenant_id=1, tenant_membership_id=21)
        self.data = data
        self.digest = __import__("hashlib").sha256(data).hexdigest()
        self.revoked = False
        self.library_revoked = False

    async def current_digest(self, doc, operation):
        raise AssertionError("PDF digest path used for a text generation")

    async def current_digest_for(self, doc, operation, allowed_formats):
        if self.revoked:
            raise PermissionError("source revoked")
        if tuple(allowed_formats) != ("text",):
            raise AssertionError(allowed_formats)
        return self.digest

    async def read_for(self, doc, operation, allowed_formats):
        if self.revoked:
            raise PermissionError("source revoked")
        return self.data

    async def text_format(self, doc):
        return "text"

    async def index_snapshot(self, doc, source_format):
        return await self.read_for(doc, "index", (source_format,)), None

    async def lock_publication(self, db, doc):
        await self.require_library(doc, "index")

    async def require_library(self, doc, operation):
        if self.library_revoked:
            raise PermissionError("library revoked")


class _Index:
    def __init__(self):
        self.generation = None

    endpoint_hash = "a" * 64

    async def write(self, doc, generation, parts, vectors, *, submitted):
        self.generation = generation
        self.parts = parts

    async def search(self, doc, generation, query, vector):
        return [f"{generation.hex}_0"] if query else []

    async def remove(self, generation):
        return None


class _ProtectedAccess(_Access):
    def __init__(self, data=b"first line\n\nsecond line\n"):
        super().__init__(data)
        self.protection = SimpleNamespace(enabled=True, sync=AsyncMock())
        self.protect_actions = []
        self.last_protection_metadata = None

    async def require_protected_generation(self, doc, generation):
        return None

    async def protect_parts(self, doc, parts, action, parser_version, normalization_profile):
        self.protect_actions.append(action)
        self.last_protection_metadata = {
            "text_snapshot_hash": "sha256:synthetic",
            "parser_version": parser_version,
            "normalization_profile": normalization_profile,
            "projection_id": "projection-1",
            "protection_revision": "revision-1",
        }
        return [dict(part, text=part["text"].replace("first", "masked")) for part in parts]


class TestTextGenerationContract(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        self.db = _Database()
        self.access = _Access()
        self.index = _Index()
        self.service = Knowledge(self.db, None, None, "", self.index)
        self.doc = Document(1, 2, 4, 7)

    async def test_text_link_search_and_citation_use_line_locations(self):
        generation = await self.service.link_text(self.access, self.doc, "text")
        self.assertIsInstance(generation, UUID)
        hits = await self.service.search(self.access, self.doc, "first", allowed_formats=("text",))
        self.assertEqual(len(hits), 1)
        self.assertEqual(hits[0].location["line_start"], 1)
        self.assertEqual(hits[0].page, None)

        text, location = await self.service.open_text(self.access, hits[0].citation)
        self.assertEqual(text, "first line")
        self.assertEqual((location["line_start"], location["line_end"]), (1, 1))

    async def test_revoked_source_blocks_search_and_old_citation(self):
        generation = await self.service.link_text(self.access, self.doc, "text")
        hits = await self.service.search(self.access, self.doc, "first", allowed_formats=("text",))
        self.access.revoked = True
        self.assertEqual(await self.service.search(self.access, self.doc, "first", allowed_formats=("text",)), [])
        with self.assertRaises(PermissionError):
            await self.service.open_text(self.access, hits[0].citation)

    async def test_projection_withdrawn_after_loading_blocks_single_search_and_text_citation(self):
        access = _ProtectedAccess()
        await self.service.link_text(access, self.doc, "text")
        access.protection.sync.assert_awaited_once_with(self.doc.tenant)
        hits = await self.service.search(access, self.doc, "first", allowed_formats=("text",))
        for operation in ("search", "citation"):
            with self.subTest(operation=operation):
                access.require_protected_generation = AsyncMock(side_effect=[None, PermissionError("released")])
                with self.assertRaisesRegex(PermissionError, "released"):
                    if operation == "search":
                        await self.service.search(access, self.doc, "first", allowed_formats=("text",))
                    else:
                        await self.service.open_text(access, hits[0].citation)

    async def test_protected_text_citation_reapplies_read_projection(self):
        self.access = _ProtectedAccess()
        self.service = Knowledge(self.db, None, None, "", self.index)
        await self.service.link_text(self.access, self.doc, "text")
        hits = await self.service.search(self.access, self.doc, "first", allowed_formats=("text",))

        # Simulate an old or differently-protected indexed payload.  The read
        # path must derive the current protected citation from the source.
        self.db.row["parts"][0]["text"] = "unprotected indexed text"
        text, _ = await self.service.open_text(self.access, hits[0].citation)

        self.assertEqual(text, "masked line")
        self.assertEqual(self.access.protect_actions, ["index", "read"])


class TestTextHTTPContract(unittest.TestCase):
    def test_public_text_routes_and_response_fields_are_declared(self):
        routes = {
            (route.path, method)
            for route in app.routes
            for method in getattr(route, "methods", ())
        }
        prefix = "/api/v1/knowledge/libraries/{library}/engines/{engine}/items/{item}"
        self.assertIn((prefix + "/text-link", "POST"), routes)
        self.assertIn((prefix + "/text-search", "POST"), routes)
        self.assertIn((prefix + "/text-generations/{generation}/refresh", "POST"), routes)
        self.assertIn((prefix + "/text-generations/{generation}/citations/{part}", "GET"), routes)
        self.assertIn((prefix + "/text-generations/{generation}", "DELETE"), routes)

        document = DocumentSummary(
            engine_id=4,
            item_id=9,
            name="manual.md",
            locator="addp://engine/4/path/manual.md?type=object&item_id=9",
            format="markdown",
            status="active",
        )
        self.assertEqual(document.format, "markdown")
        passage = LibraryPassage(
            generation=UUID("2f7b2c3d-4e5f-4678-9abc-def012345678"),
            part=0,
            text="line",
            engine_id=4,
            item_id=9,
            format="text",
            line_start=1,
            line_end=1,
        )
        self.assertEqual((passage.format, passage.line_start, passage.line_end), ("text", 1, 1))


if __name__ == "__main__":
    unittest.main()
