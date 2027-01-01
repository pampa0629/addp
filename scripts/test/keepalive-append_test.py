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


if __name__ == "__main__":
    unittest.main()
