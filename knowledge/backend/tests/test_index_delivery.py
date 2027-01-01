"""Only complete, scoped Meilisearch task histories can identify a lost receipt."""

import unittest
from unittest.mock import patch

import httpx

from search import INDEX, SearchIndex

KIND = "documentAdditionOrUpdate"
STAMP = "2027-01-01T00:00:00.100000001Z"


def task(uid, marker="expected"):
    return {"uid": uid, "type": KIND, "indexUid": INDEX, "customMetadata": marker, "enqueuedAt": STAMP}


def page(*rows, total=2, cursor=None):
    return {"total": total, "next": cursor, "results": list(rows)}


class TestIndexHistory(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        self.index = SearchIndex("https://search.invalid", "synthetic", 0)
        self.addAsyncCleanup(self.index.client.aclose)

    async def lookup(self, *pages):
        requests = []

        def remote(request):
            self.assertEqual(request.method, "GET")
            self.assertEqual(request.url.path, "/tasks")
            self.assertEqual(request.url.params["indexUids"], INDEX)
            self.assertEqual(request.url.params["types"], KIND)
            self.assertEqual(request.url.params["limit"], "100")
            if requests:
                self.assertEqual(request.url.params["from"], str(pages[len(requests)-1]["next"]))
            else:
                self.assertNotIn("from", request.url.params)
            requests.append(request)
            return httpx.Response(200, json=pages[len(requests)-1])

        with patch.object(httpx.AsyncHTTPTransport, "handle_async_request",
                          new=httpx.MockTransport(remote).handle_async_request):
            return await self.index.find_task(KIND, "expected")

    async def test_zero_cursor_and_nanosecond_stamp_are_preserved(self):
        self.assertEqual(await self.lookup(page(task(4, "other"), cursor=0), page(task(0))), (0, STAMP))
        self.assertIsNone(await self.lookup(page(task(4, "other"), total=1)))
        self.assertIsNone(await self.lookup(page(total=0)))

    async def test_history_must_be_complete_consistent_and_unambiguous(self):
        for pages in (
            (page(task(4), cursor=1), page(task(1))),
            (page(task(4), cursor=1), page(task(0, "other"))),
            (page(task(4), cursor=1), page(task(1, "other"), total=3)),
            (page(task(4), cursor=4),),
            (page(task(4), cursor=True),),
            (page(task(4), total=10001),),
            (page(task(4)),),
            (page(task(4), task(5, "other")),),
            (page(task(4), task(4, "other")),),
            (page(task(4) | {"indexUid": "another"}, total=1),),
            (page(task(4) | {"type": "documentDeletion"}, total=1),),
            (page(task(4) | {"enqueuedAt": None}, total=1),),
            (page(task(False), total=1),),
            ({"total": 1, "results": [task(4)]},),
        ):
            with self.subTest(pages=pages), self.assertRaises((RuntimeError, ValueError)):
                await self.lookup(*pages)
