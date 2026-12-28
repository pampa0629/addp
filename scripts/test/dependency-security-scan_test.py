import importlib.util
import json
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch


SPEC = importlib.util.spec_from_file_location(
    "dependency_security_scan", Path(__file__).with_name("dependency-security-scan.py")
)
MODULE = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(MODULE)


class DependencySecurityScanTest(unittest.TestCase):
    def setUp(self) -> None:
        self.temporary = tempfile.TemporaryDirectory(prefix="addp-dependency-scan-test-")
        self.addCleanup(self.temporary.cleanup)
        self.repository = Path(self.temporary.name)
        (self.repository / "common").mkdir()
        (self.repository / "common/go.mod").write_text("module example.test/common\n", encoding="utf-8")
        (self.repository / "console/frontend").mkdir(parents=True)
        (self.repository / "console/frontend/package-lock.json").write_text("{}\n", encoding="utf-8")

    @patch.object(MODULE, "_run")
    def test_finding_exit_codes_are_report_only(self, run) -> None:
        def fake_run(command, cwd, output, environment=None):
            if command[0] == "govulncheck":
                output.write_text("go finding\n", encoding="utf-8")
                return 3
            output.write_text(
                json.dumps({"metadata": {"vulnerabilities": {"high": 2, "total": 2}}}),
                encoding="utf-8",
            )
            return 1

        run.side_effect = fake_run
        output = self.repository / "report"
        self.assertEqual(0, MODULE.scan(self.repository, output, "govulncheck", "https://registry.npmjs.org"))
        summary = json.loads((output / "summary.json").read_text(encoding="utf-8"))
        self.assertEqual(0, summary["execution_failures"])
        self.assertEqual(["findings", "findings"], [item["status"] for item in summary["records"]])
        self.assertEqual(2, summary["records"][1]["counts"]["high"])

    @patch.object(MODULE, "_run")
    def test_scanner_error_fails_and_is_recorded(self, run) -> None:
        run.return_value = 17
        output = self.repository / "report"
        self.assertEqual(1, MODULE.scan(self.repository, output, "govulncheck", "https://registry.npmjs.org"))
        summary = json.loads((output / "summary.json").read_text(encoding="utf-8"))
        self.assertEqual(2, summary["execution_failures"])
        self.assertTrue(all(item["status"] == "error" for item in summary["records"]))


if __name__ == "__main__":
    unittest.main()
