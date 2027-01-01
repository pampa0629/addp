"""Run the real restart/stop selectors against a synthetic build and process table."""
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]


class BackendReloadTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = root = Path(directory.name).resolve()
        for name in ("scripts/dev", "scripts/infra", "scripts/utils", "scripts/swagger",
                     ".dev-pids", ".dev-state", ".dev-bins"):
            (root / name).mkdir(parents=True)
        dev = root / "scripts/dev"
        for name in ("restart.sh", "stop.sh", "ports.sh", "lifecycle-lock.sh", "worker-units.sh",
                     "node-dependencies.sh", "build-identity.sh", "process-metrics-launch.py", "jupyter-env.sh"):
            shutil.copy2(ROOT / "scripts/dev" / name, dev / name)
        shutil.copy2(ROOT / "scripts/infra/module-database.py", root / "scripts/infra")
        utils = root / "scripts/utils"
        shutil.copy2(ROOT / "scripts/utils/private-state.py", utils)
        shutil.copy2(ROOT / "scripts/utils/run-with-timeout.py", utils)
        (utils / "node-runtime.sh").write_text("addp_require_node_runtime() { :; }")
        (utils / "colors.sh").touch()
        (utils / "deployment-inventory.py").write_text(
            'import sys\nassert sys.argv[-2:] == ["--modules", sys.argv[-1]]\n')
        (dev / "platform-database.sh").write_text("""
addp_dev_select_database() { :; }
addp_dev_database_container() { [[ "$FAIL" != container ]]; }
""")
        (root / "scripts/infra/ports.sh").write_text("""
addp_infra_ready() { [[ "$FAIL" != infra ]]; }
addp_infra_read_actual_ports() { [[ "$FAIL" != mapping ]]; }
""")
        for name in ("gen-swagger", "check-route-coverage"):
            (root / f"scripts/swagger/{name}.sh").write_text('echo "$*" >> events\n')
        (root / "candidate").write_text("""#!/bin/bash
echo "candidate $*" >> events
if [[ "$FAIL" == private ]]; then
  [[ "$ADDP_DATABASE_RUNTIME_USER" == addp_asset_runtime && "$ADDP_DATABASE_RUNTIME_PASSWORD" == fixture_private_database_password_123 ]] || exit 2
  [[ -z "$POSTGRES_USER$ADDP_DATABASE_DEPLOY_PASSWORD$KNOWLEDGE_DSN$PGPASSWORD$ADDP_INFRA_PG_CONFIG_PASSWORD" ]] || exit 2
fi
[[ "$1" == check-database && "$FAIL" != database ]]
""")
        (root / "candidate").chmod(0o755)
        with (dev / "build-identity.sh").open("a") as f:
            f.write("""
addp_go_build_is_current() { [[ "$FAIL" == cached ]]; }
addp_atomic_go_build() {
  [[ "$GOMODCACHE" == "$ROOT_DIR/.gomodcache" && "$GOTOOLCHAIN" == local ]] || return 1
  echo "compile $1" >> events
  [[ "$FAIL" != "$1" ]] || return 1
  cp candidate "$3" && echo new > "$3.fingerprint"
}
""")
        # Only the start selector is needed. Never run startup, Docker or a server.
        start = (ROOT / "scripts/dev/start.sh").read_text()
        selection = start[start.index("# 解析命令行参数"):start.index('source "${SCRIPT_DIR}/platform-database.sh"')]
        (dev / "start.sh").write_text("""#!/bin/bash
set -e
ROOT_DIR=$PWD
source scripts/dev/lifecycle-lock.sh
source scripts/dev/worker-units.sh
addp_acquire_lifecycle_lock start "$@"
""" + selection + """
echo "start $SELECTED_MODULE" >> events
[[ "$(set | grep '^START_.*=true$')" == "START_${EXPECTED}_BACKEND=true" ]]
cmp candidate ".dev-bins/addp-$SELECTED_MODULE"
""")
        (dev / "start.sh").chmod(0o755)
        # No real signals or host discovery. Use distinct fake backend and frontend PIDs.
        (root / "mocks").write_text(r'''
kill() {
  [[ "$2" == 910001 && ! -f stopped ]] || return 1
  if [[ "$1" == -0 ]]; then return 0; fi
  echo "signal $*" >> events
  [[ "$1" == -TERM && "$FAIL" != stop ]] || return 1
  [[ "$FAIL" == cached || "$(cat .dev-bins/addp-$TARGET)" == old ]] || return 1
  touch stopped
}
ps() {
  if [[ "$2" == 910001 ]]; then
    case "$4" in
      lstart=) echo fixed ;;
      ppid=) echo 1 ;;
      command=) echo "$PWD/.dev-bins/addp-$TARGET" ;;
    esac
  elif [[ "$1" == -A ]]; then return 0
  else command ps "$@"; fi
}
lsof() {
  case "$*" in
    *" -d cwd "*) echo "n$PWD" ;;
    *"-iTCP:18183 "*|*"-iTCP:18180 "*)
      [[ ! -f stopped && "$FAIL" != ownership ]] && echo 910001 ;;
    *) return 1 ;;
  esac
}
curl() { [[ "$FAIL" != dependency ]]; }
docker() { echo unexpected-docker >> events; return 1; }
''')
        (root / ".dev-state/ports.env").write_text(subprocess.check_output(
            ["bash", "-c", 'source scripts/dev/ports.sh; addp_dev_port_specs | awk \'{print $2 "=" $3+10000}\''],
            cwd=root, text=True))

    def run_case(self, module, failure="", *, ordinary=False):
        root = self.root
        pid = root / f".dev-pids/{module}.pid"
        frontend = root / f".dev-pids/{module}-frontend.pid"
        pid.write_text("910001")
        frontend.write_text("910002")
        binary = root / f".dev-bins/addp-{module}"
        if failure == "cached":
            shutil.copy2(root / "candidate", binary)
        else:
            binary.write_text("old")
        events = root / "events"
        events.write_text("")
        env = dict(PATH=os.environ["PATH"], BASH_ENV=str(root / "mocks"), TARGET=module,
                   MEILISEARCH_PORT="17700", SERVICE_HOST="localhost", EXPECTED=module.upper(),
                   ADDP_DATABASE_RUNTIME_USER="fixture", ADDP_DATABASE_RUNTIME_PASSWORD="fixture", FAIL=failure)
        if failure in ("private", "private-invalid"):
            env.update(ADDP_DATABASE_RUNTIME_MODULES="asset,transfer", POSTGRES_USER="bootstrap",
                       ADDP_DATABASE_DEPLOY_PASSWORD="bootstrap-password", KNOWLEDGE_DSN="fixture-dsn",
                       PGPASSWORD="bootstrap-password", ADDP_INFRA_PG_CONFIG_PASSWORD="system-only")
        args = [f"-{module}"] if ordinary else ["--backend", module]
        result = subprocess.run(["bash", "scripts/dev/restart.sh", *args], env=env,
                                cwd=root, capture_output=True, text=True, timeout=15)
        success = failure in ("", "cached", "private")
        log = events.read_text().splitlines()
        self.assertEqual(result.returncode == 0, success, (result.stdout, result.stderr, log))
        if not ordinary:
            self.assertNotIn("unexpected-docker", log)
        self.assertFalse(list(root.glob(".dev-bins/.tmp/*")))
        self.assertFalse((root / ".dev-state/lifecycle.lock").exists())
        self.assertEqual(frontend.read_text(), "910002")
        if success:
            expected = [] if failure == "cached" else ["compile runtime-log", f"compile {module}"]
            self.assertEqual(log[2:], expected + ["candidate check-database", "signal -TERM 910001",
                                                 f"start {module}"])
        else:
            if failure == module:
                self.assertEqual(log[-1], f"compile {module}")
            if failure in ("database", "stop"):
                self.assertIn("candidate check-database", log)
            if failure in ("dependency", "container"):
                self.assertEqual(log[-1], "compile asset")
            self.assertEqual(binary.read_text(), "old")
            self.assertEqual(pid.read_text(), "910001")
            self.assertFalse((root / "stopped").exists())
            self.assertEqual([line for line in log if line.startswith("signal")],
                             ["signal -TERM 910001"] if failure == "stop" else [])

    def test_ordinary_system_compile_failure_preserves_service(self):
        self.run_case("system", "system", ordinary=True)

    def test_private_login_checked_before_stop_and_in_candidate(self):
        self.run_case("asset", "private-invalid")
        directory = self.root / ".dev-state/database-runtime"
        directory.mkdir(mode=0o700)
        path = directory / "asset.env"
        path.write_text("ADDP_DATABASE_RUNTIME_USER=addp_asset_runtime\nADDP_DATABASE_RUNTIME_PASSWORD=fixture_private_database_password_123\n")
        path.chmod(0o644)
        self.run_case("asset", "private-invalid")
        path.chmod(0o600)
        self.run_case("asset", "private")

    def test_asset(self):
        self.run_case("asset")

    def test_cached_system(self):
        self.run_case("system", "cached")

    def test_fail_before_publication(self):
        for failure in ("infra", "mapping", "container", "ownership", "runtime-log", "asset", "dependency", "database", "stop"):
            with self.subTest(failure=failure):
                self.run_case("asset", failure)

    def test_missing_pid_never_falls_back_to_module_restart(self):
        result = subprocess.run(["bash", "scripts/dev/restart.sh", "--backend", "asset"],
                                cwd=self.root, capture_output=True, text=True,
                                env=dict(PATH=os.environ["PATH"], BASH_ENV=str(self.root / "mocks"),
                                         MEILISEARCH_PORT="17700", ADDP_DATABASE_RUNTIME_USER="fixture",
                                         ADDP_DATABASE_RUNTIME_PASSWORD="fixture"))
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("受管 PID", result.stderr)

    def test_reject_invalid_scope(self):
        for args in (["--backend"], ["--backend", "manager"], ["-all", "--backend", "asset"]):
            self.assertEqual(subprocess.run(["bash", "scripts/dev/restart.sh", *args], cwd=self.root,
                                            capture_output=True).returncode, 2)
