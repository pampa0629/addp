"""Deterministic checks for the offline Lima OceanBase fallback entry."""
from pathlib import Path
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
        self.assertIn('ADDP_TEST_OCEANBASE_SYSTEM_HTTP=${ADDP_OCEANBASE_VM_HTTP_MODE:-manager-search}', vm)
        for image in ('ADDP_TEST_OCEANBASE_BUILD_IMAGE', 'ADDP_TEST_OCEANBASE_REDIS_IMAGE', 'ADDP_TEST_OCEANBASE_MEILI_IMAGE', 'ADDP_TEST_OCEANBASE_RUSTFS_IMAGE', 'ADDP_TEST_OCEANBASE_SOURCE_POSTGRES_IMAGE', 'ADDP_TEST_OCEANBASE_ODP_IMAGE'):
            self.assertIn(image, vm)

if __name__ == "__main__":
    unittest.main()
