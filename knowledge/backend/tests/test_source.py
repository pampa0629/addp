import unittest
from unittest.mock import patch

import httpx

from source import InternalSourceReader, ManagerSourceReader


PDF = b"%PDF-1.7\nsynthetic"
LOCATOR = "addp://engine/4/path/bucket/doc.pdf?type=object&item_id=7"
TEXT_LOCATOR = "addp://engine/4/path/bucket/guide.md?type=object&item_id=8"


class TestSourceReaders(unittest.IsolatedAsyncioTestCase):
    async def test_internal_reader_uses_current_user_and_exact_target(self):
        seen = {}

        def remote(request):
            seen.update(
                {
                    "path": request.url.path,
                    "locator": request.url.params["locator"],
                    "storage_ref": request.url.params["storage_ref"],
                    "authorization": request.headers["authorization"],
                }
            )
            return httpx.Response(200, headers={"content-length": str(len(PDF))}, content=PDF)

        with patch.object(httpx.AsyncHTTPTransport, "handle_async_request", new=httpx.MockTransport(remote).handle_async_request):
            result = await InternalSourceReader("https://system.invalid").read(
                token="addp_at_user", locator=LOCATOR, storage_ref="bucket/doc.pdf"
            )
        self.assertEqual(result, PDF)
        self.assertEqual(
            seen,
            {
                "path": "/api/v1/system/knowledge/source-stream",
                "locator": LOCATOR,
                "storage_ref": "bucket/doc.pdf",
                "authorization": "Bearer addp_at_user",
            },
        )

    async def test_internal_reader_accepts_utf8_text_sources(self):
        text = "# synthetic\n\nKnowledge".encode()

        def remote(request):
            return httpx.Response(200, headers={"content-length": str(len(text))}, content=text)

        with patch.object(httpx.AsyncHTTPTransport, "handle_async_request", new=httpx.MockTransport(remote).handle_async_request):
            result = await InternalSourceReader("https://system.invalid").read(
                token="addp_at_user", locator=TEXT_LOCATOR, storage_ref="bucket/guide.md"
            )
        self.assertEqual(result, text)

    async def test_internal_reader_rejects_range_and_wrong_source_format(self):
        def remote(request):
            return httpx.Response(200, headers={"content-length": "4", "content-range": "bytes 0-3/4"}, content=b"%PDF")

        with patch.object(httpx.AsyncHTTPTransport, "handle_async_request", new=httpx.MockTransport(remote).handle_async_request):
            with self.assertRaises(PermissionError):
                await InternalSourceReader("https://system.invalid").read(
                    token="addp_at_user", locator=LOCATOR, storage_ref="bucket/doc.pdf"
                )

        def wrong_format(request):
            return httpx.Response(200, headers={"content-length": "4"}, content=b"text")

        with patch.object(httpx.AsyncHTTPTransport, "handle_async_request", new=httpx.MockTransport(wrong_format).handle_async_request):
            with self.assertRaises(PermissionError):
                await InternalSourceReader("https://system.invalid").read(
                    token="addp_at_user", locator=LOCATOR, storage_ref="bucket/doc.pdf"
                )

    async def test_manager_reader_keeps_engine_guard(self):
        def remote(request):
            if request.url.path == "/api/v1/manager/engines":
                return httpx.Response(200, json={"data": [{"id": 4, "engine_type": "rustfs"}]})
            self.assertEqual(request.url.path, "/api/v1/manager/storage-stream")
            return httpx.Response(200, headers={"content-length": str(len(PDF))}, content=PDF)

        with patch.object(httpx.AsyncHTTPTransport, "handle_async_request", new=httpx.MockTransport(remote).handle_async_request):
            result = await ManagerSourceReader("https://manager.invalid").read(
                token="addp_at_user", locator=LOCATOR, storage_ref="bucket/doc.pdf"
            )
        self.assertEqual(result, PDF)

    async def test_manager_reader_rejects_non_rustfs_engine_before_stream(self):
        paths = []

        def remote(request):
            paths.append(request.url.path)
            return httpx.Response(200, json={"data": [{"id": 4, "engine_type": "postgresql"}]})

        with patch.object(httpx.AsyncHTTPTransport, "handle_async_request", new=httpx.MockTransport(remote).handle_async_request):
            with self.assertRaises(PermissionError):
                await ManagerSourceReader("https://manager.invalid").read(
                    token="addp_at_user", locator=LOCATOR, storage_ref="bucket/doc.pdf"
                )
        self.assertEqual(paths, ["/api/v1/manager/engines"])
