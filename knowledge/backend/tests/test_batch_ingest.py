import unittest

from batch_ingest import (
    BatchSource,
    aggregate_batch_state,
    build_batch_plan,
    build_batch_plan_from_payload,
    normalize_relative_path,
)
from document_reader_contract import digest_bytes


class TestBatchIngest(unittest.TestCase):
    def test_plan_is_sorted_and_computes_directory_paths(self):
        plan = build_batch_plan(
            1,
            9,
            (
                BatchSource(8, "water/2026/report.pdf", "a" * 64),
                BatchSource(7, "water/notes.txt", "b" * 64),
            ),
        )

        self.assertEqual([entry.item for entry in plan.entries], [8, 7])
        self.assertEqual(
            plan.directory_paths,
            (("water",), ("water", "2026")),
        )
        self.assertEqual(plan.entries[0].path_parts, ("water", "2026", "report.pdf"))

    def test_public_payload_adapter_preserves_deterministic_plan(self):
        plan = build_batch_plan_from_payload(
            1,
            9,
            [
                {"item": 8, "relative_path": "water/report.pdf", "source_digest": "a" * 64},
                {"item": 7, "relative_path": "notes.txt", "source_digest": "b" * 64},
            ],
        )
        payload = plan.to_payload()
        self.assertEqual(payload["tenant"], 1)
        self.assertEqual(payload["library"], 9)
        self.assertEqual([entry["item"] for entry in payload["entries"]], [7, 8])
        self.assertEqual(payload["directory_paths"], [["water"]])

    def test_public_payload_adapter_rejects_malformed_entries(self):
        with self.assertRaisesRegex(ValueError, "missing source_digest"):
            build_batch_plan_from_payload(1, 9, [{"item": 7, "relative_path": "notes.txt"}])
        with self.assertRaises(TypeError):
            build_batch_plan_from_payload(1, 9, "not-a-list")

    def test_empty_batch_is_rejected_before_any_side_effect(self):
        with self.assertRaisesRegex(ValueError, "batch must contain at least one source"):
            build_batch_plan(1, 9, ())

    def test_exact_duplicate_is_idempotent_but_conflicts_are_rejected(self):
        source = BatchSource(7, "notes.txt", "a" * 64)
        plan = build_batch_plan(1, 9, (source, source))
        self.assertEqual(plan.entries, (source,))
        with self.assertRaises(ValueError):
            build_batch_plan(1, 9, (source, BatchSource(7, "other.txt", "b" * 64)))
        with self.assertRaises(ValueError):
            build_batch_plan(1, 9, (source, BatchSource(8, "notes.txt", "b" * 64)))
        with self.assertRaises(ValueError):
            build_batch_plan(1, 9, (source, BatchSource(7, "other.txt", "a" * 64)))

    def test_directory_bindings_require_complete_normalized_map(self):
        plan = build_batch_plan(1, 9, (
            BatchSource(8, "water/2026/report.pdf", "a" * 64),
            BatchSource(7, "notes.txt", "b" * 64),
        ))
        self.assertEqual(
            plan.resolve_directory_bindings({("water",): 10, ("water", "2026"): 11}),
            ((8, 11),),
        )
        with self.assertRaisesRegex(ValueError, "incomplete"):
            plan.resolve_directory_bindings({("water",): 10})
        with self.assertRaisesRegex(ValueError, "unknown"):
            plan.resolve_directory_bindings({("water",): 10, ("water", "2026"): 11, ("other",): 12})
        with self.assertRaises(ValueError):
            plan.resolve_directory_bindings({("water",): 0, ("water", "2026"): 11})

    def test_root_files_do_not_need_directory_bindings(self):
        plan = build_batch_plan(1, 9, (BatchSource(7, "notes.txt", "a" * 64),))
        self.assertEqual(plan.resolve_directory_bindings({}), ())

    def test_failed_retry_selects_only_recorded_failed_entries(self):
        failed = BatchSource(7, "water/notes.txt", "a" * 64)
        active = BatchSource(8, "water/report.pdf", "b" * 64)
        plan = build_batch_plan(1, 9, (active, failed))

        retry = plan.retry_failed({failed.idempotency_key: "failed", active.idempotency_key: "active"})
        self.assertEqual(retry.entries, (failed,))
        with self.assertRaises(ValueError):
            plan.retry_failed({"missing:identity": "failed"})
        with self.assertRaises(ValueError):
            plan.retry_failed({failed.idempotency_key: "unknown"})

    def test_path_rejects_traversal_and_ambiguous_segments(self):
        for value in (
            "/absolute.txt",
            "../escape.txt",
            "water/../escape.txt",
            "water//empty.txt",
            "water/",
            "water\\report.txt",
            " water/report.txt",
            "water /report.txt",
            "water/" + "x" * 121 + ".txt",
            "",
        ):
            with self.subTest(value=value), self.assertRaises(ValueError):
                normalize_relative_path(value)

    def test_batch_state_projection_covers_planned_running_and_terminal_states(self):
        self.assertEqual(aggregate_batch_state(("pending",), started=False), "planned")
        self.assertEqual(aggregate_batch_state(("pending",), started=True), "running")
        self.assertEqual(aggregate_batch_state(("building", "succeeded")), "running")
        self.assertEqual(aggregate_batch_state(("succeeded", "skipped")), "succeeded")
        self.assertEqual(aggregate_batch_state(("succeeded", "failed")), "partial_failed")
        self.assertEqual(aggregate_batch_state(("failed", "failed")), "failed")

    def test_batch_state_projection_keeps_unknown_writes_non_terminal(self):
        self.assertEqual(
            aggregate_batch_state(("succeeded",), unknown_remote_writes=True),
            "running",
        )
        self.assertEqual(
            aggregate_batch_state(("building", "canceled"), cancel_requested=True),
            "running",
        )
        self.assertEqual(
            aggregate_batch_state(("canceled", "canceled"), cancel_requested=True),
            "canceled",
        )
        self.assertEqual(
            aggregate_batch_state(("succeeded",), cancel_requested=True),
            "succeeded",
        )

    def test_cancelled_batch_can_include_completed_or_failed_items(self):
        # Cancellation describes the batch decision after every in-flight item
        # has stopped. Completed items remain recorded, while failed items keep
        # their own failure facts for a later retry in a new plan revision.
        self.assertEqual(
            aggregate_batch_state(("succeeded", "canceled"), cancel_requested=True),
            "canceled",
        )
        self.assertEqual(
            aggregate_batch_state(("failed", "canceled"), cancel_requested=True),
            "canceled",
        )
        self.assertEqual(
            aggregate_batch_state(
                ("succeeded", "canceled"),
                cancel_requested=True,
                unknown_remote_writes=True,
            ),
            "running",
        )

    def test_batch_state_projection_rejects_empty_or_unknown_items(self):
        with self.assertRaises(ValueError):
            aggregate_batch_state(())
        with self.assertRaises(ValueError):
            aggregate_batch_state(("unknown",))

    def test_digest_matches_source_identity(self):
        self.assertEqual(
            digest_bytes(b"knowledge"),
            "e0f895872d65b2528feec97350a3a212b3d4ab88748e25d022a34641d338216b",
        )


if __name__ == "__main__":
    unittest.main()
