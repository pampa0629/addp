import re
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[2]
START_SCRIPT = ROOT / "scripts/dev/start.sh"


class StartFrontendManifestTest(unittest.TestCase):
    def setUp(self):
        self.source = START_SCRIPT.read_text()

    def test_frontend_manifest_drives_outer_start_condition(self):
        self.assertIn('addp_enable_all_frontends || exit 1', self.source)
        self.assertIn('if [ "$START_ALL" = true ] || { [ "$EXACT_PROCESS" = false ] && [ "$SELECTED_MODULE" = "console" ]; }; then', self.source)
        self.assertIn('done < <(addp_frontend_manifest_rows)', self.source)

    def test_scoped_console_dependencies_enable_manifest_frontends(self):
        function = re.search(
            r"enable_single_module_common_dependencies\(\) \{(?P<body>.*?)\n\}",
            self.source,
            re.S,
        )
        self.assertIsNotNone(function, "single-module dependency closure is missing")
        body = function.group("body")
        self.assertIn("addp_enable_all_frontends", body)
        self.assertNotIn("START_SYSTEM_FRONTEND=true", body)

    def test_bind_and_health_hosts_are_explicit(self):
        self.assertIn('FRONTEND_BIND_HOST="${FRONTEND_BIND_HOST:-127.0.0.1}"', self.source)
        self.assertIn('FRONTEND_HEALTH_HOST="${FRONTEND_HEALTH_HOST:-127.0.0.1}"', self.source)
        self.assertIn('npm run dev -- --host "$FRONTEND_BIND_HOST"', self.source)
        self.assertIn('http://${FRONTEND_HEALTH_HOST}:${port}${health_path}', self.source)

    def test_runtime_flags_are_present_in_parallel_runtime_manifest(self):
        manifest = re.search(
            r"start_selected_runtimes\(\) \{(?P<body>.*?)\n\}\n\nstart_selected_runtimes",
            self.source,
            re.S,
        )
        self.assertIsNotNone(manifest, "parallel runtime manifest is missing")
        body = manifest.group("body")
        runtime_flags = (
            "START_DUCKDB",
            "START_PYTHON_WORKFLOW",
            "START_MATH_WORKFLOW",
            "START_MODEL3D_WORKFLOW",
            "START_POINTCLOUD_WORKFLOW",
            "START_DOCUMENT_WORKFLOW",
            "START_AI_WORKFLOW",
            "START_SUPERMAP_WORKFLOW",
            "START_SPARK_WORKFLOW",
            "START_JUPYTER",
        )
        missing = [flag for flag in runtime_flags if f"|{flag}|" not in body]
        self.assertEqual(missing, [], f"runtime flags missing from parallel manifest: {missing}")


if __name__ == "__main__":
    unittest.main()
