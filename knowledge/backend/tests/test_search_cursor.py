import base64
import unittest
from datetime import datetime, timezone

from search_cursor import (
    AsyncSearchCursorCodec,
    SearchCursorChanged,
    SearchCursorCodec,
    SearchCursor,
    SearchCursorContext,
    MemorySearchCursorStateStore,
    SearchCursorError,
    SearchCursorExpired,
)


def context(**overrides):
    values = {
        "principal": 11,
        "tenant": 7,
        "membership": 21,
        "scope": "library",
        "library": 9,
        "limit": 20,
        "query": "energy storage",
        "search_revision": "index-42",
        "sort": "relevance,id",
        "observation_tag": "obs-abc",
        "engine": 4,
        "model_revision": "model-3",
        "run_id": "run-1",
    }
    values.update(overrides)
    return SearchCursorContext.from_query(**values)


class AsyncMemorySearchCursorStateStore:
    def __init__(self):
        self.states = {}

    async def put(self, handle, cursor):
        self.states[handle] = cursor

    async def get(self, handle):
        return self.states.get(handle)

    async def delete(self, handle):
        self.states.pop(handle, None)


class TestSearchCursor(unittest.TestCase):
    def codec(self, *, secret="private deployment key", max_entries=1024):
        return SearchCursorCodec(secret, store=MemorySearchCursorStateStore(max_entries=max_entries))

    def test_round_trip_binds_context_without_query_text(self):
        codec = self.codec()
        token = codec.issue(context(), position=17, pending_ids=["a_1"], previous_ids=["b_2"], now=100)
        cursor = codec.decode(token, expected=context(), now=101)

        self.assertEqual(cursor.position, 17)
        self.assertEqual(cursor.pending_ids, ("a_1",))
        self.assertEqual(cursor.previous_ids, ("b_2",))
        raw = base64.urlsafe_b64decode(token + "=" * (-len(token) % 4))
        self.assertNotIn(b"energy storage", raw)
        self.assertNotIn(b"schema", raw)
        self.assertEqual(len(raw), 64)
        self.assertEqual(cursor.expires_at, 400)

    def test_query_membership_observation_and_revision_changes_reject(self):
        codec = self.codec()
        token = codec.issue(context(), now=100)
        for changed in (
            {"query": "different"},
            {"filters": {"format": "markdown"}},
            {"limit": 10},
            {"membership": 22},
            {"observation_tag": "obs-new"},
            {"search_revision": "index-43"},
            {"model_revision": "model-4"},
            {"sort": "id"},
        ):
            with self.subTest(changed=changed):
                with self.assertRaises(SearchCursorChanged):
                    codec.decode(token, expected=context(**changed), now=101)

    def test_tenant_context_cannot_carry_library(self):
        with self.assertRaises(SearchCursorError):
            context(scope="tenant")
        tenant = context(scope="tenant", library=None)
        self.assertIsNone(tenant.library)

    def test_expiry_is_distinct_and_not_extended_by_advance(self):
        codec = self.codec()
        token = codec.issue(context(), now=100)
        cursor = codec.decode(token, expected=context(), now=399)
        advanced = cursor.advance(position=20)
        next_token = codec.encode(advanced)
        with self.assertRaises(SearchCursorExpired):
            codec.decode(next_token, expected=context(), now=400)
        with self.assertRaises(SearchCursorExpired):
            codec.decode(token, expected=context(), now=400)

    def test_tampering_and_wrong_key_are_rejected(self):
        codec = self.codec()
        token = codec.issue(context(), now=100)
        replacement = "A" if token[-1] != "A" else "B"
        tampered = token[:-1] + replacement
        for candidate, decoder in ((tampered, codec), (token, self.codec(secret="other key"))):
            with self.subTest(candidate=candidate == tampered):
                with self.assertRaises(SearchCursorError):
                    decoder.decode(candidate, expected=context(), now=101)

    def test_handle_is_not_accepted_by_another_codec_instance(self):
        token = self.codec().issue(context(), now=100)
        with self.assertRaises(SearchCursorError):
            self.codec().decode(token, expected=context(), now=101)

    def test_future_issued_cursor_and_malformed_payload_fail_closed(self):
        codec = self.codec()
        token = codec.issue(context(), now=datetime(2030, 1, 1, tzinfo=timezone.utc))
        with self.assertRaises(SearchCursorError):
            codec.decode(token, expected=context(), now=datetime(2029, 12, 31, tzinfo=timezone.utc))
        for bad in ("", "not-base64", "AA"):
            with self.assertRaises(SearchCursorError):
                codec.decode(bad, expected=context(), now=100)

    def test_state_record_rejects_unknown_or_malformed_fields(self):
        codec = self.codec()
        token = codec.issue(context(), now=100)
        record = codec.decode(token, expected=context(), now=101).to_record()
        record["unexpected"] = True
        with self.assertRaises(SearchCursorError):
            SearchCursor.from_record(record)
        record = codec.decode(token, expected=context(), now=101).to_record()
        record["context"]["query_digest"] = "bad"
        with self.assertRaises(SearchCursorError):
            SearchCursor.from_record(record)

    def test_advance_preserves_monotonic_position_and_deduplication_state(self):
        codec = self.codec()
        token = codec.issue(context(), position=4, previous_ids=["doc-1"], now=100)
        cursor = codec.decode(token, expected=context(), now=101)
        with self.assertRaises(SearchCursorError):
            cursor.advance(position=3, previous_ids=["doc-1"])
        with self.assertRaises(SearchCursorError):
            cursor.advance(position=5, previous_ids=[])
        advanced = cursor.advance(position=5, pending_ids=["doc-2"], previous_ids=["doc-1", "doc-2"])
        self.assertEqual(advanced.position, 5)
        self.assertEqual(advanced.previous_ids, ("doc-1", "doc-2"))

    def test_instances_can_share_an_injected_store(self):
        store = MemorySearchCursorStateStore()
        issuer = SearchCursorCodec("key", store=store)
        reader = SearchCursorCodec("key", store=store)
        token = issuer.issue(context(), position=8, now=100)
        self.assertEqual(reader.decode(token, expected=context(), now=101).position, 8)

    def test_expiry_removes_state_from_the_store(self):
        store = MemorySearchCursorStateStore()
        codec = SearchCursorCodec("key", store=store)
        token = codec.issue(context(), now=100)
        with self.assertRaises(SearchCursorExpired):
            codec.decode(token, expected=context(), now=400)
        with self.assertRaises(SearchCursorError):
            codec.decode(token, expected=context(), now=101)

    def test_state_store_is_explicit_and_bounded(self):
        with self.assertRaises(TypeError):
            SearchCursorCodec("key")
        store = MemorySearchCursorStateStore(max_entries=1)
        codec = SearchCursorCodec("key", store=store)
        first = codec.issue(context(), now=100)
        second = codec.issue(context(), now=100)
        with self.assertRaises(SearchCursorError):
            codec.decode(first, expected=context(), now=101)
        self.assertEqual(codec.decode(second, expected=context(), now=101).issued_at, 100)

    def test_ttl_cannot_be_extended_or_configured_above_contract(self):
        with self.assertRaises(ValueError):
            SearchCursorCodec("key", store=MemorySearchCursorStateStore(), ttl_seconds=301)
        with self.assertRaises(ValueError):
            SearchCursorCodec("key", store=MemorySearchCursorStateStore(), ttl_seconds=0)


class TestAsyncSearchCursor(unittest.IsolatedAsyncioTestCase):
    async def test_async_codec_shares_state_and_expires(self):
        store = AsyncMemorySearchCursorStateStore()
        issuer = AsyncSearchCursorCodec("key", store=store)
        reader = AsyncSearchCursorCodec("key", store=store)
        token = await issuer.issue(context(), position=8, now=100)
        self.assertEqual((await reader.decode(token, expected=context(), now=101)).position, 8)
        with self.assertRaises(SearchCursorExpired):
            await reader.decode(token, expected=context(), now=400)
        self.assertEqual(store.states, {})

    async def test_async_codec_rejects_wrong_context(self):
        store = AsyncMemorySearchCursorStateStore()
        codec = AsyncSearchCursorCodec("key", store=store)
        token = await codec.issue(context(), now=100)
        with self.assertRaises(SearchCursorChanged):
            await codec.decode(token, expected=context(query="changed"), now=101)


if __name__ == "__main__":
    unittest.main()
