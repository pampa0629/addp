import unittest
from datetime import UTC, datetime, timedelta
from types import SimpleNamespace
from unittest.mock import AsyncMock

from protection import KEEP, PHONE, Projection, ProjectionStore, apply_projection, snapshot_hash


class TestKnowledgeProtection(unittest.TestCase):
    def test_v2_snapshot_binds_parser_and_normalization(self):
        first = snapshot_hash("正文 13661384499", False, "reader/v1", "nfc/v1")
        second = snapshot_hash("正文 13661384499", False, "reader/v1", "nfc/v2")
        self.assertNotEqual(first, second)
        with self.assertRaises(PermissionError):
            snapshot_hash("正文", False, "", "nfc/v1")

    def test_phone_mask_is_applied_to_full_text(self):
        text = "甲 13661384499 乙\n订单123456789012"
        projection = Projection("p", "00000000000000000001", "active", snapshot_hash(text, False, "r", "n"), ({
            "action": "index", "component": {"key": "$document.text"},
            "decision": {"effect": "mask", "algorithm": PHONE, "parameters": {
                "prefix_runes": 3, "suffix_runes": 4, "replacement": "****", "exact_runes": 11,
            }},
        },), None)
        protected = apply_projection(text, projection, "index", projection.source_snapshot_hash)
        self.assertEqual(protected, "甲 136****4499 乙\n订单123456789012")

    def test_missing_action_or_stale_snapshot_fails_closed(self):
        text = "secret"
        projection = Projection("p", "00000000000000000001", "active", "sha256:stale", ({
            "action": "read", "component": {"key": "$document.text"},
            "decision": {"effect": "mask", "algorithm": KEEP, "parameters": {"prefix_runes": 1, "suffix_runes": 1, "replacement": "*"}},
        },), None)
        with self.assertRaises(PermissionError):
            apply_projection(text, projection, "read", snapshot_hash(text, False, "r", "n"))
        projection = Projection("p", "00000000000000000001", "active", snapshot_hash(text, False, "r", "n"), (), None)
        with self.assertRaises(PermissionError):
            apply_projection(text, projection, "read", projection.source_snapshot_hash)


class TestProjectionStore(unittest.IsolatedAsyncioTestCase):
    class _Database:
        def __init__(self, payload):
            self.payload = payload

        async def execute(self, statement, params=()):
            return SimpleNamespace(fetchone=self.fetchone)

        async def fetchone(self):
            return (self.payload,)

    async def _require(self, payload):
        store = ProjectionStore(self._Database(payload), "https://security.invalid", None, True)

        async def no_sync(tenant):
            return None

        store.sync = no_sync
        return await store.require(1, "fingerprint-1", "secret", False, "reader/v1", "nfc/v1")

    async def test_index_policy_requires_current_knowledge_document_before_read(self):
        target = {"owner_module": "meta", "resource_type": "data_item", "resource_identity": "f" * 64}
        rule = {"action": "index", "component": {"key": "$document.text"}, "decision": {"effect": "allow"}}
        payload = {
            "projection_id": "p", "revision": "00000000000000000001", "state": "active",
            "schema_version": "addp.protection_projection/v5", "consumer_owner": "knowledge",
            "target": target, "target_engine_id": 4, "rules": [rule],
            "source_snapshot_hash": snapshot_hash("secret", False, "reader/v1", "nfc/v1"),
            "valid_from": (datetime.now(UTC) - timedelta(minutes=1)).isoformat(),
        }
        store = ProjectionStore(self._Database(payload), "", None, True)
        store.sync = AsyncMock()
        projection = await store.require_index_policy(1, "f" * 64, 4)
        self.assertEqual(projection.projection_id, "p")
        store.sync.assert_awaited_once_with(1)
        for change in (
            {"consumer_owner": "manager"}, {"state": "enrolling"}, {"target_engine_id": 5},
            {"target": dict(target, resource_identity="a" * 64)}, {"source_snapshot_hash": "invalid"},
            {"valid_from": (datetime.now(UTC) + timedelta(hours=1)).isoformat()},
            {"expires_at": datetime.now(UTC).isoformat()}, {"rules": [rule, rule]},
            {"rules": [dict(rule, action="read")]}, {"rules": [dict(rule, decision={"effect": "deny"})]},
            {"rules": [dict(rule, decision={"effect": "suppress"})]},
            {"rules": [dict(rule, decision={"effect": "mask", "algorithm": "unknown"})]},
            {"rules": [dict(rule, decision={"effect": "mask", "algorithm": PHONE, "parameters": {}})]},
        ):
            with self.subTest(change=change), self.assertRaises(PermissionError):
                store.db.payload = dict(payload, **change)
                await store.require_index_policy(1, "f" * 64, 4)

    async def test_malformed_projection_payload_fails_closed(self):
        for payload in ("{invalid", [], {"projection_id": "p"}, {
            "projection_id": "p",
            "revision": "r",
            "state": "active",
            "source_snapshot_hash": snapshot_hash("secret", False, "reader/v1", "nfc/v1"),
            "rules": [None],
        }):
            with self.subTest(payload=payload), self.assertRaises(PermissionError):
                await self._require(payload)

    async def test_expired_projection_fails_closed_before_indexing(self):
        payload = {
            "projection_id": "p",
            "revision": "r",
            "state": "active",
            "source_snapshot_hash": snapshot_hash("secret", False, "reader/v1", "nfc/v1"),
            "rules": [{
                "action": "index",
                "component": {"key": "$document.text"},
                "decision": {"effect": "allow"},
            }],
            "expires_at": (datetime.now(UTC) - timedelta(seconds=1)).isoformat(),
        }
        with self.assertRaises(PermissionError):
            await self._require(payload)


if __name__ == "__main__":
    unittest.main()
