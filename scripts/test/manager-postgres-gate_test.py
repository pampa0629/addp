#!/usr/bin/env python3
"""Exercise the canonical Manager gate with fake processes, never Docker/DB."""
from __future__ import annotations

import functools
import http.server
import importlib.util
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import threading
import unittest


ROOT = Path(__file__).resolve().parents[2]
REVISION = "2627c5ff775ae6d7aef0c430121ccf857842d2f2"
IMAGE_ID = "sha256:" + "a" * 64
SOURCE = "b" * 40
DSN = "postgres://addp_ci:addp_ci_password@127.0.0.1:5432/addp_manager_disposable?sslmode=disable"

# Keep the Docker CLI boundary, including command failures and cleanup probes.
# A shell builtin writes each argument, with a blank record between calls.
DOCKER = r'''#!/bin/sh
set -eu
state=$FAKE_DOCKER
mode=$FAKE_MODE
if [ -n "${MANAGER_OBJECT_TEST_IMAGE:-}" ]; then
    state=$state/objects
    mode=${mode#objects-}
elif [ "${mode#objects-}" != "$mode" ]; then
    mode=
fi
printf '%s\0' "$@" '' >> "$state/calls"
case "$1 $2" in
    'compose '*)
        [ "$2" = --env-file ] && [ "$3" = /dev/null ] && [ "$4" = -p ] && [ "$6" = -f ] || exit 2
        printf '%s\n' "$MANAGER_PG_TEST_OWNER" > "$state/owner"
        case "$8" in
            build) echo yes > "$state/image"; [ "$mode" != build-fail ]; exit ;;
            up) echo yes > "$state/up"; [ "$mode" != up-fail ]; exit ;;
            ps) printf '%064d\n' 1; exit ;;
            port) echo 127.0.0.1:19000; exit ;;
            exec)
                cat > "$state/probe_sql"
                [ "$mode" != probe-fail ] || exit 1
                pg=150010; vector=0.8.0
                case "$mode" in
                    wrong-vector) vector=0.7.0 ;;
                    wrong-postgres) pg=160000 ;;
                esac
                printf '{"postgres_version":"PostgreSQL 15 fixture","server_version_num":"%s","postgis_version":"3.5.2","vector_version":"%s","vector_probe":"[1,2]"}\n' "$pg" "$vector"
                if [ "$mode" = probe-residue ]; then echo 1; else echo 0; fi
                exit ;;
            down) [ "$mode" != cleanup-fail ] || exit 1; : > "$state/up"; exit ;;
        esac ;;
    'image inspect')
        [ -s "$state/image" ] || exit 1
        case "$*" in
            *source_revision*) echo "$FAKE_REVISION" ;;
            *' -f '*)
                if [ "$mode" = image-replaced ] && [ -s "$FAKE_GO_TRACE" ]; then
                    echo "$FAKE_REPLACEMENT"
                else
                    echo "$FAKE_IMAGE_ID"
                fi ;;
            *) echo '{}' ;;
        esac
        exit ;;
    'image rm') : > "$state/image"; exit ;;
    'ps '*) if [ -s "$state/up" ]; then printf '%064d\n' 1; fi; exit ;;
    'network ls') if [ -s "$state/up" ]; then echo owned-network; fi; exit ;;
    'volume ls') exit 0 ;;
    'inspect '*|*' inspect')
        case "$*" in
            *'.Image'*) echo "$FAKE_IMAGE_ID"; exit ;;
            *addp.test-owner*)
                if [ "$mode" = "foreign-$1" ]; then echo foreign; else echo manager-postgres; fi
                exit ;;
            *addp.test-run*) cat "$state/owner"; exit ;;
        esac ;;
esac
echo "unexpected Docker call $*" >&2
exit 2
'''


GO = r'''#!/usr/bin/env python3
import json, os, signal, sys
from pathlib import Path
p=Path(os.environ['FAKE_GO_TRACE'])
with p.open('a') as trace: print(json.dumps(sys.argv[1:]),file=trace)
mode=os.environ.get('FAKE_MODE','')
if mode.startswith('objects-'): mode=mode[8:] if './infra/objectstore/...' in sys.argv else ''
if mode in ('term','int'): os.kill(os.getppid(),signal.SIGTERM if mode=='term' else signal.SIGINT);sys.exit(0)
if mode=='go-fail': sys.exit(1)
if sys.argv[1]=='build': sys.exit(0)
if mode=='skip': print('--- SKIP: TestIntegrationPostgresManagerCleanupProductionRepositories (0.01s)');sys.exit(0)
if mode=='no-tests': print('testing: warning: no tests to run');sys.exit(0)
if './infra/objectstore/...' in sys.argv:
    print('--- PASS: TestManagerObjectAreaAgainstMinIO (0.01s)\n--- PASS: TestExportAreaAgainstMinIO (0.01s)');sys.exit(0)
tests=['ExecutionReadIsolation'] if './internal/api' in sys.argv else ['CleanupProductionRepositories','CleanupRuntimeAtomicity','ContentSnapshots','SearchMaintenance','ProtectionReadDisconnect']
for t in tests: print('--- PASS: TestIntegrationPostgresManager'+t+' (0.01s)')
'''


