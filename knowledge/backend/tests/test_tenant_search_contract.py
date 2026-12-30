"""Tenant-wide search keeps each library's access boundary intact.

The index is only a candidate source. Every candidate is mapped back to its
active generation and library, then rechecked through the request-bound Meta
and Knowledge access contract before indexed text is returned.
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

    def __init__(self, records):
        self.records = records
        self.statements = []

    async def execute(self, statement, params=()):
        self.statements.append((statement, params))
        if statement.startswith("SELECT generation,library,engine,item,digest,source_format"):
            requested = set(params[1:])
            return _Result(
                rows=tuple(
                    (generation, library, engine, item, "a" * 64, "pdf")
                    for generation, library, engine, item, parts in self.records
                    if generation in requested
                )
            )
        if statement.startswith("SELECT parts FROM pdf_generation"):
            generation = params[-1]
            for current, _, _, _, parts in self.records:
                if current == generation:
                    return _Result((parts,))
            return _Result()
        if statement.startswith("SELECT 1 FROM pdf_generation"):
            return _Result((1,))
        raise AssertionError(f"unexpected SQL: {statement}")


class _Index:
    def __init__(self, candidates):
        self.candidates = candidates
        self.calls = []

    async def search_tenant(self, tenant, query, limit=20, offset=0):
        self.calls.append((tenant, query, limit, offset))
        return list(self.candidates) if offset == 0 else []


class _Access:
    def __init__(self, denied_libraries=()):
        self.user = AuthorizationContext(principal_id=11, tenant_id=1, tenant_membership_id=21)
        self.denied_libraries = set(denied_libraries)
        self.authorized = []

    async def require_library(self, doc, operation):
        if doc.library in self.denied_libraries:
            raise PermissionError("library membership missing")

    async def authorize_document(self, doc, allowed_formats):
        await self.require_library(doc, "read")
        self.authorized.append(doc.library)
        return "pdf"

    async def check_source_read(self, doc, source_format):
        return None


def _parts(text):
    return [{"text": text, "location": {"type": "pdf", "page": 1}}]


class TestTenantSearchContract(unittest.IsolatedAsyncioTestCase):
    async def test_search_forwards_requested_limit_and_offset(self):
        generation = uuid4()
        db = _Database([(generation, 10, 4, 7, _parts("text"))])
        index = _Index([])
        access = _Access()

        hits = await Knowledge(db, None, None, "", index).search_tenant(
            access, 1, "missing", limit=4, offset=60
        )

        self.assertEqual(hits, [])
        self.assertEqual(index.calls, [(1, "missing", 4, 60)])

    async def test_search_spans_readable_libraries_and_returns_library_identity(self):
        first, second = uuid4(), uuid4()
        db = _Database(
            [
                (first, 10, 4, 7, _parts("library ten")),
                (second, 11, 5, 8, _parts("library eleven")),
            ]
        )
        index = _Index([f"{first.hex}_0", f"{second.hex}_0"])
        access = _Access()

        hits = await Knowledge(db, None, None, "", index).search_tenant(access, 1, "library")

        self.assertEqual([hit.citation.document.library for hit in hits], [10, 11])
        self.assertEqual([hit.text for hit in hits], ["library ten", "library eleven"])
        self.assertEqual(index.calls, [(1, "library", 20, 0)])
        self.assertEqual(access.authorized, [10, 11, 10, 11])

    async def test_denied_library_candidate_is_filtered_before_parts_delivery(self):
        first, second = uuid4(), uuid4()
        db = _Database(
            [
                (first, 10, 4, 7, _parts("allowed")),
                (second, 11, 5, 8, _parts("denied")),
            ]
        )
        index = _Index([f"{first.hex}_0", f"{second.hex}_0"])
        access = _Access(denied_libraries={11})

        hits = await Knowledge(db, None, None, "", index).search_tenant(access, 1, "query")

        self.assertEqual(len(hits), 1)
        self.assertEqual(hits[0].citation.document.library, 10)
        self.assertNotIn("denied", hits[0].text)
        self.assertFalse(any("library=11" in statement for statement, _ in db.statements))

    async def test_foreign_tenant_scope_is_rejected_before_index_search(self):
        generation = uuid4()
        db = _Database([(generation, 10, 4, 7, _parts("hidden"))])
        index = _Index([f"{generation.hex}_0"])
        access = _Access()
        access.user = AuthorizationContext(principal_id=11, tenant_id=2, tenant_membership_id=21)

        with self.assertRaises(PermissionError):
            await Knowledge(db, None, None, "", index).search_tenant(access, 1, "query")

        self.assertEqual(index.calls, [])


if __name__ == "__main__":
    unittest.main()
