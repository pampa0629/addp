"""Search filters narrow candidate discovery without replacing access checks."""

import unittest
from uuid import UUID, uuid4

from addp_common.auth import AuthorizationContext
from flow import Knowledge


class _Result:
    def __init__(self, row=None, rows=()):
        self.row = row
        self.rows = list(rows)

    async def fetchone(self):
        return self.row

    async def fetchall(self):
        return self.rows


class _Database:
    autocommit = True

    def __init__(self, generation, source_format="pdf"):
        self.generation = generation
        self.source_format = source_format
        self.statements = []
        self.parameters = []

    async def execute(self, statement, params=()):
        self.statements.append(statement)
        self.parameters.append(params)
        if statement.startswith("SELECT generation,engine,item,digest,source_format FROM pdf_generation"):
            requested = {value for value in params if isinstance(value, UUID)}
            if self.generation not in requested:
                return _Result(rows=())
            return _Result(rows=((self.generation, 4, 7, "a" * 64, self.source_format),))
        if statement.startswith("SELECT parts FROM pdf_generation"):
            return _Result(([{"text": "filtered passage", "location": {"page": 1}}],))
        if statement.startswith("SELECT 1 FROM pdf_generation"):
            return _Result((1,))
        raise AssertionError(statement)


class _Index:
    def __init__(self, generation):
        self.generation = generation
        self.calls = []

    async def search_library(self, tenant, library, query, limit=20, offset=0):
        self.calls.append((tenant, library, query, limit, offset))
        return [f"{self.generation.hex}_0"] if offset == 0 else []


class _Access:
    def __init__(self):
        self.user = AuthorizationContext(principal_id=11, tenant_id=1, tenant_membership_id=21)

    async def require_library(self, doc, operation):
        return None

    async def authorize_document(self, doc, allowed_formats):
        return next(iter(allowed_formats))

    async def check_source_read(self, doc, source_format):
        return None


class TestSearchFilter(unittest.IsolatedAsyncioTestCase):
    async def test_format_filter_is_applied_before_parts_are_loaded(self):
        generation = uuid4()
        db = _Database(generation, "markdown")
        service = Knowledge(db, None, None, "", _Index(generation))

        hits = await service.search_library(
            _Access(), 1, 9, "query", source_format="markdown", status="active"
        )

        self.assertEqual([hit.text for hit in hits], ["filtered passage"])
        statement = db.statements[0]
        self.assertIn("source_format=%s", statement)
        self.assertIn("active", statement)
        self.assertEqual(db.parameters[0][-1], "markdown")

    async def test_directory_filter_uses_the_library_binding_table(self):
        generation = uuid4()
        db = _Database(generation)
        service = Knowledge(db, None, None, "", _Index(generation))

        hits = await service.search_library(_Access(), 1, 9, "query", directory=12)

        self.assertEqual(len(hits), 1)
        statement = db.statements[0]
        self.assertIn("library_document_directory", statement)
        self.assertIn("b.directory=%s", statement)
        self.assertEqual(db.parameters[0][-1], 12)

    async def test_directory_filter_is_rejected_for_tenant_scope(self):
        generation = uuid4()
        db = _Database(generation)
        service = Knowledge(db, None, None, "", _Index(generation))

        with self.assertRaises(ValueError):
            await service.search_tenant(_Access(), 1, "query", directory=12)

    async def test_invalid_format_and_status_fail_before_index_search(self):
        generation = uuid4()
        index = _Index(generation)
        service = Knowledge(_Database(generation), None, None, "", index)
        access = _Access()

        with self.assertRaises(ValueError):
            await service.search_library(access, 1, 9, "query", source_format="docx")
        with self.assertRaises(ValueError):
            await service.search_library(access, 1, 9, "query", status="building")
        self.assertEqual(index.calls, [])


if __name__ == "__main__":
    unittest.main()