class QuietHandler(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *_args):
        pass


class ManagerPostgresGateTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        # Only the read-only health endpoint is shared, never daemon state or evidence.
        health = tempfile.TemporaryDirectory()
        cls.addClassCleanup(health.cleanup)
        (Path(health.name) / "health").write_text("ok")
        handler = functools.partial(QuietHandler, directory=health.name)
        server = http.server.HTTPServer(("127.0.0.1", 0), handler)
        cls.addClassCleanup(server.server_close)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        cls.addClassCleanup(thread.join)
        cls.addClassCleanup(server.shutdown)
        cls.health_url = f"http://127.0.0.1:{server.server_port}"

    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="addp-manager-gate-policy-")
        self.addCleanup(self.temp.cleanup)
        self.base = Path(self.temp.name).resolve()
        self.repo = self.base / "repo"
        for name in ("scripts/test/manager-postgres-gate.sh", "scripts/infra/ports.sh",
                     "scripts/utils/observability-env.sh", "scripts/test/manager-objectstore-gate.sh"):
            target = self.repo / name
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(ROOT / name, target)
        (self.repo / "manager/backend").mkdir(parents=True)
        (self.repo / "common").mkdir()
        binary = self.base / "fake-bin"
        binary.mkdir()
        for name, source in {"docker": DOCKER, "go": GO,
                             "git": f"#!/bin/sh\necho {SOURCE}\n",
                             "uname": '#!/bin/sh\nif [ "$1" = -s ]; then echo Linux; else echo x86_64; fi\n'}.items():
            path = binary / name
            path.write_text(source)
            path.chmod(0o755)
        self.env = dict(os.environ, PATH=f"{binary}:{os.environ['PATH']}",
                        CI="true", GITHUB_ACTIONS="true", GITHUB_JOB="manager-postgres",
                        RUNNER_OS="Linux", RUNNER_ARCH="X64", GITHUB_WORKSPACE=str(self.repo),
                        GITHUB_RUN_ID="123", GITHUB_RUN_ATTEMPT="1",
                        MANAGER_POSTGRES_CI_OWNED="1", MANAGER_POSTGRES_TEST_DSN=DSN,
                        MANAGER_MEILISEARCH_TEST_URL=self.health_url,
                        MANAGER_MEILISEARCH_TEST_KEY="fixture", FAKE_IMAGE_ID=IMAGE_ID,
                        FAKE_REVISION=REVISION, FAKE_REPLACEMENT="sha256:" + "d" * 64)

    def run_gate(self, mode="", **environment):
        work = Path(tempfile.mkdtemp(dir=self.base))
        (work / "objects").mkdir()
        trace = work / "go"
        env = dict(self.env, FAKE_MODE=mode, FAKE_DOCKER=str(work), FAKE_GO_TRACE=str(trace),
                   RUNNER_TEMP=str(work / "runner"), **environment)
        result = subprocess.run(["bash", str(self.repo / "scripts/test/manager-postgres-gate.sh")],
                                env=env, capture_output=True, text=True, timeout=20)

        def daemon(root):
            def active(name):
                path = root / name
                return path.is_file() and path.stat().st_size > 0

            calls = (root / "calls").read_bytes().split(b"\0\0") if active("calls") else []
            up = active("up")
            return {"image": active("image"),
                    "container": up, "network": up,
                    "calls": [call.decode().split("\0") for call in calls if call]}

        self.state = daemon(work)
        if (work / "objects/calls").exists():
            self.state["objects"] = daemon(work / "objects")
        if (work / "probe_sql").exists():
            self.state["probe_sql"] = (work / "probe_sql").read_text()
        if trace.exists():
            self.state["go"] = [json.loads(line) for line in trace.read_text().splitlines()]
        evidence = work / "runner/addp-manager-pg-123-1/postgres-evidence.json"
        self.proof = json.loads(evidence.read_text()) if evidence.exists() else None
        return result

    def assert_cleaned(self, result, *, success=False):
        self.assertEqual(0, result.returncode, result.stderr) if success else self.assertNotEqual(0, result.returncode)
        for kind in ("image", "container", "network"):
            self.assertFalse(self.state.get(kind), (kind, result.stderr, self.state))
        self.assertEqual("zero_residuals", self.proof["cleanup"])
        self.assertEqual(result.returncode, self.proof["test_exit_code"])

    def test_success_checks_actual_extensions_full_suite_and_cleanup(self):
        result = self.run_gate()
        self.assert_cleaned(result, success=True)
        self.assertEqual(IMAGE_ID, self.proof["image_id"])
        self.assertEqual(SOURCE, self.proof["source"])
        self.assertEqual(REVISION, self.proof["vector_source_revision"])
        self.assertEqual("0.8.0", self.proof["vector_version"])
        self.assertNotIn("password", json.dumps(self.proof))
        self.assertIn("ROLLBACK;", self.state["probe_sql"])
        for daemon in (self.state, self.state["objects"]):
            self.assertEqual(["build", "up", "down"],
                             [args[7] for args in daemon["calls"] if args[0] == "compose"
                              and args[7] in {"build", "up", "down"}])
        self.assertEqual(4, len(self.state["go"]))
        self.assertEqual(["build", "-o"], self.state["go"][0][:2])
        self.assertEqual("./cmd/server", self.state["go"][0][-1])
        for kind in ("image", "container", "network"):
            self.assertFalse(self.state["objects"][kind])
        self.assertEqual(["test", "-p", "1", "./internal/repository", "./internal/service", "./internal/preview", "./internal/protection", "-run", "^TestIntegrationPostgresManager", "-count=1", "-v"], self.state["go"][1])
        self.assertIn("^TestIntegrationPostgresManagerExecutionReadIsolation$", self.state["go"][2])

    def test_object_failure_skip_and_empty_run_fail_and_clean(self):
        for mode in ("objects-build-fail", "objects-up-fail", "objects-go-fail", "objects-skip", "objects-no-tests", "objects-term", "objects-int"):
            with self.subTest(mode=mode):
                result = self.run_gate(mode)
                self.assert_cleaned(result)
                self.assertEqual(3 if mode in ("objects-build-fail", "objects-up-fail") else 4,
                                 len(self.state["go"]))
                for kind in ("image", "container", "network"):
                    self.assertFalse(self.state["objects"][kind])

    def test_preparation_failure_always_cleans_owned_resources(self):
        for mode in ("build-fail", "up-fail", "probe-fail", "wrong-vector", "wrong-postgres", "probe-residue"):
            with self.subTest(mode=mode):
                result = self.run_gate(mode)
                self.assert_cleaned(result)
                self.assertNotIn("go", self.state)

    def test_test_failure_skip_and_missing_required_test_are_not_passed(self):
        for mode in ("go-fail", "skip", "no-tests"):
            with self.subTest(mode=mode):
                self.assert_cleaned(self.run_gate(mode))

    def test_termination_cleans_resources_and_preserves_failure(self):
        for mode, code in (("term", 143), ("int", 130)):
            with self.subTest(mode=mode):
                result = self.run_gate(mode)
                self.assert_cleaned(result)
                self.assertEqual(code, result.returncode)

    def test_cleanup_failure_is_a_failure_even_after_tests_pass(self):
        result = self.run_gate("cleanup-fail")
        self.assertNotEqual(0, result.returncode)
        self.assertTrue(self.state["container"])
        self.assertEqual("failed", self.proof["cleanup"])
        self.assertEqual(1, self.proof["test_exit_code"]) # owned MinIO cleanup also failed

    def test_foreign_resource_prevents_compose_deletion(self):
        for mode in ("foreign-container", "foreign-network"):
            with self.subTest(mode=mode):
                result = self.run_gate(mode)
                self.assertNotEqual(0, result.returncode)
                self.assertFalse(any(a[0] == "compose" and a[7] == "down" for a in self.state["calls"]))
                self.assertEqual("failed", self.proof["cleanup"])

    def test_replaced_image_is_never_removed(self):
        result = self.run_gate("image-replaced")
        self.assertNotEqual(0, result.returncode)
        self.assertFalse(any(a[:2] == ["image", "rm"] for a in self.state["calls"]))
        self.assertEqual("failed", self.proof["cleanup"])

    def test_wrong_ci_identity_or_target_is_refused_before_docker(self):
        for environment in ({"CI": "false"}, {"GITHUB_JOB": "other"}, {"RUNNER_ARCH": "ARM64"},
                            {"GITHUB_WORKSPACE": "/foreign"}, {"MANAGER_POSTGRES_TEST_DSN": DSN.replace("addp_manager_disposable", "addp")},
                            {"MANAGER_POSTGRES_TEST_DSN": DSN.replace("127.0.0.1", "other-host")},
                            {"MANAGER_POSTGRES_CI_OWNED": "0"}):
            with self.subTest(environment=environment):
                result = self.run_gate(**environment)
                self.assertNotEqual(0, result.returncode)
                self.assertEqual([], self.state["calls"])
                self.assertIsNone(self.proof)

    def test_real_manager_build_inputs_select_the_canonical_gate(self):
        spec = importlib.util.spec_from_file_location("manager_changed_gate", ROOT / "scripts/test/changed-gate.py")
        changed = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(changed)
        for path in ("scripts/test/manager-postgres-gate.sh", "scripts/infra/Dockerfile.postgres",
                     "scripts/test/docker-compose.manager-postgres-t2.yml", "scripts/test/manager-postgres-gate_test.py",
                     "scripts/test/native-effect-proxy.py", "scripts/test/manager-objectstore-gate.sh", "scripts/infra/Dockerfile.minio"):
            with self.subTest(path=path):
                self.assertIn("manager", changed.affected_modules(ROOT, [path]))
                commands = [s.command for s in changed.plan_changed(ROOT, [path])]
                self.assertEqual(1, commands.count(("make", "test-manager-postgres")))


if __name__ == "__main__":
    unittest.main()
