from pathlib import Path
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
START_SCRIPT = ROOT / "scripts/dev/start.sh"


class RuntimeStartFailurePolicyTest(unittest.TestCase):
    def setUp(self):
        source = START_SCRIPT.read_text()
        function_start = source.index("start_selected_runtimes() {")
        function_end = source.index("\nstart_selected_runtimes\n", function_start)
        self.function = source[function_start:function_end]
        self.temporary = Path(tempfile.mkdtemp(prefix="addp-runtime-start-policy-"))

    def tearDown(self):
        for path in sorted(self.temporary.rglob("*"), reverse=True):
            if path.is_file() or path.is_symlink():
                path.unlink()
            elif path.is_dir():
                path.rmdir()
        self.temporary.rmdir()

    def run_fixture(self, selected_flag, runtime_name):
        flags = (
            "START_DUCKDB START_PYTHON_WORKFLOW START_MATH_WORKFLOW "
            "START_MODEL3D_WORKFLOW START_POINTCLOUD_WORKFLOW "
            "START_DOCUMENT_WORKFLOW START_AI_WORKFLOW START_SUPERMAP_WORKFLOW "
            "START_SPARK_WORKFLOW START_JUPYTER START_COPILOT_BACKEND "
            "START_AGENT_BACKEND START_KNOWLEDGE_BACKEND"
        )
        script = self.temporary / "fixture.sh"
        script.write_text(
            "#!/usr/bin/env bash\n"
            "set -eu\n"
            f"ROOT_DIR={self.temporary}\n"
            f"for flag in {flags}; do printf -v \"$flag\" false; done\n"
            f"{selected_flag}=true\n"
            f"start_runtime_{runtime_name}() {{ return 17; }}\n"
            f"{self.function}\n"
            "start_selected_runtimes\n"
            "rc=$?\n"
            "printf 'rc=%s\\n' \"$rc\"\n"
        )
        script.chmod(0o755)
        return subprocess.run(["bash", str(script)], text=True, capture_output=True)

    def test_optional_geopython_failure_is_recorded_without_blocking_startup(self):
        result = self.run_fixture("START_PYTHON_WORKFLOW", "geopython")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("rc=0", result.stdout)
        self.assertIn("继续启动 Gateway/前端", result.stderr)
        self.assertEqual(
            (self.temporary / ".dev-state/runtime-failures").read_text(),
            "geopython\texit=17\n",
        )

    def test_required_knowledge_failure_keeps_startup_barrier(self):
        result = self.run_fixture("START_KNOWLEDGE_BACKEND", "knowledge")
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertIn("停止后续 Gateway/前端启动", result.stderr)
        self.assertFalse((self.temporary / ".dev-state/runtime-failures").exists())


if __name__ == "__main__":
    unittest.main()
