import unittest
from unittest.mock import patch

import httpx

from addp_common.client import OAuthServiceTokenSource, ServiceTokenError
from addp_common.client.service_token import SyncOAuthServiceTokenSource


TEST_CLIENT_SECRET = "test-service-client-secret-32bytes"


class ServiceTokenDiagnosticsTests(unittest.IsolatedAsyncioTestCase):
    async def test_async_source_classifies_malformed_success_response_as_retryable(self):
        malformed_body = b'{"access_token":"addp_at_sensitive_token"'

        async def handler(_request):
            return httpx.Response(
                200,
                content=malformed_body,
                headers={"Content-Type": "application/json; charset=utf-8"},
            )

        source = OAuthServiceTokenSource(
            "http://system",
            "addp-agent",
            TEST_CLIENT_SECRET,
            transport=httpx.MockTransport(handler),
        )
        try:
            with self.assertRaises(ServiceTokenError) as raised:
                await source.platform_token()
        finally:
            await source.close()

        error = raised.exception
        self.assertEqual(error.code, "service_token_response_malformed")
        self.assertTrue(error.retryable)
        self.assertEqual(error.response_reason, "json_decode_failed")
        self.assertEqual(error.response_content_type, "application/json; charset=utf-8")
        self.assertEqual(error.response_body_bytes, len(malformed_body))
        self.assertNotIn("addp_at_sensitive_token", str(error))

    def test_sync_source_classifies_semantic_success_response_as_deterministic(self):
        body = {
            "access_token": "addp_at_valid",
            "token_type": "bearer",
            "expires_in": 300,
            "scope": "addp.api",
            "refresh_token": "addp_rt_sensitive",
        }

        def handler(_request):
            return httpx.Response(200, json=body)

        source = SyncOAuthServiceTokenSource(
            "http://system",
            "addp-model3d",
            TEST_CLIENT_SECRET,
            transport=httpx.MockTransport(handler),
        )
        try:
            with self.assertRaises(ServiceTokenError) as raised:
                source.platform_token()
        finally:
            source.close()

        error = raised.exception
        self.assertEqual(error.code, "service_token_response_invalid")
        self.assertFalse(error.retryable)
        self.assertEqual(error.response_reason, "unexpected_fields")
        self.assertGreater(error.response_body_bytes, 0)
        self.assertNotIn("addp_rt_sensitive", str(error))


class RenewalTests(unittest.IsolatedAsyncioTestCase):
    async def test_cold_and_steady_renewals(self):
        requests = 0

        def issue(request):
            nonlocal requests
            requests += 1
            return httpx.Response(200, json={
                "access_token": f"addp_at_{requests}", "token_type": "Bearer", "expires_in": ttl
            })

        for ttl in (30, 120, 239, 240, 299, 300):
            for cls in (OAuthServiceTokenSource, SyncOAuthServiceTokenSource):
                source = cls("https://system.test", "test", TEST_CLIENT_SECRET, transport=httpx.MockTransport(issue))
                sync = isinstance(source, SyncOAuthServiceTokenSource)
                try:
                    for key in ("platform", "tenant:1"):
                        async def get():
                            token = source.platform_token() if key == "platform" else source.token(1)
                            return token if sync else await token

                        with patch("addp_common.client.service_token.time.time", return_value=1000) as clock:
                            first = await get()
                            deadline = source._cache[key].refresh_at
                            advance = 1000 + ttl - 30 - deadline
                            expected = range(15) if key == "platform" else range(45, 75)
                            self.assertIn(advance, expected if ttl >= 240 else [0])
                            if deadline > 1000:
                                clock.return_value = deadline - 0.01
                                self.assertEqual(await get(), first)
                            clock.return_value = deadline
                            self.assertNotEqual(await get(), first)
                            self.assertEqual(source._cache[key].refresh_at, deadline + ttl - 30)
                finally:
                    if sync:
                        source.close()
                    else:
                        await source.close()


if __name__ == "__main__":
    unittest.main()
