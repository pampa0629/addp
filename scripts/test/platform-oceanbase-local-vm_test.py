"""Deterministic checks for the offline Lima OceanBase fallback entry."""
import hashlib
import json
from importlib import import_module
from unittest.mock import patch
import os
from pathlib import Path
import tarfile
import tempfile
import subprocess
import unittest

ROOT = Path(__file__).resolve().parents[2]
VM = ROOT / "scripts/test/platform-oceanbase-local-vm.sh"
PACKAGE = ROOT / "scripts/test/platform-oceanbase-local-vm-package.sh"

class PlatformOceanBaseLocalVMTest(unittest.TestCase):
    def test_scripts_are_strict_and_keep_fixed_inputs(self):
        for path in (VM, PACKAGE):
            result = subprocess.run(["bash", "-n", str(path)], capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
        vm = VM.read_text()
        self.assertIn("--memory=48", vm)
        self.assertIn("--disk=80", vm)
        self.assertIn("--mount-none", vm)
        self.assertIn("sha256:eaa2c3b3513fa21e4a658f197c1deb93c9d6b6eb742cfa5ef0f085f82b9cec54", vm)
        self.assertIn("file \"$VM_ROOT/tests/$binary\" | grep -F 'ARM aarch64'", vm)
        self.assertIn("vm-containers.txt", vm)
        self.assertIn("vm-networks.txt", vm)
        self.assertIn("vm-volumes.txt", vm)
        self.assertIn("tar -czf -", vm)

    def test_package_requires_offline_image_and_builder(self):
        source = PACKAGE.read_text()
        self.assertIn("docker image inspect \"$image_ref\"", source)
        self.assertIn("docker image inspect \"$builder\"", source)
        self.assertIn("docker save \"$image_ref\"", source)
        self.assertIn("binaries.tar.gz", source)
        self.assertIn("SHA256SUMS", source)
        self.assertIn("linux/arm64", source)
        self.assertIn("product_source=${ADDP_OCEANBASE_VM_PRODUCT_DIR:-}", source)
        vm = VM.read_text()
        self.assertIn('ADDP_TEST_OCEANBASE_PRODUCT_DIR=$VM_ROOT/product', vm)
        self.assertIn('ADDP_TEST_OCEANBASE_HARNESS_ROOT=$VM_ROOT/source', vm)
        self.assertIn('model3d-workflow-image.tar', source)
        self.assertIn('ADDP_TEST_OCEANBASE_SYSTEM_HTTP:-manager-search', vm)
        for image in ('ADDP_TEST_OCEANBASE_BUILD_IMAGE', 'ADDP_TEST_OCEANBASE_REDIS_IMAGE', 'ADDP_TEST_OCEANBASE_MEILI_IMAGE', 'ADDP_TEST_OCEANBASE_RUSTFS_IMAGE', 'ADDP_TEST_OCEANBASE_SOURCE_POSTGRES_IMAGE', 'ADDP_TEST_OCEANBASE_ODP_IMAGE'):
            self.assertIn(image, vm)

    def test_invalid_restore_and_release_without_manifest_stop_before_vm(self):
        for mode, restore in (("odp-failover", "1"), ("all-owners", "0"), ("typo", "0")):
            env = dict(os.environ, ADDP_TEST_OCEANBASE_SYSTEM_HTTP=mode, ADDP_TEST_OCEANBASE_RESTORE=restore)
            run = subprocess.run(["bash", VM], env=env, capture_output=True, text=True)
            self.assertEqual(run.returncode, 2)
            self.assertIn("unsupported offline OceanBase scenario", run.stderr)

    def test_layout_only_applies_to_explicit_inventory_run(self):
        for script in (VM, VM.with_name("platform-oceanbase-cluster.sh")):
            for mode, layout in (("manager-search", "grouped"), ("meta-scan", "unknown")):
                env = dict(os.environ, ADDP_TEST_OCEANBASE_SYSTEM_HTTP=mode, ADDP_TEST_OCEANBASE_META_LAYOUT=layout)
                run = subprocess.run(["bash", script], env=env, capture_output=True, text=True)
                self.assertEqual(run.returncode, 2)
                self.assertIn("Meta layout comparison requires", run.stderr)

    def test_model3d_requires_one_claim_and_exact_physical_bytes(self):
        checks = import_module("scripts.test.platform-oceanbase-model3d")
        events = [dict(kind="started", attempt=1), dict(kind="completed", attempt=1)]
        checks.check_events(events)
        for invalid in (events[1:], events + events, [events[0], dict(kind="completed", attempt=2)]):
            with self.assertRaises(RuntimeError):
                checks.check_events(invalid)
        glb = b"glTF\x00\xff"
        sha = hashlib.sha256(glb).hexdigest()
        checks.check_glb(glb, glb, len(glb), sha)
        for args in ((glb, glb[::-1], len(glb), sha), (glb, glb, 0, sha), (glb, glb, len(glb), "0" * 64)):
            with self.assertRaises(RuntimeError):
                checks.check_glb(*args)

    def test_reject_mixed_product_before_docker(self):
        with tempfile.TemporaryDirectory() as directory:
            work = Path(directory)
            for name in ("system", "go", "docker"):
                (work / name).write_text("#!/bin/sh\ntouch \"$PROBE\"\n")
                (work / name).chmod(0o700)
            (work / "go").write_text("""#!/bin/sh
echo 'build GOOS=linux'
echo 'build GOARCH=arm64'
echo 'build -ldflags=-X github.com/addp/common/buildinfo.GitCommit=0000000000000000000000000000000000000000'
""")
            env = dict(PATH=f"{work}:{os.environ['PATH']}", PROBE=str(work / "used"),
                       ADDP_OCEANBASE_VM_PRODUCT_DIR=str(work))
            run = subprocess.run(["bash", PACKAGE, work / "package"], cwd=work, env=env,
                                 text=True, capture_output=True, timeout=60)
            self.assertEqual(run.returncode, 2, run.stderr)
            self.assertIn("system: expected", run.stderr)
            self.assertFalse((work / "used").exists())

    def test_guest_clock_rejects_backwards_step_before_image_load(self):
        source = VM.read_text()
        self.assertLess(source.index("<<'VM_CLOCK'"), source.index("vm_docker load"))
        check = source.split("<<'VM_CLOCK'", 1)[1].split("\n", 1)[1].split("\nVM_CLOCK", 1)[0]
        for after in (720_000_000, 1_000_000_000, 1_010_000_000):
            with self.subTest(after=after), patch("time.monotonic", side_effect=[0, 10, 12]), \
                    patch("time.time_ns", side_effect=[1_000_000_000, after]), \
                    patch("time.sleep"), patch("builtins.print") as output:
                if after < 1_000_000_000:
                    with self.assertRaises(SystemExit):
                        exec(check, {})
                    output.assert_called_once_with("guest realtime moved backwards by 280000000 ns")
                else:
                    exec(check, {})

    def test_lima_collects_failure_and_checks_owned_cleanup(self):
        for status, code, residual, layout, expected in (("Running", 42, "", "", 42), ("Stopped", 0, "leftover", "", 1),
                                                         ("Stopped", 0, "", "", 0), ("Running", 0, "", "grouped", 0),
                                                         ("Running", 0, "", "baseline", 1)):
            with self.subTest(status=status, code=code, residual=residual), tempfile.TemporaryDirectory() as tmp:
                work = Path(tmp)
                (work / "product").mkdir()
                (work / "report").mkdir()
                (work / "report/summary.txt").write_text("stage=complete\nexit=0\ncleanup=passed\n")
                (work / "report/meta-layout.json").write_text(json.dumps(dict(layout="grouped", sha="a" * 40)))
                (work / "report/manager-model3d.json").write_text(json.dumps({
                    "result": "passed", "version": "a" * 40, "sha256": "b" * 64,
                    "object_absent": True, "cleanup": {"residual_resources": 0}}))
                (work / "report/converter.sha256").write_text("b" * 64)
                (work / "manifest.txt").write_text("source_commit=" + "a" * 40 + "\n")
                for filename in ("harness.tar", "oceanbase-image.tar", "binaries.tar.gz", "model3d-workflow-image.tar"):
                    (work / filename).touch()
                (work / "SHA256SUMS").write_text("".join(
                    f"{hashlib.sha256(path.read_bytes()).hexdigest()}  {path.name}\n"
                    for path in work.iterdir() if path.is_file()))
                (work / "uname").write_text("#!/bin/sh\nif [ \"$1\" = -s ]; then echo Darwin; else echo arm64; fi\n")
                (work / "limactl").write_text("""#!/bin/sh
echo "$*" >> calls
case "$*" in
  list*) echo "addp-oceanbase-ob $STATUS" ;;
  start*|stop*) ;;
  *" python3 -") cat >/dev/null ;;
  *"sudo mktemp"*) echo /opt/addp-oceanbase-run.X1234567 ;;
  *"sudo rm -rf -- /opt/addp-oceanbase-run.X1234567"|*"sudo test ! -e /opt/addp-oceanbase-run.X1234567") ;;
  *"docker image inspect oceanbase/"*) echo 'sha256:eaa2c3b3513fa21e4a658f197c1deb93c9d6b6eb742cfa5ef0f085f82b9cec54 arm64 linux' ;;
  *"docker image inspect addp/model3d-converter"*) echo 'sha256:0bd637514da1d8589fe8b7880c18531a9f06645a95bd641a57e08c39871b9806 arm64 linux' ;;
  *"docker image inspect addp/model3d-workflow"*) echo 'sha256:0f37d1a4a53b8ebb7d7b2e8749fbf73c1ed0f2ab65c331c01304993dae0fc9f8 arm64 linux' ;;
  *"docker volume ls"*) printf %s "$RESIDUAL" ;;
  *"docker ps"*|*"docker network ls"*|*"docker tag"*|*"sudo mkdir"*) ;;
  *"docker load"*|*"tar -x"*) cat >/dev/null ;;
  *"sudo env ADDP_TEST_OCEANBASE_PRODUCT_SHA="*)
    cat >/dev/null
    echo 'OceanBase evidence: /tmp/addp-oceanbase-platform.ABC123xy'
    exit "$CODE" ;;
  *"tar -czf - -C /tmp/addp-oceanbase-platform.ABC123xy "*) tar -czf - -C report ./summary.txt ./manager-model3d.json ./converter.sha256 ./meta-layout.json ;;
  *) echo "unexpected call $*" >&2; exit 80 ;;
esac
""")
                for name in ("uname", "limactl"):
                    (work / name).chmod(0o700)
                evidence = work / "evidence"
                env = dict(PATH=f"{work}:{os.environ['PATH']}", STATUS=status, CODE=str(code), RESIDUAL=residual,
                           ADDP_OCEANBASE_VM_PACKAGE=tmp, ADDP_OCEANBASE_VM_EVIDENCE=str(evidence))
                if layout:
                    env.update(ADDP_TEST_OCEANBASE_SYSTEM_HTTP="meta-scan", ADDP_TEST_OCEANBASE_META_LAYOUT=layout)
                run = subprocess.run(["bash", VM], cwd=work, env=env, text=True, capture_output=True, timeout=60)
                self.assertEqual(run.returncode, expected, run.stderr)
                calls = (work / "calls").read_text().splitlines()
                if layout:
                    self.assertIn(f"ADDP_TEST_OCEANBASE_META_LAYOUT={layout}", " ".join(calls))
                self.assertEqual("stop addp-oceanbase-ob" in calls, status == "Stopped")
                self.assertIn("cleanup=" + ("failed" if residual else "passed"), (evidence / "summary.txt").read_text())
                with tarfile.open(evidence / "cluster.tar.gz") as archive:
                    self.assertEqual(archive.extractfile("./summary.txt").read(), b"stage=complete\nexit=0\ncleanup=passed\n")


if __name__ == "__main__":
    unittest.main()
