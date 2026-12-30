"""Bounded Meta item fan-out used by the Knowledge document list."""

import asyncio
import sys
import unittest
from pathlib import Path


BACKEND = Path(__file__).resolve().parents[1]
if str(BACKEND) not in sys.path:
    sys.path.insert(0, str(BACKEND))

from main import DOCUMENT_META_FETCH_CONCURRENCY, _fetch_meta_items  # noqa: E402


class _Meta:
    def __init__(self):
        self.active = 0
        self.maximum = 0
        self.calls = []

    async def get(self, path):
        item = int(path.rsplit("/", 1)[-1])
        self.calls.append(item)
        self.active += 1
        self.maximum = max(self.maximum, self.active)
        try:
            await asyncio.sleep(0)
            return {"id": item}
        finally:
            self.active -= 1


class TestMetaItemFetch(unittest.IsolatedAsyncioTestCase):
    async def test_fetch_is_bounded_and_keeps_input_order(self):
        meta = _Meta()
        item_ids = list(range(1, DOCUMENT_META_FETCH_CONCURRENCY * 3 + 2))

        result = await _fetch_meta_items(meta, item_ids)

        self.assertEqual([item["id"] for item in result], item_ids)
        self.assertEqual(sorted(meta.calls), item_ids)
        self.assertLessEqual(meta.maximum, DOCUMENT_META_FETCH_CONCURRENCY)

    async def test_known_item_errors_are_returned_in_place(self):
        import httpx

        class FailingMeta(_Meta):
            async def get(self, path):
                if path.endswith("/2"):
                    request = httpx.Request("GET", "https://meta.invalid/items/2")
                    response = httpx.Response(404, request=request)
                    raise httpx.HTTPStatusError("not found", request=request, response=response)
                return await super().get(path)

        result = await _fetch_meta_items(FailingMeta(), [1, 2, 3])

        self.assertEqual(result[0]["id"], 1)
        self.assertIsInstance(result[1], httpx.HTTPStatusError)
        self.assertEqual(result[2]["id"], 3)


if __name__ == "__main__":
    unittest.main()
