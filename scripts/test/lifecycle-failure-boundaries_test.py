"""Regression tests for lifecycle failures that must not tear down healthy services."""

from __future__ import annotations

import importlib.util
import json
import os
from pathlib import Path
import shlex
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch


ROOT = Path(__file__).resolve().parents[2]


def load_publisher():
    path = ROOT / "scripts/prod/publish-module-declarations.py"
    spec = importlib.util.spec_from_file_location("publish_module_declarations", path)
    module = importlib.util.module_from_spec(spec)
    assert spec.loader is not None
    spec.loader.exec_module(module)
    return module


class LifecycleFailureBoundariesTest(unittest.TestCase):
    def test_stale_lock_quarantine_is_safe_with_set_u_and_utf8_message(self):
        lock = ROOT / "scripts/dev/lifecycle-lock.sh"
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            metadata = root / ".dev-state/lifecycle.lock/owner"
            metadata.parent.mkdir(parents=True)
            metadata.write_text("pid=99999999\noperation=stale\nstarted_at=2026-08-13T00:00:00Z\n")
            result = subprocess.run(
                ["bash", "-u", "-c",
                 'source "$1"; addp_acquire_lifecycle_lock contender; printf acquired > "$ROOT_DIR/acquired"',
                 "_", str(lock)],
                cwd=root,
                env={**os.environ, "ROOT_DIR": str(root)},
                capture_output=True,
            )
            self.assertEqual(result.returncode, 0, result.stderr.decode("utf-8", "replace"))
            self.assertTrue((root / "acquired").is_file())
            self.assertIn("不会停止现有进程", result.stderr.decode("utf-8"))
            stale = list((root / ".dev-state/lifecycle-stale").iterdir())
            self.assertEqual(len(stale), 1)

    def test_service_token_unavailable_is_recovering_and_retryable(self):
        publisher = load_publisher()
        result = subprocess.CompletedProcess(
            ["publisher"], 503, b"", b'{"error_code":"service_token_unavailable"}\n'
        )
        with tempfile.TemporaryDirectory() as directory, patch.dict(
            os.environ,
            {"ADDP_LIFECYCLE_STATE_DIR": directory, "ADDP_PUBLISH_RETRY_ATTEMPTS": "1"},
            clear=False,
        ), patch.object(publisher.subprocess, "run", return_value=result):
            self.assertFalse(publisher.run_publish_command(
                ["system", "publish-module-declaration", "meta"], input_data=b"{}"
            ))
            pending = Path(directory) / "module-publish-pending/meta-publish-module-declaration.json"
            status = Path(directory) / "module-publish-status.json"
            self.assertTrue(pending.is_file())
            self.assertEqual(json.loads(status.read_text())["state"], "recovering")
            self.assertEqual(json.loads(status.read_text())["reason"], "transient_publish_failure")

    def test_deployment_observation_failure_is_non_fatal_to_startup_phase(self):
        source = (ROOT / "scripts/dev/start.sh").read_text()
        start = source.index("# Refresh deployment-side facts")
        end = source.index("MAX_WAIT=60", start)
        phase = source[start:end]
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            fake_python = root / "python3"
            fake_python.write_text("#!/bin/sh\nexit 1\n")
            fake_python.chmod(0o700)
            script = (
                "set -eu\n"
                "ROOT_DIR=\"$CASE_ROOT\"\n"
                "ADDP_DEPLOYMENT_DISCOVERY_DIR=\"$CASE_ROOT/discovery\"\n"
                "addp_dev_publish_service_expectations() { return 1; }\n"
                + phase
                + "printf 'continued\\n'\n"
            )
            result = subprocess.run(
                ["bash", "-eu", "-c", script],
                env={**os.environ, "CASE_ROOT": str(root), "PATH": f"{root}:{os.environ['PATH']}"},
                capture_output=True,
                text=True,
            )
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertIn("continued", result.stdout)
            self.assertIn("business startup continues", result.stderr)

    def test_deployment_observation_timeout_is_non_fatal_to_startup_phase(self):
        source = (ROOT / "scripts/dev/start.sh").read_text()
        start = source.index("# Refresh deployment-side facts")
        end = source.index("MAX_WAIT=60", start)
        phase = source[start:end]
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            fake_python = root / "python3"
            fake_python.write_text(
                "#!/bin/sh\n"
                "case \"$1\" in\n"
                f"  */run-with-timeout.py) exec {shlex.quote(sys.executable)} \"$@\" ;;\n"
                "  *) sleep 30 ;;\n"
                "esac\n"
            )
            fake_python.chmod(0o700)
            script = (
                "set -eu\n"
                "ROOT_DIR=\"$CASE_ROOT\"\n"
                "ADDP_DEPLOYMENT_DISCOVERY_DIR=\"$CASE_ROOT/discovery\"\n"
                "ADDP_DEPLOYMENT_DISCOVERY_TIMEOUT_SECONDS=1\n"
                "addp_dev_publish_service_expectations() { return 1; }\n"
                + phase
                + "printf 'continued\\n'\n"
            )
            result = subprocess.run(
                ["bash", "-eu", "-c", script],
                env={**os.environ, "CASE_ROOT": str(root), "PATH": f"{root}:{os.environ['PATH']}"},
                capture_output=True,
                text=True,
                timeout=8,
            )
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertIn("continued", result.stdout)
            self.assertIn("business startup continues", result.stderr)

    def test_platform_database_docker_inventory_timeout_is_bounded(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / ".dev-state").mkdir()
            (root / ".dev-state/ports.env").write_text("POSTGRES_PORT=15432\n")
            fake_docker = root / "docker"
            marker = root / "stop-called"
            fake_docker.write_text(
                "#!/bin/sh\n"
                "case \"$1\" in\n"
                "  ps) sleep 30 ;;\n"
                "  inspect) printf 'true|addp-infra|postgres|%s\\n' \"$WORKSPACE\" ;;\n"
                "  port) printf '127.0.0.1:15432\\n' ;;\n"
                "  stop) touch \"$MARKER\" ;;\n"
                "esac\n"
            )
            fake_docker.chmod(0o700)
            script = (
                "set -eu\n"
                "ROOT_DIR=\"$REPO_ROOT\"\n"
                "ADDP_INFRA_DATABASE_PROVIDER=postgres\n"
                "ADDP_DOCKER_QUERY_TIMEOUT_SECONDS=1\n"
                "source \"$SCRIPT_PATH\"\n"
                "addp_select_managed_database \"$CASE_ROOT\"\n"
            )
            started = subprocess.run(
                ["bash", "-eu", "-c", script],
                env={
                    **os.environ,
                    "CASE_ROOT": str(root),
                    "REPO_ROOT": str(ROOT),
                    "SCRIPT_PATH": str(ROOT / "scripts/infra/platform-database.sh"),
                    "PATH": f"{root}:{os.environ['PATH']}",
                    "MARKER": str(marker),
                    "WORKSPACE": str(root),
                },
                capture_output=True,
                text=True,
                timeout=8,
            )
            self.assertEqual(started.returncode, 0, started.stdout + started.stderr)
            self.assertIn("已用已核实的 addp-postgres", started.stderr)
            self.assertFalse(marker.exists(), "a bounded inventory query must not call docker stop")

    def test_platform_database_timeout_fails_closed_without_saved_facts(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            fake_docker = root / "docker"
            fake_docker.write_text("#!/bin/sh\nsleep 30\n")
            fake_docker.chmod(0o700)
            script = (
                "set -eu\n"
                "ROOT_DIR=\"$REPO_ROOT\"\n"
                "ADDP_INFRA_DATABASE_PROVIDER=postgres\n"
                "ADDP_DOCKER_QUERY_TIMEOUT_SECONDS=1\n"
                "source \"$SCRIPT_PATH\"\n"
                "addp_select_managed_database \"$CASE_ROOT\"\n"
            )
            result = subprocess.run(
                ["bash", "-eu", "-c", script],
                env={
                    **os.environ,
                    "CASE_ROOT": str(root),
                    "REPO_ROOT": str(ROOT),
                    "SCRIPT_PATH": str(ROOT / "scripts/infra/platform-database.sh"),
                    "PATH": f"{root}:{os.environ['PATH']}",
                },
                capture_output=True,
                text=True,
                timeout=8,
            )
            self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)


if __name__ == "__main__":
    unittest.main()
