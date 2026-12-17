import importlib
import os
import shutil
import subprocess
import sys
import unittest
from pathlib import Path

SUPPORT = importlib.import_module("scripts.test.online-hosted-opengauss-gate_test")
SCRIPT = Path(__file__).with_name("online-hosted-node-metrics-gate.sh")


class HostedMetricsGateTest(unittest.TestCase):
    def setUp(self):
        self.host = SUPPORT.OnlineHostedOpenGaussGateTest()
        self.host.setUp()
        self.addCleanup(self.host.tearDown)
        self.host.prepare_run_fixture()
        shutil.copy2(SCRIPT, self.host.repository / "scripts/test" / SCRIPT.name)
        shutil.copy2(SCRIPT.parents[1] / "utils/deployment-inventory.py", self.host.repository / "scripts/utils/deployment-inventory.py")
        shutil.copy2(SCRIPT.parents[1] / "utils/metrics-project.py", self.host.repository / "scripts/utils/metrics-project.py")
        shutil.copy2(SCRIPT.parents[1] / "infra/metrics-sources.py", self.host.repository / "scripts/infra/metrics-sources.py")
        self.host._executable("python3", '''
            #!/usr/bin/env bash
            if [[ "${1:-}" == *platform-node-metrics-fixture.py ]]; then
              echo "metrics-fixture:$2" >> "$ADDP_TEST_GATE_TRACE"
              if [ "$2" = prepare ]; then
                [ "${ADDP_TEST_PREPARE_FAIL:-0}" != 1 ] || exit 1
                printf 'export ADDP_OBSERVABILITY_METRICS_ENABLED=true\\nexport ADDP_OBSERVABILITY_LOGS_ENABLED=false\\n' > "$ADDP_ONLINE_SECRET_DIR/metrics.env"
              fi
              [ "$2" != engine-up ] || [ "${ADDP_TEST_ENGINE_UP_FAIL:-0}" != 1 ] || exit 1
              [ "$2" != engine-down ] || [ "${ADDP_TEST_ENGINE_DOWN_FAIL:-0}" != 1 ] || exit 1
              [ "$2" != query ] || [ "${ADDP_TEST_QUERY_FAIL:-0}" != 1 ] || exit 1
              [ "$2" != standard-cleanup ] || [ "${ADDP_TEST_STANDARD_CLEANUP_FAIL:-0}" != 1 ] || exit 1
              [ "$2" != down ] || [ "${ADDP_TEST_CLEANUP_FAIL:-0}" != 1 ]
              exit
            elif [[ "${1:-}" == *scripts/infra/node-metrics.py ]]; then
              echo "node-source:$2" >> "$ADDP_TEST_GATE_TRACE"
              if [ "$2" = down ]; then touch "$ADDP_ONLINE_SECRET_DIR/node-stopped"; fi
              [ "$2" != up ] || [ "${ADDP_TEST_NODE_FAIL:-0}" != 1 ]
              exit
            fi
            exec "$ADDP_TEST_REAL_PYTHON" "$@"
        ''')
        self.host._write_repository_script("scripts/dev/start.sh", '''
            #!/usr/bin/env bash
            [ "$ADDP_OBSERVABILITY_METRICS_ENABLED" = true ] || exit 1
            [ "$ADDP_OBSERVABILITY_LOGS_ENABLED" = false ] || exit 1
            echo "start:$*" >> "$ADDP_TEST_GATE_TRACE"
            [ "${ADDP_TEST_APP_FAIL:-0}" != 1 ]
        ''')
        self.host._executable("npm", '''
            #!/usr/bin/env bash
            echo "browser-prepare:$*" >> "$ADDP_TEST_GATE_TRACE"
            [ ! -e "${0%/*}/fail-install" ]
        ''')
        self.host._executable("make", '''
            #!/usr/bin/env bash
            echo "make:$*" >> "$ADDP_TEST_GATE_TRACE"
            echo "suite-timeout:${ADDP_ONLINE_TEST_TIMEOUT_SECONDS:-unset}" >> "$ADDP_TEST_GATE_TRACE"
            echo "metrics-case:${ADDP_ONLINE_NODE_METRICS_CASE:-unset}" >> "$ADDP_TEST_GATE_TRACE"
            [ "${ADDP_TEST_SUITE_FAIL:-0}" != 1 ]
        ''')
        self.host._executable("docker", '''
            #!/usr/bin/env bash
            if [ "$1 $2" = "container inspect" ]; then exit 1; fi
            if [ -f "$ADDP_ONLINE_SECRET_DIR/node-stopped" ] && [[ " $* " == *" label=com.docker.compose.project=addp-metrics-sources "* ]]; then
              [ "${ADDP_TEST_INSPECTION_FAIL:-0}" != 1 ] || exit 2
              [ "${ADDP_TEST_RESIDUAL_NODE:-0}" != 1 ] || echo residual
            fi
            if [[ "$*" == *"label=com.docker.compose.project=${ADDP_TEST_OCCUPIED_PROJECT:-never}"* ]]; then echo occupied; fi
            if [[ "$*" == *"name=^${ADDP_TEST_OCCUPIED_VOLUME:-never}$"* ]]; then echo occupied; fi
            exit 0
        ''')
        subprocess.run(["git", "add", "."], cwd=self.host.repository, check=True)
        subprocess.run(["git", "commit", "-qm", "metrics fixture"], cwd=self.host.repository, check=True)

    def metrics_project(self):
        import hashlib
        return 'addp-metrics-sources'

    def run_gate(self, check=False, **overrides):
        env = dict(os.environ, PATH=f"{self.host.bin}:{os.environ['PATH']}", GITHUB_ACTIONS="true", RUNNER_OS="Linux",
                   RUNNER_TEMP=str(self.host.root), ADDP_ONLINE_HOST="1", ADDP_ONLINE_HOSTED="1", ONLINE_SUITE_INPUT="platform-node-metrics",
                   ADDP_ONLINE_ARTIFACT_DIR=str(self.host.artifacts), ADDP_ONLINE_SECRET_DIR=str(self.host.secrets),
                   ADDP_TEST_GATE_TRACE=str(self.host.trace), ADDP_TEST_BACKGROUND_PIDS=str(self.host.background_pids), ADDP_TEST_REAL_PYTHON=sys.executable)
        self.host.fail_install(overrides.pop('ADDP_TEST_BROWSER_PREPARE_FAIL', '0') == '1')
        env.update(overrides)
        return subprocess.run(["bash", "scripts/test/"+SCRIPT.name] + (["--check-only"] if check else []), cwd=self.host.repository, env=env, capture_output=True, text=True, timeout=20)

    def test_readiness_is_readonly_and_rejects_existing_projects(self):
        result = self.run_gate(check=True)
        self.assertEqual(result.returncode, 0, result.stdout+result.stderr)
        self.assertFalse(self.host.trace.exists())
        self.assertFalse(self.host.secrets.exists())
        for project in (self.metrics_project(), "addp-metrics-online"):
            result = self.run_gate(check=True, ADDP_TEST_OCCUPIED_PROJECT=project)
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse(self.host.trace.exists())
        result = self.run_gate(check=True, GITHUB_ACTIONS="false")
        self.assertNotEqual(result.returncode, 0)

    def test_success_requires_full_cleanup_and_private_credentials_destroyed(self):
        result = self.run_gate()
        self.assertEqual(result.returncode, 0, result.stdout+result.stderr)
        trace = self.host.trace.read_text()
        for item in ("infra-up", "metrics-fixture:prepare", "node-source:up", "metrics-fixture:query", "start:-monitor",
                     "browser-prepare:--prefix console/frontend exec -- playwright install --with-deps chromium", "make:test-online ONLINE_SUITE=platform-node-metrics", "application-stop", "metrics-fixture:down", "node-source:down", "infra-down"):
            self.assertIn(item, trace)
        self.assertLess(trace.index("metrics-fixture:query"), trace.index("start:-monitor"))
        for owner in ("manager", "security", "orchestrator", "copilot", "monitor", "standard", "model", "ontology"):
            installer = "install:copilot:prepare_database" if owner == "copilot" else f"install:addp-{owner}:prepare-database"
            self.assertLess(trace.index(installer), trace.index("start:-monitor -gateway"))
        self.assertEqual(trace.count("infra-up"), 2)
        self.assertLess(trace.index("application-stop"), trace.index("node-source:down"))
        self.assertFalse(self.host.secrets.exists())
        self.assertIn("infra_cleanup=zero_residuals", (self.host.artifacts / "summary.txt").read_text())

    def test_resource_fault_scene_has_its_own_bounded_suite_budget(self):
        result = self.run_gate(ADDP_ONLINE_TEST_TIMEOUT_SECONDS="5")
        self.assertEqual(result.returncode, 0, result.stdout+result.stderr)
        self.assertIn("suite-timeout:1800", self.host.trace.read_text())
        self.assertIn("infra_cleanup=zero_residuals", (self.host.artifacts / "summary.txt").read_text())

    def test_comparison_case_is_explicit_and_unknown_case_is_readonly(self):
        result = self.run_gate(ADDP_ONLINE_NODE_METRICS_CASE="complete-comparison")
        self.assertEqual(result.returncode, 0, result.stdout+result.stderr)
        self.assertIn("metrics-case:complete-comparison", self.host.trace.read_text())
        self.assertIn("infra_cleanup=zero_residuals", (self.host.artifacts / "summary.txt").read_text())
        self.host.trace.unlink()
        for value in ("", "unknown", "regression ", "cpu-pressure "):
            with self.subTest(value=value):
                result = self.run_gate(check=True, ADDP_ONLINE_NODE_METRICS_CASE=value)
                self.assertNotEqual(result.returncode, 0)
                self.assertFalse(self.host.trace.exists())
                self.assertFalse(self.host.secrets.exists())

    def test_cpu_case_uses_the_same_owned_lifecycle_and_cleanup(self):
        result=self.run_gate(ADDP_ONLINE_NODE_METRICS_CASE="cpu-pressure")
        self.assertEqual(result.returncode,0,result.stdout+result.stderr)
        self.assertIn("metrics-case:cpu-pressure",self.host.trace.read_text())
        self.assertIn("infra_cleanup=zero_residuals",(self.host.artifacts/"summary.txt").read_text())

    def test_standard_startup_preserves_readonly_preflight_and_cleans_after_application_stop(self):
        result = self.run_gate(check=True, ADDP_ONLINE_NODE_METRICS_CASE='standard-startup')
        self.assertEqual(result.returncode, 0, result.stdout+result.stderr)
        self.assertFalse(self.host.trace.exists())
        for failure in (None, 'ADDP_TEST_SUITE_FAIL', 'ADDP_TEST_STANDARD_CLEANUP_FAIL'):
            with self.subTest(failure=failure):
                if self.host.trace.exists(): self.host.trace.unlink()
                result = self.run_gate(ADDP_ONLINE_NODE_METRICS_CASE='standard-startup', **({failure: '1'} if failure else {}))
                self.assertEqual(result.returncode == 0, failure is None, result.stdout+result.stderr)
                trace = self.host.trace.read_text()
                self.assertIn('start:-monitor -gateway\n', trace)
                self.assertNotIn('start:-standard', trace)
                self.assertIn('suite-timeout:1800', trace)
                self.assertLess(trace.index('application-stop'), trace.index('metrics-fixture:standard-cleanup'))
                self.assertLess(trace.index('metrics-fixture:standard-cleanup'), trace.index('metrics-fixture:down'))
                self.assertIn('infra-down', trace)
                self.assertFalse(self.host.secrets.exists())

    def test_admission_case_uses_the_same_owned_lifecycle_and_cleanup(self):
        result = self.run_gate(ADDP_ONLINE_NODE_METRICS_CASE="host-admission")
        self.assertEqual(result.returncode, 0, result.stdout+result.stderr)
        self.assertIn("metrics-case:host-admission", self.host.trace.read_text())
        self.assertIn("start:-monitor -gateway -system", self.host.trace.read_text())
        self.assertIn("infra_cleanup=zero_residuals", (self.host.artifacts/"summary.txt").read_text())

    def test_meta_workers_uses_the_same_owned_deployment_and_cleanup(self):
        result = self.run_gate(ADDP_ONLINE_NODE_METRICS_CASE="meta-workers")
        self.assertEqual(result.returncode, 0, result.stdout+result.stderr)
        trace = self.host.trace.read_text()
        self.assertIn("metrics-case:meta-workers", trace)
        self.assertIn("start:-monitor", trace)
        self.assertNotIn("metrics-fixture:engine-up", trace)
        self.assertIn("infra_cleanup=zero_residuals", (self.host.artifacts/"summary.txt").read_text())

    def test_availability_case_recovers_workers_before_standard_application_stop(self):
        for failure in (None, "ADDP_TEST_SUITE_FAIL"):
            if self.host.trace.exists(): self.host.trace.unlink()
            result = self.run_gate(ADDP_ONLINE_NODE_METRICS_CASE="service-availability", **({failure:"1"} if failure else {}))
            self.assertEqual(result.returncode == 0, failure is None, result.stdout+result.stderr)
            trace = self.host.trace.read_text()
            self.assertIn("metrics-case:service-availability",trace)
            self.assertLess(trace.index("metrics-fixture:resume-workers"),trace.index("application-stop"))
            self.assertIn("infra_cleanup=zero_residuals",(self.host.artifacts/"summary.txt").read_text())

    def test_transfer_workers_uses_the_same_owned_deployment_and_cleanup(self):
        result = self.run_gate(ADDP_ONLINE_NODE_METRICS_CASE="transfer-workers")
        self.assertEqual(result.returncode, 0, result.stdout+result.stderr)
        trace = self.host.trace.read_text()
        self.assertIn("metrics-case:transfer-workers", trace)
        self.assertIn("start:-monitor", trace)
        self.assertNotIn("metrics-fixture:engine-up", trace)
        self.assertIn("infra_cleanup=zero_residuals", (self.host.artifacts/"summary.txt").read_text())

    def test_quality_workers_uses_the_same_owned_deployment_and_cleanup(self):
        result = self.run_gate(ADDP_ONLINE_NODE_METRICS_CASE="quality-workers")
        self.assertEqual(result.returncode, 0, result.stdout+result.stderr)
        trace = self.host.trace.read_text()
        self.assertIn("metrics-case:quality-workers", trace)
        self.assertIn("start:-monitor", trace)
        self.assertNotIn("metrics-fixture:engine-up", trace)
        self.assertIn("infra_cleanup=zero_residuals", (self.host.artifacts/"summary.txt").read_text())

    def test_engine_admission_owns_business_and_cleans_all_failure_paths(self):
        for failure in (None,"ADDP_TEST_ENGINE_UP_FAIL","ADDP_TEST_ENGINE_DOWN_FAIL","ADDP_TEST_SUITE_FAIL"):
            if self.host.trace.exists():self.host.trace.unlink()
            result=self.run_gate(ADDP_ONLINE_NODE_METRICS_CASE="engine-admission",**({failure:"1"} if failure else {}))
            self.assertEqual(result.returncode==0,failure is None,result.stdout+result.stderr)
            trace=self.host.trace.read_text()
            self.assertIn("metrics-fixture:engine-up",trace);self.assertIn("metrics-fixture:engine-down",trace);self.assertIn("infra-down",trace)
            if failure!="ADDP_TEST_ENGINE_UP_FAIL":self.assertIn("start:-monitor -gateway -system",trace)
            self.assertFalse(self.host.secrets.exists())
        for project in ("business", self.metrics_project()):
            with self.subTest(occupied=project):
                result=self.run_gate(check=True,ADDP_ONLINE_NODE_METRICS_CASE="engine-admission",ADDP_TEST_OCCUPIED_PROJECT=project)
                self.assertNotEqual(result.returncode,0)

    def test_redis_admission_keeps_an_independent_profile_and_private_volume_closure(self):
        prefix = self.metrics_project()
        for failure in (None, "ADDP_TEST_ENGINE_UP_FAIL", "ADDP_TEST_ENGINE_DOWN_FAIL", "ADDP_TEST_SUITE_FAIL"):
            with self.subTest(failure=failure):
                self.host.trace.unlink(missing_ok=True)
                result = self.run_gate(ADDP_ONLINE_NODE_METRICS_CASE="redis-engine-admission", **({failure:"1"} if failure else {}))
                self.assertEqual(result.returncode == 0, failure is None, result.stdout+result.stderr)
                trace = self.host.trace.read_text()
                self.assertIn("metrics-case:redis-engine-admission", trace) if failure is None else None
                self.assertIn("metrics-fixture:engine-down", trace)
                self.assertIn("infra-down", trace)
                self.assertFalse(self.host.secrets.exists())
                if failure != "ADDP_TEST_ENGINE_UP_FAIL": self.assertIn("start:-monitor -gateway -system", trace)
        for scope in ("infra", "business"):
            for variable, value in (("ADDP_TEST_OCCUPIED_PROJECT", prefix), ("ADDP_TEST_OCCUPIED_VOLUME", prefix+"-"+scope+"-redis-private")):
                with self.subTest(variable=variable, scope=scope):
                    result = self.run_gate(check=True, ADDP_ONLINE_NODE_METRICS_CASE="redis-engine-admission", **{variable:value})
                    self.assertNotEqual(result.returncode, 0, result.stdout+result.stderr)
                    self.assertFalse(self.host.secrets.exists())

    def test_redis_infra_shutdown_can_reload_the_same_private_deployment_credential(self):
        self.host._write_repository_script("scripts/infra/down.sh", '''
            #!/usr/bin/env bash
            set -eu
            python3 - <<'PY'
import os, re, runpy, stat
from pathlib import Path
manager = runpy.run_path("scripts/infra/metrics-sources.py")
runtime = Path(os.environ["ADDP_ONLINE_ENV_FILE"])
assert stat.S_IMODE(runtime.stat().st_mode) == 0o600
password = os.environ["REDIS_PASSWORD"]
assert re.fullmatch(r"[A-Za-z0-9_-]{43}", password)
assert manager["environment"]("infra", dict(os.environ, REDIS_PASSWORD="discarded"))["REDIS_PASSWORD"] == password
assert "BUSINESS_REDIS_ADMIN_PASSWORD" not in manager["environment"]("infra", os.environ)
PY
        ''')
        subprocess.run(["git", "add", "scripts/infra/down.sh"], cwd=self.host.repository, check=True)
        subprocess.run(["git", "commit", "-qm", "use real metrics environment reader"], cwd=self.host.repository, check=True)
        result = self.run_gate(ADDP_ONLINE_NODE_METRICS_CASE="redis-engine-admission")
        self.assertEqual(result.returncode, 0, result.stdout+result.stderr)
        self.assertFalse(self.host.secrets.exists())
        self.assertIn("cleanup=passed", (self.host.artifacts/"summary.txt").read_text())

    def test_failure_at_each_stage_still_cleans_owned_deployment(self):
        for variable in ("ADDP_TEST_PREPARE_FAIL", "ADDP_TEST_NODE_FAIL", "ADDP_TEST_QUERY_FAIL", "ADDP_TEST_APP_FAIL", "ADDP_TEST_BROWSER_PREPARE_FAIL", "ADDP_TEST_SUITE_FAIL", "ADDP_TEST_CLEANUP_FAIL", "ADDP_TEST_INSPECTION_FAIL", "ADDP_TEST_RESIDUAL_NODE"):
            with self.subTest(variable=variable):
                if self.host.artifacts.exists():
                    shutil.rmtree(self.host.artifacts)
                if self.host.trace.exists():
                    self.host.trace.unlink()
                result = self.run_gate(**{variable: "1"})
                self.assertNotEqual(result.returncode, 0, result.stdout+result.stderr)
                self.assertIn("infra-down", self.host.trace.read_text())
                self.assertFalse(self.host.secrets.exists())
                self.assertIn("result=failed", (self.host.artifacts / "summary.txt").read_text())


if __name__ == "__main__":
    unittest.main()
