import importlib.util
import subprocess
import tempfile
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location("runtime_lineage_acceptance", ROOT / "scripts/dev/runtime-lineage-acceptance.py")
MODULE = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(MODULE)


class RuntimeLineageAcceptanceTest(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.repository = Path(self.directory.name)
        subprocess.run(["git", "init", "-q", "-b", "main"], cwd=self.repository, check=True)
        subprocess.run(["git", "config", "user.email", "test@example.invalid"], cwd=self.repository, check=True)
        subprocess.run(["git", "config", "user.name", "Test"], cwd=self.repository, check=True)
        self._commit("one")
        self.first = self._head()
        self._commit("two")
        self.second = self._head()
        self._commit("three")
        self.third = self._head()

    def tearDown(self):
        self.directory.cleanup()

    def _commit(self, value):
        (self.repository / "value").write_text(value)
        subprocess.run(["git", "add", "value"], cwd=self.repository, check=True)
        subprocess.run(["git", "commit", "-qm", value], cwd=self.repository, check=True)

    def _head(self):
        return subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()

    def test_same_is_accepted(self):
        result = MODULE.compare_lineage(self.repository, self.second, self.second)
        self.assertEqual((result.classification, result.reload_required), ("same", False))

    def test_older_requires_reload(self):
        result = MODULE.compare_lineage(self.repository, self.third, self.first)
        self.assertEqual((result.classification, result.reload_required), ("older", True))

    def test_newer_same_line_is_accepted(self):
        result = MODULE.compare_lineage(self.repository, self.second, self.third)
        self.assertEqual((result.classification, result.reload_required), ("newer", False))

    def test_unknown_and_diverged_fail_closed(self):
        unknown = MODULE.compare_lineage(self.repository, self.second, "f" * 40)
        self.assertEqual((unknown.classification, unknown.reload_required), ("unknown", True))
        branch = subprocess.check_output(["git", "rev-parse", self.first], cwd=self.repository, text=True).strip()
        subprocess.run(["git", "checkout", "-qb", "other", branch], cwd=self.repository, check=True)
        self._commit("other")
        other = self._head()
        result = MODULE.compare_lineage(self.repository, self.third, other)
        self.assertEqual((result.classification, result.reload_required), ("diverged", True))


if __name__ == "__main__":
    unittest.main()
