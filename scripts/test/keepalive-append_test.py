import os
from pathlib import Path
import shutil
import signal
import subprocess
import tempfile
import time
import unittest


ROOT = Path(__file__).resolve().parents[2]
LOCK_SCRIPT = ROOT / "scripts/dev/lifecycle-lock.sh"


class KeepaliveAppendTest(unittest.TestCase):
    def setUp(self):
        self.temporary = Path(tempfile.mkdtemp(prefix="addp-keepalive-append-"))
        self.dev = self.temporary / "scripts/dev"
        self.dev.mkdir(parents=True)
        shutil.copy2(LOCK_SCRIPT, self.dev / "lifecycle-lock.sh")
        for name in ("start.sh", "restart.sh"):
            script = self.dev / name
            script.write_text(
                "#!/bin/bash\n"
                "printf '%s %s\\n' \"$0\" \"$*\" >> \"$ROOT_DIR/requests\"\n"
                "if [ \"${1:-}\" = -fail ]; then exit 7; fi\n"
            )
            script.chmod(0o755)
        self.environment = dict(os.environ, ROOT_DIR=str(self.temporary))
        self.owner = subprocess.Popen(
            [
                "bash",
                "-c",
                "source \"$ROOT_DIR/scripts/dev/lifecycle-lock.sh\"; "
                "addp_acquire_lifecycle_lock keepalive start; "
                "while true; do addp_process_keepalive_requests; sleep .05; done",
            ],
            env=self.environment,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
        )
        self.lock_owner = self.temporary / ".dev-state/lifecycle.lock/owner"
        for _ in range(100):
            if self.lock_owner.exists():
                return
            time.sleep(0.02)
        self.fail("keepalive owner did not acquire the lifecycle lock")

    def tearDown(self):
        if self.owner.poll() is None:
            self.owner.send_signal(signal.SIGTERM)
            self.owner.communicate(timeout=5)

    def request(self, operation, *args):
        command = (
            'source "$ROOT_DIR/scripts/dev/lifecycle-lock.sh"; '
            f'if addp_delegate_keepalive_operation {operation} '
            + " ".join(args)
            + '; then exit "$ADDP_LIFECYCLE_DELEGATED_RESULT"; fi; exit 99'
        )
        return subprocess.run(
            ["bash", "-c", command],
            env=self.environment,
            capture_output=True,
            text=True,
        )

    def test_start_is_serialized_by_existing_keepalive(self):
        result = self.request("start", "-ai-workflow")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("start.sh -ai-workflow", (self.temporary / "requests").read_text())
        self.assertIn("已排队执行 start -ai-workflow", result.stdout)

    def test_frontend_restart_is_one_request_with_two_arguments(self):
        result = self.request("restart", "--frontend", "manager")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((self.temporary / "requests").read_text().splitlines(),
                         [f"{self.dev}/restart.sh --frontend manager"])
        self.assertIsNone(self.owner.poll())

    def test_restart_result_is_returned_to_caller(self):
        result = self.request("restart", "-fail")
        self.assertEqual(result.returncode, 7, result.stderr)
        self.assertIn("restart.sh -fail", (self.temporary / "requests").read_text())


