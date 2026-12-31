import unittest
from types import SimpleNamespace

from search_cursor import SearchCursorContext
from search_cursor_store import PostgresSearchCursorStateStore


class FakeCursor:
    def __init__(self, row=None, rowcount=0):
        self.row = row
        self.rowcount = rowcount

    async def fetchone(self):
        return self.row


class FakeDb:
    def __init__(self):
        self.calls = []
        self.row = None
        self.rowcount = 0

    async def execute(self, statement, params=()):
        self.calls.append((statement, params))
        return FakeCursor(self.row, self.rowcount)


def cursor():
    from search_cursor import SearchCursor

    context = SearchCursorContext.from_query(
        principal=11,
        tenant=7,
        membership=21,
        scope="library",
        library=9,
        limit=20,
        query="energy storage",
        search_revision="index-42",
        sort="relevance,id",
        observation_tag="obs-abc",
    )
    return SearchCursor(context=context, issued_at=100, expires_at=400, position=3)


class TestPostgresSearchCursorStateStore(unittest.IsolatedAsyncioTestCase):
    async def test_put_stores_only_validated_record_and_expiry(self):
        db = FakeDb()
        store = PostgresSearchCursorStateStore(db)
        await store.put(b"h" * 32, cursor())
        statement, params = db.calls[0]
        self.assertIn("knowledge_search_cursor", statement)
        self.assertEqual(params[0], b"h" * 32)
        self.assertEqual(params[1].obj["schema"], "knowledge.search-continuation/v1")
        self.assertNotIn("energy storage", str(params[1].obj))

    async def test_get_rebuilds_cursor_and_missing_state_is_deleted(self):
        db = FakeDb()
        store = PostgresSearchCursorStateStore(db)
        db.row = (cursor().to_record(),)
        restored = await store.get(b"h" * 32)
        self.assertEqual(restored, cursor())
        self.assertIn("expires_at > clock_timestamp()", db.calls[0][0])

        db.row = None
        await store.get(b"missing")
        self.assertIn("DELETE FROM knowledge_search_cursor", db.calls[-1][0])

    async def test_purge_expired_is_bounded(self):
        db = FakeDb()
        db.rowcount = 2
        store = PostgresSearchCursorStateStore(db)
        self.assertEqual(await store.purge_expired(limit=50), 2)
        self.assertEqual(db.calls[0][1], (50,))
        with self.assertRaises(ValueError):
            await store.purge_expired(limit=0)
        with self.assertRaises(ValueError):
            await store.purge_expired(limit=10001)
