#!/usr/bin/env python3

from __future__ import annotations

import importlib.util
import os
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch


SCRIPT = Path(__file__).with_name("write-selection-summary.py")
SPEC = importlib.util.spec_from_file_location("write_selection_summary", SCRIPT)
MODULE = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(MODULE)


class WriteSelectionSummaryTest(unittest.TestCase):
    def test_render_summary_contains_selector_outputs(self):
        summary = MODULE.render_summary(
            {
                "system": {"outcome": "success", "outputs": {"run": "true"}},
                "image_control": {"outcome": "success", "outputs": {"only": "false", "plan": "none"}},
            },
            workflow="Platform CI", event="push", head="head", before="before",
        )
        self.assertIn("## CI selection summary", summary)
        self.assertIn("`system`", summary)
        self.assertIn("`run=true`", summary)
        self.assertIn("`only=false`", summary)

    def test_render_summary_redacts_sensitive_output_keys(self):
        summary = MODULE.render_summary(
            {"selector": {"outcome": "success", "outputs": {
                "run": "true", "token": "hidden", "api_url": "https://example.invalid",
            }}},
            workflow="Release and T2 gates", event="push", head="head", before="before",
        )
        self.assertIn("`run=true`", summary)
        self.assertNotIn("hidden", summary)
        self.assertNotIn("api_url", summary)

    def test_main_appends_summary_when_github_summary_is_available(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "summary.md"
            environment = {
                "GITHUB_STEP_SUMMARY": str(path),
                "ADDP_CI_SELECTION_STEPS": '{"selection":{"outcome":"success","outputs":{"system":"false"}}}',
                "ADDP_CI_WORKFLOW": "Platform CI",
                "ADDP_CI_EVENT": "push",
                "ADDP_CI_HEAD": "head",
                "ADDP_CI_BEFORE": "before",
            }
            with patch.dict(os.environ, environment, clear=False):
                self.assertEqual(0, MODULE.main())
            self.assertIn("system=false", path.read_text(encoding="utf-8"))


if __name__ == "__main__":
    unittest.main()
