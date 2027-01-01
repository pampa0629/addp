import json
import subprocess
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
MANIFEST = ROOT / "console/frontend/src/config/module-manifest.json"
START = ROOT / "scripts/dev/start.sh"
KEEPALIVE = ROOT / "scripts/dev/keepalive.sh"
PORTAL = ROOT / "console/frontend/src/config/portalConfig.js"
REGISTRATION = ROOT / "scripts/ci/check-frontend-ci-registration.py"


class FrontendModuleManifestTest(unittest.TestCase):
    def test_manifest_check_and_entry_shape(self):
        value = json.loads(MANIFEST.read_text(encoding="utf-8"))
        entries = value["frontends"]
        self.assertEqual(value["schema_version"], "addp.frontend-module-manifest/v1")
        self.assertEqual(len(entries), 23)
        self.assertEqual(len({entry["key"] for entry in entries}), len(entries))
        self.assertEqual(
            subprocess.run(
                ["python3", "scripts/dev/module-manifest.py", "--repository", str(ROOT), "--check"],
                cwd=ROOT, check=False, capture_output=True, text=True,
            ).returncode,
            0,
        )

    def test_manifest_drives_start_and_console_config(self):
        start = START.read_text(encoding="utf-8")
        portal = PORTAL.read_text(encoding="utf-8")
        registration = REGISTRATION.read_text(encoding="utf-8")
        self.assertIn("addp_frontend_manifest_rows", start)
        self.assertIn("module-manifest.py", start)
        self.assertIn("module-manifest.json", portal)
        self.assertIn("MODULE_GROUPS_BASE.map", portal)
        self.assertIn("ALL_HOME_CARDS_BASE.filter", portal)
        self.assertIn("module-manifest.py", registration)

    def test_readiness_and_keepalive_are_non_destructive(self):
        readiness = (ROOT / "scripts/dev/frontend-readiness.py").read_text(encoding="utf-8")
        keepalive = KEEPALIVE.read_text(encoding="utf-8")
        self.assertIn("frontend-readiness.py", keepalive)
        self.assertIn("--routes", keepalive)
        self.assertIn("repair-frontends.sh", keepalive)
        self.assertIn("-ge 30", keepalive)
        self.assertNotIn('stop.sh" "${KEEPALIVE_STOP_ARGS[@]}"', keepalive.split("reconcile_missing_frontends", 1)[1])
        self.assertIn("--host", readiness)
        self.assertIn("--routes", readiness)
        self.assertIn("module-ui", readiness)
        repair = (ROOT / "scripts/dev/repair-frontends.sh").read_text(encoding="utf-8")
        self.assertIn("--repair-shell", repair)
        self.assertIn("--help", repair)
        self.assertIn("exec nohup npm run dev", repair)
        self.assertIn('source "${SCRIPT_DIR}/ports.sh"', repair)
        self.assertIn('addp_dev_apply_endpoints', repair)
        self.assertNotIn("stop.sh", repair)


if __name__ == "__main__":
    unittest.main()
