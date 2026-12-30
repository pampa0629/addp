import re
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[2]
START_SCRIPT = ROOT / "scripts/dev/start.sh"


class StartFrontendManifestTest(unittest.TestCase):
    def setUp(self):
        self.source = START_SCRIPT.read_text()

    def test_every_frontend_config_is_guarded_by_outer_start_condition(self):
        outer_condition = re.search(
            r"if \[ \"\$START_KNOWLEDGE_FRONTEND\" = true \].*?; then",
            self.source,
        )
        self.assertIsNotNone(outer_condition, "frontend outer start condition is missing")
        outer = outer_condition.group(0)

        configured_flags = set(
            re.findall(
                r'if \[ \"\$(START_[A-Z0-9_]+)\" = true \]; then\s*\n\s*FRONTEND_CONFIGS\+=',
                self.source,
            )
        )
        self.assertGreater(len(configured_flags), 0, "no frontend configuration entries found")

        missing = sorted(
            flag for flag in configured_flags if f'"${flag}" = true' not in outer
        )
        self.assertEqual(missing, [], f"frontend config flags missing from outer guard: {missing}")

    def test_scoped_console_dependencies_enable_every_module_frontend(self):
        function = re.search(
            r"enable_single_module_common_dependencies\(\) \{(?P<body>.*?)\n\}",
            self.source,
            re.S,
        )
        self.assertIsNotNone(function, "single-module dependency closure is missing")
        body = function.group("body")
        expected = (
            "START_SYSTEM_FRONTEND",
            "START_MANAGER_FRONTEND",
            "START_META_FRONTEND",
            "START_TRANSFER_FRONTEND",
            "START_ORCHESTRATOR_FRONTEND",
            "START_DEVELOP_FRONTEND",
            "START_SERVICE_FRONTEND",
            "START_MONITOR_FRONTEND",
            "START_AGENT_FRONTEND",
            "START_INFERENCE_FRONTEND",
            "START_STANDARD_FRONTEND",
            "START_MODEL_FRONTEND",
            "START_QUALITY_FRONTEND",
            "START_SECURITY_FRONTEND",
            "START_ASSET_FRONTEND",
            "START_KNOWLEDGE_FRONTEND",
            "START_ONEMAP_FRONTEND",
            "START_ONTOLOGY_FRONTEND",
            "START_CATALOG_FRONTEND",
            "START_WORKBENCH_FRONTEND",
            "START_PORTAL_FRONTEND",
            "START_GRAPH_FRONTEND",
        )
        missing = [flag for flag in expected if f"{flag}=true" not in body]
        self.assertEqual(missing, [], f"scoped Console dependency closure misses frontends: {missing}")

    def test_workbench_and_inference_are_in_outer_start_condition(self):
        outer_condition = re.search(
            r"if \[ \"\$START_KNOWLEDGE_FRONTEND\" = true \].*?; then",
            self.source,
        )
        self.assertIsNotNone(outer_condition)
        outer = outer_condition.group(0)
        for flag in ("START_WORKBENCH_FRONTEND", "START_INFERENCE_FRONTEND"):
            self.assertIn(f'"${flag}" = true', outer)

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
