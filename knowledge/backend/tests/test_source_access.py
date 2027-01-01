import unittest
from types import SimpleNamespace
from unittest.mock import patch

import httpx

from access import RequestAccess
from flow import Document
from source import SourceAuthorizationBoundaryChanged, SourceAuthorizationRequired


class _MetaClient:
    def __init__(self, *args, **kwargs):
        pass

    async def __aenter__(self):
        return self

    async def __aexit__(self, *args):
        return None

    async def get(self, path):
        return {
            "id": 7,
            "engine_id": 4,
            "tenant_id": 1,
            "item_type": "file",
            "full_name": "docs/manual.pdf",
            "attributes": {"item": {"format": "pdf", "data_type": "document", "layout": "single"}},
        }


class TestSourceAuthorizationProbe(unittest.IsolatedAsyncioTestCase):
    def _access(self):
        access = RequestAccess(
            None,
            SimpleNamespace(meta_url="https://meta.invalid", system_url="https://system.invalid"),
            "addp_at_user",
            None,
            None,
        )

        async def allow_library(*args):
            return None

        access.require_library = allow_library
        return access

    async def test_only_explicit_source_denial_offers_a_read_request(self):
        code = "source_authorization_required"
        for status, headers, expected in (
            (403, {"X-ADDP-Error-Code": code}, SourceAuthorizationRequired),
            (403, {}, PermissionError),
            (403, {"X-ADDP-Error-Code": "forbidden"}, PermissionError),
            (401, {"X-ADDP-Error-Code": code}, PermissionError),
        ):
            def remote(request):
                self.assertEqual(request.method, "HEAD")
                return httpx.Response(status, headers=headers)

            with (
                self.subTest(status=status, headers=headers),
                patch("access.MetaClient", _MetaClient),
                patch.object(
                    httpx.AsyncHTTPTransport,
                    "handle_async_request",
                    new=httpx.MockTransport(remote).handle_async_request,
                ),
            ):
                with self.assertRaises(PermissionError) as raised:
                    await self._access().check_source_read(Document(1, 9, 4, 7), "pdf")
                self.assertIs(type(raised.exception), expected)

    async def test_head_boundary_error_uses_response_header_without_body(self):
        def remote(request):
            self.assertEqual(request.method, "HEAD")
            return httpx.Response(409, headers={"X-ADDP-Error-Code": "authorization_boundary_changed"})

        with (
            patch("access.MetaClient", _MetaClient),
            patch.object(
                httpx.AsyncHTTPTransport,
                "handle_async_request",
                new=httpx.MockTransport(remote).handle_async_request,
            ),
            self.assertRaises(SourceAuthorizationBoundaryChanged),
        ):
            await self._access().check_source_read(Document(1, 9, 4, 7), "pdf")

    async def test_head_boundary_error_falls_back_to_json_body(self):
        def remote(request):
            self.assertEqual(request.method, "HEAD")
            return httpx.Response(409, json={"error_code": "authorization_boundary_changed"})

        with (
            patch("access.MetaClient", _MetaClient),
            patch.object(
                httpx.AsyncHTTPTransport,
                "handle_async_request",
                new=httpx.MockTransport(remote).handle_async_request,
            ),
            self.assertRaises(SourceAuthorizationBoundaryChanged),
        ):
            await self._access().check_source_read(Document(1, 9, 4, 7), "pdf")


if __name__ == "__main__":
    unittest.main()
