"""Exercise restart.sh in a synthetic workspace without sockets or process signals."""

import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]


class RestartFrontendTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name).resolve()
        for path in (".node-version", "scripts/utils/node-runtime.sh", "scripts/dev/restart.sh",
                     "scripts/dev/repair-frontends.sh", "scripts/dev/restart-frontend.sh",
                     "scripts/dev/module-manifest.py", "scripts/dev/ports.sh",
                     "scripts/dev/lifecycle-lock.sh", "scripts/dev/node-dependencies.sh",
                     "console/frontend/src/config/module-manifest.json"):
            (self.root / path).parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(ROOT / path, self.root / path)
        manifest = json.loads((self.root / "console/frontend/src/config/module-manifest.json").read_text())
        for item in manifest["frontends"]:
            directory = self.root / item["directory"]
            vite = directory / "node_modules/.bin/vite"
            vite.parent.mkdir(parents=True)
            vite.touch(mode=0o755)
            (directory / "package.json").write_text("{}")
        (self.root / ".dev-state").mkdir()
        self.state = self.root / ".dev-state/ports.env"
        self.ports = "CONSOLE_FE_PORT=15170\nMANAGER_FE_PORT=15174\nKNOWLEDGE_FE_PORT=15193\nPORTAL_FE_PORT=15185\n"
        self.state.write_text(self.ports)
        (self.root / ".dev-pids").mkdir()
        self.pid = self.root / ".dev-pids/manager-frontend.pid"
        self.pid.write_text("41001\n")
        (self.root / ".dev-pids/manager.pid").write_text("41003\n")
        (self.root / "old").touch()
        self.events = self.root / "events"
        self.events.touch()
        # Simulate npm → Vite. Leave the shell's own PID visible to the real lock.
        (self.root / "mocks").write_text(r'''
kill() {
  if [[ "$1" == -0 ]]; then
    [[ -e "$FIX/old" && ( "$2" == 41001 || "$2" == 41002 ) ]]
    return
  fi
  echo "signal $*" >> "$FIX/events"
  if [[ "$*" == "-TERM 41005" ]]; then rm "$FIX/unmanaged"; return; fi
  [[ "$*" == "-TERM 41002" ]] || return 1
  if [[ "$MODE" != stuck ]]; then rm "$FIX/old"; fi
}
ps() {
  if [[ "$1" == -A ]]; then
    [[ "$MODE" != ps-error ]] || return 1
    echo "41008 node $FIX/another/$TARGET/frontend/node_modules/.bin/vite --port 5193"
    echo "41009 node $FIX/$TARGET/frontend/node_modules/.bin/vite-other --port 5193"
    if [[ "$MODE" == orphan ]]; then
      echo "41005 /bin/node $FIX/$TARGET/frontend/node_modules/.bin/vite --host 127.0.0.1 --port 5193 --strictPort"
    fi
    if [[ -e "$FIX/old" ]]; then
      echo "41002 node $FIX/$TARGET/frontend/node_modules/.bin/vite --port $PORT --strictPort"
    fi
    return 0
  fi
  case "$2:$4" in
    41005:ppid=) echo 1 ;;
    41005:lstart=)
      if [[ "$MODE" == old-reused && -e "$FIX/checked" ]]; then echo changed; else echo old; fi
      touch "$FIX/checked" ;;
    41005:uid=,pgid=) echo "$UID 42000" ;;
    41002:pgid=) if [[ "$MODE" == same-group ]]; then echo 42000; else echo 43000; fi ;;
    41005:command=) echo "node $FIX/$TARGET/frontend/node_modules/.bin/vite --port 5174 --strictPort" ;;
    41002:ppid=) echo 41001 ;;
    41001:ppid=) echo 1 ;;
    41002:lstart=)
      if [[ "$MODE" == reused && -e "$FIX/token" ]]; then echo changed; else echo initial; fi
      touch "$FIX/token" ;;
    *:command=)
      if [[ "$MODE" == non-vite ]]; then echo "node other.js"
      else echo "node $FIX/$TARGET/frontend/node_modules/.bin/vite --port $PORT --strictPort"; fi ;;
    *) command ps "$@" ;;
  esac
}
lsof() {
  case "$*" in
    *"-p 41005 -iTCP -FnT"*)
      [[ "$MODE" != unavailable ]] || return 1
      echo n127.0.0.1:5174; echo TST=LISTEN
      if [[ "$MODE" == connected ]]; then echo TST=ESTABLISHED; fi ;;
    *"-iTCP:5174 "*) [[ -e "$FIX/unmanaged" ]] && echo 41005 ;;
    *" -d cwd "*)
      if [[ "$MODE" == foreign ]]; then echo n/another/worktree; else echo "n$FIX/$TARGET/frontend"; fi ;;
    *"-iTCP:$PORT "*)
      if [[ -e "$FIX/old" ]]; then
        echo 41002
        if [[ "$MODE" == duplicate ]]; then echo 41004; fi
      elif [[ -e "$FIX/new" ]]; then cat "$FIX/.dev-pids/$TARGET-frontend.pid"
      else return 1; fi ;;
    *) echo "unexpected lsof $*" >> "$FIX/events"; return 1 ;;
  esac
}
curl() {
  echo "probe ${!#}" >> "$FIX/events"
  [[ -e "$FIX/old" || -e "$FIX/new" ]] || return 1
  if [[ "$MODE" == fallback ]]; then echo '<script src="/@vite/client"></script>'
  else echo "<script src=\"${ROUTE}@vite/client\"></script>"; fi
}
if [[ "$MODE" == stuck ]]; then sleep() { :; }; fi
''')
        npm = self.root / "npm"
        npm.write_text('''#!/bin/bash
echo "npm $PWD $* $VITE_ADDP_FRONTEND_PORTS" >> "$FIX/events"
touch "$FIX/new"
''')
        npm.chmod(0o755)

    def invoke(self, *args, mode="", target="manager", port="15174", route="/module-ui/manager/"):
        env = dict(os.environ, PATH=f"{self.root}:{os.environ['PATH']}", FIX=str(self.root),
                   BASH_ENV=str(self.root / "mocks"), MODE=mode, TARGET=target, PORT=port,
                   FRONTEND_HEALTH_HOST="127.0.0.1", ROUTE=route, ADDP_FRONTEND_REPAIR_TIMEOUT="3")
        return subprocess.run(["bash", "scripts/dev/restart.sh", *args], cwd=self.root, env=env,
                              capture_output=True, text=True, timeout=12)

    def test_only_owned_vite_replaced_on_saved_port(self):
        result = self.invoke("--frontend", "manager")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertIn("前端重载就绪", result.stdout)
        events = self.events.read_text()
        self.assertEqual([line for line in events.splitlines() if line.startswith("signal")],
                         ["signal -TERM 41002"])
        self.assertEqual(events.count("npm "), 1)
        self.assertIn(f"npm {self.root}/manager/frontend run dev -- --host", events)
        self.assertIn("--port 15174 --strictPort --force", events)
        self.assertIn("knowledge:15193", events)
        self.assertIn("http://127.0.0.1:15174/module-ui/manager/", events)
        self.assertIn("http://127.0.0.1:15170/module-ui/manager/", events)
        self.assertEqual(self.state.read_text(), self.ports)
        self.assertEqual((self.root / ".dev-pids/manager.pid").read_text(), "41003\n")
        self.assertFalse((self.root / ".dev-state/lifecycle.lock").exists())

    def test_invalid_or_mixed_selectors(self):
        for args in [("--frontend",), ("--frontend", "unknown"), ("--frontend", "manager", "-all"),
                     ("-manager", "--frontend", "manager"), ("--frontend", "manager\n-all")]:
            with self.subTest(args=args):
                self.assertEqual(self.invoke(*args).returncode, 2)
        self.assertEqual(self.events.read_text(), "")

    def test_retire_only_confirmed_idle_unmanaged_listener(self):
        (self.root / "unmanaged").touch()
        args = ("--retire-frontend", "manager", "5174", "41005", "42000")
        for mode in ("connected", "unavailable", "same-group", "old-reused", "foreign", "fallback", "duplicate"):
            with self.subTest(mode=mode):
                (self.root / "checked").unlink(missing_ok=True)
                result = self.invoke(*args, mode=mode)
                self.assertNotEqual(result.returncode, 0, result.stdout)
                self.assertNotIn("signal ", self.events.read_text())
        for invalid in [args[:-1], (*args[:-1], "42001"), (*args[:2], "15174", *args[3:]),
                        (*args[:3], "-1", "42000"), (*args, "-all")]:
            self.assertNotEqual(self.invoke(*invalid).returncode, 0)
        result = self.invoke(*args)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assertEqual([s for s in self.events.read_text().splitlines() if s.startswith("signal ")],
                         ["signal -TERM 41005"])
        self.assertNotIn("npm ", self.events.read_text())
        self.assertEqual(self.pid.read_text(), "41001\n")
        self.assertEqual(self.state.read_text(), self.ports)

    def test_unconfirmed_owner_or_port_is_preserved(self):
        for mode in ("foreign", "duplicate", "reused", "non-vite", "unrelated", "no-state"):
            with self.subTest(mode=mode):
                (self.root / "token").unlink(missing_ok=True)
                if mode == "unrelated":
                    self.pid.write_text("41003\n")
                if mode == "no-state":
                    self.state.unlink()
                result = self.invoke("--frontend", "manager", mode=mode)
                self.assertNotEqual(result.returncode, 0)
                self.assertTrue((self.root / "old").exists())
                self.assertEqual(self.events.read_text(), "")

    def test_old_vite_on_default_port_survives_repair_and_reload(self):
        for present in (True, False):
            if not present:
                (self.root / "old").unlink()
            with self.subTest(managed_listener=present):
                result = self.invoke("--frontend", "knowledge", mode="orphan",
                                     target="knowledge", port="15193", route="/module-ui/knowledge/")
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("Vite PID 41005", result.stderr)
                self.assertEqual(self.state.read_text(), self.ports)
                self.assertFalse((self.root / ".dev-pids/knowledge-frontend.pid").exists())
                self.assertNotIn("signal ", self.events.read_text())
                self.assertNotIn("npm ", self.events.read_text())

    def test_restart_preflight_distinguishes_owned_and_foreign_vite(self):
        for args, mode, allowed in (("false manager", "", True), ("false manager", "orphan", False),
                                    ("true", "orphan", False), ("false system", "orphan", True),
                                    ("false manager", "ps-error", False)):
            with self.subTest(args=args, mode=mode):
                env = dict(os.environ, FIX=str(self.root), ROOT_DIR=str(self.root), TARGET="manager",
                           BASH_ENV=str(self.root / "mocks"), MODE=mode, PORT="15174")
                result = subprocess.run(["bash", "-c", "source scripts/dev/lifecycle-lock.sh; "
                                         "source scripts/dev/ports.sh; addp_dev_check_restart_frontends " + args],
                                        cwd=self.root, env=env, capture_output=True, text=True, timeout=5)
                self.assertEqual(result.returncode == 0, allowed, result.stderr)
                self.assertEqual(self.events.read_text(), "")

    def test_stop_preserves_cache_for_another_vite_in_the_same_directory(self):
        stop = (ROOT / "scripts/dev/stop.sh").read_text()
        cleanup = stop[stop.index("# 清理 Vite 缓存"):stop.index("# 保留开发二进制文件")]
        marker = self.root / "knowledge/frontend/node_modules/.vite/keep"
        marker.parent.mkdir()
        marker.touch()
        (self.root / "old").unlink()  # The managed listener has exited.
        for mode, preserved in [("orphan", True), ("ps-error", True), ("", False)]:
            with self.subTest(mode=mode):
                env = dict(os.environ, FIX=str(self.root), ROOT_DIR=str(self.root), TARGET="knowledge",
                           BASH_ENV=str(self.root / "mocks"), MODE=mode, PORT="15193")
                result = subprocess.run(["bash", "-c", 'source scripts/dev/ports.sh; '
                                         'stop_process_selected() { [ "$1" = knowledge-frontend ]; }; '
                                         + cleanup], cwd=self.root, env=env, capture_output=True, text=True, timeout=5)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(marker.exists(), preserved)
                self.assertEqual(self.events.read_text(), "")

    def test_unpublished_lock_owner_blocks_restart(self):
        lock = self.root / ".dev-state/lifecycle.lock"
        lock.mkdir()
        result = self.invoke("--frontend", "manager")
        self.assertNotEqual(result.returncode, 0)
        self.assertTrue(lock.exists())
        self.assertEqual(self.events.read_text(), "")

    def test_stop_timeout_does_not_escalate_or_launch(self):
        result = self.invoke("--frontend", "manager", mode="stuck")
        self.assertIn("释放超时", result.stderr)
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.events.read_text(), "signal -TERM 41002\n")

    def test_console_fallback_is_not_module_readiness(self):
        result = self.invoke("--frontend", "manager", mode="fallback")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Console 入口", result.stderr)

    def test_missing_frontend_uses_its_public_entry(self):
        (self.root / "old").unlink()
        for name, port, route in [("knowledge", "15193", "/module-ui/knowledge/"),
                                  ("portal", "15185", "/portal/"), ("console", "15170", "/")]:
            with self.subTest(name=name):
                self.events.write_text("")
                result = self.invoke("--frontend", name, target=name, port=port, route=route)
                self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
                events = self.events.read_text()
                self.assertNotIn("signal", events)
                self.assertIn(f"http://127.0.0.1:15170{route}", events)
                (self.root / "new").unlink()
