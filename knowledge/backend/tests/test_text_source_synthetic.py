"""Synthetic source-stream to text-ingest contract.

The test uses only an HTTP transport double.  It proves that the internal text
boundary can consume a protected System source stream without assuming Manager
or Inference exists.  It does not create an index or read a business object.
"""

import hashlib
import unittest
from unittest.mock import patch

import httpx

from document_ingest import parse_document_text
from format_facts import FormatFacts
from source import InternalSourceReader


class TestTextSourceSynthetic(unittest.IsolatedAsyncioTestCase):
    async def test_system_stream_and_meta_text_facts_produce_line_citations(self):
        data = "第一行\n\n第二段\n".encode()
        calls = []

        def remote(request):
            calls.append((request.url.path, request.url.params, request.headers["authorization"]))
            return httpx.Response(200, headers={"content-length": str(len(data))}, content=data)

        with patch.object(
            httpx.AsyncHTTPTransport,
            "handle_async_request",
            new=httpx.MockTransport(remote).handle_async_request,
        ):
            reader = InternalSourceReader("https://system.invalid")
            body = await reader.read(
                token="synthetic-user",
                locator="addp://engine/4/path/docs/notes.txt?type=file&item_id=7",
                storage_ref="docs/notes.txt",
                source_format="text",
            )

        digest = hashlib.sha256(body).hexdigest()
        parts = parse_document_text(body, digest, FormatFacts("text", "document", "single"))

        self.assertEqual(body, data)
        self.assertEqual([part["text"] for part in parts], ["第一行", "第二段"])
        self.assertEqual(parts[1]["location"], {
            "type": "text",
            "source_hash": digest,
            "source_digest": digest,
            "line_start": 3,
            "line_end": 3,
        })
        self.assertEqual(calls[0][0], "/api/v1/system/knowledge/source-stream")
        self.assertEqual(calls[0][1]["storage_ref"], "docs/notes.txt")
        self.assertEqual(calls[0][2], "Bearer synthetic-user")

    async def test_markdown_is_sanitized_before_long_text_is_split(self):
        data = (
            "safe " * 900
            + "<script>alert('cross-part')</script>\n\n"
            + "[unsafe](java\nscript:alert('link'))\n"
        ).encode()
        digest = hashlib.sha256(data).hexdigest()

        parts = parse_document_text(data, digest, FormatFacts("markdown", "document", "single"))
        text = "\n".join(part["text"] for part in parts)

        self.assertGreater(len(parts), 1)
        self.assertNotIn("<script", text.lower())
        self.assertNotIn("alert", text.lower())
        self.assertNotIn("javascript", text.lower())
        self.assertTrue(all(part["location"]["type"] == "markdown" for part in parts))

    async def test_non_document_facts_fail_closed(self):
        digest = hashlib.sha256(b"content").hexdigest()
        with self.assertRaises(PermissionError):
            parse_document_text(b"content", digest, FormatFacts("text", "table", "single"))

    async def test_digest_mismatch_is_rejected_without_source_reparse(self):
        with self.assertRaises(PermissionError):
            parse_document_text(b"content", "0" * 64, FormatFacts("text", "document", "single"))


if __name__ == "__main__":
    unittest.main()
