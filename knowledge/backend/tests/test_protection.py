import unittest

from protection import KEEP, PHONE, Projection, apply_projection, snapshot_hash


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


if __name__ == "__main__":
    unittest.main()
