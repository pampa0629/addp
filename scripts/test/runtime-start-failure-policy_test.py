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

    def run_fixture(self, selected_flag, runtime_name, exit_code=17, *, extra=""):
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
            "GREEN= NC=\n"
            f"for flag in {flags}; do printf -v \"$flag\" false; done\n"
            f"{selected_flag}=true\n"
            f"start_runtime_{runtime_name}() {{ return {exit_code}; }}\n"
            f"{extra}\n"
            f"{self.function}\n"
            "start_selected_runtimes\n"
            "rc=$?\n"
            "report_start_completion\n"
            "printf 'rc=%s\\n' \"$rc\"\n"
        )
        script.chmod(0o755)
        return subprocess.run(["bash", str(script)], text=True, capture_output=True)

    def seed_failures(self, rows):
        path = self.temporary / ".dev-state/runtime-failures"
        path.parent.mkdir()
        path.write_text(rows)
        return path

    def test_meta_only_keeps_unselected_failure_file_untouched(self):
        path = self.seed_failures("supermap\texit=1\n")
        previous = path.stat()
        # Meta enables no Runtime. Exercise the real phase with all its flags off.
        result = self.run_fixture("START_META_BACKEND", "meta", 0)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(path.exists(), "Meta restart discarded the SuperMap failure")
        self.assertEqual(path.read_text(), "supermap\texit=1\n")
        self.assertEqual((path.stat().st_ino, path.stat().st_mtime_ns),
                         (previous.st_ino, previous.st_mtime_ns))
        self.assertIn("未复验", result.stderr)

    def test_retry_replaces_only_its_own_result_and_clears_last_success(self):
        path = self.seed_failures("supermap\texit=1\nspark\texit=2\n")
        for code in (17, 23, 0):
            with self.subTest(code=code):
                result = self.run_fixture("START_SPARK_WORKFLOW", "spark", code)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(path.read_text(), "supermap\texit=1\n" +
                                 (f"spark\texit={code}\n" if code else ""))
                self.assertNotIn("全部就绪", result.stdout)
                self.assertIn("未复验", result.stderr)
        result = self.run_fixture("START_SUPERMAP_WORKFLOW", "supermap", 0)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(path.exists())
        self.assertIn("全部就绪", result.stdout)

    def test_mixed_results_survive_required_backend_failure(self):
        path = self.seed_failures("supermap\texit=1\nspark\texit=2\n")
        result = self.run_fixture("START_KNOWLEDGE_BACKEND", "knowledge", extra="""
START_SPARK_WORKFLOW=true
start_runtime_spark() { return 0; }
START_JUPYTER=true
start_runtime_jupyter() { return 12; }
""")
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertEqual(path.read_text(), "supermap\texit=1\njupyter\texit=12\n")

    def test_optional_geopython_failure_is_recorded_without_blocking_startup(self):
        result = self.run_fixture("START_PYTHON_WORKFLOW", "geopython")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("rc=0", result.stdout)
        self.assertIn("继续启动 Gateway/前端", result.stderr)
        self.assertEqual(
            (self.temporary / ".dev-state/runtime-failures").read_text(),
            "geopython\texit=17\n",
        )

    def test_optional_failure_never_reports_all_ready(self):
        result = self.run_fixture("START_SUPERMAP_WORKFLOW", "supermap", 1)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("全部就绪", result.stdout)
        self.assertNotIn("✓ ADDP 开发环境启动完成", result.stdout)
        self.assertIn("可选 Runtime 未就绪: supermap", result.stderr)
        self.assertEqual((self.temporary / ".dev-state/runtime-failures").read_text(), "supermap\texit=1\n")

    def test_healthy_runtime_reports_success(self):
        result = self.run_fixture("START_SUPERMAP_WORKFLOW", "supermap", 0)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("全部就绪", result.stdout)
        self.assertIn("✓ ADDP 开发环境启动完成", result.stdout)

    def probe(self, status, service="supermap-workflow-engine"):
        source = (ROOT / "scripts/dev/supermap-workflow.sh").read_text()
        wait = source[source.index('echo -n "  等待 SuperMap Workflow Engine 就绪"'):]
        # No real Docker, HTTP, clock waits or service startup.
        return subprocess.run(["bash", "-c", r"""
set -eu
container_id=fixture
port=8103
docker() { echo unexpected-docker >&2; return 1; }
addp_bounded_docker_query() {
  [[ "${@: -1}" == fixture ]] || return 1
  case "$1" in
    inspect) echo "$state" ;;
    logs) echo "fixture logs" ;;
    *) return 1 ;;
  esac
}
sleep() { touch slept; SECONDS=120; }
curl() { touch probe; printf '{"status":"healthy","service":"%s"}' "$service"; }
state="$1"
service="$2"
""" + wait, "_", status, service], cwd=self.temporary, text=True, capture_output=True, timeout=5)

    def test_exited_container_takes_priority_over_unrelated_healthy_port(self):
        result = self.probe("exited:1")
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertIn("exited:1", result.stderr)
        self.assertIn("fixture logs", result.stderr)
        self.assertFalse((self.temporary / "probe").exists())
        self.assertFalse((self.temporary / "slept").exists())
        self.assertNotIn("unexpected", result.stderr)

    def test_running_container_still_requires_http(self):
        result = self.probe("running:0")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue((self.temporary / "probe").exists())
        self.assertNotIn("fixture logs", result.stderr)

    def test_healthy_response_from_another_service_is_rejected(self):
        result = self.probe("running:0", "other-engine")
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertTrue((self.temporary / "probe").exists())
        self.assertIn("fixture logs", result.stderr)

    def test_unknown_container_state_never_accepts_healthy_port(self):
        result = self.probe("unknown")
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertIn("unknown", result.stderr)
        self.assertFalse((self.temporary / "probe").exists())
        self.assertTrue((self.temporary / "slept").exists())

    def test_required_knowledge_failure_keeps_startup_barrier(self):
        result = self.run_fixture("START_KNOWLEDGE_BACKEND", "knowledge")
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertIn("停止后续 Gateway/前端启动", result.stderr)
        self.assertFalse((self.temporary / ".dev-state/runtime-failures").exists())


if __name__ == "__main__":
    unittest.main()
