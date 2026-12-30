import re
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[2]
START_SCRIPT = ROOT / "scripts/dev/start.sh"
MANIFEST = ROOT / "scripts/dev/console-frontends.tsv"
HEALTH_SCRIPT = ROOT / "scripts/dev/console-frontend-health.sh"
REPAIR_SCRIPT = ROOT / "scripts/dev/repair-console-frontends.sh"
KEEPALIVE_SCRIPT = ROOT / "scripts/dev/keepalive.sh"


class StartFrontendManifestTest(unittest.TestCase):
    def setUp(self):
        self.source = START_SCRIPT.read_text()
        self.manifest_source = MANIFEST.read_text()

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

    def test_console_manifest_is_machine_readable_and_unique(self):
        rows = [line.split("\t") for line in self.manifest_source.splitlines() if line and not line.startswith("#")]
        self.assertEqual(len(rows), 21)
        self.assertTrue(all(len(row) == 4 for row in rows))
        modules = [row[0] for row in rows]
        routes = [row[3] for row in rows]
        self.assertEqual(len(modules), len(set(modules)))
        self.assertEqual(len(routes), len(set(routes)))
        self.assertIn(("modeling", "MODEL_FE_PORT", "model/frontend", "model"), map(tuple, rows))
        self.assertIn('source "${SCRIPT_DIR}/console-frontend-manifest.sh"', self.source)
        self.assertIn('$(console_menu_frontend_manifest)', self.source)

    def test_console_readiness_gate_checks_root_and_module_ui(self):
        self.assertIn('validate_console_menu_frontends || exit 1', self.source)
        self.assertIn('/module-ui/${route}/', self.source)
        health = HEALTH_SCRIPT.read_text()
        self.assertIn('console-frontend-manifest.sh', health)
        self.assertIn('/module-ui/${route}/', health)

    def test_keepalive_health_watch_repairs_and_marks_unhealthy(self):
        keepalive = KEEPALIVE_SCRIPT.read_text()
        self.assertIn('console-frontend-health.sh', keepalive)
        self.assertIn('ADDP_CONSOLE_FRONTEND_HEALTH_INTERVAL', keepalive)
        self.assertIn('repair-console-frontends.sh', keepalive)
        self.assertIn('lifecycle-unhealthy', keepalive)
        repair = REPAIR_SCRIPT.read_text()
        self.assertIn('console-frontend-manifest.sh', repair)
        self.assertIn('npm run dev', repair)
        self.assertNotIn('start.sh', repair)

    def test_module_selection_matrix_keeps_console_frontend_closure(self):
        for module in (
            "system", "manager", "meta", "transfer", "orchestrator", "develop",
            "service", "monitor", "standard", "model", "quality", "security",
            "asset", "knowledge", "onemap", "ontology", "catalog", "workbench",
            "portal", "graph", "inference", "console",
        ):
            self.assertRegex(self.source, rf"(?m)^    {module}\)")
        self.assertIn("enable_single_module_common_dependencies", self.source)


if __name__ == "__main__":
    unittest.main()
