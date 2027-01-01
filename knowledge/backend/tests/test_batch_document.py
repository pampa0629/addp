"""Private handoff and preparation; no live System, Security or document access."""

from dataclasses import replace
from datetime import UTC, datetime, timedelta
from hashlib import sha256
from io import BytesIO
import json
import unittest
from unittest.mock import AsyncMock, patch
from uuid import uuid4

import httpx

from batch_authorization import _manifest
from batch_document import prepare_batch_document, prepare_from_executor, recover_from_executor
from batch_ingest import BatchSource, build_batch_plan
from batch_state import BatchRecord
from batch_worker import BatchWorkerConflict, claim_next, request_cancel
from flow import PARSER_VERSION, NORMALIZATION_PROFILE
from protection import PHONE, Projection, ProjectionStore, snapshot_hash


class TestLeasedDocument(unittest.IsolatedAsyncioTestCase):
    async def test_cleanup_rejects_incomplete_or_ambiguous_target_before_lookup(self):
        target = {"tenant_id": 7, "library_id": 1, "engine_id": 4, "item_id": 910, "generation": str(uuid4())}
        for invalid in (
            {**target, "tenant_id": True}, {**target, "library_id": 0}, {**target, "item_id": 2**63},
            {**target, "engine_id": "4"}, {**target, "generation": None}, {**target, "extra": 1},
            {**target, "generation": "00000000-0000-0000-0000-000000000000"},
            {k: v for k, v in target.items() if k != "generation"},
        ):
            with self.assertRaises(PermissionError):
                await recover_from_executor(BytesIO(json.dumps(invalid).encode()), db=self.db, index=None)
        raw = json.dumps(target).encode()
        for invalid in (raw + b" " * 257, raw[:-1] + b', "tenant_id": 7}', raw[:-1], raw + raw):
            with self.assertRaises(PermissionError):
                await recover_from_executor(BytesIO(invalid), db=self.db, index=None)
        self.db.execute.assert_not_awaited()

    def setUp(self):
        self.db, self.tokens, self.guard = AsyncMock(), AsyncMock(), AsyncMock()
        self.db.execute.return_value.fetchone.return_value = (12, None)
        self.tokens.token.return_value = "synthetic-machine"
        self.store = self.enterContext(patch("batch_authorization.BatchStore")).return_value
        self.protection = ProjectionStore(self.db, "", None, False)
        self.operations = []
        self.after_read = None
        self.verify_status = 204
        self.parser = AsyncMock(side_effect=self.parse)
        self.text = "synthetic 13661384499"
        self.configure("pdf", b"%PDF-example")
        self.enterContext(patch.object(httpx.AsyncHTTPTransport, "handle_async_request",
                                       new=httpx.MockTransport(self.system).handle_async_request))

    def configure(self, fmt, data):
        self.data = data
        digest = sha256(data).hexdigest()
        source = BatchSource(8, "folder/no-extension", digest)
        record = BatchRecord(uuid4(), build_batch_plan(7, 2, [source]), {source.idempotency_key: "pending"}, "planned")
        self.claim = claim_next(record)
        self.store.get = AsyncMock(return_value=self.claim.record)
        config = {"version": 1, "batch_id": str(record.batch), "library_id": 2, "entries": [{
            "engine_id": 4, "item_id": 8, "relative_path": source.relative_path, "source_digest": digest,
            "format": fmt, "item_type": "file", "storage_ref": "no-extension",
            "fingerprint": sha256(b"4:no-extension").hexdigest(),
        }]}
        self.input = {
            "execution_id": str(uuid4()), "attempt": 1, "lease_token": str(uuid4()), "tenant_id": 7,
            "membership_id": 12, "authorization_id": 31, "item_id": 8,
            "expires_at": (datetime.now(UTC) + timedelta(minutes=10)).isoformat(),
            "config_digest": _manifest(json.dumps(config).encode(), record)[0], "config": config,
        }

    def system(self, request):
        op = json.loads(request.content)["operation"]
        self.operations.append(op)
        if op == "read":
            if self.after_read:
                self.after_read()
            return httpx.Response(200, content=self.data, headers={"Content-Type": "application/octet-stream"})
        return httpx.Response(self.verify_status if op == "verify" else 204)

    async def parse(self, check, read, digest):
        await check()
        first = await read()
        self.assertIs(first, await read())
        self.assertEqual(sha256(first).hexdigest(), digest)
        return [{"text": self.text, "location": {"page": 1, "type": "pdf", "source_hash": digest}}]

    async def prepare(self, raw=None, *, index=None):
        return await prepare_batch_document(
            json.dumps(self.input).encode() if raw is None else raw, self.claim, db=self.db,
            origin="https://system.invalid", tokens=self.tokens, require_current=self.guard,
            parser=self.parser, protection=self.protection, index=index,
        )

    def enable_masking(self):
        self.protection.enabled = True
        self.protection.sync = AsyncMock()
        self.protection.lock_current = AsyncMock()
        self.protection.require = AsyncMock(return_value=Projection(
            "projection", "rev", "active", snapshot_hash(self.text, False, PARSER_VERSION, NORMALIZATION_PROFILE),
            ({"component": {"key": "$document.text"}, "action": "index", "decision": {
                "effect": "mask", "algorithm": PHONE,
                "parameters": {"exact_runes": 11, "prefix_runes": 3, "suffix_runes": 4, "replacement": "****"},
            }},), None,
        ))

        self.protection.require_index_policy = AsyncMock(return_value=self.protection.require.return_value)

    async def test_missing_policy_rejects_before_system_read(self):
        self.enable_masking()
        self.protection.require_index_policy.side_effect = PermissionError("released")
        with self.assertRaises(PermissionError):
            await self.prepare()
        self.protection.require_index_policy.assert_awaited_once_with(
            7, self.input["config"]["entries"][0]["fingerprint"], 4,
        )
        self.assertFalse(self.operations)
        self.parser.assert_not_awaited()

    async def test_revision_changed_during_read_discards_bytes_before_parsing(self):
        self.enable_masking()
        initial = self.protection.require.return_value
        self.protection.require_index_policy.side_effect = [initial, replace(initial, revision="new")]
        with self.assertRaises(PermissionError):
            await self.prepare()
        self.assertEqual(self.operations, ["read"])
        self.parser.assert_not_awaited()

    async def test_revision_changed_during_parsing_prevents_verify(self):
        self.enable_masking()
        self.protection.require.return_value = replace(self.protection.require.return_value, revision="new")
        with self.assertRaises(PermissionError):
            await self.prepare()
        self.assertEqual(self.operations, ["read", "check"])
        self.protection.lock_current.assert_not_awaited()

    async def test_pdf_checks_once_per_boundary_and_protects_before_return(self):
        self.enable_masking()
        result = await self.prepare()
        self.assertEqual(result.document.key, (7, 2, 4, 8))
        self.assertEqual(self.operations, ["read", "check", "verify"])
        self.assertEqual(result.parts[0]["location"]["page"], 1)
        self.assertEqual(result.parts[0]["text"], "synthetic 136****4499")
        self.assertNotIn("synthetic", repr(result))
        self.assertNotIn(self.input["lease_token"], repr(result))
        self.assertEqual(self.guard.await_count, 6)
        self.assertEqual(self.protection.require_index_policy.await_count, 2)
        self.protection.require.assert_awaited_once_with(
            7, self.input["config"]["entries"][0]["fingerprint"], self.text, False,
            PARSER_VERSION, NORMALIZATION_PROFILE,
        )
        self.protection.lock_current.assert_awaited_once_with(7, result.protection_binding)

    async def test_writer_requires_bound_generation_before_read(self):
        index = AsyncMock()
        for change in ({}, {"generation": None}, {"generation": "AAAAAAAA-AAAA-AAAA-AAAA-AAAAAAAAAAAA"},
                       {"generation": "00000000-0000-0000-0000-000000000000"}):
            with self.subTest(change=change), self.assertRaises(PermissionError):
                await self.prepare(json.dumps(self.input | change).encode(), index=index)
        self.input["generation"] = str(uuid4())
        with self.assertRaises(PermissionError):
            await self.prepare()
        self.assertFalse(self.operations)
        index.write.assert_not_awaited()

    async def test_only_protected_text_staged_and_projection_rechecked_after_write(self):
        self.enable_masking()
        generation = uuid4()
        self.input["generation"] = str(generation)
        index = AsyncMock()
        receipt = AsyncMock()
        receipt.reserve.return_value = True
        async def write(doc, version, parts, vectors, *, submitted):
            self.assertEqual(version, generation)
            self.assertIsNone(vectors)
            self.assertEqual(parts[0]["text"], "synthetic 136****4499")
            await submitted(0, "2027-01-01T00:00:00Z")
            self.protection.lock_current.side_effect = PermissionError("projection changed")
        index.write.side_effect = write
        with patch("batch_document.Delivery", return_value=receipt) as factory:
            with self.assertRaisesRegex(PermissionError, "projection changed"):
                await self.prepare(index=index)
        factory.assert_called_once_with(self.db, index, generation, "write")
        receipt.submitted.assert_awaited_once()
        self.assertEqual(self.operations, ["read", "check", "verify", "check", "verify"])
        receipt.reject.assert_awaited_once_with(index.write.await_args.args[0], unresolved=True)

    async def test_cancel_after_reserving_delivery_stops_dispatch(self):
        self.input["generation"] = str(uuid4())
        index = AsyncMock()
        receipt = AsyncMock()
        async def cancel(doc):
            self.store.get.return_value = request_cancel(self.claim.record)
            return True
        receipt.reserve.side_effect = cancel
        with patch("batch_document.Delivery", return_value=receipt):
            with self.assertRaises(BatchWorkerConflict):
                await self.prepare(index=index)
        index.write.assert_not_awaited()
        receipt.reject.assert_awaited_once_with(receipt.reserve.await_args.args[0], unresolved=False)

    async def test_markdown_uses_existing_line_parser(self):
        self.configure("markdown", b"# heading\n\nsecond")
        result = await self.prepare()
        self.assertEqual(self.operations, ["read", "check", "verify"])
        self.assertEqual(result.parts[-1]["location"]["line_start"], 3)
        self.assertEqual(result.parts[-1]["location"]["type"], "markdown")
        self.parser.assert_not_awaited()

    async def test_malformed_or_mismatched_handoff_never_opens_source(self):
        for changes in ({"tenant_id": 8}, {"item_id": 9}, {"attempt": True}, {"attempt": 2},
                        {"authorization_id": 0}, {"membership_id": None}, {"lease_token": "bad"},
                        {"execution_id": "bad"}, {"expires_at": "2000-01-01T00:00:00Z"},
                        {"config_digest": "0" * 64}, {"user_token": "forbidden"}):
            with self.subTest(changes=changes), self.assertRaises(PermissionError):
                await self.prepare(json.dumps(dict(self.input, **changes)).encode())
        with self.assertRaises(PermissionError):
            await self.prepare(json.dumps(self.input).replace('"attempt": 1', '"attempt": 1,"attempt": 1').encode())
        self.protection = None
        with self.assertRaises(PermissionError):
            await self.prepare()
        self.tokens.token.assert_not_awaited()
        self.assertFalse(self.operations)

    async def test_pipe_requires_fresh_exact_approval_before_opening_source(self):
        raw = json.dumps(self.input).encode()
        for reply in (b"", b"false\n", b"true", b"true!\n"):
            writer = BytesIO()
            with self.subTest(reply=reply), self.assertRaises(PermissionError):
                await prepare_from_executor(
                    BytesIO(raw + b"\n" + reply), writer, self.claim, db=self.db, origin="https://system.invalid",
                    tokens=self.tokens, parser=self.parser, protection=self.protection,
                )
            self.assertEqual(writer.getvalue(), sha256(raw).hexdigest().encode() + b"\n")
        self.assertEqual(self.operations, [])
        self.parser.assert_not_awaited()

    async def test_cancellation_during_read_never_parses(self):
        self.after_read = lambda: setattr(self.store.get, "return_value", request_cancel(self.claim.record))
        with self.assertRaises(BatchWorkerConflict):
            await self.prepare()
        self.assertEqual(self.operations, ["read"])
        self.parser.assert_not_awaited()

    async def test_lease_lost_while_parsing_prevents_verification(self):
        self.guard.side_effect = [None, None, PermissionError("lease expired")]
        with self.assertRaises(PermissionError):
            await self.prepare()
        self.parser.assert_awaited_once()
        self.assertEqual(self.operations, ["read"])

    async def test_changed_source_or_revocation_at_verify_discards_parts(self):
        for status, error in ((403, PermissionError), (409, BatchWorkerConflict)):
            self.verify_status = status
            self.operations.clear()
            with self.subTest(status=status), self.assertRaises(error):
                await self.prepare()
            self.assertEqual(self.operations, ["read", "check", "verify"])

    async def test_cancel_during_protection_sync_stops_before_verify(self):
        self.enable_masking()
        self.protection.sync.side_effect = lambda tenant: setattr(
            self.store.get, "return_value", request_cancel(self.claim.record)
        )
        with self.assertRaises(BatchWorkerConflict):
            await self.prepare()
        self.assertEqual(self.operations, ["read", "check"])
        self.protection.lock_current.assert_not_awaited()

    async def test_stale_projection_at_either_boundary_discards_parts(self):
        self.enable_masking()
        projection = self.protection.require.return_value
        self.protection.require.return_value = replace(projection, source_snapshot_hash="stale")
        with self.assertRaises(PermissionError):
            await self.prepare()
        self.assertEqual(self.operations, ["read", "check"])
        self.operations.clear()
        self.protection.require.return_value = projection
        self.protection.lock_current.side_effect = PermissionError("changed")
        with self.assertRaises(PermissionError):
            await self.prepare()
        self.assertEqual(self.operations, ["read", "check", "verify"])