class KeepaliveSessionTest(unittest.TestCase):
    """Only the real lock and keepalive loop run. No service binaries or ports."""

    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix="addp-session-")
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name).resolve()
        dev = self.root / "scripts/dev"
        dev.mkdir(parents=True)
        for name in ("keepalive.sh", "keepalive-session.py", "lifecycle-lock.sh"):
            shutil.copy2(LOCK_SCRIPT.with_name(name), dev / name)
        utils = dev.parent / "utils"
        utils.mkdir()
        (utils / "node-runtime.sh").write_text("addp_require_node_runtime() { return 0; }\n")
        for name in ("start", "restart", "stop"):
            path = dev / (name + ".sh")
            path.write_text(
                '#!/bin/bash\n'
                'echo "${0##*/} $*" >> calls\n'
                'if [ "$1" = -fail ]; then exit 7; fi\n'
                'if [ "$1" = -hold ]; then while [ ! -f proceed ]; do sleep .05; done; fi\n'
            )
            path.chmod(0o700)
        self.lock = self.root / ".dev-state/lifecycle.lock"
        self.command = ["bash", "scripts/dev/keepalive.sh", "--detach"]
        self.env = dict(os.environ, ROOT_DIR=str(self.root))
        for key in list(self.env):
            if key.startswith("ADDP_LIFECYCLE_"):
                del self.env[key]
        self.addCleanup(self.release_fixture)

    def wait_until(self, condition):
        for _ in range(250):
            if condition():
                return
            time.sleep(.02)
        self.fail("fixture did not reach expected lifecycle state")

    def request_stop(self):
        return subprocess.run(
            ["bash", "-c", 'source scripts/dev/lifecycle-lock.sh; '
             'addp_delegate_keepalive_operation stop -all || exit 99; '
             'exit "$ADDP_LIFECYCLE_DELEGATED_RESULT"'],
            cwd=self.root, env=self.env, capture_output=True, timeout=6,
        )

    def release_fixture(self):
        (self.root / "proceed").touch()
        if self.lock.exists():
            self.request_stop()
            self.wait_until(lambda: not self.lock.exists())

    def launch(self, *args):
        return subprocess.run(self.command + list(args), cwd=self.root, env=self.env,
                              capture_output=True, text=True, timeout=8)

    def test_owner_survives_invoking_process_group_loss_during_start(self):
        with subprocess.Popen(self.command + ["restart", "-hold"], cwd=self.root, env=self.env,
                              start_new_session=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE) as caller:
            try:
                self.wait_until(lambda: (self.root / "calls").exists())
                self.assertIsNone(caller.poll())
                self.assertFalse((self.lock / "session-ready").exists())
                pid = int((self.lock / "owner").read_text().splitlines()[0].split("=")[1])
                self.assertEqual(os.getpgid(pid), pid)
                self.assertNotEqual(pid, caller.pid)
            finally:
                if caller.poll() is None:
                    os.killpg(caller.pid, signal.SIGKILL)
                caller.communicate(timeout=3)
        (self.root / "proceed").touch()
        self.wait_until(lambda: (self.lock / "session-ready").exists())
        self.assertEqual(self.request_stop().returncode, 0)
        self.wait_until(lambda: not self.lock.exists())
        self.assertEqual((self.root / "calls").read_text().splitlines(), ["restart.sh -hold", "stop.sh -all"])
        self.assertIn("reason=explicit-stop-request", (self.lock.parent / "keepalive-exit.log").read_text())

    def test_ready_owner_rejects_second_launch(self):
        first = self.launch("start", "-system")
        self.assertEqual(first.returncode, 0, first.stderr)
        self.assertIn("独立保活已就绪", first.stdout)
        marker = (self.lock / "session-ready").read_text()
        self.assertNotEqual(self.launch("restart", "-all").returncode, 0)
        self.assertEqual((self.lock / "session-ready").read_text(), marker)
        self.assertEqual((self.root / "calls").read_text(), "start.sh -system\n")

    def test_detach_help_and_inherited_owner_do_not_launch(self):
        self.assertEqual(self.launch("restart", "--help").returncode, 0)
        self.env["ADDP_LIFECYCLE_OWNER_PID"] = str(os.getpid())
        self.assertNotEqual(self.launch("start", "-all").returncode, 0)
        self.assertFalse((self.root / "calls").exists())
        self.assertFalse(self.lock.exists())

    def test_start_failure_is_returned_and_never_acknowledged(self):
        result = self.launch("start", "-fail")
        self.assertEqual(result.returncode, 7, result.stderr)
        self.assertNotIn("独立保活已就绪", result.stdout)
        self.assertFalse(self.lock.exists())
        self.assertIn("exit_code=7", (self.lock.parent / "keepalive-exit.log").read_text())


if __name__ == "__main__":
    unittest.main()
