import unittest
from unittest.mock import patch

import httpx

from source import InternalSourceReader, ManagerSourceReader, SourceAuthorizationRequired


PDF = b"%PDF-1.7\nsynthetic"
LOCATOR = "addp://engine/4/path/bucket/doc.pdf?type=object&item_id=7"
FILE_LOCATOR = "addp://engine/9/path/docs/doc.pdf?type=file&item_id=8"


class TestSourceReaders(unittest.IsolatedAsyncioTestCase):
    async def test_source_denial_has_stable_authorization_error(self):
        def remote(request):
            return httpx.Response(403, json={"error_code": "source_read_denied"})

        with patch.object(
            httpx.AsyncHTTPTransport,
            "handle_async_request",
            new=httpx.MockTransport(remote).handle_async_request,
        ):
            with self.assertRaises(SourceAuthorizationRequired) as raised:
                await InternalSourceReader("https://system.invalid").read(
                    token="addp_at_user", locator=LOCATOR, storage_ref="bucket/doc.pdf", source_format="pdf"
                )
        self.assertEqual(raised.exception.error_code, "source_authorization_required")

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
                token="addp_at_user", locator=LOCATOR, storage_ref="bucket/doc.pdf", source_format="pdf"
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

    async def test_internal_reader_rejects_range_and_non_pdf(self):
        def remote(request):
            return httpx.Response(200, headers={"content-length": "4", "content-range": "bytes 0-3/4"}, content=b"%PDF")

        with patch.object(httpx.AsyncHTTPTransport, "handle_async_request", new=httpx.MockTransport(remote).handle_async_request):
            with self.assertRaises(PermissionError):
                await InternalSourceReader("https://system.invalid").read(
                    token="addp_at_user", locator=LOCATOR, storage_ref="bucket/doc.pdf", source_format="pdf"
                )

        def wrong_format(request):
            return httpx.Response(200, headers={"content-length": "4"}, content=b"text")

        with patch.object(httpx.AsyncHTTPTransport, "handle_async_request", new=httpx.MockTransport(wrong_format).handle_async_request):
            with self.assertRaises(PermissionError):
                await InternalSourceReader("https://system.invalid").read(
                    token="addp_at_user", locator=LOCATOR, storage_ref="bucket/doc.pdf", source_format="pdf"
                )

    async def test_internal_reader_rejects_invalid_or_incomplete_content_length(self):
        cases = (
            ({"content-length": str(len(PDF) - 1)}, PDF),
            ({"content-length": str(len(PDF) + 1)}, PDF[:-1]),
        )
        for headers, content in cases:
            def remote(request, headers=headers, content=content):
                return httpx.Response(200, headers=headers, content=content)

            with patch.object(
                httpx.AsyncHTTPTransport,
                "handle_async_request",
                new=httpx.MockTransport(remote).handle_async_request,
            ):
                with self.subTest(headers=headers, content_length=len(content)), self.assertRaises(PermissionError):
                    await InternalSourceReader("https://system.invalid").read(
                        token="addp_at_user", locator=LOCATOR, storage_ref="bucket/doc.pdf", source_format="pdf"
                    )

    async def test_internal_reader_uses_meta_format_over_storage_suffix(self):
        for storage_ref, content, source_format in (
            ("bucket/readme.txt", "合成文档".encode(), "text"),
            ("bucket/readme.md", b"# Synthetic", "markdown"),
            ("bucket/readme.markdown", b"## Synthetic", "markdown"),
            ("bucket/readme.bin", b"canonical text", "text"),
        ):
            def remote(request, content=content):
                return httpx.Response(200, headers={"content-length": str(len(content))}, content=content)

            with patch.object(
                httpx.AsyncHTTPTransport,
                "handle_async_request",
                new=httpx.MockTransport(remote).handle_async_request,
            ):
                result = await InternalSourceReader("https://system.invalid").read(
                    token="addp_at_user", locator=LOCATOR, storage_ref=storage_ref, source_format=source_format
                )
            self.assertEqual(result, content)

    async def test_internal_reader_rejects_non_string_format_and_invalid_length(self):
        def remote(request):
            return httpx.Response(200, headers={"content-length": "not-a-number"}, content=PDF)

        with patch.object(
            httpx.AsyncHTTPTransport,
            "handle_async_request",
            new=httpx.MockTransport(remote).handle_async_request,
        ):
            with self.assertRaises(PermissionError):
                await InternalSourceReader("https://system.invalid").read(
                    token="addp_at_user", locator=LOCATOR, storage_ref="bucket/doc.pdf", source_format="pdf"
                )

        for source_format in (None, [], {"format": "pdf"}, "PDF"):
            with self.subTest(source_format=source_format), self.assertRaises(PermissionError):
                await InternalSourceReader("https://system.invalid").read(
                    token="addp_at_user", locator=LOCATOR, storage_ref="bucket/doc.pdf", source_format=source_format
                )

    async def test_internal_reader_rejects_unknown_or_invalid_canonical_format(self):
        cases = (
            ("bucket/data.csv", b"a,b", "csv"),
            ("bucket/readme.txt", b"\xff\xfe", "text"),
            ("bucket/readme.txt", b"%PDF-1.7", "text"),
        )
        for storage_ref, content, source_format in cases:
            def remote(request, content=content):
                return httpx.Response(200, headers={"content-length": str(len(content))}, content=content)

            with patch.object(
                httpx.AsyncHTTPTransport,
                "handle_async_request",
                new=httpx.MockTransport(remote).handle_async_request,
            ):
                with self.assertRaises(PermissionError):
                    await InternalSourceReader("https://system.invalid").read(
                        token="addp_at_user", locator=LOCATOR, storage_ref=storage_ref, source_format=source_format
                    )

    async def test_manager_reader_uses_manager_storage_stream(self):
        def remote(request):
            self.assertEqual(request.url.path, "/api/v1/manager/storage-stream")
            self.assertEqual(request.url.params["locator"], LOCATOR)
            return httpx.Response(200, headers={"content-length": str(len(PDF))}, content=PDF)

        with patch.object(httpx.AsyncHTTPTransport, "handle_async_request", new=httpx.MockTransport(remote).handle_async_request):
            result = await ManagerSourceReader("https://manager.invalid").read(
                token="addp_at_user", locator=LOCATOR, storage_ref="bucket/doc.pdf", source_format="pdf"
            )
        self.assertEqual(result, PDF)

    async def test_manager_reader_reuses_storage_stream_for_object_and_file_engines(self):
        paths = []

        def remote(request):
            paths.append(request.url.path)
            self.assertEqual(request.url.path, "/api/v1/manager/storage-stream")
            return httpx.Response(200, headers={"content-length": str(len(PDF))}, content=PDF)

        with patch.object(httpx.AsyncHTTPTransport, "handle_async_request", new=httpx.MockTransport(remote).handle_async_request):
            for locator, storage_ref in ((LOCATOR, "bucket/doc.pdf"), (FILE_LOCATOR, "docs/doc.pdf")):
                with self.subTest(locator=locator):
                    result = await ManagerSourceReader("https://manager.invalid").read(
                        token="addp_at_user", locator=locator, storage_ref=storage_ref, source_format="pdf"
                    )
                    self.assertEqual(result, PDF)
        self.assertEqual(paths, ["/api/v1/manager/storage-stream"] * 2)
