"""Late join requests cannot reset an approved membership decision."""

import unittest
from types import SimpleNamespace

from addp_common.auth import AuthorizationContext
from main import request_join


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
        self.db.snapshot = (self.db.status, self.db.member)
        return self.db

    async def __aexit__(self, exc_type, exc, traceback):
        if exc_type is not None:
            self.db.status, self.db.member = self.db.snapshot
            self.db.rolled_back = True
        else:
            self.db.committed = True
        self.db.in_transaction = False
        return False


class _Database:
    def __init__(self, status=None, member=False):
        self.status = status
        self.member = member
        self.in_transaction = False
        self.committed = False
        self.rolled_back = False
        self.snapshot = None
        self.statements = []

    def transaction(self):
        return _Transaction(self)

    async def execute(self, statement, params=()):
        if not self.in_transaction:
            # library_exists performs its read before the decision transaction.
            if statement.startswith("SELECT 1 FROM library WHERE tenant=%s AND id=%s"):
                return _Result((1,))
            raise AssertionError("unexpected query outside transaction")
        self.statements.append(statement)
        normalized = " ".join(statement.split())
        if normalized.startswith("SELECT owner_membership FROM library"):
            self.assert_lock(normalized)
            return _Result((99,))
        if normalized.startswith("SELECT 1 FROM library WHERE"):
            self.assert_lock(normalized)
            return _Result((1,))
        if normalized.startswith("SELECT 1 FROM library_member"):
            return _Result((1,)) if self.member else _Result()
        if normalized.startswith("SELECT status FROM library_join_request"):
            self.assert_lock(normalized)
            return _Result((self.status,)) if self.status is not None else _Result()
        if normalized.startswith("INSERT INTO library_join_request"):
            self.status = "pending"
            return _Result((self.status,))
        raise AssertionError(statement)

    @staticmethod
    def assert_lock(statement):
        if "FOR UPDATE" not in statement:
            raise AssertionError("join decision did not lock its serialization row")


class _Access:
    def __init__(self, db):
        self.db = db
        self.user = AuthorizationContext(principal_id=11, tenant_id=1, tenant_membership_id=24)

    async def require_permission(self, permission):
        return None

    async def library_exists(self, library):
        await self.require_permission("knowledge.library.read")
        row = await self.db.execute(
            "SELECT 1 FROM library WHERE tenant=%s AND id=%s", (self.user.tenant_id, library)
        )
        if await row.fetchone() is None:
            raise PermissionError


class TestRequestJoinRaceContract(unittest.IsolatedAsyncioTestCase):
    async def test_late_request_cannot_reset_approved_member(self):
        db = _Database(status="approved", member=True)
        with self.assertRaises(PermissionError):
            await request_join(9, SimpleNamespace(access=_Access(db)))

        self.assertEqual(db.status, "approved")
        self.assertTrue(db.member)
        self.assertFalse(db.committed)
        self.assertTrue(db.rolled_back)

    async def test_rejected_request_can_be_submitted_again(self):
        db = _Database(status="rejected")
        result = await request_join(9, SimpleNamespace(access=_Access(db)))

        self.assertEqual((result.membership, result.status), ("24", "pending"))
        self.assertEqual(db.status, "pending")
        self.assertTrue(db.committed)
        self.assertFalse(db.rolled_back)


if __name__ == "__main__":
    unittest.main()
