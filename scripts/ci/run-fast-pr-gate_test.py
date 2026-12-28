#!/usr/bin/env python3

from __future__ import annotations

import importlib.util
import subprocess
import tempfile
import unittest
from pathlib import Path


SCRIPT = Path(__file__).with_name("run-fast-pr-gate.py")
WORKFLOW = SCRIPT.parents[2] / ".github/workflows/pr-fast-feedback.yml"
SPEC = importlib.util.spec_from_file_location("fast_pr_gate", SCRIPT)
MODULE = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(MODULE)


class FastPrGateTest(unittest.TestCase):
    def test_changed_files_uses_the_requested_range(self):
        with tempfile.TemporaryDirectory() as directory:
            repository = Path(directory)
            subprocess.run(["git", "init", "-q"], cwd=repository, check=True)
            subprocess.run(["git", "config", "user.name", "Test"], cwd=repository, check=True)
            subprocess.run(["git", "config", "user.email", "test@example.com"], cwd=repository, check=True)
            (repository / "before.txt").write_text("before\n")
            subprocess.run(["git", "add", "."], cwd=repository, check=True)
            subprocess.run(["git", "commit", "-qm", "before"], cwd=repository, check=True)
            base = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=repository, text=True).strip()
            (repository / "after.py").write_text("print('ok')\n")
            subprocess.run(["git", "add", "."], cwd=repository, check=True)
            subprocess.run(["git", "commit", "-qm", "after"], cwd=repository, check=True)
            head = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=repository, text=True).strip()
            self.assertEqual(["after.py"], MODULE.changed_files(repository, base, head))

    def test_script_is_explicitly_advisory_and_keeps_deep_checks_independent(self):
        source = SCRIPT.read_text()
        self.assertIn("advisory until the repository protection rule", source)
        self.assertIn('"required_replacement": False', source)
        self.assertIn('"deep_workflows": "independent and unchanged"', source)

    def test_yaml_check_accepts_compose_aliases_across_ruby_versions(self):
        source = SCRIPT.read_text()
        self.assertIn("aliases: true", source)
        self.assertIn("unknown keyword: aliases", source)

    def test_workflow_uses_the_shared_mirror_for_the_complete_diff_graph(self):
        workflow = WORKFLOW.read_text()
        self.assertNotIn("uses: actions/checkout", workflow)
        self.assertIn("/home/pampa.guest/.cache/addp-git-mirror/addp.git", workflow)
        self.assertIn("refs/pull/${ADDP_CI_PR_NUMBER}/merge", workflow)
        self.assertIn("objects/info/alternates", workflow)
        self.assertIn("ADDP_CI_BASE: ${{ github.event.pull_request.base.sha }}", workflow)
        self.assertIn("timeout-minutes: 10", workflow)


if __name__ == "__main__":
    unittest.main()
