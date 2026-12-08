#!/usr/bin/env python3

from __future__ import annotations

import importlib.util
import os
import subprocess
import tempfile
import textwrap
import unittest
from pathlib import Path
from unittest.mock import patch


SCRIPT = Path(__file__).with_name("select-image-services.py")
SPEC = importlib.util.spec_from_file_location("select_image_services", SCRIPT)
MODULE = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(MODULE)


class SelectImageServicesTest(unittest.TestCase):
    def setUp(self) -> None:
        self.temporary_directory = tempfile.TemporaryDirectory()
        self.repository = Path(self.temporary_directory.name)
        self.registrations = [
            ("system-backend", "system/backend"),
            ("agent-backend", "agent/backend"),
            ("meta-backend", "meta/backend"),
            ("meta-worker", "meta/backend"),
            ("gateway", "gateway"),
            ("geopython-workflow-engine", "engines/geopython-workflow"),
            ("spark-workflow-engine", "engines/spark-workflow"),
            ("model3d-workflow-engine", "engines/model3d-workflow"),
            ("jupyter-engine", "engines/jupyter"),
            ("console", "console/frontend"),
            ("meta-frontend", "meta/frontend"),
            ("nginx", "nginx"),
        ]
        self._write(
            "agent/backend/Dockerfile",
            "FROM scratch\nCOPY common-python /common-python\n",
        )
        self._write(
            "engines/geopython-workflow/Dockerfile",
            "FROM scratch\nCOPY common-python /common-python\n",
        )
        self._write(
            "engines/model3d-workflow/Dockerfile",
            "FROM scratch\nCOPY common-python /common-python\n",
        )
        self._write(
            "engines/spark-workflow/Dockerfile",
            "FROM scratch\nCOPY common-python /common-python\n",
        )

    def test_module_declaration_selects_owner_image(self):
        selected = MODULE.select_services(self.repository, self.registrations, {"meta/module-declaration.json"})
        self.assertIn("meta-backend", selected)
        self.assertNotIn("meta-worker", selected)

    def tearDown(self) -> None:
        self.temporary_directory.cleanup()

    def _write(self, relative_path: str, content: str) -> None:
        path = self.repository / relative_path
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content, encoding="utf-8")

    def _select(self, *paths: str) -> list[str]:
        return MODULE.select_services(
            self.repository, self.registrations, set(paths)
        )

    def test_unrelated_paths_select_no_images(self) -> None:
        self.assertEqual([], self._select("docs/README.md"))

    def test_module_change_selects_all_registered_images_in_directory(self) -> None:
        selected = self._select("meta/backend/internal/service/example.go")
        self.assertIn("meta-backend", selected)
        self.assertIn("meta-worker", selected)

    def test_shared_frontend_change_selects_all_frontends(self) -> None:
        selected = self._select("common-frontend/basic/src/index.js")
        self.assertIn("console", selected)
        self.assertIn("meta-frontend", selected)

    def test_node_version_change_selects_all_frontend_images(self) -> None:
        self.assertEqual(
            ["console", "meta-frontend"],
            self._select(".node-version"),
        )

    def test_shared_python_change_selects_real_consumers(self) -> None:
        selected = self._select("common-python/addp_common/client.py")
        self.assertIn("agent-backend", selected)
        self.assertIn("geopython-workflow-engine", selected)
        self.assertIn("spark-workflow-engine", selected)
        self.assertIn("model3d-workflow-engine", selected)

    def test_jupyter_container_gate_changes_select_its_image(self):
        for path in (".github/workflows/platform-ci.yml", "scripts/test/jupyter-isolation.sh",
                     "scripts/test/jupyter-isolation.py", "scripts/test/docker-compose.jupyter-isolation.yml",
                     "scripts/dev/docker-compose.jupyter.yml", "docker-compose.runtimes.yml"):
            with self.subTest(path=path):
                self.assertIn("jupyter-engine", self._select(path))

    def test_model3d_change_selects_hosted_native_image_build(self) -> None:
        self.assertIn("model3d-workflow-engine", self._select("engines/model3d-workflow/docker/converter/Dockerfile"))
        self.assertIn("geopython-workflow-engine", self._select("engines/geopython-workflow/native/netcdf_preflight.c"))

    def test_shared_go_change_selects_go_product_images(self) -> None:
        selected = self._select("common/client/system.go")
        self.assertIn("system-backend", selected)
        self.assertIn("meta-backend", selected)
        self.assertIn("meta-worker", selected)
        self.assertIn("gateway", selected)
        self.assertNotIn("meta-frontend", selected)

    def test_production_owner_registration_command_has_no_product_image(self) -> None:
        command = "common/authorization/cmd/manifest/production_owners.go"
        self.assertEqual([], self._select(command))
        self.assertEqual(
            ["meta-backend", "meta-worker"],
            self._select(command, "meta/backend/Dockerfile"),
        )

    def test_dockerignore_change_selects_all_hosted_images(self) -> None:
        selected = self._select(".dockerignore")
        self.assertEqual(
            {name for name, _ in self.registrations}
            - MODULE.HOSTED_RUNNER_EXCLUSIONS,
            set(selected),
        )

    def commit(self, path: str, content: str) -> str:
        self._write(path, content)
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        subprocess.run(["git", "commit", "-qm", path], cwd=self.repository, check=True)
        return subprocess.check_output(
            ["git", "rev-parse", "HEAD"], cwd=self.repository, text=True,
        ).strip()

    def init_history(self) -> str:
        subprocess.run(["git", "init", "-q"], cwd=self.repository, check=True)
        subprocess.run(["git", "config", "user.email", "ci@example.invalid"], cwd=self.repository, check=True)
        subprocess.run(["git", "config", "user.name", "CI"], cwd=self.repository, check=True)
        return self.commit(".github/workflows/platform-ci.yml", "      - name: Verify selected product images\n")

    def test_main_events_use_the_same_cumulative_inputs(self) -> None:
        before = self.init_history()
        self.commit("meta/backend/Dockerfile", "FROM scratch\n")
        head = self.commit("docs/README.md", "new documentation\n")
        for event in ("push", "schedule", "workflow_dispatch"):
            with self.subTest(event=event), patch.dict(os.environ, {
                "ADDP_CI_EVENT": event, "ADDP_CI_HEAD": head,
            }, clear=True):
                changed = MODULE.changed_paths_from_git(self.repository, before)
                self.assertEqual(["meta-backend", "meta-worker"],
                                 MODULE.select_services(self.repository, self.registrations, changed))
                self.assertEqual(set(), MODULE.changed_paths_from_git(self.repository, head))

    def test_main_image_base_ignores_failed_cancelled_skipped_and_pr_results(self) -> None:
        anchor = self.init_history()
        failed = self.commit("meta/backend/Dockerfile", "FROM scratch\n")
        cancelled = self.commit("docs/README.md", "new documentation\n")
        head = self.commit("meta/backend/README.md", "other change\n")
        runs = {"workflow_runs": [
            {"id": i, "event": event, "head_sha": sha, "run_attempt": 2}
            for i, event, sha in [
                (1, "push", anchor), (2, "push", failed), (3, "schedule", cancelled),
                (4, "push", head), (5, "pull_request", head), (6, "schedule", head),
            ]
        ]}
        attempts = {
            1: ("success", "success"), 2: ("failure", "failure"), 3: ("cancelled", "success"),
            4: ("skipped", None),
        }

        def response(endpoint: str) -> dict:
            if "/workflows/" in endpoint:
                return runs
            run_id = int(endpoint.split("/runs/", 1)[1].split("/")[0])
            self.assertIn("/attempts/2/", endpoint)
            job, step = attempts[run_id]
            return {"jobs": [{
                "name": "Product binary build", "conclusion": job,
                "steps": [{"name": MODULE.PRODUCT_IMAGE_STEP, "conclusion": step}],
            }]}

        with patch.object(MODULE, "workflow_data", side_effect=response):
            self.assertEqual(anchor, MODULE.validated_main_image_base(self.repository, head, "addp/test", "6"))

    def test_push_event_reads_exact_changed_paths_for_local_replay(self) -> None:
        before = self.init_history()
        head = self.commit("meta/backend/Dockerfile", "FROM scratch\n")
        with patch.dict(os.environ, {
            "ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": before, "ADDP_CI_HEAD": head,
        }, clear=True):
            self.assertEqual({"meta/backend/Dockerfile"}, MODULE.changed_paths_from_git(self.repository))

    def test_platform_workflow_uses_image_job_inputs_for_every_main_event(self) -> None:
        self.init_history()
        path = ".github/workflows/platform-ci.yml"
        workflow = textwrap.dedent("""\
            on: push
            jobs:
              platform-build-scope:
                runs-on: ubuntu-24.04
                outputs:
                  images: ${{ steps.images.outputs.services }}
                  other: ${{ steps.other.outputs.result }}
                steps:
                  - uses: actions/checkout@v7
                  - id: images
                    run: make select-image-services
                  - id: other
                    run: make test-other
              product-build:
                needs: platform-build-scope
                if: needs.platform-build-scope.outputs.images != ''
                runs-on: ubuntu-24.04
                steps:
                  - run: make build-images
              other:
                runs-on: ubuntu-24.04
                steps:
                  - run: make test-other
            """)
        before = self.commit(path, workflow)
        unrelated = self.commit(path, workflow.replace("make test-other", "make test-new"))
        mixed = self.commit("meta/backend/Dockerfile", "FROM scratch\n")
        for event in ("pull_request", "push", "schedule", "workflow_dispatch"):
            for head, expected in [(unrelated, set()), (mixed, {"meta/backend/Dockerfile"})]:
                with self.subTest(event=event, head=head), patch.dict(os.environ, {
                    "ADDP_CI_EVENT": event, "ADDP_CI_HEAD": head, "ADDP_CI_PR_BASE": before,
                }, clear=True):
                    self.assertEqual(expected, MODULE.changed_paths_from_git(self.repository, before))

        image_changes = [
            ("actions/checkout@v7", "actions/checkout@v8"),
            ("make select-image-services", "make select-images"),
            ("make build-images", "make verify-images"),
            ("on: push", "on: [push, schedule]"),
            ("steps.images.outputs.services", "steps.other.outputs.result"),
        ]
        for old, new in image_changes:
            head = self.commit(path, workflow.replace(old, new))
            with self.subTest(old=old), patch.dict(os.environ, {
                "ADDP_CI_EVENT": "push", "ADDP_CI_HEAD": head,
            }, clear=True):
                self.assertIn(path, MODULE.changed_paths_from_git(self.repository, before))


if __name__ == "__main__":
    unittest.main()
