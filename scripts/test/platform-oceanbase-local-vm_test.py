"""Deterministic checks for the offline Lima OceanBase fallback entry."""
import hashlib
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
        self.assertIn("file \"/opt/addp-oceanbase-precompiled/$binary\" | grep -F 'ARM aarch64'", vm)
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
        self.assertIn('ADDP_TEST_OCEANBASE_PRODUCT_DIR=/opt/addp-oceanbase-product', vm)
        self.assertIn('ADDP_TEST_OCEANBASE_HARNESS_ROOT=/opt/addp-oceanbase-harness', vm)
        self.assertIn('model3d-workflow-image.tar', source)
        self.assertIn('ADDP_TEST_OCEANBASE_SYSTEM_HTTP=manager-search', vm)
        for image in ('ADDP_TEST_OCEANBASE_BUILD_IMAGE', 'ADDP_TEST_OCEANBASE_REDIS_IMAGE', 'ADDP_TEST_OCEANBASE_MEILI_IMAGE', 'ADDP_TEST_OCEANBASE_RUSTFS_IMAGE', 'ADDP_TEST_OCEANBASE_SOURCE_POSTGRES_IMAGE', 'ADDP_TEST_OCEANBASE_ODP_IMAGE'):
            self.assertIn(image, vm)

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
                                 text=True, capture_output=True, timeout=8)
            self.assertEqual(run.returncode, 2, run.stderr)
            self.assertIn("system: expected", run.stderr)
            self.assertFalse((work / "used").exists())

    def test_lima_collects_failure_and_checks_owned_cleanup(self):
        for status, code, residual, expected in (("Running", 42, "", 42), ("Stopped", 0, "leftover", 1),
                                                  ("Stopped", 0, "", 0)):
            with self.subTest(status=status, code=code, residual=residual), tempfile.TemporaryDirectory() as tmp:
                work = Path(tmp)
                (work / "product").mkdir()
                (work / "report").mkdir()
                (work / "report/summary.txt").write_text("stage=system-http")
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
  *"docker image inspect oceanbase/"*) echo 'sha256:eaa2c3b3513fa21e4a658f197c1deb93c9d6b6eb742cfa5ef0f085f82b9cec54 arm64 linux' ;;
  *"docker image inspect addp/model3d"*) echo 'sha256:0f37d1a4a53b8ebb7d7b2e8749fbf73c1ed0f2ab65c331c01304993dae0fc9f8 arm64 linux' ;;
  *"docker volume ls"*) printf %s "$RESIDUAL" ;;
  *"docker ps"*|*"docker network ls"*|*"docker tag"*|*"sudo mkdir"*) ;;
  *"docker load"*|*"tar -x"*) cat >/dev/null ;;
  *"sudo env ADDP_TEST_OCEANBASE_PRODUCT_SHA="*)
    cat >/dev/null
    echo 'OceanBase evidence: /tmp/addp-oceanbase-platform.ABC123xy'
    exit "$CODE" ;;
  *"tar -czf - -C /tmp/addp-oceanbase-platform.ABC123xy "*) tar -czf - -C report summary.txt ;;
  *) echo "unexpected call $*" >&2; exit 80 ;;
esac
""")
                for name in ("uname", "limactl"):
                    (work / name).chmod(0o700)
                evidence = work / "evidence"
                env = dict(PATH=f"{work}:{os.environ['PATH']}", STATUS=status, CODE=str(code), RESIDUAL=residual,
                           ADDP_OCEANBASE_VM_PACKAGE=tmp, ADDP_OCEANBASE_VM_EVIDENCE=str(evidence))
                run = subprocess.run(["bash", VM], cwd=work, env=env, text=True, capture_output=True, timeout=10)
                self.assertEqual(run.returncode, expected, run.stderr)
                calls = (work / "calls").read_text().splitlines()
                self.assertEqual("stop addp-oceanbase-ob" in calls, status == "Stopped")
                self.assertIn("cleanup=" + ("failed" if residual else "passed"), (evidence / "summary.txt").read_text())
                with tarfile.open(evidence / "cluster.tar.gz") as archive:
                    self.assertEqual(archive.extractfile("summary.txt").read(), b"stage=system-http")


if __name__ == "__main__":
    unittest.main()
