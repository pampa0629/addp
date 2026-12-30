import unittest
from uuid import UUID

from batch_ingest import BatchSource, build_batch_plan
from batch_state import BatchRecord


class TestBatchState(unittest.TestCase):
    def plan(self):
        return build_batch_plan(
            1,
            9,
            (
                BatchSource(8, "water/report.pdf", "a" * 64),
                BatchSource(7, "notes.txt", "b" * 64),
            ),
        )

    def test_record_round_trips_status_payload(self):
        plan = self.plan()
        record = BatchRecord(
            UUID("11111111-1111-4111-8111-111111111111"),
            plan,
            {entry.idempotency_key: "pending" for entry in plan.entries},
            "planned",
        )
        payload = record.to_payload()
        restored = BatchRecord.from_payload(payload)
        self.assertEqual(restored, record)
        self.assertEqual(payload["state"], "planned")
        self.assertEqual(payload["tenant"], 1)
        self.assertEqual(payload["library"], 9)

    def test_record_rejects_scope_or_item_state_drift(self):
        plan = self.plan()
        key = plan.entries[0].idempotency_key
        base = {
            "batch": "11111111-1111-4111-8111-111111111111",
            "tenant": 1,
            "library": 9,
            "state": "planned",
            "plan": plan.to_payload(),
            "item_states": {key: "pending", plan.entries[1].idempotency_key: "pending"},
        }
        with self.assertRaisesRegex(ValueError, "scope"):
            BatchRecord.from_payload({**base, "plan": {**plan.to_payload(), "library": 10}})
        with self.assertRaisesRegex(ValueError, "match"):
            BatchRecord.from_payload({**base, "item_states": {key: "pending"}})

    def test_record_rejects_aggregate_state_mismatch(self):
        plan = self.plan()
        states = {entry.idempotency_key: "pending" for entry in plan.entries}
        with self.assertRaisesRegex(ValueError, "does not match"):
            BatchRecord(
                UUID("11111111-1111-4111-8111-111111111111"),
                plan,
                states,
                "succeeded",
            )

    def test_unknown_remote_write_keeps_canceled_batch_running(self):
        plan = self.plan()
        states = {entry.idempotency_key: "canceled" for entry in plan.entries}
        record = BatchRecord(
            UUID("11111111-1111-4111-8111-111111111111"),
            plan,
            states,
            "running",
            cancel_requested=True,
            unknown_remote_writes=True,
        )
        self.assertEqual(record.to_payload()["state"], "running")


if __name__ == "__main__":
    unittest.main()
