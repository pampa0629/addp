import importlib
import io
import json
import os
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT))
runner = importlib.import_module("scripts.test.iceberg-table-read-online")


class IcebergHostedTest(unittest.TestCase):
    def test_disposable_business_services(self):
        services = {k: {"image": k, "container_name": "shared", "profiles": ["polaris"], "ports": ["8181:8181"]}
                    for k in ("minio", "polaris-db", "polaris-bootstrap", "polaris", "spark-master", "unrelated")}
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, ADDP_ONLINE_SECRET_DIR=directory):
            with patch.object(sys, "stdin", io.StringIO(json.dumps({"services": services}))):
                runner.compose()
            compose = runner.read("compose.json")
            self.assertEqual(set(compose["services"]), {"minio", "polaris-db", "polaris-bootstrap", "polaris", "spark-master", "spark-worker"})
            self.assertEqual(compose["services"]["polaris"]["ports"], ["127.0.0.1::8181"])
            self.assertNotIn("ports", compose["services"]["minio"])
            self.assertIn("org.apache.spark.deploy.worker.Worker", compose["services"]["spark-worker"]["command"])
            for service in compose["services"].values():
                self.assertNotIn("container_name", service)

    def test_browser_receipt_is_the_final_dispatcher_report(self):
        dispatcher = importlib.import_module("scripts.test.online-gate")
        spark = importlib.import_module("scripts.test.spark-online-evidence")
        app = {"id": "app-20261203031149-0000", "name": "ADDP Iceberg table read", "state": "FINISHED"}
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, ADDP_ONLINE_ARTIFACT_DIR=directory):
            evidence = Path(directory, "iceberg-browser.json")
            evidence.write_text(json.dumps({"spark": {"rows": 41}, "next_page_http": 403}))

            def browser(*args, **kwargs):
                print("1 passed")

            with patch.object(sys, "argv", ["runner", "browser"]), patch.object(os, "umask"), \
                    patch.object(runner.subprocess, "run", side_effect=browser), \
                    patch.object(spark, "application_snapshot", side_effect=[{}, {"completedapps": [app]}]), \
                    patch.object(sys, "stdout", new_callable=io.StringIO) as output:
                runner.main()
            report = dispatcher._parse_stage_report("scenario", output.getvalue())
            self.assertEqual(report, json.loads(evidence.read_text()))
            self.assertEqual(report["spark"], {"rows": 41, "application_id": app["id"]})

    def test_manual_dispatch_registration(self):
        registry = importlib.import_module("scripts.test.online-gate")
        suite = registry.SUITES[runner.SUITE]
        self.assertFalse(suite.nightly)
        self.assertEqual(set(dict(suite.services)), {"gateway", "system", "meta", "security", "manager", "develop"})
        self.assertEqual(suite.command[-2:], ("scripts.test.iceberg-table-read-online", "browser"))
        yaml = (ROOT / ".github/workflows/online-t4-gates.yml").read_text()
        self.assertIn("github.event_name == 'workflow_dispatch' && inputs.suite == 'iceberg-table-read'", yaml)


if __name__ == "__main__":
    unittest.main()
