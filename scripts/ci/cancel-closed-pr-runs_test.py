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


if __name__ == "__main__":
    unittest.main()
