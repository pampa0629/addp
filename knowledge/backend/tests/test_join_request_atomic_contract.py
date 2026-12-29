"""Join-request decisions keep membership and status changes atomic."""

import unittest
from types import SimpleNamespace

from addp_common.auth import AuthorizationContext
from main import JoinDecision, review_join


class _Result:
    def __init__(self, row=None, rowcount=1):
        self.row = row
        self.rowcount = rowcount

    async def fetchone(self):
        return self.row


class _Transaction:
    def __init__(self, db):
        self.db = db

    async def __aenter__(self):
        if self.db.in_transaction:
            raise AssertionError("nested transaction")
        self.db.in_transaction = True
        self.db.snapshot = (self.db.status, self.db.member_inserted)
        return self.db

    async def __aexit__(self, exc_type, exc, traceback):
        if exc_type is not None:
            self.db.status, self.db.member_inserted = self.db.snapshot
            self.db.rolled_back = True
        else:
            self.db.committed = True
        self.db.in_transaction = False
        return False


class _Database:
    def __init__(self, status="pending", fail_insert=False):
        self.status = status
        self.member_inserted = False
        self.fail_insert = fail_insert
        self.in_transaction = False
        self.committed = False
        self.rolled_back = False
        self.snapshot = None
        self.statements = []

    def transaction(self):
        return _Transaction(self)

    async def execute(self, statement, params=()):
        if not self.in_transaction:
            raise AssertionError("join decision write escaped transaction")
        self.statements.append(statement)
        normalized = " ".join(statement.split())
        if normalized.startswith("SELECT 1 FROM library WHERE"):
            if "FOR UPDATE" not in normalized:
                raise AssertionError("library serialization query was not locked")
            return _Result((1,))
        if normalized.startswith("SELECT status FROM library_join_request"):
            if "FOR UPDATE" not in normalized:
                raise AssertionError("pending request was not locked")
            return _Result((self.status,)) if self.status is not None else _Result()
        if normalized.startswith("INSERT INTO library_member"):
            if self.fail_insert:
                raise RuntimeError("simulated member insert failure")
            self.member_inserted = True
            return _Result()
        if normalized.startswith("UPDATE library_join_request"):
            self.status = params[0]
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


class TestJoinRequestAtomicContract(unittest.IsolatedAsyncioTestCase):
    async def test_approval_locks_request_and_commits_member_and_status(self):
        db = _Database()
        result = await review_join(
            9,
            24,
            JoinDecision(status="approved"),
            SimpleNamespace(access=_Access(db)),
        )

        self.assertEqual((result.membership, result.status), ("24", "approved"))
        self.assertTrue(db.member_inserted)
        self.assertEqual(db.status, "approved")
        self.assertTrue(db.committed)
        self.assertFalse(db.rolled_back)

    async def test_rejection_updates_only_request_in_same_transaction(self):
        db = _Database()
        result = await review_join(
            9,
            24,
            JoinDecision(status="rejected"),
            SimpleNamespace(access=_Access(db)),
        )

        self.assertEqual((result.membership, result.status), ("24", "rejected"))
        self.assertFalse(db.member_inserted)
        self.assertEqual(db.status, "rejected")
        self.assertTrue(db.committed)

    async def test_member_write_failure_rolls_back_request_decision(self):
        db = _Database(fail_insert=True)
        with self.assertRaises(RuntimeError):
            await review_join(
                9,
                24,
                JoinDecision(status="approved"),
                SimpleNamespace(access=_Access(db)),
            )

        self.assertEqual(db.status, "pending")
        self.assertFalse(db.member_inserted)
        self.assertTrue(db.rolled_back)
        self.assertFalse(db.committed)


if __name__ == "__main__":
    unittest.main()
