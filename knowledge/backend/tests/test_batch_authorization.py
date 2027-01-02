"""System authorization transport with synthetic identities and no live grants."""

from dataclasses import replace
from datetime import UTC, datetime, timedelta
from hashlib import sha256
import json
from types import SimpleNamespace
import unittest
from unittest.mock import AsyncMock, call, patch
from uuid import UUID, uuid4

import httpx

from batch_authorization import BatchLease, access_batch_document, issue_batch_grant
from batch_ingest import BatchSource, build_batch_plan
from batch_state import BatchRecord
from batch_worker import BatchWorkerConflict, claim_next, request_cancel

ORIGIN = "https://system.invalid"
PDF = b"%PDF-" + b"x" * 65536
BINARY = {"Content-Type": "application/octet-stream"}


class TestBatchAuthorization(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.lease = BatchLease(uuid4(), 1, uuid4())
        self.access = SimpleNamespace(
            user=SimpleNamespace(tenant_id=7, tenant_membership_id=12), settings=SimpleNamespace(system_url=ORIGIN),
            library=AsyncMock(), db=None, _token="addp_at_synthetic_user",
        )
        self.tokens = SimpleNamespace(token=AsyncMock(return_value="addp_at_synthetic_machine"))
        self.guard = AsyncMock()
        self.db = AsyncMock()
        self.member = self.db.execute.return_value.fetchone
        self.member.return_value = (11, "editor")
        item = BatchSource(8, "目录/a<&>.pdf", sha256(PDF).hexdigest())
        plan = build_batch_plan(7, 2, [item])
        self.record = BatchRecord(uuid4(), plan, {item.idempotency_key: "pending"}, "planned")
        self.claim = claim_next(self.record)
        self.store = self.enterContext(patch("batch_authorization.BatchStore")).return_value
        self.store.get = AsyncMock(return_value=self.record)
        self.store.resolve_directories = AsyncMock(return_value={("目录",): 17})
        self.config = {
            "version": 1, "library_id": 2, "batch_id": str(self.record.batch),
            "entries": [{"item_id": 8, "engine_id": 4, "format": "pdf", "relative_path": item.relative_path,
                         "item_type": "file", "storage_ref": "docs/a.pdf", "source_digest": item.source_digest,
                         "fingerprint": sha256(b"4:docs/a.pdf").hexdigest()}],
        }
        self.raw = json.dumps(self.config).encode()
        canonical = json.dumps(self.config, sort_keys=True, ensure_ascii=False, separators=(",", ":"))
        canonical = canonical.replace("<&>", r"\u003c\u0026\u003e")
        self.issued = {
            "id": "31", "tenant_id": "7", "execution_id": str(self.lease.execution), "audience": "knowledge",
            "expires_at": (datetime.now(UTC) + timedelta(minutes=15)).isoformat(),
            "config_digest": sha256(canonical.encode()).hexdigest(),
        }
        self.requests = []
        self.response = None

        def remote(request):
            self.requests.append(request)
            return self.response if self.response is not None else httpx.Response(201, json=self.issued)

        self.enterContext(patch.object(httpx.AsyncHTTPTransport, "handle_async_request",
                                       new=httpx.MockTransport(remote).handle_async_request))

    async def issue(self):
        grant = await issue_batch_grant(self.access, self.lease.execution, self.record, self.raw)
        self.store.get.return_value = self.claim.record
        return grant

    async def consume(self, grant, operation="read"):
        return await access_batch_document(
            ORIGIN, self.tokens, grant, self.lease, self.claim, self.raw, operation, db=self.db, require_current=self.guard,
        )

    async def test_user_only_issues_machine_only_consumes_exact_item(self):
        grant = await self.issue()
        self.assertEqual(self.access.library.await_args_list, [call(2, True)] * 2)
        request, = self.requests
        self.assertEqual(request.url.path, "/api/v1/system/auth/execution-authorizations/knowledge-batches")
        self.assertEqual(request.headers["authorization"], "Bearer addp_at_synthetic_user")
        self.assertEqual(json.loads(request.content), {"execution_id": str(self.lease.execution)})
        self.assertNotIn("synthetic_user", repr(grant))
        self.assertNotIn(str(self.lease.token), repr(self.lease))
        for op in ("check", "read", "verify"):
            self.response = httpx.Response(200, headers=BINARY, content=PDF) if op == "read" else httpx.Response(204)
            self.assertEqual(await self.consume(grant, op), PDF if op == "read" else None)
            request = self.requests[-1]
            self.assertEqual(request.method, "POST")
            self.assertEqual(request.url.path, "/api/v1/system/execution-authorizations/31/knowledge-document-accesses")
            self.assertEqual(request.headers["authorization"], "Bearer addp_at_synthetic_machine")
            self.assertEqual(json.loads(request.content), {
                "execution_id": str(self.lease.execution), "attempt": 1, "lease_token": str(self.lease.token),
                "batch_id": str(self.record.batch), "library_id": 2, "item_id": 8,
                "source_digest": sha256(PDF).hexdigest(), "operation": op,
            })
        self.assertEqual(self.tokens.token.await_args_list, [call(7)] * 3)
        self.assertEqual(self.guard.await_args_list, [call(self.claim, self.lease, grant)] * 6)

    async def test_reject_unbound_reference(self):
        for changes in (
            {"id": 31}, {"id": "031"}, {"id": "0"}, {"id": str(2**63)}, {"tenant_id": "8"},
            {"audience": "manager"}, {"execution_id": str(uuid4())}, {"config_digest": sha256(self.raw).hexdigest()},
            {"expires_at": "2099-01-01T00:00:00Z"},
            {"expires_at": "2000-01-01T00:00:00Z"}, {"expires_at": "2099-01-01T00:00:00"}, {"token": "fake"},
        ):
            self.response = httpx.Response(201, json=dict(self.issued, **changes))
            with self.subTest(changes=changes), self.assertRaises(PermissionError):
                await self.issue()
        self.tokens.token.assert_not_awaited()

    async def test_cancellation_during_issuance_discards_reference(self):
        self.store.get.side_effect = [self.record, request_cancel(self.record)]
        with self.assertRaises(BatchWorkerConflict):
            await self.issue()
        self.assertEqual(len(self.requests), 1)

    async def test_directory_change_between_confirmation_and_issue_stops_before_system(self):
        with self.assertRaisesRegex(BatchWorkerConflict, "since confirmation"):
            await issue_batch_grant(
                self.access, self.lease.execution, self.record, self.raw, confirmed_directories={("目录",): 16},
            )
        self.assertFalse(self.requests)

    async def test_directory_loss_or_replacement_prevents_grant_delivery(self):
        self.store.resolve_directories.side_effect = BatchWorkerConflict("batch directory missing")
        with self.assertRaises(BatchWorkerConflict):
            await self.issue()
        self.assertFalse(self.requests)
        self.store.resolve_directories.side_effect = [{("目录",): 17}, {("目录",): 18}]
        with self.assertRaises(BatchWorkerConflict):
            await self.issue()
        self.assertEqual(len(self.requests), 1)
        self.tokens.token.assert_not_awaited()

    async def test_scope_mismatch_or_duplicate_denied_before_issue(self):
        raw = self.raw
        for self.raw in (raw.replace(b'"version": 1', b'"version": 1,"version": 1'),
                         raw.replace(b'"library_id": 2', b'"library_id": 3'),
                         raw.replace(b'"item_id": 8', b'"item_id": 9'),
                         raw.replace(str(self.record.batch).encode(), str(uuid4()).encode()),
                         raw.replace(sha256(PDF).hexdigest().encode(), b"c" * 64)):
            with self.assertRaises(ValueError):
                await self.issue()
        self.assertFalse(self.requests)

    async def test_stale_or_canceled_claim_never_fetches_machine_token(self):
        grant = await self.issue()
        lease = self.lease
        for self.lease in (replace(lease, attempt=2), replace(lease, attempt=True),
                           replace(lease, token=UUID(int=0)), replace(lease, execution=uuid4())):
            with self.assertRaises((PermissionError, BatchWorkerConflict)):
                await self.consume(grant)
        self.lease = lease
        for invalid in (replace(grant, tenant=9), replace(grant, expires_at=datetime.now(UTC)),
                        replace(grant, config_digest="c" * 64)):
            with self.assertRaises(PermissionError):
                await self.consume(invalid)
        self.claim = replace(self.claim, record=request_cancel(self.claim.record))
        with self.assertRaises(BatchWorkerConflict):
            await self.consume(grant)
        self.tokens.token.assert_not_awaited()
        self.assertEqual(len(self.requests), 1)

    async def test_local_role_and_claim_rechecked_after_read(self):
        grant = await self.issue()
        self.response = httpx.Response(200, content=PDF, headers=BINARY)
        self.member.side_effect = [(12, None), (11, "viewer"), (11, None)]
        with self.assertRaises(PermissionError):
            await self.consume(grant)
        self.assertEqual(self.db.execute.await_args.args[1], (12, 7, 2))
        self.assertEqual(len(self.requests), 2)
        with self.assertRaises(PermissionError):
            await self.consume(grant)
        self.assertEqual(len(self.requests), 2)
        self.member.side_effect = None
        self.response = httpx.Response(204)
        self.store.get.side_effect = [self.claim.record, request_cancel(self.claim.record)]
        with self.assertRaises(BatchWorkerConflict):
            await self.consume(grant, "verify")
        self.assertEqual(len(self.requests), 3)

    async def test_revoked_before_dispatch_and_during_read(self):
        grant = await self.issue()
        self.response = httpx.Response(200, content=PDF, headers=BINARY)
        self.guard.side_effect = [PermissionError(), None, BatchWorkerConflict("canceled")]
        with self.assertRaises(PermissionError):
            await self.consume(grant)
        self.assertEqual(len(self.requests), 1)
        with self.assertRaises(BatchWorkerConflict):
            await self.consume(grant)
        self.assertEqual(len(self.requests), 2)

    async def test_chunked_body_without_length_cannot_reach_parser(self):
        grant = await self.issue()
        self.response = httpx.Response(200, headers=BINARY, stream=httpx.ByteStream(PDF))
        self.assertNotIn("content-length", self.response.headers)
        with self.assertRaises(PermissionError):
            await self.consume(grant)

    async def test_no_retry_or_fallback_on_denial_drift_or_malformed_result(self):
        grant = await self.issue()
        for op, response, error in (
            ("read", httpx.Response(401), PermissionError),
            ("verify", httpx.Response(403), PermissionError),
            ("verify", httpx.Response(409), BatchWorkerConflict),
            ("verify", httpx.Response(503), httpx.HTTPStatusError),
            ("check", httpx.Response(200, content=PDF), PermissionError),
            ("read", httpx.Response(204), PermissionError),
            ("read", httpx.Response(200, content=PDF), PermissionError),
            ("read", httpx.Response(200, content=PDF + b"x", headers=BINARY), BatchWorkerConflict),
            ("read", httpx.Response(200, content=PDF, headers={**BINARY, "Content-Length": "99"}), PermissionError),
            ("read", httpx.Response(200, content=PDF, headers={**BINARY, "Content-Range": "bytes 0-3/4"}), PermissionError),
        ):
            self.response = response
            count = len(self.requests)
            with self.subTest(op=op, status=response.status_code), self.assertRaises(error):
                await self.consume(grant, op)
            self.assertEqual(len(self.requests), count + 1)
