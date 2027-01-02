"""Request-bound batch verification against synthetic Meta and System responses."""

import json
import unittest
from dataclasses import replace
from hashlib import sha256
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch
from uuid import UUID, uuid4

from access import RequestAccess
from addp_common.auth import AuthorizationContext
from batch_authorization import _manifest
from batch_ingest import BatchSource, build_batch_plan
from batch_snapshot import freeze_batch_config
from batch_state import BatchRecord
from batch_store import BatchStore
from batch_worker import BatchWorkerConflict, request_cancel


def metadata(number, data_format, path, kind="file"):
    return {
        "id": number, "tenant_id": 1, "engine_id": 4, "item_type": kind, "full_name": path,
        "fingerprint": sha256(f"4:{path}".encode()).hexdigest(),
        "attributes": {"item": {"layout": "single", "format": data_format, "data_type": "document"}},
    }


class TestBatchSnapshot(unittest.IsolatedAsyncioTestCase):
    def setUp(self):
        self.meta = [
            metadata(7, "pdf", "bucket/文档 #1.pdf", "object"),
            metadata(8, "markdown", "docs/README"),
            metadata(9, "text", "docs/notes"),
        ]
        self.data = [b"%PDF-fixture", b"# Synthetic", b"notes"]
        plan = build_batch_plan(1, 2, [
            BatchSource(row["id"], path, sha256(data).hexdigest())
            for path, row, data in zip(("a/z", "a-b", "b"), self.meta, self.data)
        ])
        self.record = BatchRecord(uuid4(), plan, {s.idempotency_key: "pending" for s in plan.entries}, "planned")
        self.store = AsyncMock(spec=BatchStore)
        self.store.resolve_directories.return_value = {("a",): 8}
        self.store.get.return_value = self.record
        self.enterContext(patch("batch_snapshot.BatchStore", return_value=self.store))
        self.lookup = self.enterContext(patch("batch_snapshot.MetaClient.get_items_by_ids"))
        self.lookup.return_value = self.meta[::-1]
        self.stream = AsyncMock()
        self.stream.read.side_effect = self.data
        self.access = RequestAccess(
            None, SimpleNamespace(meta_url="https://meta.invalid", security_enabled=False), "synthetic-token",
            AuthorizationContext(principal_id=11, tenant_id=1, tenant_membership_id=21), self.stream,
        )
        self.access.library = AsyncMock()
        self.access.require_permission = AsyncMock()

    async def freeze(self):
        return await freeze_batch_config(self.access, 2, self.record.batch)

    async def test_config_digest_matches_common_execution_cross_language_fixture(self):
        # Same three synthetic documents as Common TestKnowledgeBatchCrossLanguage.
        self.record = replace(self.record, batch=UUID("66d1ea1d-2ba2-4a9d-8182-a32855b556c5"))
        self.store.get.return_value = self.record
        digest, _ = _manifest(await self.freeze(), self.record)
        self.assertEqual(digest, "6a6a87a135fb01e57cd15f059f3e9f2d9476e514e4884002181624e76a43fca0")

    async def test_exact_ordered_config_once_per_item_without_credentials(self):
        raw = await self.freeze()
        self.assertEqual(json.loads(raw), {
            "batch_id": str(self.record.batch), "library_id": 2, "version": 1,
            "entries": [
                {"item_id": item["id"], "engine_id": 4, "storage_ref": item["full_name"],
                 "fingerprint": item["fingerprint"], "item_type": item["item_type"],
                 "format": item["attributes"]["item"]["format"], "relative_path": path,
                 "source_digest": sha256(data).hexdigest()}
                for item, data, path in zip(self.meta, self.data, ("a/z", "a-b", "b"))
            ],
        })
        self.assertEqual(self.lookup.await_count, 2)
        self.assertEqual(self.stream.read.await_count, 3)
        for call, item in zip(self.stream.read.await_args_list, self.meta):
            self.assertEqual(call.kwargs["token"], "synthetic-token")
            self.assertEqual(call.kwargs["storage_ref"], item["full_name"])
        self.assertTrue(all(call.args == (2, True) for call in self.access.library.await_args_list))
        self.store.claim.assert_not_awaited()

    async def test_missing_hidden_or_ambiguous_target_blocks_every_read(self):
        first, second, last = self.meta
        for rows in (
            [first, second], [first, second, second], [first, second, dict(last, tenant_id=2)],
            [first, second, dict(last, fingerprint="")], [first, second, dict(last, engine_id=True)],
            [first, second, dict(last, fingerprint=first["fingerprint"])],
            [first, second, metadata(9, "text", "文" * 1400)],
            [first, second, metadata(9, "csv", "doc.pdf")],
        ):
            with self.subTest(), self.assertRaises((PermissionError, ValueError)):
                self.lookup.return_value = rows
                await self.freeze()
        self.stream.read.assert_not_awaited()

    async def test_typed_catalog_identity_cannot_be_flattened_into_a_v1_file(self):
        # Both refs have the same display path. The online locator preserves
        # their kinds, but the v1 execution format has no typed path field.
        for kind in ("branch", "tag"):
            with self.subTest(kind=kind):
                self.stream.read.reset_mock()
                self.stream.read.side_effect = self.data
                git = metadata(8, "markdown", f"org/repo/{kind}:release%2Fv1/README", "file")
                git["name"] = "README"
                git["attributes"]["storage"] = {"catalog_path": {
                    "version": "catalog.path/v1", "engine_id": 4, "segments": [
                        {"term": "service", "kind": "service", "name": ""},
                        {"term": "namespace", "kind": "namespace", "name": "org"},
                        {"term": "repository", "kind": "repository", "name": "repo"},
                        {"term": "ref", "kind": kind, "name": "release/v1"},
                        {"term": "file", "kind": "file", "name": "README"},
                    ],
                }}
                self.lookup.return_value = [self.meta[0], git, self.meta[2]]
                with self.assertRaisesRegex(PermissionError, "typed catalog"):
                    await self.freeze()
                self.stream.read.assert_not_awaited()

    async def test_serialized_config_limit_precedes_source_reads(self):
        # Both paths fit their per-path limits. Together they exceed the
        # Common 512 KiB limit for 100 entries when encoded as UTF-8.
        prefix = ("目录" * 50 + "/") * 10
        self.lookup.return_value = [metadata(n, "text", f"{prefix}{n}") for n in range(1, 101)]
        plan = build_batch_plan(1, 2, [
            BatchSource(n, f"{prefix}{n}", "a" * 64) for n in range(1, 101)
        ])
        self.store.get.return_value = BatchRecord(
            self.record.batch, plan, {s.idempotency_key: "pending" for s in plan.entries}, "planned",
        )
        with self.assertRaisesRegex(ValueError, "512 KiB"):
            await self.freeze()
        self.stream.read.assert_not_awaited()

    async def test_version_drift_never_substitutes_new_content(self):
        self.stream.read.side_effect = [b"%PDF-new"]
        with self.assertRaisesRegex(BatchWorkerConflict, "source changed"):
            await self.freeze()
        self.assertEqual(self.stream.read.await_count, 1)

    async def test_cancellation_or_existing_link_stops_before_next_source(self):
        self.store.require_new_item.side_effect = [None, BatchWorkerConflict("changed")]
        with self.assertRaises(BatchWorkerConflict):
            await self.freeze()
        self.assertEqual(self.stream.read.await_count, 1)

    async def test_revoked_while_reading_stops_before_next_source(self):
        self.access.library.side_effect = [None, None, PermissionError()]
        with self.assertRaises(PermissionError):
            await self.freeze()
        self.assertEqual(self.stream.read.await_count, 1)

    async def test_enabled_protection_requires_consistent_policy_around_each_read(self):
        self.access.settings.security_enabled = True
        with self.assertRaises(PermissionError):
            await self.freeze()
        self.stream.read.assert_not_awaited()
        policy = AsyncMock(side_effect=PermissionError("denied"))
        self.access.protection = SimpleNamespace(enabled=True, db=self.access.db, require_index_policy=policy)
        with self.assertRaisesRegex(PermissionError, "denied"):
            await self.freeze()
        self.stream.read.assert_not_awaited()
        policy.assert_awaited_once_with(1, self.meta[0]["fingerprint"], 4)
        policy.side_effect = [object(), object()]
        with self.assertRaisesRegex(PermissionError, "protection changed"):
            await self.freeze()
        self.assertEqual(self.stream.read.await_count, 1)

    async def test_confirmed_policy_is_checked_twice_per_source_without_extra_reads(self):
        self.access.settings.security_enabled = True
        policy = AsyncMock(return_value=object())
        self.access.protection = SimpleNamespace(enabled=True, db=self.access.db, require_index_policy=policy)
        await self.freeze()
        self.assertEqual(self.stream.read.await_count, 3)
        self.assertEqual([c.args for c in policy.await_args_list],
                         [(1, row["fingerprint"], 4) for row in self.meta for _ in range(2)])

    async def test_source_denial_is_not_retried(self):
        self.stream.read.side_effect = PermissionError()
        with self.assertRaises(PermissionError):
            await self.freeze()
        self.assertEqual(self.stream.read.await_count, 1)

    async def test_final_catalog_change_or_cancellation_discards_entire_snapshot(self):
        changed = [*self.meta[:2], metadata(9, "text", "new/path")]
        for final, record in ((changed, self.record), (self.meta, request_cancel(self.record))):
            with self.subTest(), self.assertRaises(BatchWorkerConflict):
                self.stream.read.side_effect = self.data
                self.lookup.side_effect = [self.meta, final]
                self.store.get.side_effect = [self.record, record]
                await self.freeze()

    async def test_no_confirmation_of_started_or_uncertain_batches(self):
        for record in (request_cancel(self.record), replace(self.record, state="running"),
                       replace(self.record, unknown_remote_writes=True)):
            with self.subTest(), self.assertRaises(BatchWorkerConflict):
                self.store.get.return_value = record
                await self.freeze()
        self.lookup.assert_not_awaited()
        self.stream.read.assert_not_awaited()
