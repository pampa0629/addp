#!/usr/bin/env python3

from __future__ import annotations

import importlib.util
import json
import runpy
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

MAKEFILE = textwrap.dedent('''\
    BUILD_ARGS ?=
    build:
    \t@bash scripts/build/compile.sh $(BUILD_ARGS)

    build-images: ## Build product images
    \t@bash scripts/build/build-images.sh $(IMAGE_BUILD_ARGS)

    select-image-services:
    \t@python3 scripts/ci/select-image-services.py --repository "$(CURDIR)"

    check-node-runtime:
    \t@bash scripts/utils/node-runtime.sh

    test-platform-preflight:
    \t@$(MAKE) test-build-registration

    test-platform-checks:
    \t@$(MAKE) test-python-ci-registration
    \t@$(MAKE) test-dev-lifecycle test-online-runner -j1

    test-python-ci-registration: ## Check Python registration
    \t@$(MAKE) test-vector-topology-capacity-runner
    \t@python3 scripts/ci/check-python-ci-registration.py --repository "$(CURDIR)"
    \t@python3 scripts/ci/check-python-ci-registration_test.py
''')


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

    def test_test_files_do_not_expand_product_images(self):
        self._write("meta/backend/go.mod", "module example/meta\n")
        self.registrations.extend([
            ("manager-backend", "manager/backend"), ("duckdb-engine", "engines/duckdb"),
        ])
        self._write("manager/backend/go.mod", "module example/manager\n")
        tests = (
            "console/frontend/e2e/online/compose-public-origin.spec.js",
            "meta/frontend/tests/table.test.js",
            "common-frontend/basic/tests/authSessionLogout.test.mjs",
            "common-python/tests/test_auth.py",
            "system/backend/internal/auditarchive/testdata/start-audit-source.sh",
            "common/execution/cleanup_postgres_test.go",
            "meta/backend/internal/service/cleanup_service_test.go",
            "gateway/internal/router/router_test.go",
            "engines/duckdb/internal/duckdb/engine_test.go",
        )
        self.assertEqual([], self._select(*tests))
        self.assertEqual(["meta-backend", "meta-worker"], self._select(*tests, "meta/backend/main.go"))
        for path in (
            "common/client/system.go", "common/go.mod", "common-frontend/basic/src/index.js",
            "common-python/addp_common/client.py", "console/frontend/src/main.js",
            "meta/frontend/Dockerfile", "meta/frontend/package-lock.json", ".dockerignore",
            "manager/backend/plugins/example_test.go", "agent/backend/tests/data_test.go",
            "engines/model3d-workflow/tests/fixtures/max/example.max",
        ):
            with self.subTest(path=path):
                expected = self._select(path)
                self.assertTrue(expected)
                self.assertEqual(expected, self._select(*tests, path))

    def test_geopython_root_tests_are_not_runtime_files(self):
        root = "engines/geopython-workflow/"
        test = root + "test_online_raster_fixture.py"
        dockerfile = root + "Dockerfile"
        source = (SCRIPT.parents[2] / dockerfile).read_text()
        self._write(dockerfile, source)
        image = ["geopython-workflow-engine"]
        self.assertEqual([], self._select(test, root + "test_raster_image_export.py"))
        for other in (dockerfile, root + "operators/test_reader.py", root + "requirements.txt"):
            self.assertEqual(image, self._select(test, other))
        for copy in (test, root, ".", root + "*.py", "/" + test):
            self._write(dockerfile, source + f"\nCOPY {copy} /app/\n")
            self.assertEqual(image, self._select(test), copy)

        for instruction in (f'COPY ["{test}","/app"]', f"ADD {test} /app", "RUN --mount=type=bind,target=/repo ls"):
            self._write(dockerfile, source + "\n" + instruction + "\n")
            self.assertEqual(image, self._select(test), instruction)

    def test_image_history_retains_production_changes_across_test_only_commits(self):
        before = self.init_history()
        product = self.commit("meta/frontend/src/main.js", "export default 1\n")
        head = self.commit("common/client/system_test.go", "package client\n")
        for event in ("pull_request", "push", "schedule", "workflow_dispatch"):
            with self.subTest(event=event), patch.dict(os.environ, {
                "ADDP_CI_EVENT": event, "ADDP_CI_HEAD": head, "ADDP_CI_PR_BASE": product,
                "GITHUB_REF": "refs/pull/223/head" if event == "pull_request" else "refs/heads/main",
            }, clear=True):
                changed = MODULE.changed_paths_from_git(self.repository, before)
                self.assertEqual([] if event == "pull_request" else ["meta-frontend"], self._select(*changed))

    def test_infra_images_follow_their_build_inputs(self) -> None:
        self.registrations.extend((name, "scripts/infra") for name in
                                  ("infra-minio", "infra-postgres", "runtime-log"))
        cases = {
            ("scripts/infra/init-minio.sh", "scripts/infra/docs/storage.md",
             "scripts/test/manager-sgm-local-gate_test.py"): [],
            ("scripts/infra/Dockerfile.minio",): ["infra-minio"],
            ("scripts/infra/Dockerfile.minio.dockerignore",): ["infra-minio"],
            ("scripts/infra/minio-observation/status.go",): ["infra-minio"],
            ("scripts/infra/Dockerfile.postgres",): ["infra-postgres"],
            ("scripts/infra/Dockerfile.postgres.dockerignore",): ["infra-postgres"],
            ("scripts/infra/.dockerignore",): ["infra-postgres"],
            ("scripts/infra/Dockerfile.runtime-log",): ["runtime-log"],
            ("scripts/infra/Dockerfile.runtime-log.dockerignore",): ["runtime-log"],
            ("common/cmd/runtime-log/main.go",): ["runtime-log"],
            ("scripts/infra/init-minio.sh", "scripts/infra/Dockerfile.postgres"): ["infra-postgres"],
        }
        infra_names = {"infra-minio", "infra-postgres", "runtime-log"}
        for paths, expected in cases.items():
            with self.subTest(paths=paths):
                self.assertEqual(expected, [name for name in self._select(*paths) if name in infra_names])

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

    def test_common_guides_only_remove_their_own_image_inputs(self):
        guides = {"common/CLAUDE.md", "common/README.md"}
        self.assertEqual([], self._select(*guides))
        self.assertEqual(["meta-backend", "meta-worker"], self._select(*guides, "meta/backend/main.go"))
        for path in ("common/format/README.md", "common/logger/runtime_sql.go"):
            self.assertIn("gateway", self._select(*guides, path))

    def test_shared_go_change_selects_go_product_images(self) -> None:
        selected = self._select("common/client/system.go")
        self.assertIn("system-backend", selected)
        self.assertIn("meta-backend", selected)
        self.assertIn("meta-worker", selected)
        self.assertIn("gateway", selected)
        self.assertNotIn("meta-frontend", selected)

    def test_trino_inputs_select_only_their_backend_consumers(self) -> None:
        self.registrations.extend((("develop-backend", "develop/backend"), ("meta-backend", "meta/backend")))
        selected = self._select("common/engine/plugins/trino/plugin.go", "develop/backend/internal/service/trino_query.go")
        self.assertEqual({"system-backend", "develop-backend"}, set(selected))
        self.assertNotIn("meta-backend", selected)

    def test_glb_format_plugin_selects_only_registered_builtin_consumers(self) -> None:
        self.registrations.extend((name, f"{name.removesuffix('-backend')}/backend") for name in (
            "manager-backend", "transfer-backend", "transfer-bounded-worker",
            "transfer-continuous-worker",
        ))
        selected = self._select("common/format/plugins/glb/composition.go")
        self.assertEqual(
            {"system-backend", "manager-backend", "meta-backend", "meta-worker",
             "transfer-backend", "transfer-bounded-worker", "transfer-continuous-worker"},
            set(selected),
        )
        self.assertNotIn("agent-backend", selected)

    def test_other_builtin_format_plugins_use_the_same_registry_consumers(self) -> None:
        self.registrations.extend((name, f"{name.removesuffix('-backend')}/backend") for name in (
            "manager-backend", "transfer-backend", "transfer-bounded-worker",
            "transfer-continuous-worker",
        ))
        for path in ("common/format/plugins/netcdf/reader.go", "common/format/plugins/pdf/plugin.go"):
            with self.subTest(path=path):
                self.assertEqual(
                    {"system-backend", "manager-backend", "meta-backend", "meta-worker",
                     "transfer-backend", "transfer-bounded-worker", "transfer-continuous-worker"},
                    set(self._select(path)),
                )

    def test_unknown_common_format_plugin_keeps_conservative_fallback(self) -> None:
        self.registrations.extend((("manager-backend", "manager/backend"), ("meta-worker", "meta/backend")))
        selected = self._select("common/format/plugins/unknown/plugin.go")
        self.assertIn("system-backend", selected)
        self.assertIn("manager-backend", selected)
        self.assertIn("meta-worker", selected)

    def test_production_owner_registration_command_has_no_product_image(self) -> None:
        command = "common/authorization/cmd/manifest/production_owners.go"
        self.assertEqual([], self._select(command))
        self.assertEqual(
            ["meta-backend", "meta-worker"],
            self._select(command, "meta/backend/Dockerfile"),
        )

    def test_selector_maintenance_does_not_mask_build_inputs(self):
        selector = "scripts/ci/select-image-services.py"
        self.assertEqual([], self._select(selector, "scripts/ci/select-image-services_test.py"))
        for path in ("meta/backend/Dockerfile", "console/frontend/src/index.js", "common/client/system.go",
                     "scripts/test/jupyter-isolation.py", "scripts/build/build-images.sh", "scripts/build/compile.sh",
                     ".dockerignore", "Makefile", MODULE.PLATFORM_WORKFLOW):
            with self.subTest(path=path):
                expected = self._select(path)
                self.assertTrue(expected)
                self.assertEqual(expected, self._select(selector, path))

    def test_selector_uses_pr_range_and_keeps_pending_main_images(self):
        baseline = self.init_history()
        product = self.commit("meta/backend/Dockerfile", "FROM scratch\n")
        head = self.commit("scripts/ci/select-image-services.py", "# adjust routing\n")
        for event in ("pull_request", "push", "schedule", "workflow_dispatch"):
            with self.subTest(event=event), patch.dict(os.environ, {
                "ADDP_CI_EVENT": event, "ADDP_CI_HEAD": head, "ADDP_CI_PR_BASE": product,
                "ADDP_CI_BEFORE": product, "GITHUB_REF": "refs/pull/1/head" if event == "pull_request" else "refs/heads/main",
            }, clear=True):
                self.assertEqual(event in ("pull_request", "push"), MODULE.image_control_only(self.repository, head))
                self.assertEqual([], self._select(*MODULE.changed_paths_from_git(self.repository, product)))
                pending = MODULE.changed_paths_from_git(self.repository, baseline)
                self.assertEqual([] if event == "pull_request" else ["meta-backend", "meta-worker"],
                                 self._select(*pending))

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

    def test_single_frontend_registration_keeps_new_image_and_other_inputs(self):
        self.init_history()
        script = "scripts/build/build-images.sh"
        before = ('main() {\n    local services=(\n        "meta-backend:meta/backend"\n'
                  '        "meta-worker:meta/backend"\n    )\n}\n')
        entry = '        "sample-frontend:sample/frontend"\n'
        after = before.replace("    )", entry + "    )")
        self._write(script, before)
        (self.repository / script).chmod(0o755)
        base = self.commit(script, before)
        self._write("sample/frontend/Dockerfile", "FROM scratch\n")
        head = self.commit(script, after)
        mixed = self.commit("meta/backend/main.go", "package main\n")
        registrations = MODULE.registered_services(self.repository)
        for event in ("pull_request", "push", "schedule"):
            for revision, expected in ((head, ["sample-frontend"]),
                                       (mixed, ["meta-backend", "meta-worker", "sample-frontend"])):
                with self.subTest(event=event, head=revision), patch.dict(os.environ, {
                    "ADDP_CI_EVENT": event, "ADDP_CI_HEAD": revision, "ADDP_CI_PR_BASE": base,
                }, clear=True):
                    paths = MODULE.changed_paths_from_git(self.repository, base)
                    self.assertEqual(expected, MODULE.select_services(self.repository, registrations, paths))
        for unsafe in (after + "echo changed\n", after.replace(entry, entry * 2),
                       after.replace("sample/frontend", "other/frontend"), before + entry):
            revision = self.commit(script, unsafe)
            self.assertIn(script, MODULE.changed_image_paths(self.repository, base, revision))
        self.commit(script, before)
        existing = self.commit(script, after)
        self.assertIn(script, MODULE.changed_image_paths(self.repository, mixed, existing + "^"))
        self.assertIn(script, MODULE.changed_image_paths(self.repository, existing + "^", existing))
        (self.repository / script).chmod(0o644)
        mode = self.commit(script, after)
        self.assertIn(script, MODULE.changed_image_paths(self.repository, base, mode))

    def test_platform_test_recipes_do_not_expand_pr_push_or_scheduled_images(self):
        self.init_history()
        before = self.commit("Makefile", MAKEFILE)
        updated = MAKEFILE.replace(
            "$(MAKE) test-dev-lifecycle test-online-runner -j1",
            "$(MAKE) test-dev-lifecycle $${PLATFORM_ONLINE_TARGETS:-test-online-runner} -j1",
        ).replace(
            "\t@$(MAKE) test-vector-topology-capacity-runner\n", "",
        ).replace(
            "\t@$(MAKE) test-python-ci-registration\n", "\t@$(MAKE) test-vector-topology-capacity-runner\n",
        ).replace(
            "\t@$(MAKE) test-build-registration\n",
            "\t@$(MAKE) test-python-ci-registration\n\t@$(MAKE) test-build-registration\n",
        )
        tests_only = self.commit("Makefile", updated)
        mixed = self.commit("meta/backend/Dockerfile", "FROM scratch\n")
        for event in ("pull_request", "push", "schedule", "workflow_dispatch"):
            for head, expected in ((tests_only, []), (mixed, ["meta-backend", "meta-worker"])):
                with self.subTest(event=event, head=head), patch.dict(os.environ, {
                    "ADDP_CI_EVENT": event, "ADDP_CI_HEAD": head, "ADDP_CI_PR_BASE": before,
                    "GITHUB_REF": "refs/pull/120/head" if event == "pull_request" else "refs/heads/main",
                }, clear=True):
                    changed = MODULE.changed_paths_from_git(self.repository, before)
                    self.assertEqual(expected, self._select(*changed))

    def test_oceanbase_common_cluster_runner_recipe_does_not_expand_images(self):
        self.init_history()
        before_source = MAKEFILE.replace(
            "\t@$(MAKE) test-python-ci-registration\n",
            "\t@$(MAKE) test-python-ci-registration\n"
            "\t@$(MAKE) test-platform-oceanbase-cluster-runner\n",
            1,
        ) + (
            "\n.PHONY: test-common-oceanbase test-common-opengauss\n"
            "test-common-oceanbase:\n\t@bash scripts/test/common-oceanbase-gate.sh\n\n"
            "test-platform-oceanbase-cluster-runner:\n"
            "\t@bash -n scripts/test/platform-oceanbase-cluster.sh\n"
            "\t@python3 -m unittest scripts/test/platform-oceanbase-cluster_test.py\n"
        )
        after_source = before_source.replace(
            ".PHONY: test-common-oceanbase test-common-opengauss",
            ".PHONY: test-common-oceanbase test-common-oceanbase-cluster test-common-opengauss",
        ).replace(
            "test-common-oceanbase:\n\t@bash scripts/test/common-oceanbase-gate.sh\n\n",
            "test-common-oceanbase:\n\t@bash scripts/test/common-oceanbase-gate.sh\n\n"
            "test-common-oceanbase-cluster: ## dedicated gate\n"
            "\t@bash scripts/test/common-oceanbase-cluster-gate.sh\n\n",
        ).replace(
            "test-platform-oceanbase-cluster-runner:\n"
            "\t@bash -n scripts/test/platform-oceanbase-cluster.sh\n",
            "test-platform-oceanbase-cluster-runner:\n"
            "\t@bash -n scripts/test/platform-oceanbase-cluster.sh\n"
            "\t@bash -n scripts/test/common-oceanbase-cluster-gate.sh\n"
            "\t@set +e; ADDP_OCEANBASE_3NODE_RUNNER=0 bash scripts/test/common-oceanbase-cluster-gate.sh >/dev/null 2>&1; test $$? -eq 2\n",
        )
        base = self.commit("Makefile", before_source)
        head = self.commit("Makefile", after_source)
        self.assertEqual(set(), MODULE.changed_image_paths(self.repository, base, head))

    def test_new_python_backend_test_keeps_only_product_inputs(self):
        self.init_history()
        original = (".PHONY: test test-copilot test-go\n" + MAKEFILE
                    + "\nregistry-start:\n\t@./scripts/registry/start.sh\n"
                    + "\ntest-jupyter-container:\n\t@bash scripts/test/jupyter-isolation.sh\n"
                    + "\ntest: check-node-runtime test-copilot \\\n\ttest-go\n")
        updated = original.replace(" test-copilot ", " test-copilot test-knowledge ").replace(
            "\ntest:", "\ntest-knowledge: ## Knowledge\n"
            "\t@cd knowledge/backend && venv/bin/python -m unittest discover -s tests -v\n\ntest:",
        )
        base = self.commit("Makefile", original)
        added = self.commit("Makefile", updated)
        self.assertEqual(set(), MODULE.changed_image_paths(self.repository, base, added))
        mixed = self.commit("meta/backend/input", "change")
        self.assertEqual(["meta-backend", "meta-worker"],
                         self._select(*MODULE.changed_image_paths(self.repository, base, mixed)))
        for unsafe in (updated.replace("cd knowledge/", "cd other/"),
                       updated.replace(" -v\n", " -v\n\t@$(eval BUILD_ARGS := unsafe)\n"),
                       updated.replace("test-copilot test-knowledge test-go", "test-copilot test-go"),
                       updated.replace("check-node-runtime test-copilot", "test-go"),
                       updated + "IMAGE_BUILD_ARGS := --debug\n"):
            revision = self.commit("Makefile", unsafe)
            self.assertIn("Makefile", MODULE.changed_image_paths(self.repository, base, revision))
        for target in ("registry-start", "test-jupyter-container", "build-images"):
            edge = f"\n{target}: test\n"
            parent = self.commit("Makefile", original + edge)
            child = self.commit("Makefile", updated + edge)
            self.assertEqual({"Makefile"}, MODULE.changed_image_paths(self.repository, parent, child))

    def test_standalone_package_does_not_build_product_images(self):
        self.init_history()
        source = MAKEFILE + ("\npackage-monolith-site: package-monolith\n\t@python3 monolith/deployment.py package\n\n"
                             ".PHONY: package-monolith\npackage-monolith:\n\t@true\n")
        base = self.commit("Makefile", source)
        release = source.replace(".PHONY: package-monolith\n", (
            ".PHONY: package-monolith-release\npackage-monolith-release: package-monolith-site\n"
            "\t@python3 monolith/deployment.py release\n\n.PHONY: package-monolith\n"
        ))
        head = self.commit("Makefile", release)
        self.assertEqual(set(), MODULE.changed_image_paths(self.repository, base, head))
        mixed = self.commit("meta/backend/Dockerfile", "FROM scratch\n")
        self.assertEqual(["meta-backend", "meta-worker"],
                         self._select(*MODULE.changed_image_paths(self.repository, base, mixed)))
        for extra in ("build-images: package-monolith-release\n", "BUILD_ARGS := --debug\n"):
            head = self.commit("Makefile", release + extra)
            self.assertIn("Makefile", MODULE.changed_image_paths(self.repository, base, head))

    def test_frontend_wrappers_do_not_expand_independent_image_inputs(self):
        self.init_history()
        listing = "cd console/frontend && npm exec -- playwright test e2e/online/pool.spec.js --list"
        original = (MAKEFILE + "\nregistry-start:\n\t@./scripts/registry/start.sh\n"
                    "test-jupyter-container:\n\t@bash scripts/test/jupyter-isolation.sh\n"
                    "test-sql-pool-online-runner: check-node-runtime\n\t@" + listing + "\n")
        shell = "test-%-frontend: SHELL := /bin/bash scripts/utils/node-runtime.sh --frontend\n"
        wrapped = original.replace(listing, f"bash scripts/utils/node-runtime.sh --frontend -c '{listing}'") + shell
        base = self.commit("Makefile", original)
        head = self.commit("Makefile", wrapped)
        self.assertEqual(set(), MODULE.changed_image_paths(self.repository, base, head))
        self.commit("scripts/utils/node-runtime.sh", "# runtime\n")
        head = self.commit("meta/backend/service.go", "package main\n")
        self.assertEqual(["meta-backend", "meta-worker", "console", "meta-frontend"],
                         self._select(*MODULE.changed_image_paths(self.repository, base, head)))
        for dependency in ("build-images: test-meta-frontend", "registry-start: test-meta-frontend",
                           "test-jupyter-container: test-sql-pool-online-runner"):
            extra = "\n" + dependency + "\n"
            before = self.commit("Makefile", original + extra)
            after = self.commit("Makefile", wrapped + extra)
            self.assertEqual({"Makefile"}, MODULE.changed_image_paths(self.repository, before, after))
        for unsafe in (wrapped + "BUILD_ARGS := --force\n", wrapped.replace("test-%-frontend:", "test-%:")):
            head = self.commit("Makefile", unsafe)
            self.assertIn("Makefile", MODULE.changed_image_paths(self.repository, base, head))

    def test_other_makefile_changes_retain_full_image_selection(self):
        self.init_history()
        before = self.commit("Makefile", MAKEFILE)
        for old, new in (
            ("BUILD_ARGS ?=", "BUILD_ARGS ?= --debug"),
            ("$(IMAGE_BUILD_ARGS)", "$(IMAGE_BUILD_ARGS) --verify"),
            ("test-platform-preflight:", "test-platform-preflight: test-python-ci-registration"),
            ("\t@$(MAKE) test-build-registration", "\t@$(eval IMAGE_BUILD_ARGS := --verify)"),
            ("\t@$(MAKE) test-build-registration", "\t@$(MAKE) test-build-registration \\\n\t   --debug"),
        ):
            with self.subTest(new=new):
                head = self.commit("Makefile", MAKEFILE.replace(old, new))
                changed = MODULE.changed_image_paths(self.repository, before, head)
                self.assertEqual({"Makefile"}, changed)
                self.assertEqual([name for name, _ in self.registrations], self._select(*changed))

    def test_platform_test_recipes_remain_image_inputs_if_build_depends_on_them(self):
        self.init_history()
        for makefile in (
            MAKEFILE.replace("build-images:", "build-images: test-platform-preflight"),
            MAKEFILE + "\nbuild-images: test-platform-preflight\n",
        ):
            before = self.commit("Makefile", makefile)
            head = self.commit("Makefile", makefile.replace("test-build-registration", "test-main-publication"))
            self.assertEqual({"Makefile"}, MODULE.changed_image_paths(self.repository, before, head))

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
            self.assertEqual((anchor, []), MODULE.main_image_activity(self.repository, head, "addp/test", "6"))

    def test_partial_success_cannot_replace_a_complete_coverage_base(self) -> None:
        anchor = self.init_history()
        partial = self.commit(MODULE.PLATFORM_WORKFLOW, (
            "      - name: Verify selected product images\n"
            "      - name: Product image plan ${{ needs.platform-build-scope.outputs.image_plan }}\n"
        ))
        head = self.commit("docs/README.md", "updated\n")
        full_plan = MODULE.PRODUCT_IMAGE_PLAN_STEP + MODULE.image_plan(["meta-backend"], complete=True)
        partial_plan = full_plan.replace("complete ", "partial ")
        verify_step = {"name": MODULE.PRODUCT_IMAGE_STEP, "conclusion": "success"}
        busy_job = {
            "id": 101, "name": "Product binary build", "status": "in_progress", "conclusion": None,
            "steps": [{"name": full_plan, "conclusion": "success"}],
        }
        partial_job = {
            "name": "Product binary build", "status": "completed", "conclusion": "success",
            "steps": [{"name": partial_plan, "conclusion": "success"}, verify_step],
        }
        workflow = {"workflow_runs": [
            {"id": run_id, "event": "push", "head_sha": sha, "run_attempt": 1}
            for run_id, sha in [(1, anchor), (2, partial), (3, head)]
        ]}

        def response(endpoint: str) -> dict:
            if "/workflows/" in endpoint:
                return workflow
            run_id = int(endpoint.split("/runs/", 1)[1].split("/")[0])
            jobs = {
                1: [{"name": "Product binary build", "conclusion": "success", "steps": [verify_step]}],
                2: [partial_job],
                3: [busy_job],
            }
            return {"jobs": jobs[run_id]}

        with patch.object(MODULE, "workflow_data", side_effect=response):
            self.assertEqual((anchor, [(head, busy_job)]),
                             MODULE.main_image_activity(self.repository, head, "addp/test", "0"))
            busy_job["steps"].append({"name": MODULE.PRODUCT_IMAGE_STEP, "conclusion": "failure"})
            self.assertEqual((anchor, []), MODULE.main_image_activity(self.repository, head, "addp/test", "0"))
            partial_job["steps"][0]["name"] = full_plan
            self.assertEqual((partial, []), MODULE.main_image_activity(self.repository, head, "addp/test", "0"))

    def test_running_partial_only_defers_the_exact_unchanged_remainder(self) -> None:
        self.init_history()
        base = self.commit(MODULE.PLATFORM_WORKFLOW, (
            "      - name: Verify selected product images\n"
            "      - name: Product image plan ${{ needs.platform-build-scope.outputs.image_plan }}\n"
        ))
        first = self.commit("console/frontend/a.js", "first")
        second = self.commit("meta/backend/Dockerfile", "FROM scratch")
        docs = self.commit("business/README.md", "docs")
        changed = self.commit("meta/backend/Dockerfile", "FROM busybox")
        meta = ["meta-backend", "meta-worker"]
        full = MODULE.PRODUCT_IMAGE_PLAN_STEP + MODULE.image_plan(["console"], True)
        partial = MODULE.PRODUCT_IMAGE_PLAN_STEP + MODULE.image_plan(meta, False)
        jobs = {
            i: {"id": i, "name": "Product binary build", "status": "in_progress", "conclusion": None,
                "steps": [{"name": marker, "conclusion": "success"}]}
            for i, marker in enumerate([MODULE.PRODUCT_IMAGE_PLAN_STEP + MODULE.image_plan([], True), full, partial])
        }
        jobs[0].update(status="completed", conclusion="success")
        jobs[0]["steps"].append({"name": MODULE.PRODUCT_IMAGE_STEP, "conclusion": "success"})

        def response(endpoint: str) -> dict:
            if "/workflows/" in endpoint:
                return {"workflow_runs": [
                    {"id": i, "event": "push", "head_sha": sha, "run_attempt": 1}
                    for i, sha in enumerate([base, first, second])
                ]}
            return {"jobs": [jobs[int(endpoint.split("/runs/")[1].split("/")[0])]]}

        with patch.object(MODULE, "workflow_data", side_effect=response):
            def remaining(anchor, head):
                actual, active = MODULE.main_image_activity(self.repository, head, "addp/test", "3")
                self.assertEqual(anchor, actual)
                selected = MODULE.select_services(
                    self.repository, self.registrations, MODULE.changed_image_paths(self.repository, anchor, head),
                )
                return MODULE.defer_active_images(self.repository, self.registrations, anchor, head, selected, active)

            # Newer partial is discovered first. Match it only after accounting for the older full plan.
            self.assertEqual([], remaining(base, docs))
            self.assertEqual(meta, remaining(base, changed))
            jobs[1].update(status="completed", conclusion="success")
            jobs[1]["steps"].append({"name": MODULE.PRODUCT_IMAGE_STEP, "conclusion": "success"})
            self.assertEqual([], remaining(first, docs))
            for invalid in [partial[:-1], partial + "0", MODULE.PRODUCT_IMAGE_PLAN_STEP + MODULE.image_plan(meta[:1], False)]:
                jobs[2]["steps"][0]["name"] = invalid
                self.assertEqual(meta, remaining(first, docs))
            jobs[2]["steps"][0]["name"] = partial
            jobs[2]["steps"][0]["conclusion"] = None
            self.assertEqual(meta, remaining(first, docs))
            jobs[2]["steps"][0]["conclusion"] = "success"
            for result in ("failure", "cancelled"):
                jobs[2]["steps"].append({"name": MODULE.PRODUCT_IMAGE_STEP, "conclusion": result})
                self.assertEqual(meta, remaining(first, docs))
                jobs[2]["steps"].pop()
            jobs[2].update(status="completed", conclusion="success")
            jobs[2]["steps"].append({"name": MODULE.PRODUCT_IMAGE_STEP, "conclusion": "success"})
            self.assertEqual(meta, remaining(first, docs))

    def test_running_complete_plan_only_covers_unchanged_inputs(self) -> None:
        base = self.init_history()
        active_sha = self.commit("meta/backend/Dockerfile", "FROM scratch\n")
        from_meta = ["meta-backend", "meta-worker"]
        marker = MODULE.PRODUCT_IMAGE_PLAN_STEP + MODULE.image_plan(from_meta, complete=True)
        job = {"id": 42, "steps": [{"name": marker, "conclusion": "success"}]}
        agent = self.commit("agent/backend/Dockerfile", "FROM busybox\n")
        active = [(active_sha, job)]
        cases = [
            (active_sha, from_meta, []),
            (agent, ["agent-backend", *from_meta], ["agent-backend"]),
            (self.commit("meta/backend/Dockerfile", "FROM busybox\n"),
             ["agent-backend", *from_meta], ["agent-backend", *from_meta]),
        ]
        for head, selected, remaining in cases:
            with self.subTest(head=head):
                self.assertEqual(remaining, MODULE.defer_active_images(
                    self.repository, self.registrations, base, head, selected, active,
                ))
        job["steps"][0]["name"] = MODULE.PRODUCT_IMAGE_PLAN_STEP + MODULE.image_plan(["meta-worker"], complete=True)
        self.assertEqual(from_meta, MODULE.defer_active_images(
            self.repository, self.registrations, base, active_sha, from_meta, active,
        ))

    def test_geopython_reuse_requires_both_full_steps_and_only_the_known_scope_selector(self):
        selector = runpy.run_path(str(SCRIPT.with_name("select-module-gate.py")))
        source = (SCRIPT.parents[2] / MODULE.PLATFORM_WORKFLOW).read_text()
        workflow = json.loads(selector["parsed_workflows"]((source,)))[0]
        job = workflow["jobs"]["geopython-workflow-tests"]
        steps = job["steps"]
        required = MODULE.platform_pr_gates(workflow, [])[job["name"]][2]
        self.assertEqual({step["name"] for step in steps} - {
            "Run curvature fixtures and algorithm regressions",
            "Run raster computation and operator metadata regressions",
            "Run raster fixture and image export regressions",
            "Run GeoPython operator catalogue regressions",
        }, required)
        for step, change in (
            (steps[1], {"if": "github.event_name == 'pull_request'"}),
            (steps[2], {"if": "github.ref == 'refs/heads/main'"}),
            (steps[7], {"if": "always()"}),
            (steps[8], {"if": "always()"}),
            (steps[8], {"run": "true"}),
            (steps[9], {"if": "always()"}),
            (steps[10], {"env": {"PYTEST_ADDOPTS": "-k netcdf"}}),
            (steps[10], {"run": steps[9]["run"]}),
            (steps[10], {"continue-on-error": "true"}),
        ):
            with self.subTest(step=step["name"], change=change), patch.dict(step, change):
                self.assertNotIn(job["name"], MODULE.platform_pr_gates(workflow, []))

    def platform_log(self):
        self._write("common/go.mod", "go 1.24.2\n")
        self._write(".node-version", "24\n")
        lines = ["  PLATFORM_CHECKS: full", "  CHECKS: full", "  ADDP_PLATFORM_PREPARED: true",
                 "  IMAGE_ONLY: false", "  IMAGE_ONLY: false", "  PLATFORM_FORMAT_DOCS: ",
                 "  PLATFORM_ONLINE_TARGETS: ", "  PLATFORM_ONLINE_TARGETS: ",
                 "go version go1.24.2 linux/amd64", *(["node: v24.22.3"] * 3),
                 "##[group]Run make check-node-runtime test-node-runtime test-dev-environment",
                 "##[group]Run make test-platform-checks"]

        return lines

    def test_platform_consistency_requires_complete_plan(self):
        lines = self.platform_log()

        def verified(rows):
            logs = "".join("2026-12-22T07:00:00Z " + row + "\n" for row in rows)
            return MODULE.verified_platform_outputs(self.repository, "platform-consistency", [], logs, [])

        self.assertEqual(verified(lines), ["online:"])
        plan = ("test-online-registration-unit test-online-dispatcher-unit test-redis-core-online-runner "
                "test-notebook-storage-online-runner test-workflow-runtime-health-online-runner")
        scoped = [row + plan if "PLATFORM_ONLINE_TARGETS" in row else row for row in lines]
        self.assertEqual(verified(scoped), ["online:" + plan])
        self.assertNotEqual(verified(scoped), verified(lines))
        for changed in ("", plan.split()[0], " ".join(reversed(plan.split()))):
            mismatch = scoped.copy()
            mismatch[mismatch.index("  PLATFORM_ONLINE_TARGETS: " + plan)] = "  PLATFORM_ONLINE_TARGETS: " + changed
            self.assertFalse(verified(mismatch))
        for invalid in (plan + " " + plan, " " + plan, plan + " -j", plan + " $other", plan.upper()):
            self.assertFalse(verified([row.replace(plan, invalid) for row in scoped]))
        self.assertFalse(verified(scoped + ["  PLATFORM_ONLINE_TARGETS: " + plan]))
        self.assertFalse(verified([row + "unaffected" if "PLATFORM_FORMAT_DOCS" in row else row for row in scoped]))
        for index in range(len(lines)):
            self.assertFalse(verified(lines[:index] + lines[index+1:]))
        for field in ("PLATFORM_ONLINE_TARGETS", "PLATFORM_FORMAT_DOCS"):
            self.assertFalse(verified([row + "partial" if field in row else row for row in lines]))

    def test_platform_plan_output_requires_success_and_same_base(self):
        before = self.init_history()
        head = self.commit(MODULE.PLATFORM_WORKFLOW, (SCRIPT.parents[2] / MODULE.PLATFORM_WORKFLOW).read_text())
        output = self.repository / "output"
        event = self.repository / "event"
        event.write_text(json.dumps(dict(before=before, after=head, forced=False, ref="refs/heads/main")))
        env = dict(ADDP_CI_EVENT="push", ADDP_CI_HEAD=head, ADDP_CI_REPORT_IMAGE_PLAN="true",
                   GITHUB_REPOSITORY="addp/test", GITHUB_RUN_ID="10", GITHUB_REF="refs/heads/main",
                   GITHUB_EVENT_PATH=str(event), GH_TOKEN="test", GITHUB_OUTPUT=str(output),
                   GITHUB_ENV=str(self.repository / "env"))
        base_log = self.platform_log()
        selector = runpy.run_path(str(SCRIPT.with_name("select-module-gate.py")))
        args = MODULE.argparse.Namespace(repository=self.repository, changed_path=[], image_control_scope=False)

        def outputs(first, second, review=before, outcome="success"):
            def jobs(repository, evidence, workflow_name, gates):
                name, title, required = gates["Platform consistency"]
                record = dict(workflow="Platform CI", job=name, gate_outcome=outcome)
                targets = iter((first, second))
                rows = [line + next(targets) if "PLATFORM_ONLINE_TARGETS" in line else line for line in base_log]
                rows.extend(["  BASE_REF: " + before, "  ADDP_PLATFORM_REVIEW_BASE: " + review])
                logs = "".join("2026-12-22T07:00:00Z " + line + "\n" for line in rows)
                yield dict(steps=[dict(name=s, conclusion="success") for s in required]), record, logs, "url/platform"

            selector["same_tree_pr_jobs"] = jobs
            output.write_text("")
            with (patch.dict(os.environ, env, clear=True), patch.object(MODULE, "parse_args", return_value=args),
                  patch.object(MODULE, "registered_services", return_value=self.registrations),
                  patch.object(MODULE, "main_image_activity", return_value=(head, [])),
                  patch.object(MODULE.runpy, "run_path", return_value=selector)):
                self.assertEqual(MODULE.main(), 0)
            return [line for line in output.read_text().splitlines() if line.startswith("platform_")]

        plan = "test-online-registration-unit test-online-dispatcher-unit"
        for value in ("", plan):
            self.assertEqual(outputs(value, value), ["platform_plan=online:" + value, "platform_covered=true"])
        self.assertFalse(outputs(plan, ""))
        self.assertFalse(outputs(plan, plan, review=head))
        self.assertFalse(outputs(plan, plan, outcome="cancelled"))

    def test_platform_coverage_needs_real_main_merge_and_complete_suites(self):
        before = self.init_history()
        workflow = (SCRIPT.parents[2] / MODULE.PLATFORM_WORKFLOW).read_text()
        head = self.commit(MODULE.PLATFORM_WORKFLOW, workflow)
        event_path = self.repository / "event"
        event = dict(before=before, after=head, forced=False, ref="refs/heads/main")
        env = dict(ADDP_CI_EVENT="push", ADDP_CI_HEAD=head, ADDP_CI_REPORT_IMAGE_PLAN="true",
                   GITHUB_REF=event["ref"], GITHUB_EVENT_PATH=str(event_path), GH_TOKEN="test",
                   GITHUB_ENV=str(self.repository / "env"))
        selector = runpy.run_path(str(SCRIPT.with_name("select-module-gate.py")))
        stamp = "2026-12-16T00:00:00Z "
        self._write("common/go.mod", "go 1.24.2\n")
        self._write(".node-version", "24\n")
        owners = {"system": "1.24.7", "develop": "1.24.7", "transfer": "1.24.2"}
        samples = {}
        for owner, version in owners.items():
            toolchain = "" if owner == "transfer" else "toolchain go1.24.7\n"
            self._write(f"{owner}/backend/go.mod", "go 1.24.2\n" + toolchain)
            samples[owner + "-go-ci-runner"] = [
                "node: v24.22.3", f"go version go{version} linux/amd64",
                f"##[group]Run make test-module MODULE={owner} GO_ONLY=1",
                f"==> {owner} Go T1 ({owner}/backend): go test ./... (cwd=/work/{owner}/backend)",
                f"ok  \tgithub.com/addp/{owner}/internal/api\t0.028s",
            ]
        connect = "connect-cdc-authorization"
        registration = "production-owner-registration"
        samples[registration] = [
            "go version go1.24.2 linux/amd64", "##[group]Run make test-production-owner-registration",
            *(f"ok  \tgithub.com/addp/{package}\t0.024s" for package in (
                "common/production", "common/client", "common/authorization", "common/authorization/cmd/manifest",
                "system/internal/api", "meta/cmd/worker", "meta/internal/service")),
        ]
        samples[connect] = [
            "go version go1.24.2 linux/amd64", "  Distribution: temurin", "  Version: 17.0.21+2",
            "##[group]Run make test-transfer-connect-management",
            "--- PASS: TestCDCSourceLeaseStopsPostgresReplication (20.35s)",
            "PUT /connectors/name/resume -> 403", "Kafka event at offset 0: op=r order=1",
            "    --- PASS: TestIntegrationPostgresCDCResumeSourceOffset/original_offset (1.30s)",
            "Kafka event at offset 1: op=c order=2",
            "    --- PASS: TestIntegrationPostgresCDCResumeSourceOffset/missing_offset (0.12s)",
            "Transfer refused resume with lost source offset; original PostgreSQL slot remains inactive",
        ]
        report = dict(schema="addp.agent-evaluation-gate/v2", mode="offline", status="passed", failures=[],
                      source=dict(revision=head, worktree_dirty=False),
                      checks=[dict(name=name, status="passed") for name in (
                          "scenario_contracts", "agent_evaluation_and_persistence", "common_python")])
        samples["agent-offline-evaluation"] = [
            "Successfully set up CPython (3.12.16)", "##[group]Run make test-agent-eval",
            "[command]/usr/bin/git log -1 --format=%H", head, json.dumps(report, separators=(",", ":")),
        ]
        samples["common-python-tests"] = [
            "Successfully set up CPython (3.11.18)", "##[group]Run make test-common-python",
            "671 passed, 1 skipped, 68 subtests passed in 24.52s",
        ]
        samples["copilot-tests"] = [
            "Successfully set up CPython (3.11.18)", "##[group]Run make test-copilot",
            "postgres service is healthy.", "  COPILOT_POSTGRES_TEST_DSN: ***127.0.0.1:5432/addp_copilot_disposable?sslmode=disable",
            "192 passed, 3 warnings in 4.43s",
        ]
        geo = "geopython-workflow-tests"
        samples[geo] = [
            "Platform consistency scope: full.", "Successfully set up CPython (3.12.16)",
            "GeoPython CI 原生 GDAL: 3.8.4 (/usr/bin/gdal-config)",
            *(json.dumps(dict(result="passed", order=order, gdal="3.8.4", pyarrow="26.0.1"))
              for order in ("gdal-first", "arrow-first")),
            "##[group]Run make test-geopython-workflow GEOPYTHON_WORKFLOW_TEST_ARGS='-k netcdf --tb=short'",
            "120 passed, 8 warnings in 31.23s",
            "##[group]Run make test-geopython-workflow",
            "22440 passed, 141 warnings in 1483.92s (0:24:43)",
        ]
        for name, old, new in (
            (registration, "1.24.2", "1.24.3"),
            (registration, "test-production-owner-registration", "test-production-owner-registration -n"),
            (registration, "common/client", "common/production"),
            (registration, "0.024s", "(cached)"),
            (geo, "scope: full", "scope: raster-curvature"),
            (geo, "scope: full", "scope: raster-histogram"),
            (geo, "scope: full", "scope: online-contracts"),
            (geo, "scope: full", "scope: documentation"),
            (geo, "3.12.16", "3.11.18"),
            (geo, "GDAL: 3.8.4", "GDAL: 3.8.5"),
            (geo, "arrow-first", "gdal-first"),
            (geo, '"result": "passed"', '"result": "failed"'),
            (geo, "-k netcdf", "-k curvature"),
            (geo, "22440 passed", "22440 passed, 1 skipped"),
            (geo, "120 passed", "1 failed, 120 passed"),
            ("agent-offline-evaluation", '"worktree_dirty":false', '"worktree_dirty":true'),
            ("agent-offline-evaluation", '"revision":"' + head, '"revision":"' + before),
            ("agent-offline-evaluation", '"status":"passed"', '"status":"failed"'),
            ("common-python-tests", "3.11.18", "3.12.16"),
            ("common-python-tests", "1 skipped", "2 skipped"),
            ("copilot-tests", "3 warnings", "1 skipped"),
            ("copilot-tests", "test-copilot", "test-copilot ARGS=-k"),
        ):
            with self.subTest(name=name, old=old):
                logs = "".join(stamp + item + "\n" for item in samples[name])
                self.assertIn(old, logs)
                self.assertFalse(MODULE.verified_platform_outputs(self.repository, name, [], logs.replace(old, new), []))
        outcome = "success"

        def jobs(repository, evidence, workflow_name, gates):
            self.assertEqual(before, evidence["ADDP_CI_BEFORE"])
            self.assertEqual("platform-ci.yml", workflow_name)
            self.assertEqual(set(MODULE.RUNTIME_SUITES) | {"go-tests", "platform-consistency"} | set(samples), {g[0] for g in gates.values()})
            for name, title, required in gates.values():
                steps = [{"name": step, "conclusion": "success"} for step in required]
                record = dict(workflow="Platform CI", job=name)
                logs = ""
                if name in samples:
                    logs = "".join(stamp + line + "\n" for line in samples[name])
                    if name == connect:
                        record["gate_outcome"] = outcome
                elif name == "go-tests":
                    steps.append(dict(name="Run all tracked Go module tests", conclusion="success"))
                    logs = stamp + "go version go1.24.2 linux/amd64\n" + stamp + "##[group]Run make test-go\n"
                elif name in ("pointcloud-workflow-tests", "document-workflow-tests"):
                    logs = stamp + "##[group]Run make test-" + MODULE.RUNTIME_SUITES[name] + "\n"
                    if name.startswith("document"):
                        logs += stamp + "##[group]Run make test-document-native\n"
                yield dict(steps=steps), record, logs, "url/" + name

        selector["same_tree_pr_jobs"] = jobs
        with patch.object(MODULE.runpy, "run_path", return_value=selector):
            for change in ({"forced": True}, {"after": before}, {"ref": "refs/heads/other"}):
                event_path.write_text(json.dumps(event | change))
                self.assertFalse(MODULE.platform_pr_coverage(self.repository, env, [], None, deferred=False, active=[]))
            event_path.write_text(json.dumps(event))
            for change in ({"ADDP_CI_EVENT": "schedule"}, {"ADDP_CI_EVENT": "pull_request"}, {"GH_TOKEN": ""}):
                self.assertFalse(MODULE.platform_pr_coverage(self.repository, env | change, [], before, deferred=False, active=[]))
            expected = {"go": "url/go-tests", "document_workflow": "url/document-workflow-tests"}
            expected["production_owner"] = "url/" + registration
            expected["geopython_workflow"] = "url/" + geo
            expected.update(python_agent="url/agent-offline-evaluation", python_copilot="url/copilot-tests",
                            python_common_python="url/common-python-tests")
            expected.update({owner + "_go": f"url/{owner}-go-ci-runner" for owner in owners})
            self.assertEqual(expected | {"connect": "url/" + connect},
                             MODULE.platform_pr_coverage(self.repository, env, [], None, deferred=False, active=[]))
            for outcome in (None, "skipped", "failure"):
                self.assertEqual(expected, MODULE.platform_pr_coverage(self.repository, env, [], None, deferred=False, active=[]))
        for name, lines in samples.items():
            for index, line in enumerate(lines):
                with self.subTest(job=name, missing=line):
                    logs = "".join(stamp + item + "\n" for i, item in enumerate(lines) if i != index)
                    self.assertEqual([], MODULE.verified_platform_outputs(self.repository, name, [], logs, []))
        logs = "".join(stamp + line + "\n" for line in samples["system-go-ci-runner"])
        for bad in (logs.replace("1.24.7", "1.24.2"), logs.replace("v24.", "v22."), logs.replace("./...", "./api")):
            self.assertFalse(MODULE.verified_platform_outputs(self.repository, "system-go-ci-runner", [], bad, []))

    def test_pr_images_require_complete_exact_plan_and_actual_verification(self):
        self._write(".node-version", "24\n")
        self._write("common/go.mod", "go 1.24.2\n")
        services = ["meta-backend", "jupyter-engine"]
        marker = MODULE.PRODUCT_IMAGE_PLAN_STEP + MODULE.image_plan(services, True)
        logs = "".join("2026-12-16T00:00:00Z " + line + "\n" for line in [
            "node: v24.22.3", "go version go1.24.2 linux/amd64", "##[group]Run make check-node-runtime",
            "##[group]Run make build BUILD_ARGS=--force", "##[group]Run make registry-start",
            '##[group]Run make build-images IMAGE_BUILD_ARGS="--verify --services $IMAGE_SERVICES"',
            "  IMAGE_SERVICES: meta-backend,jupyter-engine", "##[group]Run make test-jupyter-container",
        ])

        def verified(plan=marker, text=logs, selected=services, isolation="success"):
            steps = [{"name": plan, "conclusion": "success"},
                     {"name": "Verify Jupyter container isolation with real kernels", "conclusion": isolation}]
            return MODULE.verified_platform_outputs(self.repository, "product-build", steps, text, selected)

        self.assertEqual(["images"], verified())
        self.assertFalse(verified(isolation="skipped"))
        self.assertFalse(verified(plan=marker.replace("complete", "partial")))
        self.assertFalse(verified(selected=services[::-1]))
        for token in ("meta-backend", "--verify", "test-jupyter-container", "go1.24.2", "v24.", "BUILD_ARGS=--force"):
            with self.subTest(token=token):
                self.assertFalse(verified(text=logs.replace(token, "other")))

    def test_adjacent_merges_require_complete_plans_for_all_changed_images(self):
        self.init_history()
        self._write(".node-version", "24\n")
        self._write("common/go.mod", "go 1.24.2\n")
        registration_test = "scripts/ci/check-frontend-ci-registration_test.py"
        self._write(registration_test, "# initial")
        module = "scripts/ci/select-module-gate.py"
        module_test = "scripts/ci/select-module-gate_test.py"
        spec = "docs/spec/testing/CI与交付规范.md"
        module_source = """\
def select_mysql_cases(repository, environment): return []
def scoped_selector_tree(source, path, consumer): return None
def record_release_pr_coverage(): return []
def same_tree_pr_jobs():
    for candidates in runs:
        jobs = candidates
        def execution(job):
            return job if job["conclusion"] == "success" else None
        if job_id in {"platform-consistency"}:
            check_identity()
"""
        self._write(module, module_source)
        self._write(module_test, "# initial")
        self._write(spec, "initial")
        image = "scripts/ci/select-image-services.py"
        source = SCRIPT.read_text()
        self._write(image, source)
        site = "monolith/deployment.py"
        companions = ("scripts/ci/check-build-registration_test.py", "docs/guide/addp部署和开发步骤.md")
        transition = "def runtime_transition(root, old): return old\ndef package(): pass\n"
        self._write(site, transition)
        for path in companions:
            self._write(path, "initial")
        base = self.commit(MODULE.PLATFORM_WORKFLOW, (SCRIPT.parents[2] / MODULE.PLATFORM_WORKFLOW).read_text())

        def git(*args):
            return subprocess.check_output(["git", *args], cwd=self.repository, text=True).strip()

        def merge(parent, branch, files):
            git("switch", "-qc", branch, parent)
            for path in files:
                self._write(path, branch)
            topic = self.commit(registration_test if registration_test in files else "docs/plan/readme.md", branch)
            git("switch", "-q", "--detach", parent)
            git("merge", "-q", "--no-ff", "-m", branch, topic)
            return git("rev-parse", "HEAD")

        previous = merge(base, "previous", ["meta/backend/input", "engines/jupyter/input"])
        head = merge(previous, "current", ["meta/backend/input", "console/frontend/input"])
        previous_plan = ["meta-backend", "meta-worker", "jupyter-engine"]
        current_plan = ["meta-backend", "meta-worker", "console"]
        cumulative = previous_plan + ["console"]
        event = self.repository / ".git" / "event"
        env = dict(ADDP_CI_EVENT="push", ADDP_CI_HEAD=head, GITHUB_REF="refs/heads/main",
                   ADDP_CI_REPORT_IMAGE_PLAN="true", GH_TOKEN="fixture", GITHUB_ENV="env", GITHUB_EVENT_PATH=str(event))
        selector = runpy.run_path(str(SCRIPT.with_name("select-module-gate.py")))

        def check(earlier=previous_plan, latest=current_plan, missing=None, selected=cumulative, anchor=base,
                  revision=head, partial=None, forced=False, carrier=None, active=None, schedule=None, schedule_base=base):
            event.write_text(json.dumps(dict(ref=env["GITHUB_REF"], before=revision if carrier else previous,
                                             after=carrier or revision, forced=forced)))

            def jobs(repository, inputs, workflow, gates):
                sha = inputs["ADDP_CI_HEAD"]
                if schedule is not None:
                    self.assertEqual(set(gates), {"Product binary build"})
                    self.assertEqual(inputs["ADDP_CI_EVENT"], "push")
                    self.assertEqual(inputs["ADDP_CI_BEFORE"], previous)
                if active:
                    self.assertEqual(sha, revision)  # No borrowing from earlier PRs.
                    if "Product binary build" not in gates:
                        return
                if sha in (missing, carrier) or sha not in (revision, previous):
                    return
                plan = latest if sha == revision else earlier
                if sha == previous:
                    self.assertEqual(inputs["ADDP_CI_BEFORE"], base)
                    self.assertEqual(set(gates), {"Product binary build"})
                required = gates["Product binary build"][2]
                if anchor == base and revision == head:
                    self.assertEqual("Verify Jupyter container isolation with real kernels" in required, sha == previous)
                steps = [dict(name=name, conclusion="success") for name in required]
                steps.append(dict(name=MODULE.PRODUCT_IMAGE_PLAN_STEP + MODULE.image_plan(plan, sha != partial),
                                  conclusion="success"))
                lines = ["node: v24.22.3", "go version go1.24.2 linux/amd64", "##[group]Run make check-node-runtime",
                         "##[group]Run make build BUILD_ARGS=--force", "##[group]Run make registry-start",
                         '##[group]Run make build-images IMAGE_BUILD_ARGS="--verify --services $IMAGE_SERVICES"',
                         "  IMAGE_SERVICES: " + ",".join(plan)]
                if "jupyter-engine" in plan:
                    lines.append("##[group]Run make test-jupyter-container")
                logs = "".join("2026-12-16T00:00:00Z " + line + "\n" for line in lines)
                yield dict(steps=steps), dict(workflow="Platform CI", job="product-build"), logs, sha

            selector["same_tree_pr_jobs"] = jobs
            with (patch.object(MODULE.runpy, "run_path", return_value=selector),
                  patch.object(MODULE, "registered_services", return_value=self.registrations)):
                inputs = env | {"ADDP_CI_HEAD": carrier or revision}
                if active is None:
                    return MODULE.platform_pr_coverage(self.repository, inputs, selected, anchor, deferred=False, active=[])
                output = self.repository / ".git" / "output"
                output.write_text("")
                args = MODULE.argparse.Namespace(repository=self.repository, changed_path=[], image_control_scope=False)
                inputs.update(GITHUB_OUTPUT=str(output), GITHUB_REPOSITORY="addp/test", GITHUB_RUN_ID="123")
                if schedule is not None:
                    inputs.update(ADDP_CI_EVENT="schedule", GITHUB_EVENT_NAME="schedule",
                                  GITHUB_JOB="platform-build-scope", GITHUB_SHA=revision)
                    inputs.pop("GITHUB_EVENT_PATH")
                    selector["release_schedule_base"] = lambda *_: schedule_base
                with (patch.dict(os.environ, inputs, clear=True),
                      patch.object(MODULE, "workflow_data", return_value={"workflow_runs": [schedule]}),
                      patch.object(MODULE, "parse_args", return_value=args),
                      patch.object(MODULE, "main_image_activity", return_value=(anchor, active)),
                      patch("builtins.print", wraps=print) as printed):
                    self.assertEqual(0, MODULE.main())
                pending = printed.call_args.args[0]
                plan = pending.split(",") if pending else []
                self.assertEqual("plan=" + MODULE.image_plan(plan, plan == cumulative) + "\n", output.read_text())
                return pending

        self.assertEqual({"images": previous + " + " + head}, check())
        # A missing/partial older plan cannot clear Jupyter. Only the newest
        # complete PR can clear Meta (changed twice) and Console.
        for change in (dict(missing=previous), dict(partial=previous), dict(earlier=previous_plan[:-1])):
            with self.subTest(change=change):
                self.assertEqual("jupyter-engine", check(active=[], **change))
        for change in (dict(missing=head), dict(partial=head), dict(latest=["console"]), dict(forced=True)):
            with self.subTest(change=change):
                self.assertEqual(",".join(cumulative), check(active=[], **change))
        self.assertFalse(check(selected=cumulative + ["gateway"]))
        self.assertFalse(check(anchor=None))
        self.assertFalse(check(anchor=previous))
        # Jupyter is still running. Meta changed again and must be covered
        # together with Console by the new PR, even if the earlier PR passed.
        marker = MODULE.PRODUCT_IMAGE_PLAN_STEP + MODULE.image_plan(previous_plan, True)
        running = [(previous, dict(id=42, steps=[dict(name=marker, conclusion="success")]))]
        self.assertEqual("", check(active=running))
        for change in (dict(missing=head), dict(partial=head), dict(forced=True),
                       dict(latest=current_plan[::-1]), dict(latest=["console"]), dict(latest=cumulative)):
            with self.subTest(change=change):
                self.assertEqual(",".join(current_plan), check(active=running, **change))

        # #943: the PR verified the latest change, a same-SHA push is still
        # building only the ordered remainder when the schedule starts.
        push = dict(event="push", id=100, run_attempt=2, path=MODULE.PLATFORM_WORKFLOW,
                    head_sha=head, head_branch="main", head_repository={"full_name": "addp/test"},
                    status="in_progress")
        pending = dict(id=44, run_id=100, run_attempt=2, head_sha=head, runner_id=3, labels=["ubuntu-24.04"],
                       steps=[dict(name=MODULE.PRODUCT_IMAGE_PLAN_STEP + MODULE.image_plan(["jupyter-engine"], False),
                                   conclusion="success")])
        scheduled = dict(active=[(head, pending)], schedule=push)
        self.assertEqual("", check(**scheduled))
        for change in (dict(missing=head), dict(partial=head), dict(latest=current_plan[::-1]),
                       dict(schedule_base=""), dict(active=[]), dict(active=[(previous, pending)]),
                       dict(active=[(head, pending)] * 2), dict(active=[(head, pending | {"runner_id": 0})]),
                       dict(active=[(head, pending | {"steps": [dict(name=MODULE.PRODUCT_IMAGE_PLAN_STEP
                                  + MODULE.image_plan(["console"], False), conclusion="success")]})]),
                       *(dict(schedule=push | invalid) for invalid in (
                           dict(status="completed"), dict(event="workflow_dispatch"), dict(head_sha=previous),
                           dict(id=101), dict(run_attempt=3), dict(head_repository={"full_name": "other/test"})))):
            with self.subTest(change=change):
                self.assertEqual(",".join(cumulative), check(**(scheduled | change)))

        other = merge(previous, "toolchain", ["console/frontend/input", ".node-version"])
        self.assertFalse(check(revision=other))

        # No new build inputs after two overlapping plans. A later omission
        # of Meta cannot be repaired with the older plan that also lists it.
        registration = merge(head, "registration", [registration_test])
        docs_after = merge(head, "docs-after", ["docs/plan/check.md"])
        for carrier in (registration, docs_after):
            self.assertEqual({"images": previous + " + " + head}, check(carrier=carrier))
            for sha in (previous, head):
                self.assertFalse(check(carrier=carrier, missing=sha))
                self.assertFalse(check(carrier=carrier, partial=sha))
            self.assertFalse(check(carrier=carrier, latest=["console"]))
            self.assertFalse(check(carrier=carrier, selected=cumulative[::-1]))
        mixed = merge(head, "registration-mixed", [registration_test, "Makefile"])
        self.assertFalse(check(carrier=mixed))
        self.assertFalse(check(carrier=merge(docs_after, "second-doc", ["docs/plan/another.md"])))

        # An edit inside the evidence lookup can carry the last complete
        # product plan. Never hide a change in its caller or in validation.
        def maintain(parent, branch, code, path=image, extra=()):
            git("switch", "-qc", branch, parent)
            for file in extra:
                self._write(file, branch)
            topic = self.commit(path, code)
            git("switch", "-q", "--detach", parent)
            git("merge", "-q", "--no-ff", "-m", branch, topic)
            return git("rev-parse", "HEAD")

        # PR #793 changed MySQL routing and its impact comparator together.
        mysql = module_source.replace("return []", "return ['projection']", 1).replace("return None", "return source")
        carrier = maintain(previous, "mysql", mysql, module, (module_test, spec))
        proof = dict(revision=carrier, missing=carrier, selected=previous_plan)
        self.assertEqual({"images": previous}, check(**proof))
        self.assertFalse(check(**proof, partial=previous))
        self.assertFalse(check(**proof, forced=True))
        for index, mutation in enumerate((
            mysql.replace("jobs = candidates", "jobs = []"),
            mysql.replace("repository, environment", "repository, environment=None"),
            mysql + "def select_mysql_cases(): pass\n",
            mysql + "invalid syntax\n",
        )):
            other = maintain(previous, f"unsafe-module-{index}", mutation, module)
            self.assertFalse(check(revision=other, missing=other, selected=previous_plan))
        for index, extra in enumerate(("scripts/build/compile.sh", registration_test)):
            mixed = maintain(previous, f"mysql-mixed-{index}", mysql, module, (extra,))
            self.assertFalse(check(revision=mixed, missing=mixed, selected=previous_plan))

        # #904 after two overlapping product plans. Compare the same shared
        # reader before and after the Release-only additions.
        filters = """\
        monitor = {name for name, (gate, _, _) in gates.items()
                   if gate in {"monitor-metrics", "monitor-metrics-cases"}}
        if monitor - {job["name"] for job in jobs}:
            jobs = [job for job in jobs if job["name"] not in monitor]
"""
        release = module_source.replace("        jobs = candidates\n", "        jobs = candidates\n" + filters)
        release = release.replace("            return job", """\
            if job["name"] in monitor or gates[job["name"]][0] in {
                    "common-postgres", "catalog-postgres", "develop-postgres", "common-elasticsearch"}:
                return None
            return job""").replace('{"platform-consistency"}', '{"platform-consistency", "monitor-metrics"}')
        release = release.replace("record_release_pr_coverage(): return []",
                                  "record_release_pr_coverage(): return monitor_pr_gates({})") + textwrap.dedent("""\
            def monitor_pr_gates(workflow): return {}
            def normal_main_push(env): return True
            def database_pr_gates(workflow): return {}
        """)
        carrier = maintain(head, "release", release, module, (module_test, spec))
        self.assertEqual({"images": previous + " + " + head}, check(carrier=carrier))
        for sha in (previous, head):
            self.assertFalse(check(carrier=carrier, missing=sha))
            self.assertFalse(check(carrier=carrier, partial=sha))
        self.assertFalse(check(carrier=carrier, latest=["console"]))
        self.assertFalse(check(carrier=carrier, forced=True))
        for i, mutation in enumerate((
            release.replace('job["conclusion"] == "success"', 'job["conclusion"] != "failure"'),
            release.replace('"common-elasticsearch"', '"product-build"'),
            release.replace('"monitor-metrics-cases"', '"product-build"'),
            release.replace('"platform-consistency"', '"product-build"'),
            release.replace("jobs = candidates", "jobs = monitor_pr_gates({})"),
            release.replace("def normal_main_push", "@cache\ndef normal_main_push"),
            release.replace("database_pr_gates(workflow)", "database_pr_gates(workflow=read_jobs())"),
            release + "def monitor_pr_gates(workflow): return {}\n",
        )):
            self.assertNotEqual(release, mutation)
            unsafe = maintain(head, f"unsafe-release-{i}", mutation, module, (module_test, spec))
            self.assertFalse(check(carrier=unsafe))
        mixed = maintain(head, "release-mixed", release, module, (module_test, spec, "Makefile"))
        self.assertFalse(check(carrier=mixed))

        start = source.index("    head =", source.index("def platform_pr_coverage("))
        evidence = source[:start] + "    coverage_hint = None\n" + source[start:]
        changed = maintain(previous, "evidence", evidence)
        proof = dict(revision=changed, missing=changed, selected=previous_plan)
        self.assertEqual({"images": previous}, check(**proof))
        self.assertFalse(check(**proof, partial=previous))
        self.assertFalse(check(**proof, forced=True))
        self.assertFalse(check(**proof, anchor=None))
        for index, mutation in enumerate((
            evidence.replace("if FULL_BUILD_INPUTS.intersection", "if not FULL_BUILD_INPUTS.intersection"),
            evidence.replace("remaining = services", "remaining = []"),
            evidence.replace("def verified_platform_outputs(", "def changed_validation("),
            evidence.replace("def platform_pr_coverage(", "def changed_signature("),
            evidence + "\ninvalid syntax\n",
        )):
            self.assertNotEqual(evidence, mutation)
            other = maintain(previous, f"unsafe-evidence-{index}", mutation)
            self.assertFalse(check(revision=other, missing=other, selected=previous_plan))

        # #940 + #946 covered overlapping services. #947 only connected
        # the running partial plan to the schedule evidence reader.
        def without_schedule_hook(code):
            start = code.rindex('            if job := coverage.pop("deferred_job", None):')
            end = code.index("        if source:", start)
            return ((code[:start] + code[end:]).replace("deferred: bool, active: list[tuple[str, dict]]", "deferred: bool")
                    .replace("deferred=remaining != services, active=active,", "deferred=remaining != services,"))

        old = without_schedule_hook(source)
        neutral = maintain(head, "schedule-hook", old)
        self.assertEqual({"images": previous + " + " + head}, check(carrier=neutral))
        for change in (dict(missing=head), dict(partial=previous), dict(latest=["console"]),
                       dict(forced=True), dict(selected=cumulative[::-1])):
            with self.subTest(change=change):
                self.assertFalse(check(carrier=neutral, **change))
        for index, mutation in enumerate((
            old.replace("deferred=remaining != services,", "deferred=False,"),
            old.replace("remaining = services", "remaining = []"),
            old.replace("deferred: bool", "deferred: bool = False"),
            source.replace("active=active,", "active=[],"),
            source.replace('coverage.pop("deferred_job", None)', 'coverage.pop("images", None)'),
        )):
            self.assertNotIn(mutation, (source, old))
            unsafe = maintain(head, f"changed-hook-{index}", mutation)
            self.assertFalse(check(carrier=unsafe))

        # #948 built every registered service. #949 changed only how
        # Makefile tests are classified. Require the old *full* ordered plan.
        all_services = [name for name, _ in self.registrations]
        rule = source.replace("    wrapper = b", "    flag = True\n    wrapper = b", 1)
        self.assertNotEqual(rule, source)
        update = maintain(previous, "make-classifier", rule)
        full = dict(revision=update, missing=update, selected=previous_plan, earlier=all_services)
        self.assertEqual({"images": previous}, check(**full))
        for change in (dict(earlier=previous_plan), dict(earlier=all_services[:-1]),
                       dict(earlier=all_services[::-1]), dict(selected=previous_plan[::-1]),
                       dict(partial=previous), dict(forced=True), dict(anchor=None)):
            with self.subTest(change=change):
                self.assertFalse(check(**(full | change)))
        for index, path in enumerate(("Makefile", "scripts/build/compile.sh", "meta/backend/input")):
            mixed = maintain(previous, f"mixed-classifier-{index}", rule, image, (path,))
            self.assertFalse(check(**(full | dict(revision=mixed, missing=mixed))))

        # #792 -> #794 (evidence only) -> #795 (site transition). Only
        # the first PR built images. Check each intervening merge separately.
        updated = transition.replace("return old", "return None")
        site_change = maintain(changed, "site-transition", updated, site, companions)
        chain = dict(proof, carrier=site_change)
        self.assertEqual({"images": previous}, check(**chain))
        for change in (dict(partial=previous), dict(earlier=previous_plan[:-1]),
                       dict(selected=previous_plan[::-1]), dict(anchor=previous), dict(forced=True)):
            with self.subTest(change=change):
                self.assertFalse(check(**(chain | change)))
        for index, (code, extra) in enumerate((
            (updated.replace("package(): pass", "package(): return 1"), ()),
            (updated.replace("root, old", "root, old=None"), ()),
            (updated, ("Makefile",)),
            (updated, ("meta/backend/input",)),
        )):
            unsafe = maintain(changed, f"site-mixed-{index}", code, site, extra)
            self.assertFalse(check(**proof, carrier=unsafe))
        for index, unsafe in enumerate((
            maintain(previous, "unrelated-body", evidence + "other = 1\n"),
            maintain(previous, "mixed-body", evidence, image, ("Makefile",)),
            maintain(changed, "third-merge", evidence + "# comment\n"),
        )):
            after = maintain(unsafe, f"site-after-{index}", updated, site)
            self.assertFalse(check(revision=unsafe, missing=unsafe, carrier=after, selected=previous_plan), index)

        # A narrative merge has no image job of its own. The preceding
        # verified plan must cover the entire unchanged list, including Jupyter.
        docs = merge(previous, "docs", ["docs/plan/Iceberg设计.md", "docs/plan/checklist.md"])
        narrative = dict(revision=docs, missing=docs, selected=previous_plan)
        self.assertEqual({"images": previous}, check(**narrative))
        for change in (dict(partial=previous), dict(missing=previous), dict(missing=None), dict(forced=True),
                       dict(earlier=previous_plan[:-1]), dict(selected=previous_plan[::-1]),
                       dict(anchor=None), dict(anchor=previous)):
            with self.subTest(change=change):
                self.assertFalse(check(**(narrative | change)))
        for index, path in enumerate(("docs/plan/input.py", "docs/unknown.md", "meta/backend/input",
                                      "Makefile", ".github/actions/tool/action.yml")):
            revision = merge(previous, f"mixed-{index}", [path])
            self.assertFalse(check(revision=revision, missing=revision, selected=previous_plan), path)
        git("switch", "-q", "--detach", previous)
        single = self.commit("docs/plan/single.md", "not a merge")
        self.assertFalse(check(revision=single, missing=single, selected=previous_plan))
        git("switch", "-q", "--detach", previous)
        (self.repository / "docs/plan/link.md").symlink_to("readme.md")
        link = merge(previous, "link", [])
        self.assertFalse(check(revision=link, missing=link, selected=previous_plan))

    def test_workflow_records_partial_plan_without_claiming_complete_coverage(self) -> None:
        base = self.init_history()
        active_sha = self.commit("meta/backend/Dockerfile", "FROM scratch\n")
        head = self.commit("agent/backend/Dockerfile", "FROM busybox\n")
        marker = MODULE.PRODUCT_IMAGE_PLAN_STEP + MODULE.image_plan(["meta-backend", "meta-worker"], True)
        job = {"id": 42, "steps": [{"name": marker, "conclusion": "success"}]}
        output = self.repository / "output"
        environment = {
            "GITHUB_REF": "refs/heads/main", "GITHUB_REPOSITORY": "addp/test", "GITHUB_RUN_ID": "10",
            "GITHUB_OUTPUT": str(output), "ADDP_CI_HEAD": head, "ADDP_CI_EVENT": "schedule",
            "ADDP_CI_REPORT_IMAGE_PLAN": "true",
        }
        with (patch.dict(os.environ, environment, clear=True),
              patch.object(MODULE, "parse_args", return_value=MODULE.argparse.Namespace(
                  repository=self.repository, changed_path=[], image_control_scope=False)),
              patch.object(MODULE, "registered_services", return_value=self.registrations),
              patch.object(MODULE, "main_image_activity", return_value=(base, [(active_sha, job)])),
              patch("builtins.print", wraps=print) as printed):
            self.assertEqual(0, MODULE.main())
        printed.assert_any_call("agent-backend")
        self.assertEqual("plan=" + MODULE.image_plan(["agent-backend"], False) + "\n", output.read_text())

    def test_image_control_scope_preserves_unrelated_workflow_and_product_inputs(self) -> None:
        self.init_history()
        workflow = textwrap.dedent("""\
            on: pull_request
            jobs:
              platform-build-scope:
                steps:
                  - id: images
                    run: make select-image-services
              product-build:
                steps:
                  - run: make build-images
              other:
                steps:
                  - run: make test-other
            """)
        baseline = self.commit(MODULE.PLATFORM_WORKFLOW, workflow)
        image = self.commit(MODULE.PLATFORM_WORKFLOW, workflow.replace("make build-images", "make verify-images"))
        unrelated = self.commit(MODULE.PLATFORM_WORKFLOW, workflow.replace("make test-other", "make test-new"))
        mixed = self.commit("meta/backend/Dockerfile", "FROM scratch\n")
        for event, ref in (("pull_request", "refs/pull/1/head"), ("push", "refs/heads/main")):
            for head, only in [(image, True), (unrelated, False), (mixed, False)]:
                with self.subTest(event=event, head=head), patch.dict(os.environ, {
                    "ADDP_CI_EVENT": event, "ADDP_CI_HEAD": head,
                    "ADDP_CI_BEFORE": baseline, "ADDP_CI_PR_BASE": baseline, "GITHUB_REF": ref,
                }, clear=True):
                    self.assertEqual(only, MODULE.image_control_only(self.repository, head))

    def test_image_only_push_cannot_hide_earlier_unverified_inputs(self):
        baseline = self.init_history()
        before = self.commit("meta/backend/new.go", "package meta\n")
        head = self.commit("scripts/ci/select-image-services.py", "# image selector\n")
        with patch.dict(os.environ, {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": before,
                                     "GITHUB_REF": "refs/heads/main"}, clear=True):
            self.assertTrue(MODULE.image_control_only(self.repository, head))
            os.environ["ADDP_CI_MAIN_BASE"] = baseline
            self.assertFalse(MODULE.image_control_only(self.repository, head))

    def test_image_control_scope_requires_a_main_push_with_an_ancestor(self):
        baseline = self.init_history()
        image = self.commit("scripts/ci/select-image-services.py", "# image selector\n")
        later = self.commit("docs/README.md", "other work\n")
        for event, ref, before in (
            ("push", "refs/heads/main", ""),
            ("push", "refs/heads/main", "0" * 40),
            ("push", "refs/heads/main", later),
            ("push", "refs/heads/topic", baseline),
            ("push", "refs/tags/v1.0.0", baseline),
            ("schedule", "refs/heads/main", baseline),
            ("workflow_dispatch", "refs/heads/main", baseline),
        ):
            with self.subTest(event=event, ref=ref, before=before), patch.dict(os.environ, {
                "ADDP_CI_EVENT": event, "ADDP_CI_BEFORE": before, "GITHUB_REF": ref,
            }, clear=True):
                self.assertFalse(MODULE.image_control_only(self.repository, image))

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
