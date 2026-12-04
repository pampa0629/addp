"""Deterministic ownership and failure-cleanup checks for the OceanBase gate."""

import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
ENTRY = ROOT / "scripts/test/platform-oceanbase-cluster.sh"


class PlatformOceanBaseClusterTest(unittest.TestCase):
    def test_second_observer_failure_removes_only_owned_resources(self):
        with tempfile.TemporaryDirectory() as directory:
            work = Path(directory).resolve()
            docker = work / "docker"
            docker.write_text(f"#!{sys.executable}\n" + """
import json
import os
from pathlib import Path
import sys

args = sys.argv[1:]
with Path(os.environ["DOCKER_CALLS"]).open("a") as log:
    log.write(json.dumps(args) + "\\n")

if args[0] == "compose":
    print("oceanbase/oceanbase-ce:4.4.2-lts@sha256:" + "a" * 64)
elif args[:2] == ["network", "create"]:
    print("owned-network")
elif args[0] == "run":
    if args[args.index("--name") + 1].endswith("-2"):
        sys.exit(42)
    print("owned-node")
elif args[0] == "inspect":
    print("true" if "State.Running" in args[2] else "192.0.2.5")
""")
            docker.chmod(0o700)
            calls = work / "docker-calls.jsonl"
            result = subprocess.run(
                ["bash", ENTRY], cwd=work, text=True, capture_output=True,
                env=dict(os.environ, PATH=f"{work}:{os.environ['PATH']}", TMPDIR=str(work), DOCKER_CALLS=str(calls)),
            )
            self.assertEqual(result.returncode, 42, result.stderr)
            evidence, = work.glob("addp-oceanbase-platform.*")
            self.assertIn("stage=bootstrap\nexit=42\ncleanup=passed\n", (evidence / "summary.txt").read_text())
            commands = [json.loads(line) for line in calls.read_text().splitlines()]
            network, = [args for args in commands if args[:2] == ["network", "create"]]
            self.assertIn("--internal", network)
            for args in [args for args in commands if args[0] == "run"]:
                self.assertEqual(args[args.index("--network") + 1], "owned-network")
                self.assertNotIn("-p", args)
                self.assertNotIn("--publish", args)
            self.assertEqual([args for args in commands if args[0] == "rm"], [["rm", "-fv", "owned-node"]])
            self.assertEqual([args for args in commands if args[:2] == ["network", "rm"]],
                             [["network", "rm", "owned-network"]])


if __name__ == "__main__":
    unittest.main()
