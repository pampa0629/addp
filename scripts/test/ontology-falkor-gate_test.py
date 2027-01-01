#!/usr/bin/env python3
"""Verify disposable FalkorDB gate policy without running Docker or Go."""
import os
import importlib.util
import json
from pathlib import Path
import shutil
import subprocess
import tempfile
import time
import unittest

SCRIPT = Path(__file__).with_name("ontology-falkor-gate.sh")
REPOSITORY = SCRIPT.resolve().parents[2]


class FalkorGateTest(unittest.TestCase):
    def setUp(self):
        self.temporary = tempfile.TemporaryDirectory(prefix="addp-falkor-gate-policy-")
        self.addCleanup(self.temporary.cleanup)
        self.root = Path(self.temporary.name)
        target = self.root / "scripts/test/ontology-falkor-gate.sh"
        target.parent.mkdir(parents=True)
        shutil.copyfile(SCRIPT, target)
        utility = self.root / "scripts/infra/ports.sh"
        utility.parent.mkdir(parents=True)
        shutil.copyfile(REPOSITORY / "scripts/infra/ports.sh", utility)
        log_utility = self.root / "scripts/utils/observability-env.sh"
        log_utility.parent.mkdir(parents=True)
        shutil.copyfile(REPOSITORY / "scripts/utils/observability-env.sh", log_utility)
        (self.root / "ontology/backend").mkdir(parents=True)
        fake_bin = self.root / "fake-bin"
        fake_bin.mkdir()
        programs = {
            "docker": '''#!/bin/bash
echo "docker $*" >> "$TEST_INVOCATIONS"
case "$*" in
    *"--force-recreate"*) exit "${TEST_RECREATE_EXIT:-0}" ;;
    *"up -d"*) exit "${TEST_START_EXIT:-0}" ;;
    *"--raw SAVE"*) echo "${TEST_SAVE_RESULT:-OK}" ;;
    *"--raw GRAPH.RO_QUERY"*) echo ontology-infra-recovered ;;
    *"env -u REDISCLI_AUTH"*) echo 'NOAUTH Authentication required.' ;;
    *"port falkordb"*) echo "${TEST_PORT:-127.0.0.1:23456}" ;;
    *"down --volumes --remove-orphans"*) exit "${TEST_CLEANUP_EXIT:-0}" ;;
    "ps -aq"*) [ "${TEST_RESIDUAL:-0}" = 0 ] || echo residual ;;
esac
exit 0
''',
            "go": '''#!/bin/bash
echo "go $*" >> "$TEST_INVOCATIONS"
case "$*" in
    *TestPostgresGateCleanup*) exit "${TEST_PG_CLEANUP_EXIT:-0}" ;;
    *TestPostgresProjectionRuntime*) exit "${TEST_RUNTIME_EXIT:-0}" ;;
esac
[ "$ONTOLOGY_FALKOR_TEST_ADDRESS" = '127.0.0.1:23456' ] || exit 2
[ "${#ONTOLOGY_FALKOR_TEST_PASSWORD}" = 32 ] || exit 2
[ "$INFRA_FALKORDB_PASSWORD" = "$ONTOLOGY_FALKOR_TEST_PASSWORD" ] || exit 2
[ "$ADDP_ONTOLOGY_FALKOR_INTEGRATION" = 1 ] || exit 2
if [ "${TEST_MODE:-}" = skip ]; then echo '--- SKIP: fixture'; fi
if [ "${TEST_MODE:-}" = pause ]; then sleep 0.5; fi
exit "${TEST_MAIN_EXIT:-0}"
''',
        }
        for name, content in programs.items():
            path = fake_bin / name
            path.write_text(content)
            path.chmod(0o700)
        self.log = self.root / "invocations.log"
        self.command = ["bash", str(target)]
        self.env = dict(os.environ, PATH=str(fake_bin) + os.pathsep + os.environ["PATH"],
                        TEST_INVOCATIONS=str(self.log),
                        ONTOLOGY_POSTGRES_TEST_DSN="postgres://fixture@127.0.0.1/addp_test",
                        GITHUB_ACTIONS="true",
                        ONTOLOGY_FALKOR_TEST_ADDRESS="production:6379",
                        INFRA_FALKORDB_PASSWORD="inherited-infra-not-allowed",
                        ONTOLOGY_FALKOR_TEST_PASSWORD="inherited-not-allowed")

    def test_exit_paths_cleanup_and_reject_residuals(self):
        for extra, success in (({}, True), ({"TEST_MAIN_EXIT": "1"}, False),
                               ({"TEST_MODE": "skip"}, False), ({"TEST_START_EXIT": "1"}, False),
                               ({"TEST_RECREATE_EXIT": "1"}, False), ({"TEST_SAVE_RESULT": "ERR"}, False),
                               ({"TEST_CLEANUP_EXIT": "1"}, False), ({"TEST_RESIDUAL": "1"}, False),
                               ({"TEST_RUNTIME_EXIT": "1"}, False), ({"TEST_PG_CLEANUP_EXIT": "1"}, False),
                               ({"TEST_PORT": "0.0.0.0:6379"}, False)):
            with self.subTest(extra=extra):
                result = subprocess.run(self.command, env=dict(self.env, **extra), capture_output=True, text=True, timeout=10)
                self.assertEqual(success, result.returncode == 0, result.stdout + result.stderr)
                log = self.log.read_text()
                self.assertIn("down --volumes --remove-orphans", log)
                self.assertIn("--env-file /dev/null", log)
                self.assertNotIn("production", log)
                if success:
                    self.assertIn("TestPostgresProjectionRuntime", log)
                    self.assertIn("TestPostgresGateCleanup", log)
                self.log.unlink()

    def test_postgres_preflight_before_docker(self):
        result = subprocess.run(self.command, env=dict(self.env, ONTOLOGY_POSTGRES_TEST_DSN=""),
                                capture_output=True, text=True, timeout=10)
        self.assertNotEqual(0, result.returncode)
        self.assertFalse(self.log.exists())

    def test_term_cleans_owned_project_and_is_not_success(self):
        process = subprocess.Popen(self.command, env=dict(self.env, TEST_MODE="pause"),
                                   stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        deadline = time.monotonic() + 5
        while time.monotonic() < deadline:
            if self.log.exists() and "go " in self.log.read_text():
                break
            time.sleep(0.01)
        else:
            process.kill()
            stdout, stderr = process.communicate()
            invocations = self.log.read_text() if self.log.exists() else "<none>"
            self.fail(f"fake test did not start; exit={process.returncode}; invocations={invocations}; stdout={stdout}; stderr={stderr}")
        process.terminate()
        process.communicate(timeout=10)
        self.assertEqual(143, process.returncode)
        self.assertIn("down --volumes --remove-orphans", self.log.read_text())


class DevInfraStartupTest(unittest.TestCase):
    """Execute the actual startup decision with a fake Infra owner."""

    def run_check(self, ready=True, up_exit=0):
        source = (REPOSITORY / "scripts/dev/start.sh").read_text()
        block = source.split("# 1. 启动基础设施\n", 1)[1].split('# Runtime 容器归属与清理', 1)[0]
        with tempfile.TemporaryDirectory(prefix="addp-infra-startup-test-") as directory:
            root = Path(directory)
            utility = root / "scripts/infra/ports.sh"
            utility.parent.mkdir(parents=True)
            utility.write_text('''addp_infra_ready() { [ "$TEST_INFRA_READY" = 1 ]; }
addp_runtime_logs_enabled() { return 0; }
addp_runtime_log_preflight() { return 0; }
addp_metrics_enabled() { return 0; }
addp_metrics_preflight() { return 0; }
addp_infra_read_actual_ports() { POSTGRES_PORT=25432; REDIS_PORT=26379; MINIO_API_PORT=19000; }
''')
            # exec bash resolves a script on disk, not a function in the parent shell.
            (utility.parent / "up.sh").write_text('''set -eu
[ "$#" = 0 ] && [ "$0" = "$ROOT_DIR/scripts/infra/up.sh" ] || exit 99
echo infra-up
exit "$TEST_UP_EXIT"
''')
            harness = '''set -eu
YELLOW='' GREEN='' RED='' NC=''
'''
            return subprocess.run(
                ["bash"], input=harness + block, capture_output=True, text=True, timeout=5,
                env=dict(PATH=os.environ["PATH"], ROOT_DIR=str(root), SCRIPT_DIR=str(REPOSITORY / "scripts/dev"),
                         TEST_INFRA_READY=str(int(ready)), TEST_UP_EXIT=str(up_exit)),
            )

    def test_existing_infra_without_falkordb_invokes_owner_startup(self):
        result = self.run_check(ready=False)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertEqual(1, result.stdout.splitlines().count("infra-up"))
        self.assertNotIn("复用现有容器", result.stdout)

    def test_healthy_owner_skips_and_unhealthy_owner_starts_infra(self):
        result = self.run_check()
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertIn("复用现有容器", result.stdout)
        self.assertNotIn("infra-up", result.stdout)
        result = self.run_check(ready=False)
        self.assertEqual(0, result.returncode, result.stdout + result.stderr)
        self.assertEqual(1, result.stdout.splitlines().count("infra-up"))

    def test_missing_falkordb_start_failure_stops_before_backends(self):
        result = self.run_check(ready=False, up_exit=1)
        self.assertNotEqual(0, result.returncode)
        self.assertEqual(1, result.stdout.splitlines().count("infra-up"))
        self.assertIn("基础设施启动失败", result.stdout)
        self.assertNotIn("基础设施启动完成", result.stdout)


class InfraContractTest(unittest.TestCase):
    def test_shared_readiness_inputs_select_existing_ontology_gate(self):
        spec = importlib.util.spec_from_file_location('ontology_ready_change_contract', REPOSITORY / 'scripts/test/changed-gate.py')
        changed = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(changed)
        for path in ('scripts/dev/start.sh', 'scripts/dev/module-manifest.py',
                     'console/frontend/src/config/module-manifest.json', 'scripts/test/ontology-falkor-gate_test.py',
                     'scripts/test/ontology-falkor-gate.sh'):
            with self.subTest(path=path):
                self.assertIn('ontology', changed.affected_modules(REPOSITORY, [path]))

    def test_backend_runtime_and_build_registration(self):
        service = self.render("docker-compose.yml")["services"]["ontology-backend"]
        self.assertEqual("falkordb:6379", service["environment"]["INFRA_FALKORDB_ADDRESS"])
        self.assertEqual("contract-test-only", service["environment"]["INFRA_FALKORDB_PASSWORD"])
        self.assertEqual("8195", service["environment"]["ONTOLOGY_BACKEND_PORT"])
        self.assertEqual({"system-backend"}, set(service["depends_on"]))
        for path in ("scripts/build/compile.sh", "scripts/build/build-images.sh"):
            self.assertIn('"ontology-backend:ontology/backend"', (REPOSITORY / path).read_text())
        start = (REPOSITORY / "scripts/dev/start.sh").read_text()
        self.assertIn("-ontology|", start)
        self.assertIn('build_service "ontology" "ontology/backend"', start)
        self.assertIn('check_service_running "ontology" "$ONTOLOGY_BACKEND_PORT"', start)
        self.assertIn('START_ONTOLOGY_BACKEND=true', start)
        self.assertIn('START_ONTOLOGY_FRONTEND=false', start)
        self.assertIn('START_ONTOLOGY_FRONTEND=true', start)
        # Exercise just the manifest reader and configuration loop, with no process startup.
        reader = start.index("addp_frontend_manifest_rows() {")
        loop = start.index("FRONTEND_CONFIGS=()")
        end = "done < <(addp_frontend_manifest_rows)"
        config = start[reader:start.index("\n}", reader) + 2] + "\n" + start[loop:start.index(end, loop) + len(end)]
        for enabled, expected in (("true", "ontology:15192:ontology/frontend:/"), ("false", "")):
            result = subprocess.run(
                ["bash", "-ec", config + '\nprintf "%s\\n" "${FRONTEND_CONFIGS[@]}"'],
                env=dict(PATH=os.environ["PATH"], ROOT_DIR=str(REPOSITORY), SCRIPT_DIR=str(REPOSITORY / "scripts/dev"),
                         START_ONTOLOGY_FRONTEND=enabled, ONTOLOGY_FE_PORT="15192"),
                capture_output=True, text=True, timeout=10,
            )
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(result.stdout.strip(), expected)
        services = self.render("docker-compose.yml")["services"]
        frontend = services["ontology-frontend"]
        self.assertNotIn("ports", frontend)
        self.assertIn("ontology-frontend", services["nginx"]["depends_on"])
        self.assertIn("ontology-frontend:80", (REPOSITORY / "nginx/nginx.conf").read_text())
        self.assertEqual({"ontology-backend"}, set(frontend["depends_on"]))
        self.assertIn('-ontology|', (REPOSITORY / "scripts/dev/restart.sh").read_text())

    def test_ontology_readiness_uses_configured_port_and_propagates_failure(self):
        start = (REPOSITORY / "scripts/dev/start.sh").read_text()
        begin = start.index("\nwait_backend_ready() {")
        ready = start[begin:start.index("\n}", begin) + 2]
        phase = start.index("# Phase 3: ")
        begin = start.index('  if [ "$START_ONTOLOGY_BACKEND" = true ]; then', phase)
        registration = start[begin:start.index("\n  fi", begin) + len("\n  fi")]
        cases = [
            {"name": "one-second-ready", "calls": [(0, 1)]},
            {"name": "one-second-failure", "status": 22, "calls": [(0, 1)], "sleeps": [(0, 1)], "exit": 1},
            {"name": "not-selected", "selected": "false", "calls": []},
            {"name": "five-second-request-cap", "budget": 7, "calls": [(0, 5)]},
            {"name": "response-and-retry-share-deadline", "budget": 7, "elapsed": 2, "status": 22,
             "calls": [(0, 5), (3, 4), (6, 1)], "sleeps": [(2, 1), (5, 1)], "exit": 1},
            {"name": "transient-failure-recovers", "budget": 7, "status": 22, "transient": "true",
             "calls": [(0, 5), (1, 5)], "sleeps": [(0, 1)]},
            {"name": "success-at-deadline-rejected", "budget": 5, "elapsed": 5, "calls": [(0, 5)], "exit": 1},
        ]
        with tempfile.TemporaryDirectory(prefix="addp-ontology-ready-contract-") as directory:
            for case in cases:
                with self.subTest(case=case["name"]):
                    root = Path(directory) / case["name"]
                    root.mkdir()
                    trace, failure, sleeps = root / "curl", root / "failure", root / "sleep"
                    shell = r'''
set -e
# Unsetting Bash's special SECONDS creates an ordinary variable for a fully
# deterministic clock. Only the request and sleep stubs advance it.
unset SECONDS
SECONDS=0
MAX_WAIT="$TEST_WAIT_BUDGET"
HEALTH_CHECK_PIDS=()
CURL_CALLS=0
curl() {
  local previous= argument limit=missing elapsed="$CURL_ELAPSED"
  for argument in "$@"; do
    [ "$previous" != --max-time ] || limit="$argument"
    previous="$argument"
  done
  printf '%s|%s\n' "$SECONDS" "$*" >> "$TRACE"
  # A request cannot consume more than its declared total timeout.
  [ "$elapsed" -le "$limit" ] || elapsed="$limit"
  SECONDS=$((SECONDS + elapsed))
  CURL_CALLS=$((CURL_CALLS + 1))
  if [ "$CURL_TRANSIENT" = true ] && [ "$CURL_CALLS" -gt 1 ]; then return 0; fi
  return "$CURL_STATUS"
}
sleep() {
  printf '%s|%s\n' "$SECONDS" "$1" >> "$SLEEPS"
  SECONDS=$((SECONDS + $1))
}
report_backend_readiness_failure() { printf '%s|%s|%s\n' "$1" "$2" "$3" >> "$FAILURE"; }
''' + ready + "\n" + registration + '''
status=0
for pid in "${HEALTH_CHECK_PIDS[@]}"; do wait "$pid" || status=1; done
printf 'final-status=%s\n' "$status"
exit "$status"
'''
                    result = subprocess.run(["bash", "-c", shell], env=dict(
                        os.environ, TRACE=str(trace), FAILURE=str(failure), SLEEPS=str(sleeps),
                        TEST_WAIT_BUDGET=str(case.get("budget", 1)), CURL_ELAPSED=str(case.get("elapsed", 0)),
                        CURL_STATUS=str(case.get("status", 0)), CURL_TRANSIENT=case.get("transient", "false"),
                        START_ONTOLOGY_BACKEND=case.get("selected", "true"),
                        ONTOLOGY_BACKEND_PORT="32195", ONTOLOGY_PID=str(os.getpid()),
                    ), capture_output=True, text=True, timeout=5)
                    wanted_status = case.get("exit", 0)
                    self.assertEqual(result.returncode, wanted_status, result.stdout + result.stderr)
                    self.assertIn("final-status=" + str(wanted_status), result.stdout)
                    self.assertEqual(trace.read_text().splitlines() if trace.exists() else [], [
                        str(at) + "|-f --connect-timeout " + str(limit) + " --max-time " + str(limit)
                        + " http://localhost:32195/health/ready" for at, limit in case["calls"]])
                    self.assertEqual(sleeps.read_text().splitlines() if sleeps.exists() else [], [
                        str(at) + "|" + str(seconds) for at, seconds in case.get("sleeps", [])])
                    if wanted_status:
                        self.assertEqual(failure.read_text().splitlines(), [f"ontology|{os.getpid()}|Ontology Backend"])
                    else:
                        self.assertFalse(failure.exists())

    def render(self, path, password="contract-test-only"):
        result = subprocess.run(
            ["docker", "compose", "--env-file", str(REPOSITORY / ".env.example"),
             "-f", str(REPOSITORY / path), "config", "--format", "json"],
            env=dict(os.environ, INFRA_FALKORDB_PASSWORD=password, LOKI_READ_TOKEN="a"*32, LOKI_WRITE_TOKEN="b"*32, LOKI_S3_SECRET_KEY="c"*32),
            capture_output=True, text=True, timeout=30,
        )
        if password:
            self.assertEqual(0, result.returncode, result.stderr)
            return json.loads(result.stdout)
        self.assertNotEqual(0, result.returncode)

    def test_shared_service_boundary_and_volume(self):
        infra = self.render("docker-compose.infra.yml")["services"]["falkordb"]
        test = self.render("scripts/test/docker-compose.ontology-falkor-t2.yml")["services"]["falkordb"]
        for key in ("image", "entrypoint", "command", "environment", "healthcheck", "mem_limit", "cpus"):
            self.assertEqual(infra[key], test[key], key)
        self.assertIn("@sha256:", infra["image"])
        self.assertEqual(["redis-server"], infra["entrypoint"])
        self.assertEqual("contract-test-only", infra["environment"]["REDISCLI_AUTH"])
        self.assertEqual("/data", infra["volumes"][0]["target"])
        self.assertEqual("volume", infra["volumes"][0]["type"])
        self.assertEqual("127.0.0.1", infra["ports"][0]["host_ip"])
        self.assertEqual("16479", infra["ports"][0]["published"])
        self.assertEqual(1, len(infra["ports"]))
        declaration = next(line for line in SCRIPT.read_text().splitlines()
                           if line.startswith("# ADDP_T2_INPUT_FILES="))
        inputs = declaration.split("=", 1)[1].split()
        self.assertIn("scripts/infra/falkordb.yml", inputs)
        self.assertIn("docker-compose.infra.yml", inputs)
        for path in inputs:
            self.assertTrue((REPOSITORY / path).is_file(), path)
        self.assertNotIn("addp-network", test["networks"])
        self.assertNotIn("container_name", test)
        for flag, value in (("TIMEOUT_MAX", "2000"), ("TIMEOUT_DEFAULT", "2000"),
                            ("--save", "60 1"), ("--dir", "/data"),
                            ("--maxmemory-policy", "noeviction")):
            self.assertEqual(value, infra["command"][infra["command"].index(flag) + 1])
        self.render("docker-compose.infra.yml", password="")

    def test_production_secret_generation_and_fail_closed_validation(self):
        with tempfile.TemporaryDirectory(prefix="addp-infra-secret-test-") as directory:
            root = Path(directory)
            shutil.copyfile(REPOSITORY / ".env.example", root / ".env.example")
            binary = root / "bin"
            binary.mkdir()
            docker = binary / "docker"
            docker.write_text("#!/bin/sh\nexit 1\n")
            docker.chmod(0o700)
            env = dict(os.environ, PATH=str(binary) + os.pathsep + os.environ["PATH"])
            command = ["bash", str(REPOSITORY / "scripts/prod/setup-env.sh")]
            result = subprocess.run(command, cwd=root, env=env, capture_output=True, text=True, timeout=30)
            self.assertEqual(0, result.returncode, result.stdout + result.stderr)
            baseline = (root / ".env").read_text()
            values = dict(line.split("=", 1) for line in baseline.splitlines() if "=" in line and not line.startswith("#"))
            secret = values["INFRA_FALKORDB_PASSWORD"]
            self.assertEqual(24, len(secret))
            self.assertNotEqual(secret, values["REDIS_PASSWORD"])
            self.assertNotIn(secret, result.stdout + result.stderr)
            system_secret = values["SYSTEM_SERVICE_CLIENT_SECRET"]
            self.assertGreaterEqual(len(system_secret), 32)
            service_secrets = {key: value for key, value in values.items() if key.endswith("_SERVICE_CLIENT_SECRET")}
            self.assertEqual({key for key, value in service_secrets.items() if not value}, {
                "PROMETHEUS_SERVICE_CLIENT_SECRET", "JUPYTER_METRICS_SERVICE_CLIENT_SECRET",
                "SUPERMAP_METRICS_SERVICE_CLIENT_SECRET", "AI_WORKFLOW_SERVICE_CLIENT_SECRET",
            })
            configured = [value for value in service_secrets.values() if value]
            self.assertEqual(len(configured), len(set(configured)))
            self.assertNotIn(system_secret, result.stdout + result.stderr)
            # Existing deployments may omit this independent optional capability.
            # Validation must neither generate a secret nor borrow Catalog's one.
            for replacement in ("", values["CATALOG_SERVICE_CLIENT_SECRET"]):
                current = baseline.replace("SYSTEM_SERVICE_CLIENT_SECRET=" + system_secret,
                                           "SYSTEM_SERVICE_CLIENT_SECRET=" + replacement)
                (root / ".env").write_text(current)
                result = subprocess.run(command, cwd=root, env=env, capture_output=True, text=True, timeout=30)
                if replacement:
                    self.assertNotEqual(0, result.returncode, "borrowed service secret was accepted")
                else:
                    self.assertEqual(0, result.returncode, result.stdout + result.stderr)
                self.assertEqual(current, (root / ".env").read_text())
            # A fresh install leaves AI Workflow disabled. Supplying an independent
            # credential is explicit and must not rewrite existing deployments.
            ai_key = "AI_WORKFLOW_SERVICE_CLIENT_SECRET="
            for replacement, valid in ((None, True), ("short", False),
                                       (values["DEVELOP_SERVICE_CLIENT_SECRET"], False),
                                       ("independent-ai-workflow-test-secret-123456", True)):
                current = (baseline.replace(ai_key + "\n", "") if replacement is None
                           else baseline.replace(ai_key, ai_key + replacement))
                (root / ".env").write_text(current)
                result = subprocess.run(command, cwd=root, env=env, capture_output=True, text=True, timeout=30)
                self.assertEqual(result.returncode == 0, valid)
                self.assertTrue(current == (root / ".env").read_text())
                if replacement:
                    self.assertFalse(replacement in result.stdout + result.stderr)
            for invalid in ("", "addp_falkordb", values["REDIS_PASSWORD"]):
                current = baseline.replace("INFRA_FALKORDB_PASSWORD=" + secret, "INFRA_FALKORDB_PASSWORD=" + invalid)
                (root / ".env").write_text(current)
                result = subprocess.run(command, cwd=root, env=env, capture_output=True, text=True, timeout=30)
                self.assertNotEqual(0, result.returncode, "invalid production secret was accepted")
                self.assertEqual(current, (root / ".env").read_text())


if __name__ == "__main__":
    unittest.main()
