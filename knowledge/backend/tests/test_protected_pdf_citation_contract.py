"""Protected PDF citations return only the requested protected part."""

import unittest
from hashlib import sha256
from types import SimpleNamespace
from uuid import uuid4

from addp_common.auth import AuthorizationContext
from flow import Citation, Document, Knowledge


class _Result:
    def __init__(self, row=None):
        self.row = row

    async def fetchone(self):
        return self.row


class _Database:
    autocommit = True

    def __init__(self, generation, parts, digest):
        self.generation = generation
        self.parts = parts
        self.digest = digest

    async def execute(self, statement, params=()):
        if statement.startswith("SELECT generation,digest,source_format,profile,model_version,deployment"):
            return _Result((self.generation, self.digest, "pdf", "", None, None))
        if statement.startswith("SELECT parts FROM pdf_generation"):
            return _Result((self.parts,))
        if statement.startswith("SELECT 1 FROM pdf_generation"):
            return _Result((1,))
        raise AssertionError(f"unexpected SQL: {statement}")


class _Access:
    def __init__(self, data):
        self.user = AuthorizationContext(principal_id=11, tenant_id=1, tenant_membership_id=21)
        self.data = data
        self.digest = sha256(data).hexdigest()
        self.protection = SimpleNamespace(enabled=True)
        self.protection_calls = []
        self.read_calls = 0
        self.revoked = False

    async def current_digest(self, doc, operation):
        return self.digest

    async def require_library(self, doc, operation):
        return None

    async def authorize_document(self, doc, allowed_formats):
        self.authorize_formats = tuple(allowed_formats)
        if self.revoked:
            raise PermissionError("source revoked")
        return "pdf"

    async def require_protected_generation(self, doc, generation):
        self.protection_calls.append(generation)

    async def read(self, doc, operation="read"):
        self.read_calls += 1
        return self.data

    async def protect_parts(self, doc, parts, action, parser_version, normalization_profile):
        self.protect_action = (action, parser_version, normalization_profile)
        return [
            dict(part, text=f"protected-{index}")
            for index, part in enumerate(parts)
        ]


class TestProtectedPdfCitationContract(unittest.IsolatedAsyncioTestCase):
    async def test_open_returns_only_requested_protected_part_and_location(self):
        data = b"%PDF-1.4\nfirst\nsecond\n"
        generation = uuid4()
        parts = [
            {"text": "first", "location": {"type": "pdf", "page": 1, "source_hash": "a" * 64}},
            {"text": "second", "location": {"type": "pdf", "page": 2, "source_hash": "a" * 64}},
        ]

        async def parse(check, read, digest):
            await check()
            self.assertEqual(await read(), data)
            # The reader protocol may request the snapshot more than once.
            # Knowledge must serve the already-authorized bytes each time.
            self.assertEqual(await read(), data)
            self.assertEqual(digest, sha256(data).hexdigest())
            return parts

        access = _Access(data)
        service = Knowledge(_Database(generation, parts, access.digest), parse, None, "", object())
        content, location = await service.open(access, Citation(Document(1, 2, 4, 7), generation, 1))

        self.assertEqual(content, b"protected-1")
        self.assertEqual(location, {"type": "protected-text", "page": 2, "source_hash": "a" * 64})
        self.assertEqual(access.protection_calls, [generation])
        self.assertEqual(access.read_calls, 1)

    async def test_open_rechecks_meta_and_generation_before_delivery(self):
        data = b"%PDF-1.4\nfirst\n"
        generation = uuid4()
        parts = [{"text": "first", "location": {"type": "pdf", "page": 1, "source_hash": "a" * 64}}]
        access = _Access(data)

        async def parse(check, read, digest):
            await check()
            self.assertEqual(await read(), data)
            access.revoked = True
            return parts

        service = Knowledge(_Database(generation, parts, access.digest), parse, None, "", object())
        with self.assertRaises(PermissionError):
            await service.open(access, Citation(Document(1, 2, 4, 7), generation, 0))
        self.assertEqual(access.read_calls, 1)

    async def test_open_rejects_protection_output_without_requested_part(self):
        data = b"%PDF-1.4\nfirst\n"
        generation = uuid4()
        parts = [{"text": "first", "location": {"type": "pdf", "page": 1, "source_hash": "a" * 64}}]

        async def parse(check, read, digest):
            await check()
            await read()
            return parts

        access = _Access(data)

        async def drop_part(doc, parsed, action, parser_version, normalization_profile):
            return []

        access.protect_parts = drop_part
        service = Knowledge(_Database(generation, parts, access.digest), parse, None, "", object())
        with self.assertRaises(PermissionError):
            await service.open(access, Citation(Document(1, 2, 4, 7), generation, 0))


if __name__ == "__main__":
    unittest.main()
