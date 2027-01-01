import unittest
from uuid import UUID

from batch_ingest import BatchSource, build_batch_plan
from main import BatchSourceInput
from batch_store import batch_record_from_row


class TestBatchApiContract(unittest.TestCase):
    def plan(self):
        return build_batch_plan(1, 9, (BatchSource(7, "water/report.pdf", "a" * 64),))

    def test_input_keeps_exact_source_contract(self):
        source = BatchSourceInput(item=7, relative_path="water/report.pdf", source_digest="a" * 64)
        self.assertEqual(source.model_dump(), {
            "item": 7,
            "relative_path": "water/report.pdf",
            "source_digest": "a" * 64,
        })

    def test_row_round_trips_through_durable_record(self):
        plan = self.plan()
        batch = UUID("11111111-1111-4111-8111-111111111111")
        row = (
            batch,
            "planned",
            plan.to_payload(),
            {plan.entries[0].idempotency_key: "pending"},
            False,
            False,
            None,
            None,
        )
        record = batch_record_from_row(row, tenant=1, library=9)
        self.assertEqual(record.batch, batch)
        self.assertEqual(record.to_payload()["state"], "planned")

    def test_row_rejects_scope_mismatch(self):
        plan = self.plan()
        row = (
            UUID("11111111-1111-4111-8111-111111111111"),
            "planned",
            plan.to_payload(),
            {plan.entries[0].idempotency_key: "pending"},
            False,
            False,
            None,
            None,
        )
        with self.assertRaises(ValueError):
            batch_record_from_row(row, tenant=1, library=10)


if __name__ == "__main__":
    unittest.main()
