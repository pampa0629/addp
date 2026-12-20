import importlib
import os
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

SUPPORT = importlib.import_module("scripts.test.online-hosted-opengauss-gate_test")
SCRIPT = Path(__file__).with_name("online-hosted-ontology-gate.sh")


class HostedOntologyGateTest(unittest.TestCase):
    def setUp(self):
        self.host = SUPPORT.OnlineHostedOpenGaussGateTest()
        self.host.setUp()
        self.addCleanup(self.host.tearDown)
        self.host.prepare_run_fixture()
        shutil.copy2(SCRIPT, self.host.repository / "scripts/test/online-hosted-ontology-gate.sh")
        self.host._executable("make", '''
            #!/usr/bin/env bash
            echo "make:$*" >> "$ADDP_TEST_GATE_TRACE"
            [ "${ADDP_TEST_SUITE_FAIL:-0}" != 1 ]
        ''')
        self.host._executable("docker", '''
            #!/usr/bin/env bash
            if [ "$1 $2" = "container inspect" ]; then
              [ "${ADDP_TEST_EXISTING_CONTAINER:-}" = "$3" ]; exit
            fi
            if [ "$1 $2" = "volume ls" ]; then
              if [ "${ADDP_TEST_EXISTING_VOLUME:-0}" = 1 ] ||
                 { [ "${ADDP_TEST_RESIDUAL:-0}" = 1 ] && [ -f "$ADDP_TEST_GATE_TRACE" ]; }; then
                echo owned-volume
              fi
            fi
            exit 0
        ''')
        subprocess.run(["git", "add", "."], cwd=self.host.repository, check=True)
        subprocess.run(["git", "commit", "-qm", "ontology fixture"], cwd=self.host.repository, check=True)

    def run_gate(self, check=False, **overrides):
        env = dict(os.environ, PATH=f"{self.host.bin}:{os.environ['PATH']}", GITHUB_ACTIONS="true",
                   RUNNER_OS="Linux", RUNNER_TEMP=str(self.host.root), ADDP_ONLINE_HOST="1", ADDP_ONLINE_HOSTED="1",
                   ONLINE_SUITE_INPUT="ontology-revision-lifecycle", ADDP_ONLINE_ARTIFACT_DIR=str(self.host.artifacts),
                   ADDP_ONLINE_SECRET_DIR=str(self.host.secrets), ADDP_TEST_GATE_TRACE=str(self.host.trace),
                   ADDP_TEST_BACKGROUND_PIDS=str(self.host.background_pids))
        env.update(overrides)
        return subprocess.run(["bash", "scripts/test/online-hosted-ontology-gate.sh"] + (["--check-only"] if check else []),
                              cwd=self.host.repository, env=env, capture_output=True, text=True, timeout=20)

    def test_manager_native_preparation_uses_discovered_runtime_search_target(self):
        root = SCRIPT.resolve().parents[2]
        with tempfile.TemporaryDirectory() as directory:
            fixture = Path(directory)
            for path in ("scripts/dev", "scripts/infra", "scripts/utils"):
                (fixture/path).mkdir(parents=True, exist_ok=True)
            (fixture/"scripts/dev/build-identity.sh").write_text("")
            shutil.copy2(root/"scripts/utils/observability-env.sh", fixture/"scripts/utils/observability-env.sh")
            ports = (root/"scripts/infra/ports.sh").read_text()
            ports += '''
addp_infra_verify_container() { return 0; }
addp_infra_mapped_port() {
  [ "${FAIL_MAPPING:-0}" != 1 ] || return 1
  if [ "$1" = addp-meilisearch ]; then echo 24770; else echo 25432; fi
}
'''
            (fixture/"scripts/infra/ports.sh").write_text(ports)
            command = '''
set -eu
source "$1/scripts/test/hosted-platform-database.sh"
ROOT_DIR="$2"
hosted_prepare_registered_databases() { printf '%s|%s' "$MEILISEARCH_URL" "$POSTGRES_PORT"; }
hosted_prepare_native_database manager
'''
            env = dict(os.environ, SERVICE_HOST="127.0.0.1", MEILISEARCH_URL="http://localhost:17700",
                       ADDP_OBSERVABILITY_LOGS_ENABLED="false", ADDP_ONLINE_HOST="1",
                       ADDP_INFRA_SEARCH_PROVIDER="meilisearch")
            result = subprocess.run(["bash", "-c", command, "_", str(root), str(fixture)],
                                    env=env, capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(result.stdout, "http://127.0.0.1:24770|25432")
            rejected = subprocess.run(["bash", "-c", command, "_", str(root), str(fixture)],
                                      env=dict(env, FAIL_MAPPING="1"), capture_output=True, text=True)
            self.assertNotEqual(rejected.returncode, 0)
            self.assertNotIn("localhost:17700|", rejected.stdout)

    def test_preflight_rejects_personal_environment_and_old_graph_resources(self):
        for overrides in ({"GITHUB_ACTIONS": "false"}, {"RUNNER_OS": "macOS"}, {"ADDP_ONLINE_HOSTED": "0"},
                          {"ADDP_TEST_EXISTING_CONTAINER": "addp-falkordb"}, {"ADDP_TEST_EXISTING_VOLUME": "1"},
                          {"COMPOSE_PROJECT_NAME": "another-project"}):
            with self.subTest(overrides=overrides):
                result = self.run_gate(check=True, **overrides)
                self.assertNotEqual(0, result.returncode)
                self.assertFalse(self.host.trace.exists())

    def test_success_starts_ontology_without_business_engine_and_destroys_history(self):
        result = self.run_gate()
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        trace = self.host.trace.read_text()
        for step in ("start:-ontology", "make:test-online ONLINE_SUITE=ontology-revision-lifecycle", "application-stop", "infra-down"):
            self.assertIn(step, trace)
        self.assertNotIn("install:addp-service:", trace)
        self.assertNotIn("install:addp-graph:", trace)
        self.assertNotIn("install:addp-inference:", trace)
        self.assertLess(trace.index("install:addp-ontology:prepare-database"), trace.index("start:-ontology"))
        self.assertNotIn("fixture:start", trace)
        self.assertFalse(self.host.secrets.exists())
        self.assertIn("infra_cleanup=zero_residuals", (self.host.artifacts / "summary.txt").read_text())

    def test_suite_failure_still_destroys_owned_deployment(self):
        result = self.run_gate(ADDP_TEST_SUITE_FAIL="1")
        self.assertNotEqual(0, result.returncode)
        self.assertIn("infra-down", self.host.trace.read_text())
        self.assertFalse(self.host.secrets.exists())
        self.assertIn("result=failed", (self.host.artifacts / "summary.txt").read_text())

    def test_residual_volume_makes_successful_suite_fail(self):
        result = self.run_gate(ADDP_TEST_RESIDUAL="1")
        self.assertNotEqual(0, result.returncode)
        self.assertIn("infra_cleanup=failed", (self.host.artifacts / "summary.txt").read_text())

    def test_agent_protection_starts_real_owners_and_cleans_business_fixture(self):
        launcher = self.host.repository / "scripts/dev/start.sh"
        launcher.write_text(launcher.read_text().replace("#!/usr/bin/env bash\n", '''#!/usr/bin/env bash
python3 -c 'import base64,hashlib,os; key=base64.b64decode(os.environ["ENCRYPTION_KEY"],validate=True); assert len(key)==32; open(os.environ["ADDP_TEST_GATE_TRACE"],"a").write("ephemeral-key:"+hashlib.sha256(key).hexdigest()+"\\n")'
''', 1))
        producer = SCRIPT.resolve().parents[2] / "business/scripts/online-security-owner-fixture.sh"
        descriptor_export = next(line for line in producer.read_text().splitlines()
                                 if line.startswith("export ADDP_ONLINE_SECURITY_POSTGRES_DESCRIPTOR="))
        self.host._write_repository_script("business/scripts/online-security-owner-fixture.sh", '''
            #!/usr/bin/env bash
            echo "ontology-business:$1" >> "$ADDP_TEST_GATE_TRACE"
            if [ "$1" = start ] && [ "${ADDP_TEST_MISSING_DESCRIPTOR:-0}" != 1 ]; then
              #PRODUCER_DESCRIPTOR_EXPORT
              printf '{}\\n' > "$ADDP_ONLINE_SECURITY_POSTGRES_DESCRIPTOR"
              chmod 600 "$ADDP_ONLINE_SECURITY_POSTGRES_DESCRIPTOR"
            fi
        '''.replace("#PRODUCER_DESCRIPTOR_EXPORT", descriptor_export))
        self.host._write_repository_script("scripts/test/online-engine-registration.py", '''
            import os, pathlib, stat, sys
            descriptor = pathlib.Path(sys.argv[sys.argv.index('--descriptor') + 1])
            assert descriptor.is_absolute() and descriptor.is_file() and not descriptor.is_symlink()
            assert descriptor.parent == pathlib.Path(os.environ['ADDP_ONLINE_SECRET_DIR'])
            assert stat.S_IMODE(descriptor.stat().st_mode) == 0o600
            output = pathlib.Path(sys.argv[sys.argv.index('--output') + 1])
            output.write_text("export ADDP_ONLINE_CONSUMER_ENGINE_ID=42\\n")
        ''')
        self.host._write_repository_script("scripts/test/ontology-agent-protection-online.py", """
            #!/usr/bin/env python3
            import json,sys
            from pathlib import Path
            assert sys.argv[1] == "--manager-diagnostics"
            assert sys.argv[4] == "2"
            assert Path(sys.argv[2]) == Path.cwd()/"isolated-runtime"/"manager"
            Path(sys.argv[3]).write_text(json.dumps({"source_present": False, "matched_lines": 0}))
        """)
        subprocess.run(["git", "add", "."], cwd=self.host.repository, check=True)
        subprocess.run(["git", "commit", "-qm", "ontology business fixture"], cwd=self.host.repository, check=True)
        for failed in ("0", "1"):
            with self.subTest(suite_failed=failed):
                result = self.run_gate(ONLINE_SUITE_INPUT="ontology-agent-protection", ADDP_TEST_SUITE_FAIL=failed, ADDP_ONLINE_TEST_TENANT_ID="2", ADDP_RUNTIME_LOG_ROOT="isolated-runtime")
                self.assertEqual(result.returncode == 0, failed == "0", result.stdout + result.stderr)
                if failed == "1":
                    self.assertEqual(result.returncode, 1)
                    self.assertTrue((self.host.artifacts / "manager-protection-diagnostics.json").is_file())
                trace = self.host.trace.read_text()
                for owner in ("service", "graph"):
                    self.assertLess(trace.index(f"install:addp-{owner}:prepare-database"), trace.index("start:-ontology"))
                self.assertLess(trace.index("install:addp-inference:prepare-database"), trace.index("start:-inference"))
                self.assertLess(trace.index("install:addp-ontology:prepare-database"), trace.index("start:-ontology"))
                self.assertLess(trace.index("install:agent:prepare_database"), trace.index("start:-agent"))
                for owner in ("ontology", "security", "service", "agent", "inference"):
                    self.assertIn("start:-" + owner, trace)
                self.assertIn("make:test-online ONLINE_SUITE=ontology-agent-protection", trace)
                self.assertIn("ontology-business:start", trace)
                self.assertIn("ontology-business:stop", trace)
                keys = {line for line in trace.splitlines() if line.startswith("ephemeral-key:")}
                self.assertEqual(len(keys), 1 if failed == "0" else 2,
                                 "each deployment needs one fresh key shared by every owner")
                self.assertFalse(self.host.secrets.exists())

        previous = len(self.host.trace.read_text())
        result = self.run_gate(ONLINE_SUITE_INPUT="ontology-agent-protection", ADDP_TEST_MISSING_DESCRIPTOR="1")
        self.assertNotEqual(result.returncode, 0)
        trace = self.host.trace.read_text()[previous:]
        self.assertNotIn("start:-ontology", trace, "missing fixture output must fail before backend startup")
        self.assertIn("ontology-business:stop", trace)
        self.assertIn("infra-down", trace)
        self.assertFalse(self.host.secrets.exists())

    def test_agent_protection_refuses_existing_business_container(self):
        result = self.run_gate(check=True, ONLINE_SUITE_INPUT="ontology-agent-protection",
                               ADDP_TEST_EXISTING_CONTAINER="addp-security-online-postgres")
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(self.host.trace.exists())


if __name__ == "__main__":
    unittest.main()
