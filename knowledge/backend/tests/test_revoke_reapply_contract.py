"""Revoking a member preserves re-application and audit semantics."""

import unittest
from types import SimpleNamespace

from addp_common.auth import AuthorizationContext
from main import request_join, revoke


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
        self.member = True
        self.status = "approved"
        self.fail_status_update = fail_status_update
        self.in_transaction = False
        self.committed = False
        self.rolled_back = False
        self.snapshot = None

    def transaction(self):
        return _Transaction(self)

    async def execute(self, statement, params=()):
        normalized = " ".join(statement.split())
        if not self.in_transaction:
            if normalized.startswith("SELECT 1 FROM library WHERE"):
                return _Result((1,))
            raise AssertionError("unexpected query outside transaction")
        if normalized.startswith("SELECT 1 FROM library WHERE"):
            if "FOR UPDATE" not in normalized:
                raise AssertionError("revoke did not lock the library row")
            return _Result((1,))
        if normalized.startswith("DELETE FROM library_member"):
            self.member = False
            return _Result()
        if normalized.startswith("UPDATE library_join_request"):
            if self.fail_status_update:
                raise RuntimeError("simulated request audit failure")
            self.status = "rejected"
            return _Result()
        if normalized.startswith("SELECT owner_membership FROM library"):
            if "FOR UPDATE" not in normalized:
                raise AssertionError("request submission did not lock the library row")
            return _Result((99,))
        if normalized.startswith("SELECT 1 FROM library_member"):
            return _Result((1,)) if self.member else _Result()
        if normalized.startswith("SELECT status FROM library_join_request"):
            if "FOR UPDATE" not in normalized:
                raise AssertionError("request submission did not lock the request row")
            return _Result((self.status,)) if self.status is not None else _Result()
        if normalized.startswith("INSERT INTO library_join_request"):
            self.status = "pending"
            return _Result((self.status,))
        raise AssertionError(statement)


class _Access:
    def __init__(self, db):
        self.db = db
        self.user = AuthorizationContext(principal_id=11, tenant_id=1, tenant_membership_id=24)

    async def library(self, library, write):
        return None

    async def require_permission(self, permission):
        return None

    async def library_exists(self, library):
        await self.require_permission("knowledge.library.read")
        row = await self.db.execute(
            "SELECT 1 FROM library WHERE tenant=%s AND id=%s", (self.user.tenant_id, library)
        )
        if await row.fetchone() is None:
            raise PermissionError


class TestRevokeReapplyContract(unittest.IsolatedAsyncioTestCase):
    async def test_revoke_marks_approved_request_rejected_and_reapply_is_pending(self):
        db = _Database()
        access = _Access(db)
        response = await revoke(9, 24, SimpleNamespace(access=access))
        self.assertEqual(response.status_code, 204)
        self.assertFalse(db.member)
        self.assertEqual(db.status, "rejected")
        self.assertTrue(db.committed)

        db.committed = False
        result = await request_join(9, SimpleNamespace(access=access))
        self.assertEqual((result.membership, result.status), ("24", "pending"))
        self.assertEqual(db.status, "pending")
        self.assertTrue(db.committed)

    async def test_audit_update_failure_rolls_back_member_revocation(self):
        db = _Database(fail_status_update=True)
        with self.assertRaises(RuntimeError):
            await revoke(9, 24, SimpleNamespace(access=_Access(db)))

        self.assertTrue(db.member)
        self.assertEqual(db.status, "approved")
        self.assertTrue(db.rolled_back)
        self.assertFalse(db.committed)


if __name__ == "__main__":
    unittest.main()
