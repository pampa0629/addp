import unittest
from uuid import UUID

from batch_ingest import BatchSource, build_batch_plan
from batch_state import BatchRecord
from batch_worker import (
    BatchWorkerConflict,
    claim_next,
    complete_item,
    retry_failed,
    settle_remote_writes,
)


class TestBatchWorkerTransitions(unittest.TestCase):
    def plan(self):
        return build_batch_plan(
            1,
            9,
            (
                BatchSource(8, "water/report.pdf", "a" * 64),
                BatchSource(7, "notes.txt", "b" * 64),
            ),
        )

    def record(self, *, states=None, state="planned", cancel_requested=False, unknown=False):
        plan = self.plan()
        return BatchRecord(
            UUID("11111111-1111-4111-8111-111111111111"),
            plan,
            states or {entry.idempotency_key: "pending" for entry in plan.entries},
            state,
            cancel_requested=cancel_requested,
            unknown_remote_writes=unknown,
        )

    def test_claim_is_deterministic_and_only_claims_pending(self):
        record = self.record()
        claim = claim_next(record)
        self.assertEqual(claim.item_key, record.plan.entries[0].idempotency_key)
        self.assertEqual(claim.record.item_states[claim.item_key], "building")
        self.assertEqual(claim.record.state, "running")
        with self.assertRaisesRegex(BatchWorkerConflict, "not pending"):
            claim_next(claim.record, item_key=claim.item_key)

    def test_claim_rejects_cancelled_or_terminal_batches(self):
        with self.assertRaisesRegex(BatchWorkerConflict, "cancellation"):
            claim_next(self.record(cancel_requested=True))
        terminal = self.record(
            states={entry.idempotency_key: "succeeded" for entry in self.plan().entries},
            state="succeeded",
        )
        with self.assertRaisesRegex(BatchWorkerConflict, "terminal"):
            claim_next(terminal)

    def test_completion_requires_claim_and_replaying_same_result_is_idempotent(self):
        record = self.record()
        key = record.plan.entries[0].idempotency_key
        with self.assertRaisesRegex(BatchWorkerConflict, "claimed"):
            complete_item(record, key, "succeeded")
        claimed = claim_next(record, item_key=key).record
        completed = complete_item(claimed, key, "succeeded")
        self.assertEqual(completed.item_states[key], "succeeded")
        self.assertEqual(complete_item(completed, key, "succeeded"), completed)
        uncertain = complete_item(completed, key, "succeeded", remote_write_state="unknown")
        self.assertTrue(uncertain.unknown_remote_writes)
        self.assertEqual(uncertain.state, "running")
        with self.assertRaisesRegex(BatchWorkerConflict, "already terminal"):
            complete_item(completed, key, "failed")

    def test_unknown_remote_write_keeps_batch_running_until_settled(self):
        record = self.record()
        key = record.plan.entries[0].idempotency_key
        claimed = claim_next(record, item_key=key).record
        uncertain = complete_item(claimed, key, "failed", remote_write_state="unknown")
        self.assertEqual(uncertain.state, "running")
        self.assertTrue(uncertain.unknown_remote_writes)
        settled = settle_remote_writes(uncertain)
        self.assertEqual(settled.state, "running")
        self.assertFalse(settled.unknown_remote_writes)

    def test_settle_rejects_in_flight_work(self):
        plan = self.plan()
        states = {plan.entries[0].idempotency_key: "building", plan.entries[1].idempotency_key: "pending"}
        record = self.record(states=states, state="running", unknown=True)
        with self.assertRaisesRegex(BatchWorkerConflict, "in-flight"):
            settle_remote_writes(record)

    def test_canceling_claimed_item_requires_confirmed_remote_write(self):
        record = self.record()
        key = record.plan.entries[0].idempotency_key
        claimed = claim_next(record, item_key=key).record
        with self.assertRaisesRegex(BatchWorkerConflict, "not requested"):
            complete_item(claimed, key, "canceled")
        canceled_request = self.record(cancel_requested=True, state="running", states={
            key: "building",
            self.plan().entries[1].idempotency_key: "pending",
        })
        with self.assertRaisesRegex(BatchWorkerConflict, "unknown remote"):
            complete_item(canceled_request, key, "canceled", remote_write_state="unknown")
        canceled = complete_item(canceled_request, key, "canceled")
        self.assertEqual(canceled.item_states[key], "canceled")

    def test_retry_selects_only_failed_items_and_never_uncertain_work(self):
        plan = self.plan()
        states = {
            plan.entries[0].idempotency_key: "failed",
            plan.entries[1].idempotency_key: "succeeded",
        }
        record = self.record(states=states, state="partial_failed")
        retry = retry_failed(record)
        self.assertEqual(retry.entries, (plan.entries[0],))
        uncertain = self.record(states=states, state="running", unknown=True)
        with self.assertRaisesRegex(BatchWorkerConflict, "only failed"):
            retry_failed(uncertain)

    def test_retry_does_not_reuse_canceled_batch(self):
        plan = self.plan()
        states = {entry.idempotency_key: "failed" for entry in plan.entries}
        record = self.record(states=states, state="failed", cancel_requested=True)
        with self.assertRaisesRegex(BatchWorkerConflict, "canceled batch"):
            retry_failed(record)


if __name__ == "__main__":
    unittest.main()
