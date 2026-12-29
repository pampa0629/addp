"""Direct member grants serialize with pending join requests."""

import unittest
from types import SimpleNamespace

from addp_common.auth import AuthorizationContext
from main import allow


class _Result:
    def __init__(self, row=None):
        self.row = row

    async def fetchone(self):
        return self.row


class _Transaction:
    def __init__(self, db):
        self.db = db

    async def __aenter__(self):
        if self.db.in_transaction:
            raise AssertionError("nested transaction")
        self.db.in_transaction = True
        self.db.snapshot = (self.db.member, self.db.status)
        return self.db

    async def __aexit__(self, exc_type, exc, traceback):
        if exc_type is not None:
            self.db.member, self.db.status = self.db.snapshot
            self.db.rolled_back = True
        else:
            self.db.committed = True
        self.db.in_transaction = False
        return False


class _Database:
    def __init__(self, fail_status_update=False):
        self.member = False
        self.status = "pending"
        self.fail_status_update = fail_status_update
        self.in_transaction = False
        self.committed = False
        self.rolled_back = False
        self.snapshot = None

    def transaction(self):
        return _Transaction(self)

    async def execute(self, statement, params=()):
        if not self.in_transaction:
            raise AssertionError("direct grant escaped transaction")
        normalized = " ".join(statement.split())
        if normalized.startswith("SELECT 1 FROM library WHERE"):
            if "FOR UPDATE" not in normalized:
                raise AssertionError("direct grant did not lock the library row")
            return _Result((1,))
        if normalized.startswith("INSERT INTO library_member"):
            self.member = True
            return _Result()
        if normalized.startswith("UPDATE library_join_request"):
            if self.fail_status_update:
                raise RuntimeError("simulated request status failure")
            self.status = "approved"
            return _Result()
        raise AssertionError(statement)


class _Access:
    def __init__(self, db):
        self.db = db
        self.user = AuthorizationContext(principal_id=11, tenant_id=1, tenant_membership_id=21)

    async def library(self, library, write):
        return None

    async def require_permission(self, permission):
        return None

    async def require_reader_target(self, membership):
        return None


class TestAllowJoinRaceContract(unittest.IsolatedAsyncioTestCase):
    async def test_direct_grant_promotes_pending_request_atomically(self):
        db = _Database()
        response = await allow(9, 24, SimpleNamespace(access=_Access(db)))

        self.assertEqual(response.status_code, 204)
        self.assertTrue(db.member)
        self.assertEqual(db.status, "approved")
        self.assertTrue(db.committed)
        self.assertFalse(db.rolled_back)

    async def test_request_status_failure_rolls_back_member_grant(self):
        db = _Database(fail_status_update=True)
        with self.assertRaises(RuntimeError):
            await allow(9, 24, SimpleNamespace(access=_Access(db)))

        self.assertFalse(db.member)
        self.assertEqual(db.status, "pending")
        self.assertTrue(db.rolled_back)
        self.assertFalse(db.committed)


if __name__ == "__main__":
    unittest.main()
