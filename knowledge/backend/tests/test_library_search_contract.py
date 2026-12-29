"""Library search keeps source checks ahead of plaintext loading.

These tests use only in-memory doubles. They protect the request-bound access
boundary without starting services or reading a business object.
"""

import unittest
from uuid import uuid4

from addp_common.auth import AuthorizationContext
from flow import Knowledge


class _Result:
    def __init__(self, row=None, rows=()):
        self._row = row
        self._rows = rows

    async def fetchone(self):
        return self._row

    async def fetchall(self):
        return list(self._rows)


class _Database:
    autocommit = True

    def __init__(self, generation, document_parts):
        self.generation = generation
        self.document_parts = document_parts
        self.statements = []

    async def execute(self, statement, params=()):
        self.statements.append(statement)
        if statement.startswith("SELECT generation,engine,item,digest,source_format FROM pdf_generation"):
            return _Result(rows=((self.generation, 4, 7, "a" * 64, "pdf"),))
        if statement.startswith("SELECT parts FROM pdf_generation"):
            return _Result((self.document_parts,))
        if statement.startswith("SELECT 1 FROM pdf_generation"):
            return _Result((1,))
        raise AssertionError(f"unexpected SQL: {statement}")


class _Index:
    def __init__(self, candidates):
        self.candidates = candidates

    async def search_library(self, tenant, library, query):
        return list(self.candidates)


class _Access:
    def __init__(self, digest, fail_after=None):
        self.user = AuthorizationContext(principal_id=11, tenant_id=1, tenant_membership_id=21)
        self.digest = digest
        self.calls = 0
        self.fail_after = fail_after

    async def authorize_document(self, doc, allowed_formats):
        self.calls += 1
        if self.fail_after is not None and self.calls > self.fail_after:
            raise PermissionError("source revoked")
        return "pdf"

    async def current_digest(self, doc, operation):
        self.calls += 1
        if self.fail_after is not None and self.calls > self.fail_after:
            raise PermissionError("source revoked")
        return self.digest

    async def require_library(self, doc, operation):
        return None


def _parts():
    return [{"text": "protected text", "location": {"page": 1, "bbox": [0, 0, 1, 1]}}]


class TestLibrarySearchContract(unittest.IsolatedAsyncioTestCase):
    async def test_no_candidates_does_not_load_plaintext_parts(self):
        generation = uuid4()
        db = _Database(generation, _parts())
        index = _Index([])
        access = _Access("a" * 64)

        hits = await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "missing")

        self.assertEqual(hits, [])
        self.assertEqual(access.calls, 0)
        self.assertFalse(any(statement.startswith("SELECT parts FROM") for statement in db.statements))

    async def test_revoked_candidate_is_rejected_before_parts_load(self):
        generation = uuid4()
        db = _Database(generation, _parts())
        index = _Index([f"{generation.hex}_0"])
        access = _Access("a" * 64, fail_after=0)

        hits = await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "query")

        self.assertEqual(hits, [])
        self.assertEqual(access.calls, 1)
        self.assertFalse(any(statement.startswith("SELECT parts FROM") for statement in db.statements))

    async def test_revocation_after_parts_load_filters_delivery(self):
        generation = uuid4()
        db = _Database(generation, _parts())
        index = _Index([f"{generation.hex}_0"])
        access = _Access("a" * 64, fail_after=1)

        hits = await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "query")

        self.assertEqual(hits, [])
        self.assertEqual(access.calls, 2)
        self.assertEqual(sum(statement.startswith("SELECT parts FROM") for statement in db.statements), 1)

    async def test_authorized_candidate_loads_parts_once(self):
        generation = uuid4()
        db = _Database(generation, _parts())
        index = _Index([f"{generation.hex}_0"])
        access = _Access("a" * 64)

        hits = await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "query")

        self.assertEqual(len(hits), 1)
        self.assertEqual(hits[0].text, "protected text")
        self.assertEqual(access.calls, 2)
        self.assertEqual(sum(statement.startswith("SELECT parts FROM") for statement in db.statements), 1)

    async def test_library_search_does_not_reopen_original_source(self):
        generation = uuid4()
        db = _Database(generation, _parts())
        index = _Index([f"{generation.hex}_0"])
        access = _Access("a" * 64)

        async def unexpected_source_read(*args, **kwargs):
            raise AssertionError("library search must use Meta authorization without source reads")

        access.current_digest = unexpected_source_read
        hits = await Knowledge(db, None, None, "", index).search_library(access, 1, 9, "query")

        self.assertEqual(len(hits), 1)


if __name__ == "__main__":
    unittest.main()
