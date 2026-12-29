#!/usr/bin/env python3

from __future__ import annotations

import importlib.util
import unittest
from pathlib import Path


SCRIPT = Path(__file__).with_name("cancel-closed-pr-runs.py")
SPEC = importlib.util.spec_from_file_location("cancel_closed_pr_runs", SCRIPT)
MODULE = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(MODULE)


class CancelClosedPrRunsTest(unittest.TestCase):
    def test_cleanup_workflow_uses_hourly_sweep_with_manual_override(self):
        workflow = (SCRIPT.parents[2] / ".github/workflows/cancel-closed-pr-runs.yml").read_text(encoding="utf-8")
        self.assertIn('    - cron: "0 * * * *"', workflow)
        self.assertIn("  workflow_dispatch:\n", workflow)
        self.assertNotIn('    - cron: "*/15 * * * *"', workflow)

    def test_selects_only_active_runs_for_same_pr(self):
        pages = [{"workflow_runs": [
            {"id": 10, "status": "queued", "pull_requests": [{"number": 42}]},
            {"id": 11, "status": "in_progress", "pull_requests": [{"number": 7}]},
            {"id": 12, "status": "completed", "pull_requests": [{"number": 42}]},
            {"id": 13, "status": "queued", "pull_requests": []},
            {"id": 14, "status": "waiting", "pull_requests": [{"number": 42}]},
        ]}]
        self.assertEqual([10, 14], MODULE.runs_for_closed_pr(pages, pull_request=42, current_run=99))

    def test_excludes_cleanup_run_and_deduplicates_pages(self):
        page = {"workflow_runs": [{"id": 99, "status": "in_progress", "pull_requests": [{"number": 42}]},
                                   {"id": 10, "status": "queued", "pull_requests": [{"number": 42}]}]}
        self.assertEqual([10], MODULE.runs_for_closed_pr([page, page], pull_request=42, current_run=99))

    def test_sweep_selects_active_runs_for_any_closed_pr(self):
        pages = [{"workflow_runs": [
            {"id": 10, "status": "queued", "pull_requests": [{"number": 42}]},
            {"id": 11, "status": "in_progress", "pull_requests": [{"number": 7}]},
            {"id": 12, "status": "completed", "pull_requests": [{"number": 42}]},
        ]}]
        self.assertEqual([10], MODULE.runs_for_closed_pull_requests(
            pages, closed_pull_requests={42}, current_run=99,
        ))

    def test_sweep_matches_closed_pr_head_sha_when_run_has_no_pull_requests(self):
        pages = [{"workflow_runs": [
            {"id": 10, "status": "queued", "head_sha": "closed-head", "pull_requests": []},
            {"id": 11, "status": "queued", "head_sha": "open-head", "pull_requests": []},
            {"id": 12, "status": "completed", "head_sha": "closed-head", "pull_requests": []},
        ]}]
        self.assertEqual([10], MODULE.runs_for_closed_pull_request_heads(
            pages, closed_pull_request_heads={"closed-head"}, current_run=99,
        ))

    def test_pull_request_numbers_are_sorted_and_deduplicated(self):
        pages = [{"workflow_runs": [
            {"pull_requests": [{"number": 42}, {"number": 7}]},
            {"pull_requests": [{"number": 42}]},
        ]}]
        self.assertEqual([7, 42], MODULE.pull_request_numbers(pages))


if __name__ == "__main__":
    unittest.main()
