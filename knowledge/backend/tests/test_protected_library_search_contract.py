"""Protected library search fails closed on a withdrawn Security projection.

The search path must not reopen every Business object just to check a current
projection.  It compares the generation binding with the local Security
projection through the request access adapter before loading indexed parts.
"""

import unittest
from datetime import UTC, datetime, timedelta
from types import SimpleNamespace
from uuid import uuid4

from addp_common.auth import AuthorizationContext
from access import RequestAccess
from flow import Document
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

    def __init__(self, generation, parts):
        self.generation = generation
        self.parts = parts
        self.statements = []

    async def execute(self, statement, params=()):
        self.statements.append(statement)
        if statement.startswith("SELECT generation,engine,item,digest,source_format FROM pdf_generation"):
            return _Result(rows=((self.generation, 4, 7, "a" * 64, "pdf"),))
        if statement.startswith("SELECT parts FROM pdf_generation"):
            return _Result((self.parts,))
        if statement.startswith("SELECT 1 FROM pdf_generation"):
            return _Result((1,))
        raise AssertionError(f"unexpected SQL: {statement}")


class _Index:
    def __init__(self, generation):
        self.generation = generation

    async def search_library(self, tenant, library, query, limit=20, offset=0):
        return [f"{self.generation.hex}_0"] if offset == 0 else []


class _Access:
    def __init__(self, generation, fail=False, fail_after=None):
        self.user = AuthorizationContext(principal_id=11, tenant_id=1, tenant_membership_id=21)
        self.protection = SimpleNamespace(enabled=True)
        self.generation = generation
        self.fail = fail
        self.fail_after = fail_after
        self.protection_calls = []
        self.authorization_calls = 0

    async def authorize_document(self, doc, allowed_formats):
        self.authorization_calls += 1
        return "pdf"

    async def check_source_read(self, doc, source_format):
        return None

    async def require_protected_generation(self, doc, generation):
        self.protection_calls.append(generation)
        if self.fail or (self.fail_after is not None and len(self.protection_calls) > self.fail_after):
            raise PermissionError("protected generation projection is stale")

    async def require_library(self, doc, operation):
        return None


class TestProtectedLibrarySearchContract(unittest.IsolatedAsyncioTestCase):
    async def test_stale_projection_is_rejected_before_indexed_parts_load(self):
        generation = uuid4()
        db = _Database(generation, [{"text": "secret", "location": {"page": 1}}])
        access = _Access(generation, fail=True)
        hits = await Knowledge(db, None, None, "", _Index(generation)).search_library(
            access, 1, 9, "secret"
        )

        self.assertEqual(hits, [])
        self.assertEqual(access.protection_calls, [generation])
        self.assertEqual(access.authorization_calls, 1)
        self.assertFalse(any(statement.startswith("SELECT parts FROM") for statement in db.statements))

    async def test_active_projection_allows_indexed_parts(self):
        generation = uuid4()
        db = _Database(generation, [{"text": "protected", "location": {"page": 1}}])
        access = _Access(generation)
        hits = await Knowledge(db, None, None, "", _Index(generation)).search_library(
            access, 1, 9, "protected"
        )

        self.assertEqual(len(hits), 1)
        self.assertEqual(hits[0].text, "protected")
        self.assertEqual(access.protection_calls, [generation, generation])
        self.assertTrue(any(statement.startswith("SELECT parts FROM") for statement in db.statements))

    async def test_projection_withdrawn_after_parts_load_filters_delivery(self):
        generation = uuid4()
        db = _Database(generation, [{"text": "protected", "location": {"page": 1}}])
        # The first projection check admits the candidate and loads indexed parts.
        # A withdrawal that arrives before response delivery must still suppress it.
        access = _Access(generation, fail_after=1)
        hits = await Knowledge(db, None, None, "", _Index(generation)).search_library(
            access, 1, 9, "protected"
        )

        self.assertEqual(hits, [])
        self.assertEqual(access.protection_calls, [generation, generation])
        self.assertTrue(any(statement.startswith("SELECT parts FROM") for statement in db.statements))

    async def test_request_access_rejects_revision_mismatch_without_source_read(self):
        generation = uuid4()

        class ProjectionStore:
            enabled = True

            def __init__(self):
                self.sync_calls = 0

            async def sync(self, tenant):
                self.sync_calls += 1

        class Database:
            async def execute(self, statement, params=()):
                if statement.startswith("SELECT projection_id,protection_revision"):
                    return _Result(("published", "r1"))
                if statement.startswith("SELECT projection_id,revision,state,expires_at"):
                    return _Result(("published", "r2", "active", None))
                raise AssertionError(statement)

        actor = AuthorizationContext(principal_id=11, tenant_id=1, tenant_membership_id=21)
        protection = ProjectionStore()
        access = RequestAccess(Database(), SimpleNamespace(), "token", actor, None, protection)
        source_reads = []

        async def identity(doc):
            source_reads.append(doc)
            return "fingerprint-1"

        access.source_identity = identity
        with self.assertRaises(PermissionError):
            await access.require_protected_generation(Document(1, 9, 4, 7), generation)
        self.assertEqual(protection.sync_calls, 1)
        self.assertEqual(len(source_reads), 1)

    async def test_request_access_rejects_expired_projection(self):
        generation = uuid4()

        class ProjectionStore:
            enabled = True

            async def sync(self, tenant):
                return None

        class Database:
            async def execute(self, statement, params=()):
                if statement.startswith("SELECT projection_id,protection_revision"):
                    return _Result(("published", "r1"))
                if statement.startswith("SELECT projection_id,revision,state,expires_at"):
                    return _Result(("published", "r1", "active", datetime.now(UTC) - timedelta(seconds=1)))
                raise AssertionError(statement)

        actor = AuthorizationContext(principal_id=11, tenant_id=1, tenant_membership_id=21)
        access = RequestAccess(Database(), SimpleNamespace(), "token", actor, None, ProjectionStore())
        access.source_identity = lambda doc: _fingerprint()
        with self.assertRaises(PermissionError):
            await access.require_protected_generation(Document(1, 9, 4, 7), generation)


async def _fingerprint():
    return "fingerprint-1"


if __name__ == "__main__":
    unittest.main()
