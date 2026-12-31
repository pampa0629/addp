#!/usr/bin/env python3

from __future__ import annotations

import importlib.util
import os
import runpy
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch


SCRIPT = Path(__file__).with_name("changed-gate.py")
SPEC = importlib.util.spec_from_file_location("changed_gate", SCRIPT)
MODULE = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
sys.modules[SPEC.name] = MODULE
SPEC.loader.exec_module(MODULE)


class ChangedGateTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        # On macOS use the same developer Git directly for the fixture suite.
        if sys.platform == "darwin" and shutil.which("git") == "/usr/bin/git":
            git = Path(subprocess.check_output(["/usr/bin/xcrun", "--find", "git"], text=True).strip())
            if git.is_file():
                tools = cls.enterClassContext(tempfile.TemporaryDirectory())
                (Path(tools) / "git").symlink_to(git)
                cls.enterClassContext(patch.dict(os.environ, PATH=tools + os.pathsep + os.environ["PATH"]))

        seed = tempfile.TemporaryDirectory()
        cls.addClassCleanup(seed.cleanup)
        cls.seed = Path(seed.name)
        subprocess.run(["git", "init", "-q"], cwd=cls.seed, check=True)
        files = {
            "ontology/backend/internal/platform/baseline.review.json": '{"sources":[{"path":"docs/other.md"}]}',
            "common/go.mod": "module github.com/addp/common\n",
            "sample/backend/go.mod": (
                "module example.com/sample\nrequire github.com/addp/common v0.0.0\n"
            ),
            "sample/frontend/package.json": (
                '{"dependencies":{"@addp/common-frontend":"file:../../common-frontend"}}\n'
            ),
            "other/frontend/package.json": "{}\n",
            "alias/frontend/package.json": "{}\n",
            "alias/frontend/vite.config.js": (
                "resolve(__dirname, '../../common-frontend/basic/src')\n"
            ),
            "common-python/pyproject.toml": "[project]\nname='common-python'\n",
            "agent/backend/requirements.txt": "-e ../../common-python\n",
            "agent/frontend/package.json": "{}\n",
            "scripts/build/build-images.sh": "local services=(\n  system-backend:system/backend\n  sample-backend:sample/backend\n)\n",
            "Makefile": (
                "test-platform:\n\t@true\n"
                "test-sample-frontend:\n\t@true\n"
                "test-other-frontend:\n\t@true\n"
                "test-agent-eval: test-agent-frontend\n\t@true\n"
                "test-agent-frontend:\n\t@true\n"
                "test-common-python:\n\t@true\n"
            ),
        }
        for relative_path, content in files.items():
            path = cls.seed / relative_path
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(content, encoding="utf-8")
        subprocess.run(["git", "add", "."], cwd=cls.seed, check=True)
        subprocess.run(
            ["git", "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-qm", "fixture"],
            cwd=cls.seed,
            check=True,
        )

    def setUp(self) -> None:
        # Copy the index, refs and working files together. No test writes to the seed.
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.repository = Path(work.name).resolve() / "repo"
        shutil.copytree(self.seed, self.repository)

        # Many cases exercise PR, push and schedule against one checkout.
        # Reuse the selector module within one test, never the selected paths.
        selector = SCRIPT.resolve().parents[1] / "ci/select-module-gate.py"
        source = namespace = None

        def load(path):
            nonlocal source, namespace
            if Path(path).resolve() != selector:
                return runpy.run_path(path)
            current = selector.read_bytes()
            if current != source:
                namespace = runpy.run_path(path)
                source = current
            return namespace.copy()

        self.enterContext(patch.object(MODULE, "runpy", SimpleNamespace(run_path=load)))

    def test_selector_fixture_reuses_source_but_not_mutated_namespace(self):
        path = SCRIPT.resolve().parents[1] / "ci/select-module-gate.py"
        with patch.object(runpy, "run_path", wraps=runpy.run_path) as load:
            first = MODULE.runpy.run_path(path)
            first.pop("select_module")
            self.assertIn("select_module", MODULE.runpy.run_path(path))
            load.assert_called_once()

    def commit_makefile(self, source):
        (self.repository / "Makefile").write_text(source)
        subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                        "commit", "-qm", "make inputs", "--", "Makefile"], cwd=self.repository, check=True)
        return subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()

    def test_oceanbase_runner_keeps_direct_tests_and_isolates_only_its_make_addition(self):
        cluster = "test-platform-oceanbase-cluster-runner"
        vm = "test-platform-oceanbase-local-vm-runner"
        before = (f"test-common-oceanbase:\n\t@true\n\n.PHONY: test-platform-oceanbase-cluster {cluster}\n"
                  f"{cluster}:\n\t@python3 -m unittest scripts/test/platform-oceanbase-cluster_test.py\n\n"
                  f"test-platform-checks:\n\t@$(MAKE) {cluster}\n")
        block = (f"{vm}: ## offline checks\n"
                 "\t@bash -n scripts/test/platform-oceanbase-local-vm.sh\n"
                 "\t@bash -n scripts/test/platform-oceanbase-local-vm-package.sh\n"
                 "\t@python3 -m unittest scripts/test/platform-oceanbase-local-vm_test.py\n\n")
        after = before.replace(cluster + "\n", cluster + " " + vm + "\n").replace(
            "test-platform-checks:", block + "test-platform-checks:")
        base = self.commit_makefile(before)
        script = "scripts/test/platform-oceanbase-local-vm.sh"
        (self.repository / script).parent.mkdir(parents=True)
        (self.repository / script).write_text("exit 0\n")
        subprocess.run(["git", "add", script], cwd=self.repository, check=True)
        self.commit_makefile(after)
        subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                        "commit", "-qm", "VM script"], cwd=self.repository, check=True)
        head = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()
        self.assertEqual([script], MODULE.runtime_paths_between(self.repository, base, head))
        self.assertIn("Makefile", MODULE.module_paths_between(self.repository, base, head, ("Makefile",)))
        output = self.repository / ".git/selection"
        for event in ("pull_request", "push"):
            output.write_text("")
            env = dict(ADDP_CI_EVENT=event, ADDP_CI_HEAD=head, ADDP_CI_PR_BASE=base,
                       ADDP_CI_BEFORE=base, GITHUB_OUTPUT=str(output))
            MODULE.select_platform_scope(self.repository, env)
            MODULE.select_go_workspace(self.repository, env)
            MODULE.select_runtime_jobs(self.repository, env)
            selected = output.read_text().splitlines()
            self.assertIn("platform_checks=build-registration", selected)
            self.assertIn("go=false", selected)
            self.assertIn("geopython_workflow=false", selected)
            self.assertNotIn("=true", output.read_text())
        command = [sys.executable, str(SCRIPT), "--repository", str(self.repository), "--base-ref", base]
        plan = subprocess.check_output(command + ["--dry-run"], text=True)
        self.assertIn(f"test-build-registration {cluster} {vm}", plan)
        self.assertFalse(MODULE.oceanbase_runner_only(self.repository, [script, "sample/backend/api.go"], base, head))
        for unsafe in (after + "SHELL := /bin/false\n", after + "test-go: " + vm + "\n",
                       after.replace("@bash -n", "@true"), after.replace("@python3", "@-python3")):
            self.assertFalse(MODULE.scoped_make_changes(self.repository, base, self.commit_makefile(unsafe)))
        output.write_text("")
        MODULE.select_platform_scope(self.repository, env | {"ADDP_CI_BEFORE": "0" * 40})
        self.assertIn("platform_checks=full", output.read_text())

    def test_oceanbase_cluster_gate_registration_avoids_unrelated_platform_jobs(self):
        cluster = "test-platform-oceanbase-cluster-runner"
        vm = "test-platform-oceanbase-local-vm-runner"
        before_make = (f"test-common-oceanbase:\n\t@true\n\n.PHONY: test-platform-oceanbase-cluster {cluster}\n"
                       f"{cluster}:\n\t@python3 -m unittest scripts/test/platform-oceanbase-cluster_test.py\n\n"
                       f"test-platform-checks:\n\t@$(MAKE) {cluster}\n")
        after_make = (f"test-common-oceanbase:\n\t@true\n\n.PHONY: test-platform-oceanbase-cluster {cluster} {vm}\n"
                      f"{cluster}:\n\t@python3 -m unittest scripts/test/platform-oceanbase-cluster_test.py\n\n"
                      f"{vm}: ## offline checks\n\t@bash -n scripts/test/platform-oceanbase-local-vm.sh\n"
                      f"\t@bash -n scripts/test/platform-oceanbase-local-vm-package.sh\n"
                      f"\t@python3 -m unittest scripts/test/platform-oceanbase-local-vm_test.py\n\n"
                      f"test-platform-checks:\n\t@$(MAKE) {cluster} {vm}\n")
        base_workflow = self.repository / ".github/workflows/release-and-t2-gates.yml"
        base_workflow.parent.mkdir(parents=True, exist_ok=True)
        base_workflow.write_text("jobs:\n  selection:\n    outputs:\n")
        paths = {
            "docs/spec/testing/CI作业选择与专项预算.md": "# CI\n",
            "meta/backend/internal/service/catalog_feed_concurrency_test.go": "package service\n",
            "scripts/ci/check-t2-ci-registration_test.py": "# registration\n",
            "scripts/ci/select-module-gate_test.py": "# selector\n",
            "scripts/test/common-oceanbase-cluster-gate.sh": "#!/usr/bin/env bash\n",
            "scripts/test/platform-oceanbase-cluster.sh": "#!/usr/bin/env bash\n",
            "scripts/test/platform-oceanbase-cluster_test.py": "# runner\n",
        }
        for relative, content in paths.items():
            target = self.repository / relative
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text(content)
        base = self.commit_makefile(before_make)
        subprocess.run(["git", "add", ".github/workflows/release-and-t2-gates.yml", *paths],
                       cwd=self.repository, check=True)
        subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                        "commit", "-qm", "OceanBase gate base"], cwd=self.repository, check=True)

        self.commit_makefile(after_make)
        additions = (
            "      oceanbase_cluster: ${{ steps.oceanbase_cluster.outputs.run }}\n"
            "      - name: Select OceanBase three-node Common and Meta inputs\n"
            "  common-oceanbase-cluster:\n"
            "    name: Common and Meta OceanBase three-node concurrency (dedicated runner)\n"
            "    runs-on: [linux, oceanbase-3node]\n"
            "        run: make test-common-oceanbase-cluster\n"
        )
        base_workflow.write_text(base_workflow.read_text() + additions)
        (self.repository / "meta/backend/internal/service/catalog_feed_concurrency_test.go").write_text(
            "package service\n\n// TestCatalogFeedConcurrentAppend\n"
        )
        (self.repository / "scripts/test/platform-oceanbase-cluster.sh").write_text(
            "#!/usr/bin/env bash\n-test.run '^TestCatalogFeedConcurrentAppend$'\n"
        )
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                        "commit", "-qm", "OceanBase gate registration"], cwd=self.repository, check=True)
        head = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()
        files = MODULE.changed_files_between(self.repository, base, head)
        self.assertTrue(MODULE.oceanbase_cluster_gate_only(self.repository, files, base, head))
        output = self.repository / ".git/scope"
        output.write_text("")
        MODULE.select_platform_scope(self.repository, {
            "ADDP_CI_EVENT": "pull_request", "GITHUB_REF": "refs/pull/1/head",
            "ADDP_CI_HEAD": head, "ADDP_CI_PR_BASE": base, "GITHUB_OUTPUT": str(output),
        })
        self.assertIn("platform_checks=build-registration", output.read_text())
        plan = subprocess.check_output([
            sys.executable, str(SCRIPT), "--repository", str(self.repository),
            "--base-ref", base, "--dry-run",
        ], text=True)
        self.assertIn(
            "OceanBase T0: make test-python-ci-registration test-build-registration "
            "test-platform-oceanbase-cluster-runner",
            plan,
        )
        self.assertNotIn("==> platform T0: make test-platform", plan)
        self.assertNotIn("frontend T1/T3", plan)

        base_workflow.write_text(base_workflow.read_text().replace(
            "    runs-on: [linux, oceanbase-3node]\n", "    runs-on: [ubuntu-latest]\n"))
        subprocess.run(["git", "add", str(base_workflow.relative_to(self.repository))],
                       cwd=self.repository, check=True)
        subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                        "commit", "-qm", "unrelated workflow change"], cwd=self.repository, check=True)
        changed = MODULE.changed_files_between(self.repository, head, "HEAD")
        self.assertFalse(MODULE.oceanbase_cluster_gate_only(self.repository, changed, head, "HEAD"))

    def test_oceanbase_common_cluster_gate_isolated_from_image_build(self):
        cluster = "test-platform-oceanbase-cluster-runner"
        before = (".PHONY: test-common-oceanbase test-common-opengauss\n\n"
                  "test-common-oceanbase:\n\t@bash scripts/test/common-oceanbase-gate.sh\n\n"
                  f"test-platform-oceanbase-cluster-runner:\n"
                  "\t@bash -n scripts/test/platform-oceanbase-cluster.sh\n"
                  "\t@python3 -m unittest scripts/test/platform-oceanbase-cluster_test.py\n\n"
                  f"test-platform-checks:\n\t@$(MAKE) {cluster}\n")
        after = before.replace(
            "test-platform-oceanbase-cluster-runner:\n"
            "\t@bash -n scripts/test/platform-oceanbase-cluster.sh\n",
            "test-common-oceanbase-cluster: ## dedicated gate\n"
            "\t@bash scripts/test/common-oceanbase-cluster-gate.sh\n\n"
            "test-platform-oceanbase-cluster-runner:\n"
            "\t@bash -n scripts/test/platform-oceanbase-cluster.sh\n"
            "\t@bash -n scripts/test/common-oceanbase-cluster-gate.sh\n"
            "\t@set +e; ADDP_OCEANBASE_3NODE_RUNNER=0 bash scripts/test/common-oceanbase-cluster-gate.sh >/dev/null 2>&1; test $$? -eq 2\n",
        )
        after = after.replace(
            ".PHONY: test-common-oceanbase test-common-opengauss",
            ".PHONY: test-common-oceanbase test-common-oceanbase-cluster test-common-opengauss", 1,
        )
        base = self.commit_makefile(before)
        head = self.commit_makefile(after)
        self.assertEqual({"test-platform-oceanbase-local-vm-runner", "test-platform-checks"},
                         MODULE.scoped_make_changes(self.repository, base, head))

    def test_oceanbase_runner_maintenance_only_accepts_workspace_cleanup(self):
        workflow = self.repository / ".github/workflows/release-and-t2-gates.yml"
        workflow.parent.mkdir(parents=True, exist_ok=True)
        workflow.write_text(
            "jobs:\n  common-oceanbase-cluster:\n"
            "    steps:\n      - run: |\n"
            "          rm -rf \"$GITHUB_WORKSPACE\"\n"
            "  common-tidb:\n",
            encoding="utf-8",
        )
        self.commit_makefile("test-platform-checks:\n\t@true\n")
        subprocess.run(["git", "add", str(workflow.relative_to(self.repository))], cwd=self.repository, check=True)
        subprocess.run(
            ["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
             "commit", "-qm", "runner workflow base"],
            cwd=self.repository, check=True,
        )
        base = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()
        (self.repository / "scripts/ci/check-t2-ci-registration_test.py").parent.mkdir(
            parents=True, exist_ok=True,
        )
        (self.repository / "scripts/ci/check-t2-ci-registration_test.py").write_text(
            "def test_oceanbase_dedicated_runner_removes_stale_workspace_as_root():\n    pass\n",
            encoding="utf-8",
        )
        workflow.write_text(
            workflow.read_text(encoding="utf-8").replace(
                '          rm -rf "$GITHUB_WORKSPACE"\n',
                '          cd /\n          sudo -n rm -rf -- "$GITHUB_WORKSPACE"\n',
            ),
            encoding="utf-8",
        )
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        subprocess.run(
            ["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
             "commit", "-qm", "runner cleanup"],
            cwd=self.repository, check=True,
        )
        head = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()
        files = MODULE.changed_files_between(self.repository, base, head)
        self.assertTrue(MODULE.oceanbase_runner_maintenance_only(self.repository, files, base, head))

        workflow.write_text(
            workflow.read_text(encoding="utf-8").replace(
                "    steps:\n", "    timeout-minutes: 120\n    steps:\n", 1,
            ),
            encoding="utf-8",
        )
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        subprocess.run(
            ["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
             "commit", "-qm", "unrelated workflow"],
            cwd=self.repository, check=True,
        )
        unrelated = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()
        self.assertFalse(MODULE.oceanbase_runner_maintenance_only(
            self.repository, MODULE.changed_files_between(self.repository, base, unrelated), base, unrelated,
        ))

    def test_platform_ownership_checks_run_first_without_changing_product_inputs(self):
        current = (SCRIPT.parents[2] / "Makefile").read_text()
        header = "test-platform-checks:\n"
        guards = "\t@$(MAKE) test-execution-fixtures\n\t@$(MAKE) test-projection-store-ownership\n"
        self.assertIn(header + guards, current)
        self.assertEqual(current.count(guards), 1)
        later = "\t@$(MAKE) test-authorization\n"
        old = current.replace(header + guards, header).replace(later, guards + later, 1)
        base = self.commit_makefile(old)
        head = self.commit_makefile(current)
        self.assertEqual({"test-platform-checks"}, MODULE.scoped_make_changes(self.repository, base, head))
        output = self.repository / ".git" / "scope"
        inputs = ["Makefile", "scripts/test/changed-gate.py", "scripts/test/changed-gate_test.py"]
        def targets(event, files, revision):
            output.write_text("")
            with patch.object(MODULE, "changed_files_between", return_value=files):
                MODULE.select_platform_scope(self.repository, {
                    "ADDP_CI_PR_BASE": base, "ADDP_CI_BEFORE": base, "ADDP_CI_HEAD": revision,
                    "ADDP_CI_EVENT": event, "GITHUB_OUTPUT": str(output), "GITHUB_REF": "refs/pull/1/head",
                })
            fields = dict(line.split("=", 1) for line in output.read_text().splitlines())
            self.assertEqual("full", fields["platform_checks"])
            return set(fields.get("online_targets", "").split())

        for event in ("pull_request", "push"):
            self.assertEqual({"test-online-registration-unit", "test-online-dispatcher-unit",
                              "test-redis-core-online-runner", "test-notebook-storage-online-runner",
                              "test-workflow-runtime-health-online-runner"}, targets(event, inputs, head))
            self.assertFalse(targets(event, inputs + ["system/backend/main.go"], head))
        altered = current.replace("$${PLATFORM_ONLINE_TARGETS:-test-online-runner}", "test-online-runner")
        self.assertFalse(targets("pull_request", inputs, self.commit_makefile(altered)))
        for extra in (current.replace("ADDP_PLATFORM_PREPARED", "OTHER_FLAG"),
                      current + "SHELL := /bin/false\n", current.replace(guards, ""),
                      current.replace(guards, guards * 2), current + header + "\t@true\n"):
            self.assertFalse(MODULE.scoped_make_changes(self.repository, base, self.commit_makefile(extra)))

    def test_swagger_target_parameter_is_a_platform_only_make_change(self):
        current = (SCRIPT.parents[2] / "Makefile").read_text()
        before_line = "\t@bash scripts/swagger/check-route-coverage.sh all\n"
        after_line = "\t@bash scripts/swagger/check-route-coverage.sh $${ADDP_SWAGGER_TARGETS:-all}\n"
        self.assertIn(after_line, current)
        before = current.replace(after_line, before_line)
        base = self.commit_makefile(before)
        head = self.commit_makefile(current)
        self.assertEqual({"test-swagger"}, MODULE.scoped_make_changes(self.repository, base, head))

    def test_platform_recipes_follow_consuming_targets(self):
        before = (self.repository / "Makefile").read_text() + (
            "test-platform-checks:\n\t@$(MAKE) test-dev-lifecycle test-online-runner -j1\n"
            "test-go:\n\t@true\n"
            "test-transfer-cdc-source-guard:\n\t@true\n"
        )
        after = before.replace("test-online-runner", "$${PLATFORM_ONLINE_TARGETS:-test-online-runner}")
        base = self.commit_makefile(before)
        head = self.commit_makefile(after)
        self.assertEqual({"test-platform-checks"}, MODULE.scoped_make_changes(self.repository, base, head))

        def selected(base, head):
            output = self.repository / ".git" / "selection"
            output.write_text("")
            MODULE.select_go_workspace(self.repository, {
                "ADDP_CI_EVENT": "pull_request", "ADDP_CI_HEAD": head, "ADDP_CI_PR_BASE": base,
                "GITHUB_REF": "refs/pull/1/head", "GITHUB_OUTPUT": str(output),
            })
            return output.read_text().splitlines()

        self.assertEqual(["go=false", "cdc=false"], selected(base, head))
        self.assertEqual(["go=true", "cdc=true"], selected(base, self.commit_makefile(after + "SHELL := /bin/bash\n")))
        for extra in ("test-platform-checks: extra\n", "test-platform-checks:\n\t@true\n"):
            self.assertFalse(MODULE.scoped_make_changes(self.repository, base, self.commit_makefile(after + extra)))
        dependency = "test-go: test-platform-checks"
        base = self.commit_makefile(before.replace("test-go:", dependency))
        head = self.commit_makefile(after.replace("test-go:", dependency))
        self.assertEqual(["go=true", "cdc=false"], selected(base, head))

        # A real source change must still select CDC alongside the recipe edit.
        probe = self.repository / "transfer/connect/test/SourceLeaseProbe.java"
        probe.parent.mkdir(parents=True)
        probe.write_text("class SourceLeaseProbe {}")
        subprocess.run(["git", "add", str(probe)], cwd=self.repository, check=True)
        subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                        "commit", "-qm", "CDC probe"], cwd=self.repository, check=True)
        self.assertEqual(["go=true", "cdc=true"], selected(base, "HEAD"))

    def test_release_test_recipes_keep_platform_and_mixed_inputs(self):
        source = (SCRIPT.parents[2] / "Makefile").read_text()
        base = self.commit_makefile(source)
        command = "\t@python3 scripts/test/site-watch_test.py\n"
        for target in ("test-k3s-pilot", "test-compose-release", "test-k3s-release"):
            with self.subTest(target=target):
                pos = source.index("\n", source.index("\n"+target+":") + 1)
                pos = source.index("\n", pos + 1) + 1
                amended = source[:pos] + command + source[pos:]
                head = self.commit_makefile(amended)
                changes = MODULE.scoped_make_changes(self.repository, base, head)
                self.assertEqual(changes, {target})
                self.assertTrue(MODULE.make_targets_read_changes(self.repository, ("test-platform",), changes))
                self.assertEqual([], MODULE.runtime_paths_between(self.repository, base, head))
                self.assertEqual(["Makefile"], MODULE.module_paths_between(self.repository, base, head, ("Makefile",)))
                self.assertEqual(["sample/backend/app.go"], MODULE.module_paths_between(
                    self.repository, base, head, original=["Makefile", "sample/backend/app.go"]))
        for unsafe in (amended + "SHELL := /bin/bash\n", amended.replace("--help >", "--help -v >"),
                       amended.replace(command, command.rstrip() + " && echo done\n"),
                       amended.replace("test-k3s-release:", "test-k3s-release: another"),
                       amended + "test-go: test-k3s-release\n"):
            self.assertIn("Makefile", MODULE.runtime_paths_between(
                self.repository, base, self.commit_makefile(unsafe)))
        # A second consumer in both revisions also invalidates isolation.
        extra = "\ntest-go: test-k3s-release\n"
        base = self.commit_makefile(source + extra)
        self.assertFalse(MODULE.scoped_make_changes(self.repository, base, self.commit_makefile(amended + extra)))

    def test_standalone_make_arguments_belong_to_one_test_target(self):
        repository = self.repository
        makefile = repository / "Makefile"
        before = makefile.read_text() + (
            "test-common-iceberg-rest:\n\t@bash scripts/test/common-iceberg-rest-gate.sh\n"
            "test-integration: test-common-iceberg-rest\n\t@true\n"
        )

        base = self.commit_makefile(before)
        after = before.replace("test-common-iceberg-rest:", "ICEBERG_TEST_ARGS ?=\n"
                              "test-common-iceberg-rest:").replace("common-iceberg-rest-gate.sh\n",
                                                                 "common-iceberg-rest-gate.sh $(ICEBERG_TEST_ARGS)\n")
        head = self.commit_makefile(after)
        changed = MODULE.scoped_make_changes(repository, base, head)
        self.assertEqual(frozenset({"test-common-iceberg-rest"}), changed)
        self.assertTrue(MODULE.make_targets_read_changes(repository, ("test-integration",), changed))
        self.assertFalse(MODULE.make_targets_read_changes(repository, ("test-sample-frontend",), changed))
        for source in (after + "build: test-common-iceberg-rest\n",
                       after.replace("ICEBERG_TEST_ARGS ?=", "ICEBERG_TEST_ARGS ?= --unsafe-default"),
                       after + "test-common-iceberg-rest: test-other-frontend\n"):
            self.assertFalse(MODULE.scoped_make_changes(repository, base, self.commit_makefile(source)))

    def test_raster_permission_helper_keeps_execution_and_excludes_unrelated_builds(self):
        current = (SCRIPT.parents[2] / "Makefile").read_text()
        owner = "test-raster-viewshed-preparation"
        case = "RasterHostedSourcePreparation/raster-viewshed-persistence"
        helper = next(line for line in current.splitlines() if line.startswith("override raster_source_subtest = "))
        before = (
            f"test-execution-online-ci-runner: test-raster-focal-neighborhood-preparation {owner}\n"
            f"{owner}:\n\t@bash -n scripts/test/online-hosted-raster-viewshed-gate.sh\n"
            f"\t@cd system/backend && GOWORK=off go test ./cmd/online-test-fixture -run '{case}' -count=1\n"
        )
        after = helper + "\n\n" + before[:before.index("\t@cd")] + f"\t@$(call raster_source_subtest,{case})\n"
        base = self.commit_makefile(before)
        head = self.commit_makefile(after)
        changes = MODULE.scoped_make_changes(self.repository, base, head)
        self.assertEqual({owner}, changes)
        self.assertTrue(MODULE.make_targets_read_changes(self.repository, ("test-execution-online-ci-runner",), changes))
        self.assertFalse(MODULE.make_targets_read_changes(self.repository, ("build-images",), changes))
        output = self.repository / ".git" / "scope"
        for event, checks in (("pull_request", "selector"), ("push", "selector"), ("schedule", "full")):
            with self.subTest(event=event):
                output.write_text("")
                MODULE.select_platform_scope(self.repository, {
                    "ADDP_CI_PR_BASE": base, "ADDP_CI_BEFORE": base, "ADDP_CI_HEAD": head,
                    "GITHUB_OUTPUT": str(output), "ADDP_CI_EVENT": event,
                })
                self.assertIn("platform_checks=" + checks + "\n", output.read_text())
                if checks == "selector":
                    self.assertIn("selector_suite=all\n", output.read_text())
        for other in ("common/main.go", ".github/workflows/platform-ci.yml", "unknown"):
            self.assertFalse(MODULE.selector_checks_only(self.repository, base, head, ["Makefile", other]))
        for missing in ("test-raster-focal-neighborhood-preparation", owner):
            old = self.commit_makefile(before.replace(missing, "", 1))
            new = self.commit_makefile(after.replace(missing, "", 1))
            self.assertFalse(MODULE.selector_checks_only(self.repository, old, new, ["Makefile"]))
        for mixed in (after + "SHELL := /bin/bash\n", after + "build: " + owner + "\n",
                      after.replace(case, "RasterHostedSourcePreparation/raster-other"),
                      after + "build:\n\t@$(call raster_source_subtest,other)\n",
                      after.replace("go test", "go build"), after.replace("bash -n", "bash")):
            self.assertFalse(MODULE.scoped_make_changes(self.repository, base, self.commit_makefile(mixed)))

    def test_shared_online_units_cannot_mask_a_build_edit(self):
        go = "\t@cd system/backend && GOWORK=off go test ./cmd/online-test-fixture\n"
        engine = "\t@python3 -m unittest scripts/test/online-engine-registration_test.py\n"
        before = "build:\n\t@true\ntest-online-runner:\n" + go + engine
        base = self.commit_makefile(before)
        after = ("build:\n\t@true\ntest-online-runner: test-online-core-runner test-raster-source-permissions-unit\n"
                 "test-online-core-runner: test-online-go-fixture-unit test-online-engine-registration-unit\n"
                 "test-online-go-fixture-unit:\n" + go + "test-online-engine-registration-unit:\n" + engine
                 + "test-raster-source-permissions-unit:\n" + go)
        changes = MODULE.scoped_make_changes(self.repository, base, self.commit_makefile(after))
        self.assertIn("test-online-runner", changes)
        for variant in (after.replace("@true", "@false"), after + "SHELL := /bin/bash\n",
                        after.replace("build:", "build: test-online-runner"), after.replace(engine, ""),
                        after.replace(go, "\t@go build ./cmd/online-test-fixture\n", 1)):
            self.assertFalse(MODULE.scoped_make_changes(self.repository, base, self.commit_makefile(variant)))

    def test_shared_online_plan_preserves_non_duplicate_tests_and_build_inputs(self):
        core = "test-online-core-runner"
        shared = "test-online-shared-unit"
        fixture = "\t@python3 -m unittest scripts/test/online-security-owner-fixture_test.py\n"
        kept = "\t@python3 -m unittest scripts/test/redis-consumer-flow-online_test.py\n"
        prefix = "build:\n\t@true\n" + core + ": test-security-online-runner"
        base = self.commit_makefile(prefix + "\n" + kept + fixture +
                                    "\t@python3 -m unittest scripts/test/online-preflight_test.py\n")
        after = prefix + " " + shared + "\n" + kept + "\n.PHONY: " + shared + "\n" + shared + ":\n" + fixture
        self.assertEqual(MODULE.scoped_make_changes(self.repository, base, self.commit_makefile(after)), {core, shared})
        for unsafe in (after.replace("build:", "build: " + core), after.replace("true", "false"),
                       after.replace(fixture, ""), after.replace("security-owner", "other"),
                       after.replace("test-security-online-runner", "test-unknown"), after + "export FLAGS=1\n"):
            self.assertFalse(MODULE.scoped_make_changes(self.repository, base, self.commit_makefile(unsafe)))

    def test_capacity_sharing_keeps_non_platform_make_changes_visible(self):
        capacity = "test-vector-topology-capacity-runner"
        lifecycle = "test-dev-lifecycle $${PLATFORM_ONLINE_TARGETS:-test-online-runner}"
        plan = f"\t@$(MAKE) {lifecycle} -j1"
        check = '\t@python3 scripts/ci/check-python-ci-registration.py --repository "$(CURDIR)"\n'
        shared = " scripts/test/online-engine-registration_test.py scripts/test/online-gate_test.py"
        tests = " scripts.ci.check-online-ci-registration_test.OnlineCIRegistrationTest.test_capacity_requires_full_scene"
        old = (f"test-platform-checks:\n{plan}\n\t@$(MAKE) {capacity}\n\t@$(MAKE) test-t2-ci-registration\n\n"
               f"{capacity}: ## capacity\n\t@python3 -m unittest{shared}{tests}\n"
               "\t@cd system/backend && GOWORK=off go test ./cmd/online-test-fixture\n" + check +
               "test-online-dispatcher-unit:\ntest-online-engine-registration-unit:\ntest-online-go-fixture-unit:\n")
        new = old.replace(f"\t@$(MAKE) {capacity}\n", "").replace(
            plan, f"\t@$(MAKE) {capacity} {lifecycle} -j1 $(if $(filter success,$(PLATFORM_PREFLIGHT)),-o test-gate-selection-unit)")
        new = new.replace(": ## capacity", ": test-online-dispatcher-unit test-online-engine-registration-unit"
                          " test-online-go-fixture-unit ## capacity").replace(shared, "").replace(
                              "\t@cd system/backend && GOWORK=off go test ./cmd/online-test-fixture\n", "")
        base = self.commit_makefile(old)
        self.assertEqual(MODULE.scoped_make_changes(self.repository, base, self.commit_makefile(new)),
                         {"test-platform-checks", capacity})
        for unsafe in (new + "SHELL := /bin/false\n", new.replace("$(PLATFORM_PREFLIGHT)", "success"),
                       new.replace(check, ""), new.replace(" test-online-go-fixture-unit ##", " ##")):
            self.assertFalse(MODULE.scoped_make_changes(self.repository, base, self.commit_makefile(unsafe)))

    def test_platform_reuses_only_successful_selection_preflight(self):
        root = SCRIPT.parents[2]
        capacity = "test-vector-topology-capacity-runner"
        def check_shared(plan):
            for unit in ("online-gate", "online-engine-registration", "vector-topology-capacity"):
                self.assertEqual(plan.count(f"scripts/test/{unit}_test.py"), 1, unit)
            self.assertEqual(plan.splitlines().count("cd system/backend && GOWORK=off go test -v ./cmd/online-test-fixture"), 1)
            self.assertIn("test_capacity_requires_full_scene_resource_profile_and_owner_regressions", plan)

        standalone = subprocess.check_output(["make", "--no-print-directory", "-n", capacity], cwd=root, text=True)
        check_shared(standalone)
        for outcome in ("success", "", "skipped", "failure", "cancelled"):
            with self.subTest(outcome=outcome):
                plan = subprocess.check_output(
                    ["make", "--no-print-directory", "-n", "test-platform-checks"], cwd=root, text=True,
                    env={**os.environ, "PLATFORM_PREFLIGHT": outcome, "PLATFORM_ONLINE_TARGETS": "test-online-core-runner"})
                self.assertEqual(plan.count("scripts/test/changed-gate_test.py"), int(outcome != "success"))
                self.assertEqual(plan.count("scripts/ci/check-online-ci-registration_test.py"), 1)
                check_shared(plan)

    def test_full_online_retains_the_shared_suites_once(self):
        for target in ("test-online-runner", "test-online-core-runner"):
            plan = subprocess.check_output(["make", "--no-print-directory", "-n", target],
                                           cwd=SCRIPT.parents[2], text=True)
            for name in ("online-preflight", "online-hosted-public-origin-gate", "compose-public-origin-online",
                         "online-hosted-metric-gate", "online-security-owner-fixture", "changed-gate",
                         "manager-orc-online", "quality-dynamic-binding-online", "redis-consumer-flow-online"):
                self.assertEqual(plan.count(f"scripts/test/{name}_test.py"), 1, (target, name))

    def test_extracting_identical_raster_tests_preserves_both_consumers_only(self):
        shared = "test-raster-contour-fixture-unit"
        tests = "scripts/test/contour_test.py scripts/test/fixture_test.py"
        owners = ("test-raster-online-runner", "test-vector-topology-online-runner")
        before = "test-online-runner: " + " ".join(owners) + "\n"
        after = before + f".PHONY: {shared}\n{shared}:\n\t@python3 -m unittest {tests}\n\n"
        for owner in owners:
            command = f"\t@python3 -m unittest scripts/test/{owner}_test.py"
            before += f"{owner}: syntax\n{command} {tests}\n"
            after += f"{owner}: syntax {shared}\n{command}\n"
        base = self.commit_makefile(before)
        head = self.commit_makefile(after)
        changes = MODULE.scoped_make_changes(self.repository, base, head)
        self.assertEqual({shared, *owners}, changes)
        output = self.repository / ".git" / "scope"
        for event in ("pull_request", "push"):
            output.write_text("")
            MODULE.select_platform_scope(self.repository, {
                "ADDP_CI_PR_BASE": base, "ADDP_CI_BEFORE": base, "ADDP_CI_HEAD": head,
                "GITHUB_OUTPUT": str(output), "ADDP_CI_EVENT": event,
            })
            fields = dict(line.split("=", 1) for line in output.read_text().splitlines())
            self.assertTrue({*owners, "test-online-registration-unit"} <= set(fields["online_targets"].split()))
        self.assertTrue(MODULE.make_targets_read_changes(self.repository, ("test-online-runner",), changes))
        self.assertFalse(MODULE.make_targets_read_changes(self.repository, ("build-images",), changes))
        for unsafe in (after.replace("syntax " + shared, "syntax", 1),
                       after.replace(tests, tests + " scripts/test/extra_test.py"),
                       after + "build-images: " + shared + "\n", after + "export FLAGS=1\n"):
            self.assertFalse(MODULE.scoped_make_changes(self.repository, base, self.commit_makefile(unsafe)))

    def test_extracted_readme_check_changes_only_its_make_targets(self):
        makefile = self.repository / "Makefile"
        assertion = "\t@grep -Fq 'bash scripts/start.sh -kingbase' business/README.md\n"
        owner = "test-business-config:"
        before = makefile.read_text() + owner + "\n\t@true\n" + assertion
        after = before.replace(assertion, "").replace(
            owner, ".PHONY: test-business-readme\n"
            "test-business-readme:\n" + assertion + "\n" + owner + " test-business-readme",
        )

        base = self.commit_makefile(before)
        changed = MODULE.scoped_make_changes(self.repository, base, self.commit_makefile(after))
        self.assertEqual({"test-business-config", "test-business-readme"}, changed)
        self.assertFalse(MODULE.make_targets_read_changes(self.repository, ("test-common-spark-federation",), changed))
        self.assertFalse(MODULE.scoped_make_changes(self.repository, base, self.commit_makefile(after + "SHELL := /bin/bash\n")))
        self.assertFalse(MODULE.scoped_make_changes(self.repository, base, self.commit_makefile(after.replace("-kingbase", "-oracle"))))

    def test_go_and_cdc_jobs_use_independent_inputs(self):
        def outputs(path, *, remove=False):
            base = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()
            candidate = self.repository / path
            candidate.parent.mkdir(parents=True, exist_ok=True)
            if remove:
                candidate.unlink()
            else:
                candidate.write_text("fixture")
            subprocess.run(["git", "add", "-A"], cwd=self.repository, check=True)
            subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                            "commit", "-qm", "job inputs"], cwd=self.repository, check=True)
            with tempfile.TemporaryDirectory() as tmp:
                output = Path(tmp) / "output"
                MODULE.select_go_workspace(self.repository, {
                    "ADDP_CI_EVENT": "push", "ADDP_CI_HEAD": "HEAD", "ADDP_CI_BEFORE": base,
                    "GITHUB_OUTPUT": str(output),
                })
                return output.read_text().splitlines()

        self.assertEqual(["go=false", "cdc=false"],
                         outputs("console/frontend/e2e/online/compose-public-origin.spec.js"))
        self.assertEqual(["go=false", "cdc=false"], outputs("docs/spec/testing/CI与交付规范.md"))
        for path in ("docs/spec/addp内置数据类型与文件格式规范.md", "docs/spec/builtin-formats/raster.md",
                     "docs/concepts/addp数据类型和格式体系图.md"):
            self.assertEqual(["go=true", "cdc=false"], outputs(path))
        self.assertEqual(["go=false", "cdc=true"], outputs("transfer/connect/test/SourceLeaseProbe.java"))
        self.assertEqual(["go=true", "cdc=false"], outputs("sample/backend/testdata/config.json"))
        self.assertEqual(["go=true", "cdc=false"], outputs("sample/backend/go.mod", remove=True))
        self.assertEqual(["go=true", "cdc=false"], outputs("monolith/go.mod"))
        self.assertEqual(["go=false", "cdc=false"], outputs("monolith/Dockerfile.prebuilt"))
        self.assertEqual(["go=false", "cdc=false"], outputs("monolith/deployment.py"))
        self.assertEqual(["go=true", "cdc=false"], outputs("monolith/cmd/server/testdata/fixture.json"))
        self.assertEqual(["go=true", "cdc=false"], outputs("monolith/cmd/server/main.go"))

    def test_main_pr_runtime_evidence_only_covers_the_named_runtime(self):
        output = self.repository / ".git" / "selection"
        base = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()
        for name in ("ai-workflow", "math-workflow"):
            path = self.repository / "engines" / name / "test.py"
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("fixture")
        subprocess.run(["git", "add", "engines"], cwd=self.repository, check=True)
        subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                        "commit", "-qm", "runtime changes"], cwd=self.repository, check=True)
        for event in ("push", "schedule"):
            output.write_text("")
            MODULE.select_runtime_jobs(self.repository, {
                "ADDP_CI_EVENT": event, "ADDP_CI_HEAD": "HEAD", "ADDP_CI_BEFORE": base,
                "GITHUB_OUTPUT": str(output), "ADDP_CI_SCHEDULE_BASE": base,
                "GITHUB_REF": "refs/heads/main", "ADDP_CI_PR_ai_workflow": "verified",
            })
            selected = {line.split("=")[0] for line in output.read_text().splitlines() if line.endswith("=true")}
            self.assertEqual({"math_workflow"} if event == "push" else {"ai_workflow", "math_workflow"}, selected)

    def test_schedule_go_push_cannot_cover_jvm_or_first_run(self):
        output = self.repository / "selection.txt"
        env = {"ADDP_CI_EVENT": "schedule", "ADDP_CI_HEAD": "HEAD", "ADDP_CI_PUSH_go": "source",
               "GITHUB_OUTPUT": str(output)}
        before = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()
        (self.repository / "go.work").write_text("go 1.24.2")
        subprocess.run(["git", "add", "go.work"], cwd=self.repository, check=True)
        subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                        "commit", "-qm", "shared workspace"], cwd=self.repository, check=True)
        MODULE.select_go_workspace(self.repository, env)
        MODULE.select_go_workspace(self.repository, env | {"ADDP_CI_SCHEDULE_BASE": before})
        self.assertEqual(output.read_text().splitlines(), ["go=true", "cdc=true", "go=false", "cdc=true"])

        push = env | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": before, "GITHUB_REF": "refs/heads/main",
                      "ADDP_CI_PR_cdc": "pr-cdc"}
        for change, expected in (({}, ["go=true", "cdc=false"]),
                                 ({"GITHUB_REF": "refs/heads/topic"}, ["go=true", "cdc=true"]),
                                 ({"ADDP_CI_BEFORE": ""}, ["go=true", "cdc=true"])):
            MODULE.select_go_workspace(self.repository, push | change)
            self.assertEqual(output.read_text().splitlines()[-2:], expected)

    def test_python_runtime_inputs_and_full_events(self):
        python_jobs = {"ai_workflow", "geopython_workflow", "math_workflow", "pointcloud_workflow", "model3d_workflow",
                       "document_workflow", "jupyter", "spark_workflow"}
        all_jobs = python_jobs | {"raster_mosaic_runtime", "supermap_workflow"}

        def selected(paths, event="push", *, based_schedule=False):
            base = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()
            for name in paths:
                path = self.repository / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text("fixture")
            subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
            subprocess.run(["git", "-c", "user.name=test", "-c", "user.email=test@localhost", "commit",
                            "-qm", "inputs", "--allow-empty"], cwd=self.repository, check=True)
            with tempfile.TemporaryDirectory() as tmp:
                output = Path(tmp) / "output"
                MODULE.select_runtime_jobs(self.repository, {
                    "ADDP_CI_EVENT": event, "ADDP_CI_HEAD": "HEAD", "ADDP_CI_BEFORE": base,
                    "GITHUB_OUTPUT": str(output),
                    "ADDP_CI_SCHEDULE_BASE": base if based_schedule else "",
                })
                records = [line.split("=", 1) for line in output.read_text().splitlines()]
                self.assertCountEqual(all_jobs, [key for key, _ in records])
                self.assertTrue(all(value in ("true", "false") for _, value in records))
                return {key for key, value in records if value == "true"}

        self.assertEqual(set(), selected(["common/engine/plugins/geoserver/plugin.go",
                                          "common-frontend/basic/src/i18n/en.json",
                                          "scripts/ci/check-engine-startup-isolation.py"]))
        self.assertEqual({"model3d_workflow", "document_workflow", "jupyter"}, selected([
            "common/format/plugins/fbx/testdata/composition-cases.json", "scripts/dev/jupyter-env.sh",
            "business/fixtures/manager/addp_online_preview_fixture.pptx"]))
        self.assertEqual({"ai_workflow", "pointcloud_workflow", "geopython_workflow", "raster_mosaic_runtime"},
                         selected(["scripts/dev/lifecycle-lock.sh"]))
        for path in ("manager/backend/cmd/app/main.go", "manager/backend/cmd/server/main.go",
                     "manager/raster-mosaic-runtime/runtime/auth.py", "manager/backend/internal/service/raster_mosaic_tile_service.go",
                     "manager/backend/internal/api/raster_mosaic_tile_handler.go"):
            with self.subTest(raster_input=path):
                self.assertEqual({"raster_mosaic_runtime"}, selected([path]))
        self.assertEqual(set(), selected(["manager/frontend/package.json"], "schedule", based_schedule=True))
        self.assertEqual({"raster_mosaic_runtime"}, selected(["manager/raster-mosaic-runtime/requirements.txt"],
                                                               "schedule", based_schedule=True))
        self.assertEqual({"math_workflow"}, selected(["engines/math-workflow/api_server.py"]))
        for path in ("business/testdata/netcdf4/fixture.nc", "scripts/test/raster-nibble-persistence-online.py",
                     "common/format/plugins/kml/testdata/simple-features.kml", "business/scripts/online-orc-fixture.py",
                     "engines/docs/workflow-engine-api-v1.yaml"):
            with self.subTest(path=path):
                self.assertEqual({"geopython_workflow"}, selected([path]))
        self.assertEqual({"spark_workflow"}, selected(["engines/spark-workflow/query_driver.py"]))
        self.assertEqual({"supermap_workflow"}, selected(["engines/supermap-workflow/src/main/cpp/workflow_engine.cpp"]))
        self.assertEqual({"supermap_workflow"}, selected(["scripts/test/supermap-sgm-probe.py"], "schedule", based_schedule=True))
        self.assertEqual({"geopython_workflow"}, selected(["engines/geopython-workflow/operators/netcdf.py"]))
        self.assertEqual(set(), selected(["common/format/plugins/netcdf/plugin.go"]))
        self.assertEqual({"ai_workflow"}, selected(["scripts/dev/ai-workflow.sh"]))
        self.assertEqual({"ai_workflow"}, selected(["engines/ai-workflow/segmentation.py"]))
        self.assertEqual({"ai_workflow"}, selected(["engines/ai-workflow/requirements.txt"], "schedule", based_schedule=True))
        self.assertEqual(python_jobs, selected(["common-python/pyproject.toml"]))
        for job in sorted(all_jobs):
            root = "manager" if job == "raster_mosaic_runtime" else "engines"
            with self.subTest(single_runtime=job):
                self.assertEqual({job}, selected([f"{root}/{job.replace('_', '-')}/src/fixture.py"]))
        self.assertEqual(all_jobs, selected([], "schedule"))
        self.assertEqual(all_jobs, selected([], "workflow_dispatch"))
        with self.assertRaises(MODULE.MODULE_GATE.ModuleGateError):
            selected([], "pull_request")

    def test_platform_validator_does_not_expand_other_changes(self):
        paths = ["scripts/ci/check-engine-startup-isolation.py", "scripts/ci/check-engine-startup-isolation_test.py",
                 "scripts/ci/check-online-ci-registration.py", "scripts/ci/check-online-ci-registration_test.py"]
        self.assertEqual([], MODULE.affected_modules(self.repository, paths))
        self.assertEqual(MODULE.affected_modules(self.repository, ["sample/backend/main.go"]),
                         MODULE.affected_modules(self.repository, paths + ["sample/backend/main.go"]))

    def test_registration_only_changes_do_not_expand_the_frontend_matrix(self):
        paths = ["scripts/ci/check-online-ci-registration.py", "scripts/ci/check-online-ci-registration_test.py",
                 "common/authorization/cmd/manifest/production_owners.go",
                 "common/authorization/cmd/manifest/production_owners_test.go"]
        self.assertEqual([], MODULE.affected_modules(self.repository, paths, frontend=True))
        for source in ("sample/frontend/src/view.js", "common-frontend/basic/index.js"):
            with self.subTest(source=source):
                expected = MODULE.affected_modules(self.repository, [source], frontend=True)
                self.assertTrue(expected)
                self.assertEqual(expected, MODULE.affected_modules(self.repository, paths + [source], frontend=True))

    def test_reviewed_guides_do_not_select_database_owners_by_directory(self):
        projects = ["AGENTS.md", "docs/projects/hunan-bigdata/AGENTS.md", "docs/projects/guoneng/AGENTS.md"]
        self.assertTrue(MODULE.documentation_only(projects))
        for extra in ("docs/projects/other/AGENTS.md", "scripts/AGENTS.md", "security/backend/policy.go"):
            self.assertFalse(MODULE.documentation_only(projects + [extra]))
        guides = ["security/CLAUDE.md", "system/CLAUDE.md", "transfer/CLAUDE.md",
                  "docs/spec/testing/evidence/security.md", "docs/spec/testing/evidence/transfer.md"]
        snapshot = {"modules": ["transfer", "security", "system", "workbench"], "declarations": {}}
        def owners(paths):
            return MODULE.affected_modules(self.repository, paths, release_selection=True, release_inputs=snapshot)
        self.assertEqual([], owners(guides))
        docs = ["docs/README.md", "docs/concepts/addp术语表.md", "docs/plan/Service统一授权迁移与验收.md",
                "docs/spec/addp数据服务消费与数据应用规范.md", "service/CLAUDE.md", "workbench/CLAUDE.md"]
        self.assertTrue(MODULE.documentation_only(docs))
        self.assertEqual([], owners(docs))
        self.assertEqual(["workbench"], owners(docs + ["workbench/backend/handler.go"]))
        self.assertEqual(["workbench"], owners(["workbench/fixtures/CLAUDE.md"]))
        snapshot["declarations"]["scripts/test/workbench-postgres-gate.sh"] = (None, ["workbench/CLAUDE.md"])
        self.assertEqual(["workbench"], owners(docs))
        self.assertEqual(["security"], owners(guides + ["security/backend/policy.go"]))
        self.assertEqual(["transfer"], owners(["transfer/fixtures/CLAUDE.md"]))
        snapshot["declarations"]["scripts/test/transfer-export-gate.sh"] = (None, ["transfer/CLAUDE.md"])
        self.assertEqual(["transfer"], owners(guides))

    def test_ci_regressions_476_and_483_keep_documentation_scope(self):
        cases = (
            (
                "476",
                [
                    "docs/spec/testing/evidence/Security保护策略与交付验收.md",
                    "docs/spec/testing/evidence/Transfer执行与扫描验收.md",
                    "security/CLAUDE.md",
                    "system/CLAUDE.md",
                    "transfer/CLAUDE.md",
                ],
                {"security", "system", "transfer"},
            ),
            (
                "483",
                [
                    "AGENTS.md",
                    "docs/projects/guoneng/AGENTS.md",
                    "docs/projects/hunan-bigdata/AGENTS.md",
                ],
                {"security", "system", "transfer"},
            ),
        )
        output = self.repository / ".git" / "case-scope"
        for name, paths, modules in cases:
            base = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()
            for path in paths:
                target = self.repository / path
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_text(f"# {name} documentation\n", encoding="utf-8")
            subprocess.run(["git", "add", "--", *paths], cwd=self.repository, check=True)
            subprocess.run(
                ["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                 "commit", "-qm", f"case {name}"],
                cwd=self.repository,
                check=True,
            )
            head = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()
            files = MODULE.changed_files_between(self.repository, base, head)
            self.assertEqual(paths, files, name)
            self.assertTrue(MODULE.documentation_only(files), name)
            self.assertFalse(MODULE.requires_platform_review(self.repository, files), name)
            release_inputs = {"modules": sorted(modules), "declarations": {}}
            self.assertEqual([], MODULE.affected_modules(
                self.repository, files, release_selection=True, release_inputs=release_inputs,
            ), name)
            output.write_text("")
            MODULE.select_platform_scope(self.repository, {
                "ADDP_CI_EVENT": "pull_request",
                "ADDP_CI_PR_BASE": base,
                "ADDP_CI_BEFORE": base,
                "ADDP_CI_HEAD": head,
                "GITHUB_JOB": "platform-build-scope",
                "GITHUB_OUTPUT": str(output),
            })
            self.assertEqual(
                f"scope=documentation\nbase={base}\nplatform_checks=documentation\n"
                "documentation_checked=true\n",
                output.read_text(),
                name,
            )

    def test_reviewed_module_docs_keep_direct_inputs_and_mixed_code(self):
        docs = ["business/README.md", "develop/CLAUDE.md", "standard/CLAUDE.md", "system/CLAUDE.md",
                "manager/docs/数据预览与资源树实现规范.md", "scripts/infra/docs/指标中心与来源.md",
                "system/docs/IAM数据模型与迁移规范.md"]
        owners = ["develop", "standard", "system", "manager"]
        snapshot = {"modules": owners, "declarations": {}}
        self.assertTrue(MODULE.documentation_only(docs))
        def selected(files, frontend=False):
            return MODULE.affected_modules(self.repository, files, frontend=frontend,
                                           release_selection=not frontend, release_inputs=snapshot)

        for frontend in (True, False):
            self.assertEqual([], selected(docs, frontend))
            self.assertIn("system", selected(docs + ["system/backend/internal/service/grant.go"], frontend))
            self.assertIn("develop", selected(docs + ["develop/frontend/src/App.vue"], frontend))
            self.assertIn("standard", selected(docs + ["scripts/infra/unknown.md"], frontend))
        snapshot["declarations"]["scripts/test/system-cleanup-direct-gate.sh"] = (None, [docs[-1]])
        self.assertEqual(["system"], selected(docs))
        for extra in ("system/docs/新契约.md", "system/backend/migration.sql", "scripts/infra/app.sh",
                      ".github/workflows/platform-ci.yml", "develop/frontend/src/App.vue"):
            self.assertFalse(MODULE.documentation_only(docs + [extra]))

    def test_operator_catalogue_retains_its_consumers_in_a_document_batch(self):
        docs = ["business/README.md", "develop/CLAUDE.md", "docs/plan/Iceberg来源与字段保护.md",
                "engines/geopython-workflow/operators/README.md", "manager/docs/数据预览与资源树实现规范.md",
                "meta/CLAUDE.md", "model/docs/model概念与数据约束规范.md", "ontology/CLAUDE.md",
                "scripts/docs/Online数据保护.md", "scripts/infra/docs/指标中心与来源.md",
                "service/docs/testing/查询与要素协议.md", "standard/CLAUDE.md", "system/CLAUDE.md",
                "system/docs/IAM数据模型与迁移规范.md", "transfer/CLAUDE.md"]
        snapshot = {"modules": sorted({p.split("/")[0] for p in docs} - {"docs", "scripts"}), "declarations": {}}
        for frontend in (True, False):
            self.assertEqual([], MODULE.affected_modules(self.repository, docs, frontend=frontend,
                                                        release_selection=not frontend, release_inputs=snapshot))
        snapshot["declarations"]["scripts/test/service-gate.sh"] = (None, [docs[10]])
        self.assertEqual(["service"], MODULE.affected_modules(self.repository, docs, release_inputs=snapshot))
        output = self.repository / ".git/choices"
        base = self.commit_document("sample/backend/readme_test.go", 'var filename = "README.md"')
        for path in docs:
            file = self.repository / path
            file.parent.mkdir(parents=True, exist_ok=True)
            file.write_text("# guide\n")
        subprocess.run(["git", "add", "--", *docs], cwd=self.repository, check=True)
        head = self.commit_document(MODULE.GEOPYTHON_CATALOGUE, "# catalogue\n")

        def selected(event, before, after):
            env = {"ADDP_CI_EVENT": event, "ADDP_CI_HEAD": after, "ADDP_CI_PR_BASE": before,
                   "ADDP_CI_BEFORE": before, "GITHUB_OUTPUT": str(output)}
            output.write_text("")
            MODULE.select_platform_scope(self.repository, env)
            MODULE.select_go_workspace(self.repository, env)
            MODULE.select_runtime_jobs(self.repository, env)
            return dict(line.split("=", 1) for line in output.read_text().splitlines())

        for event in ("pull_request", "push"):
            result = selected(event, base, head)
            self.assertEqual("documentation", result["platform_checks"])
            self.assertEqual("operator-metadata", result["geopython_suite"])
            self.assertEqual("true", result["geopython_workflow"])
            self.assertEqual("false", result["go"])
        for extra in ("engines/geopython-workflow/operators/raster_compute.py", "scripts/docs/unknown.md",
                      "system/backend/migration.sql", ".github/workflows/platform-ci.yml"):
            self.assertFalse(MODULE.documentation_only(docs + [extra]))
        mixed = self.commit_document("engines/geopython-workflow/operators/raster_compute.py", "x = 1")
        for before in (base, "0" * 40):
            result = selected("push", before, mixed)
            self.assertNotIn("geopython_suite", result)
            self.assertEqual("true", result["geopython_workflow"])
        base = self.commit_document("sample/backend/readme_test.go", 'var guide = "operators/README.md"')
        head = self.commit_document(MODULE.GEOPYTHON_CATALOGUE, "# More")
        self.assertEqual("true", selected("push", base, head)["go"])

    def commit_document(self, path, body):
        file = self.repository / path
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text(body)
        subprocess.run(["git", "add", path], cwd=self.repository, check=True)
        subprocess.run(["git", "-c", "user.name=CI", "-c", "user.email=ci@example.invalid",
                        "commit", "-qm", "fixture"], cwd=self.repository, check=True)
        return subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()

    def test_selector_checks_plain_markdown_before_reporting_coverage(self):
        output = self.repository / ".git/choices"
        document = "docs/plan/Iceberg来源与字段保护.md"
        base = self.commit_document("docs/index.md", "# Contents\n")
        head = self.commit_document(document, "[index](../index.md#contents)\n")

        def select(**changes):
            output.write_text("")
            env = {"ADDP_CI_EVENT": "pull_request", "ADDP_CI_PR_BASE": base, "ADDP_CI_HEAD": head,
                   "ADDP_CI_BEFORE": base, "GITHUB_OUTPUT": str(output), "GITHUB_JOB": "platform-build-scope"}
            MODULE.select_platform_scope(self.repository, env | changes)
            return "documentation_checked=true" in output.read_text().splitlines()

        self.assertTrue(select())
        self.assertTrue(select(ADDP_CI_EVENT="push"))
        self.assertFalse(select(GITHUB_JOB="platform-consistency"))
        self.assertFalse(select(ADDP_CI_EVENT="push", ADDP_CI_BEFORE="0"*40))
        self.assertFalse(select(ADDP_CI_EVENT="schedule"))
        for body, error in (("[broken](../index.md#unknown)\n", MODULE.MODULE_GATE.ModuleGateError),
                            ("bad whitespace  \n", subprocess.CalledProcessError)):
            head = self.commit_document(document, body)
            with self.assertRaises(error):
                select()
            self.assertNotIn("documentation_checked=true", output.read_text())
        head = self.commit_document(document, "valid\n")
        head = self.commit_document("sample/backend/source.go", "package sample\n")
        self.assertFalse(select())
        for path in (*MODULE.DOCUMENTATION_GATES, "docs/books/sample/intro.md"):
            base = head
            head = self.commit_document(path, "# Guide\n")
            self.assertFalse(select())
            self.assertIn("scope=documentation", output.read_text())

    def test_reviewed_docs_respect_frozen_sources_and_go_fixture_reads(self):
        guide = "scripts/infra/docs/指标中心与来源.md"
        review = "ontology/backend/internal/platform/sample.review.json"
        output = self.repository / ".git/choices"
        with tempfile.TemporaryDirectory() as empty:
            self.assertTrue(MODULE.requires_platform_review(Path(empty), [guide]))
        for frozen in (False, True):
            if frozen:
                self.commit_document("sample/backend/metrics_test.go", f'var guide = "{guide}"\n')
            source = guide if frozen else "docs/other.md"
            base = self.commit_document(review, '{"sources":[{"path":"' + source + '"}]}')
            head = self.commit_document(guide, f"# metrics {frozen}\n")
            for event in ("pull_request", "push"):
                env = {"ADDP_CI_EVENT": event, "ADDP_CI_HEAD": head, "ADDP_CI_PR_BASE": base,
                       "ADDP_CI_BEFORE": base, "GITHUB_OUTPUT": str(output)}
                output.write_text("")
                MODULE.select_platform_scope(self.repository, env | {"GITHUB_JOB": "platform-build-scope"})
                MODULE.select_go_workspace(self.repository, env)
                lines = output.read_text().splitlines()
                self.assertEqual("documentation_checked=true" in lines, not frozen)
                self.assertIn("scope=full" if frozen else "scope=documentation", lines)
                self.assertIn("go=true" if frozen else "go=false", lines)

    def test_documentation_scope_accepts_the_three_report_samples_and_rejects_mixed_changes(self):
        samples = (
            ["docs/plan/栅格算子体系后续专题.md", "docs/spec/testing/scenarios/D8水文分析.md"],
            ["docs/spec/testing/scenarios/栅格采样.md"],
            ["docs/spec/testing/scenarios/分区统计.md"],
        )
        for files in samples:
            self.assertTrue(MODULE.documentation_only(files))
        self.assertTrue(MODULE.documentation_only(["AGENTS.md"]))
        self.assertTrue(MODULE.documentation_only(["system/CLAUDE.md"]))
        self.assertTrue(MODULE.documentation_only(["AGENTS.md", "scripts/CLAUDE.md", "CLAUDE.md", "manager/CLAUDE.md"]))
        for other in ("scripts/ci/CLAUDE.md", "scripts/README.md", "scripts/dev/start.sh", "scripts/CLAUDE.md.py"):
            self.assertFalse(MODULE.documentation_only(["scripts/CLAUDE.md", other]))
        self.assertTrue(MODULE.documentation_only(["common/CLAUDE.md", "common/README.md"]))
        self.assertFalse(MODULE.documentation_only(["common/format/README.md"]))
        self.assertTrue(MODULE.documentation_only(["common-frontend/docs/components/资源定位与树组件.md"]))
        self.assertTrue(MODULE.documentation_only(["AGENTS.md", *samples[0]]))
        for path in (
            "sample/backend/example.go", ".github/workflows/platform-ci.yml", "scripts/test/changed-gate_test.py",
            "scripts/build/compile.sh", "docs/spec/addp技术栈规约.md", "docs/spec/builtin-formats/GeoPackage.md",
            "docs/books/数据治理100问/README.md", "skills/develop/SKILL.md", "docs/plan/a.json",
            "system/AGENTS.md", "common/execution/clock.go", "common-python/pyproject.toml",
        ):
            with self.subTest(path=path):
                self.assertFalse(MODULE.documentation_only(samples[0] + [path]))
                self.assertFalse(MODULE.documentation_only(["AGENTS.md", path]))
        self.assertFalse(MODULE.documentation_only([]))

    def test_platform_report_exports_only_use_standalone_documentation_checks(self):
        report = "docs/ppt/一体化平台建设思路"
        files = ["docs/README.md", report + "（七章完整思维导图）.xmind",
                 *(f"{report}.{ext}" for ext in ("md", "docx", "html", "pptx"))]
        self.assertTrue(MODULE.documentation_only(files))
        for path in files:
            self.assertTrue(MODULE.documentation_only([path]))
            self.assertFalse(MODULE.documentation_only([path], standalone=False))
        for other in ("docs/ppt/fixture.docx", report + ".js", "scripts/build/compile.sh",
                      "common/format/type.go", ".github/workflows/platform-ci.yml"):
            self.assertFalse(MODULE.documentation_only([*files, other]))

    def test_workflow_design_docs_keep_code_and_unreviewed_contracts_out_of_t0(self):
        docs = [
            "docs/README.md", "docs/concepts/addp引擎体系图.md", "docs/concepts/addp术语表.md",
            "docs/concepts/glossary/工作流与空间计算.md", "docs/concepts/glossary/智能体与语义.md",
            "docs/spec/addp AI推理接口规范.md", "docs/spec/addp工作流计算引擎接口规范.md",
            "docs/spec/workflow/智能计算工作流.md",
        ]
        self.assertTrue(MODULE.documentation_only(docs))
        for path in docs:
            self.assertTrue(MODULE.documentation_only([path]))
        table = "common/format/external/table.go"
        self.assertTrue(MODULE.external_table_format_only([table, "docs/concepts/addp术语表.md"]))
        self.assertFalse(MODULE.external_table_format_only([table, *docs]))
        for other in ("docs/spec/workflow/未登记算子契约.md", "docs/concepts/addp数据类型和格式体系图.md",
                      "engines/docs/workflow_operator_contract.py", ".github/workflows/platform-ci.yml",
                      "docs/spec/builtin-formats/GeoPackage.md", "common/format/external/table.go"):
            with self.subTest(path=other):
                self.assertFalse(MODULE.documentation_only([*docs, other]))

    def test_reviewed_specs_use_documentation_gate_only_without_implementation_changes(self):
        specs = [
            "docs/spec/addp企业资源目录实现规范.md", "docs/spec/addp元数据扫描机制规范.md",
            "docs/spec/addp数据安全与隐私保护实现规范.md", "docs/spec/workflow/栅格算子契约.md",
            "docs/spec/workflow/矢量算子契约.md",
        ]
        self.assertTrue(MODULE.documentation_only(specs))
        self.assertTrue(MODULE.documentation_only([*specs, "docs/spec/testing/evidence/验收.md"]))
        for path in specs:
            self.assertTrue(MODULE.documentation_only([path]))
            self.assertFalse(MODULE.documentation_only([path], standalone=False))
        for other in ("docs/spec/workflow/新算子契约.md", "docs/spec/builtin-formats/列式文件与数据容器.md",
                      "docs/spec/addp技术栈规约.md", "docs/spec/testing/CI与交付规范.md",
                      "engines/geopython-workflow/operators/raster_compute.py", "common/format/external/table.go",
                      ".github/workflows/platform-ci.yml", "scripts/test/changed-gate.py"):
            with self.subTest(other=other):
                self.assertFalse(MODULE.documentation_only([*specs, other]))
        self.assertFalse(MODULE.external_table_format_only(["common/format/external/table.go", *specs]))

    def test_template_guide_does_not_select_orchestration_or_quality_by_directory(self):
        guide = "orchestrator/docs/参数化模板说明.md"
        docs = [guide, "docs/plan/停车场院离线模型验证.md", "docs/plan/地膜拆除整治离线变化验证.md"]
        self.assertTrue(MODULE.documentation_only(docs))
        snapshot = {"modules": ["orchestrator", "quality", "sample"], "declarations": {}}

        def owners(paths, frontend=False):
            return MODULE.affected_modules(self.repository, paths, frontend=frontend,
                                           release_selection=not frontend, release_inputs=snapshot)

        for frontend in (True, False):
            self.assertEqual([], owners(docs, frontend))
            self.assertEqual(["sample"], owners(docs + ["sample/backend/service.go"], frontend))
        for path in ("orchestrator/docs/数据库架构.md", "orchestrator/docs/docs.go",
                     "orchestrator/backend/internal/migration/reference.sql"):
            self.assertFalse(MODULE.documentation_only(docs + [path]))
            self.assertEqual(["orchestrator", "quality"], owners(docs + [path]))
        self.assertFalse(MODULE.documentation_only(docs + [".github/workflows/platform-ci.yml"]))
        self.assertEqual(["orchestrator", "quality"], owners(docs + ["orchestrator/frontend/src/App.vue"], True))
        snapshot["declarations"]["scripts/test/sample-postgres-gate.sh"] = (None, [guide])
        self.assertEqual(["sample"], owners(docs))
        self.assertNotIn(guide, MODULE.backend_gate_exclusions(("orchestrator/docs/",)))

    def test_registered_business_readme_runs_only_the_documentation_gate(self):
        def git(*args):
            return subprocess.check_output(
                ["git", "-c", "user.name=Test", "-c", "user.email=test@example.com", *args],
                cwd=self.repository, text=True,
            ).strip()

        readme = self.repository / "business/README.md"
        readme.parent.mkdir()
        with (self.repository / "Makefile").open("a", encoding="utf-8") as makefile:
            makefile.write("test-business-readme:\n"
                           "\t@grep -Fq 'bash scripts/start.sh -kingbase' business/README.md\n")
        git("add", "Makefile")
        git("commit", "-qm", "register README check")
        base = git("rev-parse", "HEAD")
        readme.write_text("# 部署验收\n\n[检查入口](../Makefile)\n\n"
                          "bash scripts/start.sh -kingbase\n", encoding="utf-8")
        git("add", "business/README.md")
        git("commit", "-qm", "edit module README")
        scope = self.repository / ".git/scope-output"
        for event in ("pull_request", "push"):
            with self.subTest(event=event):
                scope.unlink(missing_ok=True)
                MODULE.select_platform_scope(self.repository, {
                    "ADDP_CI_EVENT": event, "ADDP_CI_PR_BASE": base, "ADDP_CI_BEFORE": base,
                    "ADDP_CI_HEAD": "HEAD", "GITHUB_OUTPUT": str(scope),
                })
                self.assertEqual(f"scope=documentation\nbase={base}\nplatform_checks=documentation\n", scope.read_text())
        command = [sys.executable, str(SCRIPT), "--repository", str(self.repository), "--base-ref", base]
        passed = subprocess.run(command, capture_output=True, text=True, check=True)
        self.assertIn("Documentation checks passed", passed.stdout)
        self.assertIn("business/README.md T0: make test-business-readme", passed.stdout)
        self.assertNotIn("Affected registered modules", passed.stdout)
        readme.write_text("# 部署验收\n", encoding="utf-8")
        failed = subprocess.run(command, capture_output=True, text=True)
        self.assertEqual(1, failed.returncode)
        self.assertIn("test-business-readme", failed.stderr)

        source = "sample/backend/example.go"
        self.assertFalse(MODULE.documentation_only(["business/README.md", source]))
        self.assertFalse(MODULE.documentation_only(["sample/README.md"]))
        self.assertFalse(MODULE.external_table_format_only(["common/format/external/table.go", "business/README.md"]))
        self.assertEqual(MODULE.affected_modules(self.repository, [source]),
                         MODULE.affected_modules(self.repository, ["business/README.md", source]))
        self.assertEqual(MODULE.affected_modules(self.repository, [source]),
                         MODULE.affected_modules(self.repository, ["system/CLAUDE.md", source]))

    def test_deployment_guide_keeps_environment_contract_and_mixed_deployments_run_full(self):
        guide = "docs/guide/addp部署和开发步骤.md"
        base = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()
        output = self.repository / ".git/scope-output"
        for path, expected in ((guide, "documentation"),
                               ("monolith/deployment.py", "build-registration"),
                               ("scripts/ci/check-build-registration_test.py", "build-registration"),
                               ("scripts/infra/up.sh", "full")):
            target = self.repository / path
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text("# GeoServer\n", encoding="utf-8")
            subprocess.run(["git", "add", path], cwd=self.repository, check=True)
            subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                            "commit", "-qm", path], cwd=self.repository, check=True)
            for event in ("pull_request", "push"):
                output.write_text("")
                MODULE.select_platform_scope(self.repository, {
                    "ADDP_CI_EVENT": event, "ADDP_CI_PR_BASE": base, "ADDP_CI_BEFORE": base,
                    "ADDP_CI_HEAD": "HEAD", "GITHUB_OUTPUT": str(output),
                })
                scope = "documentation" if expected == "documentation" else "full"
                self.assertEqual(f"scope={scope}\nbase={base}\nplatform_checks={expected}\n", output.read_text())
            plan = subprocess.check_output([sys.executable, str(SCRIPT), "--repository", str(self.repository),
                                            "--base-ref", base, "--dry-run"], text=True)
            self.assertEqual(expected != "full", "make test-dev-environment" in plan)
            self.assertEqual(int(expected == "build-registration"), plan.count("make test-build-registration"))
            self.assertEqual(expected == "full", "make test-platform" in plan)
        self.assertFalse(MODULE.documentation_only([guide, "AGENTS.md"]))
        self.assertFalse(MODULE.documentation_only(["docs/guide/addp IAM三员初始化操作指南.md"]))
        self.assertFalse(MODULE.external_table_format_only(["common/format/external/table.go", guide]))

    def test_reviewed_documentation_batch_keeps_the_deployment_consumers(self):
        docs = [
            MODULE.DEPLOYMENT_GUIDE, "docs/guide/微服务部署与地图服务.md",
            "docs/spec/testing/CI与交付规范.md", "docs/spec/testing/CI作业选择与专项预算.md",
            "docs/spec/tasks/Transfer同步执行.md", "docs/spec/workflow/DEM与水文算子.md",
            "docs/spec/testing/scenarios/Manager与空间成果.md", "docs/ppt/一体化平台建设思路.md",
        ]
        self.assertTrue(MODULE.documentation_only(docs))
        self.assertFalse(MODULE.documentation_only(docs, standalone=False))
        for other in ("Makefile", "docs/spec/未登记.md", "monolith/deployment.py", "common/format/type.go",
                      "docs/spec/builtin-formats/GeoPackage.md", ".github/workflows/platform-ci.yml"):
            self.assertFalse(MODULE.documentation_only([*docs, other]), other)
        for path in docs:
            target = self.repository / path
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text("# 文档\n", encoding="utf-8")
        plan = subprocess.check_output([sys.executable, str(SCRIPT), "--repository", str(self.repository),
                                        "--dry-run"], text=True)
        self.assertEqual(plan.count("make test-dev-environment"), 1)
        self.assertEqual(plan.count("test_release_unpacked_commands_and_optional_extensions"), 1)
        self.assertNotIn("make test-platform", plan)

    def test_build_registration_selects_only_consumed_inputs_and_propagates_failure(self):
        site = "monolith/deployment.py"
        for path in (site, *MODULE.BUILD_REGISTRATION_TESTS):
            self.assertTrue(MODULE.build_registration_only([path]))
        for path in ("Makefile", "scripts/ci/select-image-services.py", ".github/workflows/platform-ci.yml",
                     "common/client/api.go", "monolith/Dockerfile.prebuilt", "docs/guide/other.md"):
            self.assertFalse(MODULE.build_registration_only([site, path]), path)
        target = self.repository / site
        target.parent.mkdir()
        target.write_text('# [not a Markdown link](missing.md)\n')
        command = [sys.executable, str(SCRIPT), "--repository", str(self.repository)]
        plan = subprocess.check_output(command + ["--dry-run"], text=True)
        self.assertIn("make test-build-registration", plan)
        self.assertNotIn("make test-dev-environment", plan)
        self.assertNotIn("make test-platform", plan)
        failed = subprocess.run(command, capture_output=True, text=True)
        self.assertNotEqual(failed.returncode, 0)
        self.assertIn("test-build-registration", failed.stderr)
        guide = self.repository / MODULE.DEPLOYMENT_GUIDE
        guide.parent.mkdir(parents=True)
        guide.write_text("[missing](missing.md)\n")
        failed = subprocess.run(command, capture_output=True, text=True)
        self.assertNotEqual(failed.returncode, 0)
        self.assertIn("missing repository link target", failed.stderr)

    def test_build_registration_requires_the_selected_changed_gate(self):
        workflow = (SCRIPT.parents[2] / ".github/workflows/platform-ci.yml").read_text()
        job = workflow.split("  platform-consistency:\n", 1)[1].split("  platform-build-scope:\n", 1)[0]
        step, = [s for s in job.split("      - name: ") if "        id: build-registration-gate\n" in s]
        self.assertIn("if: steps.changed-whitespace.outputs.platform_checks == 'build-registration'", step)
        self.assertIn("BASE_REF: ${{ steps.changed-whitespace.outputs.base }}", step)
        self.assertIn("run: make test-changed", step)
        self.assertNotIn("continue-on-error:", step)
        self.assertIn("BUILD_REGISTRATION: ${{ steps.build-registration-gate.outcome }}", job)
        self.assertIn("build-registration) result=$BUILD_REGISTRATION ;;", job)

    def test_book_changes_run_only_the_book_gate_until_product_inputs_are_present(self):
        def git(*args):
            return subprocess.check_output(
                ["git", "-c", "user.name=Test", "-c", "user.email=test@example.com", *args],
                cwd=self.repository, text=True,
            ).strip()

        with (self.repository / "Makefile").open("a", encoding="utf-8") as makefile:
            makefile.write("test-book:\n\t@echo book-check-ran\n")
        git("add", "Makefile")
        git("commit", "-qm", "register book command")
        base = git("rev-parse", "HEAD")
        output = self.repository / ".git" / "scope-output"
        article = self.repository / MODULE.DATA_GOVERNANCE_BOOK_ROOT / "补1-流水线.md"
        tool = article.parent / "tools" / "validate.py"
        tool.parent.mkdir(parents=True)
        article.write_text("# 书稿\n", encoding="utf-8")
        tool.write_text("pass\n", encoding="utf-8")
        git("add", MODULE.DATA_GOVERNANCE_BOOK_ROOT)
        git("commit", "-qm", "book and tools")
        governance_head = git("rev-parse", "HEAD")
        env = {"ADDP_CI_HEAD": "HEAD", "ADDP_CI_PR_BASE": base, "ADDP_CI_BEFORE": base,
               "GITHUB_OUTPUT": str(output)}
        for event in ("pull_request", "push"):
            with self.subTest(event=event):
                output.write_text("")
                MODULE.select_platform_scope(self.repository, env | {"ADDP_CI_EVENT": event})
                self.assertEqual(f"scope=documentation\nbase={base}\nplatform_checks=book\n", output.read_text())
        for paths in ([str(article.relative_to(self.repository))], [str(tool.relative_to(self.repository))]):
            self.assertTrue(MODULE.book_only(paths))
            for other in ("sample/backend/main.go", "scripts/build/compile.sh", ".github/workflows/platform-ci.yml",
                          "docs/spec/builtin-formats/GeoPackage.md", "docs/books-other/tools/validate.py"):
                self.assertFalse(MODULE.book_only(paths + [other]))

        command = [sys.executable, str(SCRIPT), "--repository", str(self.repository), "--base-ref", base]
        result = subprocess.run(command, capture_output=True, text=True, check=True)
        self.assertIn("book T0: make test-book", result.stdout)
        self.assertEqual(1, result.stdout.count("book-check-ran"))
        stray = article.parent / "新稿.md"
        stray.write_text("# 末尾空白  \n", encoding="utf-8")
        result = subprocess.run(command, capture_output=True, text=True)
        self.assertNotEqual(0, result.returncode)
        self.assertNotIn("book-check-ran", result.stdout)
        stray.unlink()

        for relative in ("人工智能（AI）100问/正文.md", "数据管理与应用100问/正文.md", "新书/tools/export.py"):
            path = self.repository / MODULE.BOOKS_ROOT / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("书稿内容\n", encoding="utf-8")
        git("add", MODULE.BOOKS_ROOT)
        git("commit", "-qm", "other books")
        for event in ("pull_request", "push"):
            with self.subTest(event=event, scope="other books"):
                output.write_text("")
                MODULE.select_platform_scope(self.repository, env | {
                    "ADDP_CI_EVENT": event, "ADDP_CI_PR_BASE": governance_head, "ADDP_CI_BEFORE": governance_head,
                })
                self.assertEqual(
                    f"scope=documentation\nbase={governance_head}\nplatform_checks=book\n", output.read_text(),
                )
        other_books = subprocess.run([*command[:-1], governance_head], capture_output=True, text=True, check=True)
        self.assertIn("book T0: Git whitespace checks", other_books.stdout)
        self.assertNotIn("make test-book", other_books.stdout)
        all_books = subprocess.run(command, capture_output=True, text=True, check=True)
        self.assertEqual(1, all_books.stdout.count("book-check-ran"))

        git("mv", "sample/backend/go.mod", str(article.parent / "旧模块文件.md"))
        git("commit", "-qm", "rename a product input into book")
        output.write_text("")
        MODULE.select_platform_scope(self.repository, env | {"ADDP_CI_EVENT": "push"})
        self.assertEqual(f"scope=full\nbase={base}\nplatform_checks=full\n", output.read_text())

    def test_selector_scope_runs_registration_and_requires_its_result(self):
        workflow = (SCRIPT.parents[2] / ".github/workflows/platform-ci.yml").read_text()
        job = workflow.split("  platform-consistency:\n", 1)[1].split("  platform-build-scope:\n", 1)[0]
        steps = job.split("      - name: ")
        checks = [step for step in steps if "        id: selector-gate\n" in step]
        self.assertEqual(len(checks), 1)
        self.assertEqual(checks[0].splitlines()[1:6], [
            "        id: selector-gate",
            "        if: steps.changed-whitespace.outputs.platform_checks == 'selector'",
            "        env:",
            "          SELECTOR_SUITE: ${{ steps.changed-whitespace.outputs.selector_suite }}",
            "        run: |",
        ])
        command = checks[0].split("        run: |\n", 1)[1]
        stub = 'make() { echo "make $*"; }\npython3() { echo "python3 $*"; }\n'
        full = ["make test-frontend-ci-registration test-online-registration-unit test-t2-ci-registration",
                "python3 scripts/test/module-gate_test.py"]
        frontend = ["make test-frontend-ci-registration"]
        shared = frontend + [
            "python3 scripts/ci/check-online-ci-registration.py --repository .",
            "python3 -m unittest scripts.ci.check-online-ci-registration_test.ExecutionRunnerCIRegistrationTest "
            "scripts.ci.check-t2-ci-registration_test.SparkT2FrontendSelectionRegistrationTest "
            "scripts.test.module-gate_test.ModuleGateTest.test_go_ci_jobs_use_independent_canonical_go_only_owner_gates "
            "scripts.test.module-gate_test.ModuleGateTest.test_connect_cdc_uses_registered_inputs_for_pr_and_main_push "
            "scripts.test.module-gate_test.ModuleGateTest.test_platform_optional_jobs_use_upstream_selection_before_starting_services",
        ]
        owners = [
            "python3 -m unittest scripts.ci.check-t2-ci-registration_test.CommonPostgresExecutionSelectionTest."
            "test_capacity_snapshot_inputs_select_the_existing_common_t2_owner "
            "scripts.ci.check-t2-ci-registration_test.SystemCleanupPostgresRunnerTest."
            "test_real_registration_and_automatic_owner_selection_cover_cleanup "
            "scripts.test.manager-postgres-gate_test.ManagerPostgresGateTest.test_real_manager_build_inputs_select_the_canonical_gate",
        ]
        for suite, expected in (("module-test", frontend), ("change-test", frontend), ("selector-tests", frontend),
                                ("frontend-registration", frontend),
                                ("iam-service", ["make test-local-ci-runner test-system-iam-runner test-release-runner "
                                                 "test-t2-ci-registration test-workflow-security"]),
                                ("module-source", shared + ["python3 scripts/ci/check-t2-ci-registration.py --repository ."]),
                                ("change-source", shared + owners),
                                ("online", ["make test-frontend-ci-registration test-online-registration-unit"]),
                                ("all", full), ("", full), ("unknown", full)):
            with self.subTest(suite=suite):
                env = {**os.environ, "SELECTOR_SUITE": suite}
                result = subprocess.run(["bash", "-e", "-c", stub + command], env=env, check=True,
                                        text=True, capture_output=True)
                self.assertEqual(expected, result.stdout.splitlines())
                failed = subprocess.run(["bash", "-e", "-c", "make() { return 17; }\npython3() { return 17; }\n" + command],
                                        env=env, capture_output=True)
                self.assertEqual(failed.returncode, 17)
                if suite in {"module-source", "change-source"}:
                    # A failing consumer must not be masked by the next successful command.
                    reject = 'make() { :; }\npython3() { if [[ "$1" == -m ]]; then return 23; fi; }\n'
                    result = subprocess.run(["bash", "-e", "-c", reject + command], env=env, capture_output=True)
                    self.assertEqual(result.returncode, 23)
        self.assertNotIn("continue-on-error:", checks[0])
        self.assertIn("SELECTOR: ${{ steps.selector-gate.outcome }}", job)
        self.assertIn("selector) result=$SELECTOR ;;", job)

    def test_selector_suite_requires_an_exclusive_diff(self):
        def git(*args):
            return subprocess.check_output(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                                            *args], cwd=self.repository, text=True).strip()

        module = "scripts/ci/select-module-gate_test.py"
        change = "scripts/test/changed-gate_test.py"
        online = "scripts/ci/check-online-ci-registration.py"
        frontend = "scripts/ci/check-frontend-ci-registration_test.py"
        spec = "docs/spec/testing/CI与交付规范.md"
        output = self.repository / ".git" / "selection"
        for names, expected in (
            ((module,), "module-test"), ((change, spec), "change-test"),
            ((online, "scripts/ci/check-online-ci-registration_test.py", spec), "online"),
            ((frontend, spec), "frontend-registration"), ((frontend, module, change), "frontend-registration"),
            ((frontend, online), "all"), ((frontend, "sample/backend/service.go"), None),
            ((module, change), "selector-tests"), ((online, module), "all"), ((module, "sample/backend/service.go"), None),
        ):
            base = git("rev-parse", "HEAD")
            for name in names:
                path = self.repository / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(f"# {base}\n")
            git("add", ".")
            git("commit", "-qm", "inputs")
            for kind in ("pull_request", "push", "schedule"):
                with self.subTest(names=names, event=kind):
                    output.write_text("")
                    MODULE.select_platform_scope(self.repository, {
                        "ADDP_CI_HEAD": "HEAD", "ADDP_CI_EVENT": kind, "ADDP_CI_PR_BASE": base,
                        "ADDP_CI_BEFORE": base, "GITHUB_REF": "refs/pull/1/head", "GITHUB_OUTPUT": str(output),
                    })
                    fields = dict(line.split("=", 1) for line in output.read_text().splitlines())
                    suite = expected if kind != "schedule" else None
                    self.assertEqual(fields.get("selector_suite"), suite)
                    self.assertEqual(fields["platform_checks"], "selector" if suite else "full")

    def test_image_evidence_preflight_requires_unchanged_shared_selector(self):
        def commit(name, source):
            path = self.repository / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(source)
            subprocess.run(["git", "add", name], cwd=self.repository, check=True)
            subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                            "commit", "-qm", name], cwd=self.repository, check=True)
            return subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()

        image = "scripts/ci/select-image-services.py"
        source = (SCRIPT.parents[2] / image).read_text()
        base = commit(image, source)
        commit("scripts/ci/select-image-services_test.py", "# proof tests")
        commit("docs/spec/testing/CI与交付规范.md", "# Evidence")
        evidence = source.replace('names = [*RUNTIME_SUITES,', 'names = [*RUNTIME_SUITES, "extra-job",', 1)
        cases = [
            (commit(image, evidence), True),
            (commit(image, evidence.replace("return registrations", "return []", 1)), False),
            (commit(image, evidence.replace("if args.image_control_scope:", "if not args.image_control_scope:")), False),
            (commit(image, evidence + "\nsyntax error !"), False),
        ]
        commit(image, evidence)
        cases.append((commit("sample/backend/service.go", "package sample\n"), False))
        output = self.repository / ".git" / "selection"
        for head, eligible in cases:
            for event in ("pull_request", "push", "schedule", "workflow_dispatch"):
                with self.subTest(event=event, head=head):
                    output.write_text("")
                    MODULE.select_platform_scope(self.repository, dict(
                        ADDP_CI_EVENT=event, ADDP_CI_PR_BASE=base, ADDP_CI_BEFORE=base,
                        ADDP_CI_HEAD=head, GITHUB_OUTPUT=str(output)))
                    fields = dict(line.split("=", 1) for line in output.read_text().splitlines())
                    self.assertEqual(fields["platform_checks"], "full")
                    expected = eligible and event in {"pull_request", "push"}
                    self.assertEqual(fields.get("selector_suite"), "image-evidence" if expected else None)

    def test_format_documentation_only_skips_reviewed_non_consumers(self):
        base = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()
        output = self.repository / ".git" / "scope"
        env = dict(ADDP_CI_PR_BASE=base, ADDP_CI_BEFORE=base, ADDP_CI_HEAD="HEAD", GITHUB_OUTPUT=str(output))
        ci = ["scripts/test/prepare-platform-sources.py",
              "scripts/ci/check-build-registration.py", "docs/spec/testing/CI与交付规范.md"]
        for extra, skip in (([], True), (["system/backend/cmd/online-test-fixture/main.go"], True),
                            (["common/client/catalog.go"], False), (["common/go.mod"], False),
                            (["common/format/builtin/registry.go"], False), (["Makefile"], False),
                            (["docs/spec/builtin-formats/a.md"], False), (["unknown"], False)):
            for event in ("pull_request", "push", "schedule", "workflow_dispatch"):
                with self.subTest(extra=extra, event=event), patch.object(
                        MODULE, "changed_files_between", return_value=ci + extra):
                    output.write_text("")
                    MODULE.select_platform_scope(self.repository, env | {"ADDP_CI_EVENT": event})
                    fields = dict(line.split("=", 1) for line in output.read_text().splitlines())
                    self.assertEqual(fields["platform_checks"], "full")
                    expected = skip and event in ("pull_request", "push")
                    self.assertEqual(fields.get("format_docs"), "unaffected" if expected else None)

    def test_only_iam_postgres_service_options_use_release_checks(self):
        path = ".github/workflows/release-and-t2-gates.yml"
        target = self.repository / path
        target.parent.mkdir(parents=True, exist_ok=True)
        source = (SCRIPT.parents[2] / path).read_text()

        def commit(content):
            target.write_text(content)
            subprocess.run(["git", "add", path], cwd=self.repository, check=True)
            subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                            "commit", "-qm", "workflow"], cwd=self.repository, check=True)
            return subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()

        base = commit(source)
        output = self.repository / ".git" / "scope"
        options = source.replace("--tmpfs /var/lib/postgresql/data:rw,size=2g", "--tmpfs /var/lib/postgresql/data:rw,size=1g")
        self.assertNotEqual(source, options)
        for content, expected in ((options, "selector"),
                                  (options.replace("make test-system-iam-postgres", "make test-system-iam-postgres -n"), "full"),
                                  (options.replace("timeout-minutes: 30", "timeout-minutes: 31"), "full")):
            head = commit(content)
            for event in ("pull_request", "push"):
                output.write_text("")
                MODULE.select_platform_scope(self.repository, dict(
                    ADDP_CI_EVENT=event, ADDP_CI_BEFORE=base, ADDP_CI_PR_BASE=base, ADDP_CI_HEAD=head,
                    GITHUB_OUTPUT=str(output)))
                fields = dict(line.split("=", 1) for line in output.read_text().splitlines())
                self.assertEqual(fields["platform_checks"], expected)
                self.assertEqual(fields.get("selector_suite"), "iam-service" if expected == "selector" else None)

    def test_format_documentation_keeps_workflow_setup_changes(self):
        path = ".github/workflows/platform-ci.yml"
        target = self.repository / path
        target.parent.mkdir(parents=True, exist_ok=True)
        source = (SCRIPT.parents[2] / path).read_text()

        def commit(content):
            target.write_text(content)
            subprocess.run(["git", "add", path], cwd=self.repository, check=True)
            subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                            "commit", "-qm", "workflow"], cwd=self.repository, check=True)
            return subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()

        base = commit(source)
        output = self.repository / ".git" / "scope"
        for old, new, expected in (
            ("Fetch historical sources for platform checks", "Prepare historical objects", "unaffected"),
            ("go-version-file: common/go.mod", "go-version-file: other/go.mod", None),
            ("make test-platform-checks", "make test-platform-checks -n", None),
        ):
            output.write_text("")
            MODULE.select_platform_scope(self.repository, dict(
                ADDP_CI_EVENT="push", ADDP_CI_BEFORE=base, ADDP_CI_HEAD=commit(source.replace(old, new)),
                GITHUB_OUTPUT=str(output)))
            fields = dict(line.split("=", 1) for line in output.read_text().splitlines())
            self.assertEqual(fields.get("format_docs"), expected)

    def test_k3s_watch_keeps_release_and_documentation_checks(self):
        def git(*args):
            return subprocess.check_output(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                                            *args], cwd=self.repository, text=True).strip()

        paths = ["scripts/prod/k3s-lima-watch.py", "scripts/test/k3s-lima-watch_test.py", "scripts/prod/k3s-release.md"]
        for path in paths:
            (self.repository / path).parent.mkdir(exist_ok=True, parents=True)
            (self.repository / path).write_text("# baseline\n")
        git("add", ".")
        git("commit", "-qm", "baseline")
        base = git("rev-parse", "HEAD")
        output = self.repository / ".git" / "scope"

        def checks(event, before=base):
            output.write_text("")
            MODULE.select_platform_scope(self.repository, dict(
                ADDP_CI_EVENT=event, ADDP_CI_BEFORE=before, ADDP_CI_HEAD="HEAD",
                ADDP_CI_PR_BASE=base, GITHUB_OUTPUT=str(output)))
            return dict(line.split("=", 1) for line in output.read_text().splitlines())["platform_checks"]

        for path in paths:
            (self.repository / path).write_text("# changed\n")
        git("commit", "-qam", "K3s watch")
        for event in ("pull_request", "push"):
            self.assertEqual("test-files", checks(event))
        for event in ("schedule", "workflow_dispatch"):
            self.assertEqual("full", checks(event))
        self.assertEqual("full", checks("push", "0" * 40))
        local = [sys.executable, str(SCRIPT), "--repository", str(self.repository), "--base-ref", base, "--dry-run"]
        plan = subprocess.check_output(local, text=True)
        self.assertEqual(1, plan.count("make test-k3s-release"))
        self.assertNotIn("make test-platform", plan)
        (self.repository / paths[-1]).write_text("[broken](missing.md)\n")
        git("commit", "-qam", "broken link")
        with self.assertRaisesRegex(MODULE.MODULE_GATE.ModuleGateError, "missing repository link"):
            checks("pull_request")
        git("rm", "-q", paths[0])
        git("commit", "-qm", "delete watcher")
        self.assertEqual("full", checks("pull_request"))
        git("restore", "--source", base, paths[0])
        git("add", paths[0])
        git("commit", "-qm", "restore")
        self.commit_makefile("test-platform:\n\t@true\n")
        self.assertEqual("full", checks("pull_request"))

    def test_private_test_edits_share_local_and_platform_checks(self):
        def git(*args):
            return subprocess.check_output(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                                            *args], cwd=self.repository, text=True).strip()

        module = "scripts/ci/select-module-gate_test.py"
        manager = "scripts/test/manager-postgres-gate_test.py"
        online = "scripts/test/online-elasticsearch-consumer-fixture_test.py"
        table = "scripts/test/manager-avro-online_test.py"
        shared = "scripts/test/online-hosted-hdfs-gate_test.py"
        with (self.repository / "Makefile").open("a") as stream:
            stream.write("test-alias-frontend:\n\t@true\ntest-manager-postgres:\n\t@true\n")
        for path in (module, manager, online, shared, table):
            (self.repository / path).parent.mkdir(parents=True, exist_ok=True)
            (self.repository / path).write_text("# baseline\n")
        (self.repository / "scripts/test/manager-postgres-gate.sh").write_text(
            f"# ADDP_T2_SERVICES=postgres\n# ADDP_T2_INPUT_FILES={manager}\n"
            "# ADDP_T2_REQUIRED_ENV=MANAGER_POSTGRES_TEST_DSN\n")
        git("add", ".")
        git("commit", "-qm", "baseline")
        base = git("rev-parse", "HEAD")
        output = self.repository / ".git" / "selection"
        local = [sys.executable, str(SCRIPT), "--repository", str(self.repository), "--base-ref", base, "--dry-run"]

        def check(event="pull_request", before=base):
            output.write_text("")
            MODULE.select_platform_scope(self.repository, dict(
                ADDP_CI_EVENT=event, ADDP_CI_BEFORE=before, ADDP_CI_HEAD="HEAD",
                ADDP_CI_PR_BASE=base, GITHUB_OUTPUT=str(output)))
            fields = dict(line.split("=", 1) for line in output.read_text().splitlines())
            self.assertEqual(fields["scope"], "full")
            return fields["platform_checks"]

        for path in (module, manager):
            (self.repository / path).write_text("# test only\n")
        git("commit", "-qam", "module selector and Manager gate tests")
        for event in ("pull_request", "push"):
            self.assertEqual(check(event), "test-files")
        for event in ("schedule", "workflow_dispatch"):
            self.assertEqual(check(event), "full")
        self.assertEqual(check("push", "0" * 40), "full")
        plan = subprocess.check_output(local, text=True)
        for command in ("python3 " + module, "python3 " + manager, "make test-frontend-ci-registration",
                        "make test-manager-postgres", "python3 scripts/ci/check-t2-ci-registration.py"):
            self.assertEqual(plan.count(command), 1, plan)
        self.assertNotIn("make test-platform", plan)
        self.assertNotIn("test-online-runner", plan)
        self.assertNotIn("test-agent-eval", plan)
        (self.repository / table).write_text("# table failure scenes\n")
        git("commit", "-qam", "table")
        for event in ("pull_request", "push"):
            self.assertEqual(check(event), "test-files")
        self.assertEqual(check("schedule"), "full")
        self.assertEqual(check("push", "0" * 40), "full")
        (self.repository / online).write_text("# independent online tests\n")
        git("commit", "-qam", "online")
        self.assertEqual(check(), "test-files")
        plan = subprocess.check_output(local, text=True)
        for command in ("test-elasticsearch-online-runner", "test-online-registration-unit",
                        "test-online-dispatcher-unit", "test-manager-online-syntax", table):
            self.assertEqual(plan.count(command), 1, plan)
        self.assertNotIn("test-manager-online-runner", plan)
        (self.repository / shared).write_text("# imported by several suites\n")
        git("commit", "-qam", "shared fixture")
        self.assertEqual(check(), "full")
        git("restore", "--source", base, shared)
        git("rm", "-q", online)
        git("commit", "-qam", "delete")
        self.assertEqual(check(), "full")
        self.assertIn("make test-platform", subprocess.check_output(local, text=True))

    def test_online_test_owners_cover_make_commands_once_and_exclude_shared_inputs(self):
        scope = runpy.run_path(str(SCRIPT.with_name("platform_test_scope.py")))
        root = SCRIPT.parents[2]
        makefile = (root / "Makefile").read_text()
        tables = scope["MANAGER_TABLE_TESTS"]
        self.assertEqual(len(tables), 4)
        for path in tables:
            self.assertTrue((root / path).is_file(), path)
            self.assertEqual(makefile.count(path), 1)
        group = ("python3", "-m", "unittest", *tables)
        recipe = makefile.split("\ntest-manager-online-runner:", 1)[1].split("\n\n", 1)[0]
        self.assertIn("\t@" + " ".join(group), recipe.splitlines())
        self.assertIn("scripts/test/online-manager-nfs-fixture_test.py", recipe.split())
        for changed in ([tables[1]], list(tables)):
            plan = scope["plan"](root, changed, "HEAD", "HEAD")
            self.assertEqual(plan[-1], group)
            self.assertEqual(plan[-2], ("make", "-j1", "test-manager-online-syntax",
                                        "test-online-registration-unit", "test-online-dispatcher-unit"))
            for extra in ("scripts/test/manager-avro-online.py", "business/scripts/online-avro-fixture.py",
                          "scripts/test/online-table-fixture-support.py", "manager/backend/main.go"):
                self.assertEqual(scope["plan"](root, [*changed, extra], "HEAD", "HEAD"), [])
        paths = list(scope["ONLINE_OWNERS"])
        for path, target in scope["ONLINE_OWNERS"].items():
            self.assertTrue((root / path).is_file(), path)
            recipe = makefile.split("\n" + target + ":", 1)[1].split("\n\n", 1)[0]
            self.assertIn(path, recipe.split())
            self.assertEqual(makefile.count(path), 1)
        commands = scope["plan"](root, paths, "HEAD", "HEAD")
        self.assertEqual(commands[-1], ("make", "-j1", "test-online-registration-unit",
                                        "test-online-dispatcher-unit", *sorted(scope["ONLINE_TESTS"])))
        for extra in ("scripts/test/online-hosted-hdfs-gate_test.py", "scripts/test/unknown_test.py",
                      "scripts/test/relational-consumer-flow-online_test.py", "Makefile",
                      ".github/workflows/platform-ci.yml", "manager/backend/main.go"):
            self.assertEqual(scope["plan"](root, paths + [extra], "HEAD", "HEAD"), [])

    def platform_fields(self, base, head, event="pull_request"):
        output = self.repository / ".git" / "scope"
        output.write_text("")
        MODULE.select_platform_scope(self.repository, {
            "ADDP_CI_EVENT": event, "ADDP_CI_PR_BASE": base, "ADDP_CI_BEFORE": base,
            "ADDP_CI_HEAD": head, "GITHUB_OUTPUT": str(output)})
        return dict(line.split("=", 1) for line in output.read_text().splitlines())

    def test_platform_swagger_targets_follow_consumers_and_keep_full_fallback(self):
        self.assertEqual(
            MODULE.platform_swagger_targets(["transfer/backend/internal/service/service.go"], "full", "pull_request", "base"),
            ["transfer"],
        )
        self.assertEqual(
            MODULE.platform_prepare_targets(["transfer/backend/internal/service/service.go"], "full", "pull_request", "base"),
            ["console", "manager"],
        )
        self.assertEqual(
            MODULE.platform_swagger_targets(["agent/backend/main.py"], "full", "pull_request", "base"),
            ["agent"],
        )
        self.assertEqual(
            MODULE.platform_prepare_targets(["agent/backend/main.py"], "full", "pull_request", "base"),
            ["agent", "console", "manager"],
        )
        self.assertEqual(
            MODULE.platform_prepare_targets(["knowledge/backend/main.py"], "full", "pull_request", "base"),
            ["console", "knowledge", "manager"],
        )
        self.assertEqual(
            MODULE.platform_prepare_targets(["knowledge/backend/main.py"], "knowledge-backend", "pull_request", "base"),
            ["knowledge"],
        )
        self.assertEqual(
            MODULE.platform_swagger_targets(["scripts/test/changed-gate.py"], "full", "pull_request", "base"),
            list(MODULE.PLATFORM_SWAGGER_MODULES),
        )
        self.assertEqual(
            MODULE.platform_swagger_targets(["transfer/backend/internal/service/service.go"], "full", "schedule", "base"),
            list(MODULE.PLATFORM_SWAGGER_MODULES),
        )

    def test_knowledge_search_body_keeps_independent_backend_gate(self):
        flow = "knowledge/backend/flow.py"
        tests = "knowledge/backend/tests/test_backend.py"
        doc = "docs/plan/Knowledge知识库接入.md"
        original = "class Knowledge:\n    async def search(self, ids): return ids\n    def other(self): pass\n"
        edit = original.replace("return ids", "return ids or ()")
        self.commit_document(flow, original)
        self.commit_document(tests, "pass\n")
        base = self.commit_document(doc, "# Knowledge\n")
        self.commit_document(tests, "def test_search(): pass\n")
        self.commit_document(doc, "# Knowledge search\n")
        head = self.commit_document(flow, edit)
        for event in ("pull_request", "push"):
            self.assertEqual(self.platform_fields(base, head, event)["platform_checks"], "preflight")
        for event in ("schedule", "workflow_dispatch"):
            self.assertEqual(self.platform_fields(base, head, event)["platform_checks"], "full")
        self.assertEqual(self.platform_fields("0" * 40, head, "push")["platform_checks"], "full")
        for unsafe in (edit.replace("self, ids", "self, ids, query"), edit.replace("pass", "return False"),
                       edit.replace("return ids", "yield ids"), "class Knowledge: pass\n", "invalid !\n"):
            head = self.commit_document(flow, unsafe)
            self.assertEqual(self.platform_fields(base, head)["platform_checks"], "full")
        self.commit_document(flow, edit)
        backend_base = self.commit_document("knowledge/backend/main.py", "pass\n")
        backend_head = self.commit_document("knowledge/backend/main.py", "pass\n# backend change\n")
        self.assertEqual(self.platform_fields(backend_base, backend_head)["platform_checks"], "knowledge-backend")

        requirements_head = self.commit_document("knowledge/backend/requirements.txt", "fastapi\n")
        self.assertEqual(self.platform_fields(backend_head, requirements_head)["platform_checks"], "knowledge-backend")

    def test_knowledge_docs_use_documentation_scope(self):
        document = "knowledge/docs/格式识别与解析复用契约.md"
        base = self.commit_document(document, "# Knowledge format\n")
        head = self.commit_document(document, "# Knowledge format\n\nUpdated contract.\n")
        fields = self.platform_fields(base, head)
        self.assertEqual(fields["scope"], "documentation")
        self.assertEqual(fields["platform_checks"], "documentation")

        mixed = self.commit_document("knowledge/backend/access.py", "# backend change\n")
        self.assertEqual(self.platform_fields(head, mixed)["platform_checks"], "knowledge-backend")

    def test_redis_readiness_excludes_only_unlinked_format_check(self):
        redis = "common/modulelifecycle/redis.go"
        use = 'import "github.com/addp/common/modulelifecycle"\n'
        self.commit_document("common/middleware/logging/logging_test.go", use)
        base = self.commit_document(redis, "package modulelifecycle\n")
        self.commit_document("common/modulelifecycle/redis_batch_test.go", "package modulelifecycle\n")
        head = self.commit_document(redis, "package modulelifecycle\n// batch\n")
        for event in ("pull_request", "push"):
            fields = self.platform_fields(base, head, event)
            self.assertEqual(fields["platform_checks"], "full")
            self.assertEqual(fields["format_docs"], "unaffected")
        self.assertNotIn("format_docs", self.platform_fields(base, head, "schedule"))
        for path in ("common/format/builtin/builtin_test.go", "common/engine/reader.go"):
            base = self.commit_document(path, use)
            head = self.commit_document(redis, "// " + path + "\n")
            self.assertNotIn("format_docs", self.platform_fields(base, head))
            self.commit_document(path, "package other\n")
        head = self.commit_document("Makefile", "all:\n")
        self.assertNotIn("format_docs", self.platform_fields(base, head))

    def test_online_targets_preserve_full_platform_and_shared_execution(self):
        def git(*args):
            return subprocess.check_output(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                                            *args], cwd=self.repository, text=True).strip()

        output = self.repository / ".git" / "scope"
        service = "service/backend/internal/service/periodic.go"
        grants = "system/backend/internal/engineaccess/source_grant.go"
        query = "develop/backend/internal/service/federated_query_service.go"
        execution = "develop/backend/internal/api/execution_handler.go"

        def selection(base, event):
            output.write_text("")
            MODULE.select_platform_scope(self.repository, {
                "ADDP_CI_EVENT": event, "ADDP_CI_PR_BASE": base, "ADDP_CI_BEFORE": base,
                "ADDP_CI_HEAD": git("rev-parse", "HEAD"), "GITHUB_OUTPUT": str(output)})
            fields = dict(line.split("=", 1) for line in output.read_text().splitlines())
            self.assertEqual(fields["platform_checks"], "full")
            return fields.get("online_targets", "")

        for paths, expected in (
            ([service, "service/backend/internal/repository/tables.mysql.sql", "scripts/test/module-platform-deployment.sh"], True),
            ([grants, "system/backend/internal/migration/sql/000359_table_creator_grants.up.sql",
              "system/backend/docs/swagger.yaml", "system/frontend/src/i18n/en.json"], True),
            ([query, "develop/backend/internal/api/query_handler_test.go"], True),
            ([query, execution, "develop/backend/docs/swagger.yaml", "develop/backend/i18n/locales/zh-cn.toml",
              "develop/frontend/src/views/QueryEditor.vue", "develop/frontend/e2e/query-workbench.spec.mjs"], True),
            ([execution], False),
            ([query, "develop/backend/internal/service/workflow_service.go"], False),
            ([query, execution, "scripts/test/raster-workflow-online.py"], False),
            ([query, service], False),
            ([grants, service], False),
            ([service, "scripts/test/online-raster-lineage_test.py"], False),
            ([grants, "system/backend/cmd/online-test-fixture/main.go"], False),
            ([service, "common/format/plugins/geo.go"], False),
            ([service, "service/backend/internal/service/unknown.go"], False),
        ):
            base = git("rev-parse", "HEAD")
            for path in paths:
                target = self.repository / path
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_text(base + "\n")
            git("add", *paths)
            git("commit", "-qm", "sample")
            for event in ("pull_request", "push", "schedule", "workflow_dispatch"):
                with self.subTest(paths=paths, event=event):
                    narrow = expected and event in ("pull_request", "push")
                    targets = selection(base, event)
                    if not narrow or query not in paths:
                        self.assertEqual(targets, "test-online-core-runner" if narrow else "")
                        continue
                    goals = targets.split()
                    self.assertIn("test-hdfs-online-runner", goals)
                    self.assertIn("test-security-online-runner", goals)
                    for goal in ("test-raster-workflow-online-runner", "test-vector-topology-online-runner",
                                 "test-workflow-runtime-health-online-runner", "test-vector-pmtiles-online-runner"):
                        self.assertEqual(goal in goals, execution in paths)
                    plan = subprocess.check_output(
                        ["make", "--no-print-directory", "-n", "test-dev-lifecycle", *goals, "-j1"],
                        cwd=SCRIPT.parents[2], text=True)
                    for command in ("go test -v ./cmd/online-test-fixture",
                                    "-run 'RasterHostedSourcePreparation' -count=1",
                                    "online-security-owner-fixture_test.py", "online-preflight_test.py",
                                    "online-hosted-metric-gate_test.py", "compose-public-origin-online_test.py",
                                    "online-hosted-public-origin-gate_test.py", "scripts/test/online-gate_test.py",
                                    "check-online-ci-registration_test.py", "online-engine-registration_test.py",
                                    "security-mysql-owner-protection-online_test.py",
                                    "transfer-relational-sql-etl-online_test.py"):
                        self.assertEqual(plan.count(command), 1, command)
                    for command in ("scripts/test/changed-gate_test.py", "manager-orc-online_test.py",
                                    "quality-dynamic-binding-online_test.py", "-run Metrics -count=1",
                                    "redis-consumer-flow-online_test.py"):
                        self.assertNotIn(command, plan)
                    self.assertNotIn("-run 'RasterHostedSourcePreparation/", plan)
        base = git("rev-parse", "HEAD")
        git("rm", "-q", service)
        git("commit", "-qm", "delete")
        self.assertEqual(selection(base, "push"), "")
        self.assertEqual(selection("0" * 40, "push"), "")

    def test_full_platform_scopes_only_online_for_reviewed_ci_inputs(self):
        base = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()
        output = self.repository / ".git" / "scope"
        env = {"ADDP_CI_PR_BASE": base, "ADDP_CI_BEFORE": base, "ADDP_CI_HEAD": "HEAD",
               "GITHUB_OUTPUT": str(output)}
        shared = [".github/workflows/platform-ci.yml", "docs/spec/testing/CI与交付规范.md",
                  "scripts/ci/check-online-ci-registration_test.py"]
        build = shared + ["scripts/ci/check-build-registration.py", "scripts/ci/check-build-registration_test.py",
                          "scripts/test/changed-gate.py", "scripts/test/changed-gate_test.py",
                          "scripts/test/prepare-platform-sources.py"]
        online = shared + ["scripts/ci/check-online-ci-registration.py"]
        tables = ["scripts/test/platform_test_scope.py", "scripts/test/changed-gate.py",
                  "scripts/test/changed-gate_test.py", "scripts/test/manager-avro-online_test.py",
                  "docs/spec/testing/CI与交付规范.md"]
        owners = {"test-online-registration-unit", "test-online-dispatcher-unit", "test-redis-core-online-runner",
                  "test-notebook-storage-online-runner", "test-workflow-runtime-health-online-runner"}
        consumers = {"test-execution-retention-online-runner", "test-execution-events-pagination-runner",
                     "test-catalog-browser-local-runner", "test-sql-pool-online-runner", "test-highgo-online-runner",
                     "test-raster-image-export-online-runner", "test-manager-sgm-local-runner",
                     "test-quality-online-runner"}
        selectors = ["scripts/ci/select-module-gate.py", "scripts/ci/select-module-gate_test.py",
                     "scripts/test/changed-gate.py", "scripts/test/changed-gate_test.py",
                     "docs/spec/testing/CI与交付规范.md"]
        for paths, expected in (
            (selectors, {"test-online-registration-unit", "test-online-dispatcher-unit"}),
            (selectors + ["scripts/test/redis-core-http-online_test.py"], owners),
            (selectors + [".github/workflows/platform-ci.yml"], owners),
            (selectors + ["scripts/ci/check-online-ci-registration.py"], owners | consumers),
            (selectors + ["develop/backend/internal/api/notebook.go"], set()),
            (selectors + ["scripts/test/unknown.py"], set()),
            (tables, owners | {"test-manager-online-runner"}),
            (tables + ["scripts/test/online-manager-nfs-fixture_test.py"], owners | {"test-manager-online-runner"}),
            (tables + ["business/scripts/online-manager-nfs-fixture.sh"], set()),
            (tables + ["scripts/test/manager-orc-online_test.py", "scripts/test/tidb-node-read-online_test.py"],
             owners | {"test-manager-online-runner", "test-tidb-online-runner"}),
            (tables + ["scripts/test/manager-avro-online.py"], set()),
            (tables + ["manager/backend/main.go"], set()),
            (build + ["scripts/ci/select-image-services.py", "scripts/ci/select-image-services_test.py"], owners),
            (build, owners), (build + ["scripts/test/redis-core-http-online_test.py"], owners),
            (build + ["scripts/ci/select-module-gate.py", "scripts/ci/select-module-gate_test.py",
                      "scripts/test/platform_test_scope.py"], owners),
            (build + ["scripts/test/pinned_identity.py"], owners | {"test-infra-object-online-runner"}),
            (build + ["scripts/test/infra-object-storage-online_test.py"], owners | {"test-infra-object-online-runner"}),
            (build + ["scripts/test/pinned_identity.py", "system/backend/main.go"], set()),
            (online, owners | consumers), ([], set()),
            (online + ["Makefile"], set()), (build + ["scripts/test/online-gate.py"], set()),
            (build + ["common/execution/events.go"], set()), (online + ["unregistered"], set()),
        ):
            for event in ("pull_request", "push", "schedule", "workflow_dispatch"):
                with self.subTest(paths=paths, event=event), patch.object(MODULE, "changed_files_between", return_value=paths):
                    output.write_text("")
                    MODULE.select_platform_scope(self.repository, env | {"ADDP_CI_EVENT": event})
                    fields = dict(line.split("=", 1) for line in output.read_text().splitlines())
                    self.assertEqual((fields["scope"], fields["platform_checks"]), ("full", "full"))
                    self.assertEqual(set(fields.get("online_targets", "").split()),
                                     expected if event in ("pull_request", "push") else set())

    def test_go_package_tests_keep_workspace_but_only_preflight_platform(self):
        def git(*args):
            return subprocess.check_output(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                                            *args], cwd=self.repository, text=True).strip()

        base = git("rev-parse", "HEAD")
        output = self.repository / "output"
        env = {"ADDP_CI_PR_BASE": base, "ADDP_CI_BEFORE": base, "ADDP_CI_HEAD": "HEAD", "GITHUB_OUTPUT": str(output)}
        for name, expected in (("system/backend/internal/api/cdc_source_replication_test.go", "preflight"),
                               ("common/client/reader_test.go", "preflight"),
                               ("common/execution/state_test.go", "preflight"),
                               ("common/engine/plugin/http_runtime_test.go", "preflight"),
                               ("common/client/reader.go", "full")):
            path = self.repository / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("package fixture\n")
            git("add", name)
            git("commit", "-qm", name)
            for event in ("pull_request", "push"):
                output.write_text("")
                MODULE.select_platform_scope(self.repository, env | {"ADDP_CI_EVENT": event})
                self.assertEqual(f"scope=full\nbase={base}\nplatform_checks={expected}\n", output.read_text())
        output.write_text("")
        MODULE.select_platform_scope(self.repository, env | {"ADDP_CI_EVENT": "workflow_dispatch"})
        self.assertIn("platform_checks=full", output.read_text())

    def test_online_contracts_preserve_shared_inputs_and_independent_jobs(self):
        def git(*args):
            return subprocess.check_output(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                                            *args], cwd=self.repository, text=True).strip()

        def commit(files):
            for name, body in files.items():
                path = self.repository / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(body)
            git("add", ".")
            git("commit", "-qm", "sample")
            return git("rev-parse", "HEAD")

        source = "engines/geopython-workflow/operators/raster_compute.py"
        tests = "engines/geopython-workflow/test_raster_compute.py"
        fixture = "system/backend/cmd/online-test-fixture/main.go"
        runner = "scripts/test/iceberg-table-read-online.py"
        unit = "scripts/test/iceberg-table-read-online_test.py"
        doc = "docs/plan/Iceberg接入验收清单.md"
        code = "def _focal_moments(x): return x\n"
        focal = "def _focal_kernel_sum(x): return x+1\ndef _focal_moments(x): return _focal_kernel_sum(x)\n"
        grid = "".join(f"def raster_{name}(x): return x\n"
                       for name in ("info", "clip", "mosaic", "align", "stack", "select_bands", "update"))
        grid += "def _align_tile_options(): return ()\n"
        tiles = ("_BAND_TILE_OPTIONS = ('COMPRESS=DEFLATE',)\ndef _warp(x): return x\n"
                 + grid.replace("clip(x): return x", "clip(x): return _warp(x)"))
        bands = (grid.replace("_align_tile_options", "_band_copy_tile_options")
                 .replace("stack(x): return x", "stack(x): return _copy_data_bands(x)")
                 .replace("select_bands(x): return x", "select_bands(x): return _copy_data_bands(x)")
                 .replace("align(x): return x", "align(x): return _band_copy_tile_options()")
                 + "def _copy_data_bands(x): return x\n")
        updated = bands.replace("update(x): return x", "update(x): return _band_copy_tile_options()")
        classification = "".join(f"def {name}(x): return x\n" for name in (
            "raster_sieve", "raster_region_group", "raster_boundary_clean",
            "_classification_components", "_sieve_donors", "_boundary_clean_round",
        ))
        d8 = "".join(f"def _d8_{name}(x): return x\n" for name in (
            "topological_order", "flow_length", "upstream_flow_length", "weighted_accumulation", "drainage_basins",
        ))
        code += grid + classification + d8
        focal += grid + classification + d8
        length = code.replace("flow_length(x): return x", "flow_length(x): return x+1")
        weighted = code.replace("weighted_accumulation(x): return x", "weighted_accumulation(x): return x+1")
        labels = code.replace("_classification_components(x): return x", "_classification_components(x): return x+1")
        boundary = labels.replace("_boundary_clean_round(x): return x", "_boundary_clean_round(x): return _boundary_expand(x)")
        boundary += "def _boundary_expand(x): return x\n"
        roles = ('var icebergApplicantPermissions = []string{\n\t"meta.read",\n}\n'
                 'var icebergReviewerPermissions = []string{\n\t"security.review",\n}\n'
                 'var roles = [][]string{icebergApplicantPermissions, icebergReviewerPermissions}\n')
        revised = roles.replace('"meta.read",', '"meta.read", "develop.task.execute",')
        base = commit({source: code, tests: "def test_focal(): assert True\n", fixture: roles, runner: "pass\n", unit: "pass\n", doc: "# A\n"})
        iceberg = {fixture: revised, runner: "x = 1\n", unit: "assert True\n", doc: "# B\n"}
        raster = {source: focal, tests: "def test_focal(): pass\n"}
        out = self.repository / ".git" / "scope"
        for changes, expected in (
            ({source: length, tests: "def test_length(): pass\n"}, "d8-length"),
            ({source: weighted}, "d8-weighted"),
            ({source: code.replace("drainage_basins(x): return x", "drainage_basins(x): return x+1")}, "d8-basins"),
            ({source: weighted.replace("flow_length(x): return x", "flow_length(x): return x+1")}, ""),
            ({source: length.replace("topological_order(x): return x", "topological_order(x): return x+1")}, ""),
            ({source: weighted.replace("weighted_accumulation(x)", "weighted_accumulation(x, y)")}, ""),
            ({source: length, tests: "def fixture(): pass\n"}, ""),
            ({source: weighted, "other.py": "pass\n"}, ""),
            ({source: labels}, "raster-classification"),
            ({source: boundary, tests: "def test_boundary(): pass\n"}, "raster-classification"),
            ({source: labels.replace("raster_sieve(x)", "raster_sieve(x, mask)")}, ""),
            ({source: boundary + "def shared(x): return _boundary_expand(x)\n"}, ""),
            ({source: labels, tests: "def fixture(): pass\n"}, ""),
            ({source: labels, "other.py": "pass\n"}, ""),
            ({source: code.replace(grid, updated), tests: "def test_update(): pass\n"}, "raster-grid"),
            ({source: code.replace(grid, updated.replace("update(x)", "update(x, mask)"))}, ""),
            ({source: code.replace(grid, updated), "other.py": "pass\n"}, ""),
            ({source: code.replace(grid, bands),
              tests: "@pytest.mark.parametrize('i', [1, 2])\ndef test_stack(i): pass\n"}, "raster-grid"),
            ({source: code.replace(grid, bands.replace("stack(x)", "stack(x, y)"))}, ""),
            ({source: code.replace(grid, bands.replace("def raster_select_bands", "@register\ndef raster_select_bands"))}, ""),
            ({source: code.replace(grid, bands), tests: "@pytest.fixture\ndef test_shared(): pass\n"}, ""),
            ({source: code.replace(grid, bands) + "register(raster_stack)\n"}, ""),
            ({source: code.replace(grid, tiles), tests: "def test_tiles(): pass\n"}, "raster-grid"),
            ({source: code.replace(grid, tiles.replace("clip(x)", "clip(x, crs)"))}, ""),
            ({source: code.replace(grid, tiles.replace("('COMPRESS=DEFLATE',)", "options()"))}, ""),
            ({source: code.replace(grid, tiles) + "def shared(): pass\n"}, ""),
            ({source: code.replace(grid, tiles), tests: "def fixture(): pass\n"}, ""),
            ({source: code.replace(grid, tiles), "other.py": "pass\n"}, ""),
            (iceberg, "iceberg"), (raster, "focal"), (iceberg | raster, "both"),
            ({fixture: revised + "func shared() {}\n"}, ""),
            ({fixture: revised.replace('"meta.read"', 'external')}, ""),
            ({fixture: revised + "var other = icebergReviewerPermissions\n"}, ""),
            ({source: focal.replace("moments(x)", "moments(x, y)")}, ""),
            ({source: focal + "def shared(x): return _focal_kernel_sum(x)\n"}, ""),
            (iceberg | {tests: "def shared(): pass\n"}, ""),
            (iceberg | {"unknown.py": "pass\n"}, ""),
        ):
            head = commit(changes)
            events = ["pull_request", "push"]
            if expected in ("both", "raster-grid", "raster-classification", "d8-length", "d8-weighted", "d8-basins"):
                events.extend(["schedule", "workflow_dispatch", "push-no-base"])
            for event in events:
                with self.subTest(head=head, event=event):
                    out.write_text("")
                    MODULE.select_platform_scope(self.repository, {
                        "ADDP_CI_EVENT": event.split("-")[0], "ADDP_CI_HEAD": head,
                        "ADDP_CI_BEFORE": base if event != "push-no-base" else "0" * 40,
                        "ADDP_CI_PR_BASE": base, "GITHUB_OUTPUT": str(out),
                    })
                    values = dict(line.split("=", 1) for line in out.read_text().splitlines())
                    suite = expected if event in {"pull_request", "push"} else ""
                    self.assertEqual(values["scope"], "full")
                    self.assertEqual(values["platform_checks"], "online-contracts" if suite else "full")
                    self.assertEqual(values.get("online_suite", ""), suite)
            git("checkout", "-q", "--detach", base)

    def test_online_contracts_execute_only_selected_targets_and_propagate_failures(self):
        workflow = (SCRIPT.parents[2] / ".github/workflows/platform-ci.yml").read_text()
        step = workflow.split("        id: online-contracts-gate\n", 1)[1].split("      - name:", 1)[0]
        command = step.split("        run: |\n", 1)[1]
        stub = 'python3() { echo "$@"; return "$PY_CODE"; }\n'
        stub += 'make() { echo "$@"; return "$MAKE_CODE"; }\ngo() { echo "$@"; return "$GO_CODE"; }\n'
        for suite in ("iceberg", "focal", "both", "raster-fixture", "raster-grid", "raster-classification", "d8-length", "d8-weighted", "d8-basins", "", "unknown"):
            for py_code, make_code, go_code in ((0, 0, 0), (16, 0, 0), (0, 17, 0), (0, 0, 19)):
                with self.subTest(suite=suite, py=py_code, make=make_code, go=go_code):
                    result = subprocess.run(["bash", "-e", "-c", stub + command], cwd=SCRIPT.parents[2],
                                            env={**os.environ, "SUITE": suite, "PY_CODE": str(py_code),
                                                 "MAKE_CODE": str(make_code),
                                                 "GO_CODE": str(go_code)}, text=True, capture_output=True)
                    if suite in ("d8-length", "d8-weighted", "d8-basins"):
                        self.assertEqual(result.returncode, make_code)
                        names = {"d8-length": ("flow-length", "flow-length-upstream"),
                                 "d8-weighted": ("flow-accumulation-weighted",),
                                 "d8-basins": ("drainage-basins",)}[suite]
                        self.assertEqual(result.stdout.split(), ["test-raster-workflow-online-runner",
                            *(f"test-raster-{name}-d8-online-runner" for name in names)])
                        continue
                    if suite == "raster-classification":
                        self.assertEqual(result.returncode, make_code)
                        self.assertEqual(result.stdout.split(), [
                            f"test-raster-{name}-online-runner" for name in (
                                "workflow", "region-group", "sieve", "sieve-protected", "sieve-area",
                                "boundary-clean", "boundary-clean-two-rounds",
                            )
                        ])
                        continue
                    if suite == "raster-grid":
                        self.assertEqual(result.returncode, make_code)
                        self.assertEqual(result.stdout.split(), ["test-raster-workflow-online-runner",
                                                                 "test-vector-topology-capacity-runner"])
                        continue
                    if suite == "raster-fixture":
                        self.assertEqual(result.returncode, make_code)
                        self.assertEqual(result.stdout.splitlines(), ["test-online-registration-unit"])
                        continue
                    if suite in ("", "unknown"):
                        self.assertEqual((result.returncode, result.stdout), (1, ""))
                        continue
                    self.assertEqual(result.returncode, py_code or make_code or go_code, result.stderr)
                    lines = result.stdout.splitlines()
                    self.assertEqual(lines[0], "scripts/ci/check-online-ci-registration.py --repository .")
                    if py_code:
                        self.assertEqual(len(lines), 1)
                        continue
                    self.assertEqual("circle-weighted-persistence-online_test.py" in result.stdout, suite != "iceberg")
                    self.assertNotIn("percentiles", result.stdout)
                    targets = lines[1 if suite == "iceberg" else 2].split()
                    self.assertNotIn("test-online-registration-unit", targets)
                    self.assertIn("test-online-dispatcher-unit", targets)
                    self.assertEqual("test-iceberg-online-runner" in targets, suite != "focal")
                    self.assertEqual("test-raster-lineage-observer-unit" in targets, suite != "iceberg")
                    self.assertEqual("test-raster-focal-weighted-stddev-preparation" in targets, suite != "iceberg")
                    self.assertEqual("test ./cmd/online-test-fixture" in result.stdout, not make_code)

    def test_redis_browser_contract_runs_real_consumers_and_stops_on_failure(self):
        root = SCRIPT.parents[2]
        workflow = (root / ".github/workflows/platform-ci.yml").read_text()
        step = workflow.split("        id: online-contracts-gate\n", 1)[1].split("      - name:", 1)[0]
        command = step.split("        run: |\n", 1)[1]
        tests = next(line.strip()[1:] for line in (root / "Makefile").read_text().splitlines()
                     if line.startswith("\t@python3 -m unittest scripts/test/redis-consumer-flow-online_test.py"))
        expected = [
            "python3 scripts/ci/check-online-ci-registration.py --repository .",
            "node --check console/frontend/e2e/online/redis-consumer-flow.spec.js",
            tests, "make test-online-dispatcher-unit",
        ]
        stub = 'call() { echo "$@"; if [[ "$1 $2" == "$FAIL" ]]; then return 17; fi; }\n'
        stub += ''.join(f'{exe}() {{ call {exe} "$@"; }}\n' for exe in ("python3", "node", "make", "go"))
        for count in range(len(expected) + 1):
            fail = " ".join(expected[count - 1].split()[:2]) if count else ""
            result = subprocess.run(["bash", "-e", "-c", stub + command], cwd=root, text=True,
                                    env={**os.environ, "SUITE": "redis", "FAIL": fail}, capture_output=True)
            self.assertEqual(result.returncode, 17 if fail else 0, result.stderr)
            self.assertEqual(result.stdout.splitlines(), expected[:count or None])

    def test_histogram_scope_keeps_shared_inputs_and_unproven_changes_full(self):
        def git(*args):
            return subprocess.check_output(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                                            *args], cwd=self.repository, text=True).strip()

        source = "engines/geopython-workflow/operators/raster_compute.py"
        tests = "engines/geopython-workflow/test_raster_compute.py"
        doc = "docs/spec/workflow/栅格算子契约.md"
        original = "def raster_histogram(source, bins=256):\n    return bins\n"
        revised = "def _histogram_edges(n):\n    return n+1\n" + original.replace("return bins", "return _histogram_edges(bins)")
        unit = "def test_stats():\n    assert True\n"

        def commit(code, cases, text, extra=False):
            files = {source: code, tests: cases, doc: text}
            if extra:
                files["common-python/shared.py"] = "pass\n"
            for name, body in files.items():
                path = self.repository / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(body)
                git("add", name)
            git("commit", "-qm", "sample")
            return git("rev-parse", "HEAD")

        base = commit(original, unit, "# Raster\n")
        output = self.repository / ".git" / "scope"
        for code, cases, extra, expected in (
            (revised, unit + "    assert raster_histogram(2)\n", False, "raster-histogram"),
            (revised + "def stats(): return _histogram_edges(2)\n", unit, False, "full"),
            (revised + "def shared(): pass\n", unit, False, "full"),
            (revised.replace("bins=256", "bins=64"), unit, False, "full"),
            (revised, unit + "def source_plan(): pass\n", False, "full"),
            (revised, unit, True, "full"),
            ("def broken(", unit, False, "full"),
            # Source and tests are identical to base. Only the reviewed contract changed.
            (original, unit, False, "documentation"),
        ):
            head = commit(code, cases, "# Results\n", extra)
            for event in ("pull_request", "push", "schedule", "workflow_dispatch"):
                with self.subTest(head=head, event=event):
                    output.write_text("")
                    MODULE.select_platform_scope(self.repository, {
                        "ADDP_CI_EVENT": event, "ADDP_CI_HEAD": head, "ADDP_CI_BEFORE": base,
                        "ADDP_CI_PR_BASE": base, "GITHUB_OUTPUT": str(output),
                    })
                    scope = expected if event in {"pull_request", "push"} else "full"
                    self.assertIn("platform_checks=" + scope, output.read_text().splitlines())
            git("checkout", "-q", "--detach", base)

    def test_pool_checks_keep_schema_ownership_and_propagate_failure_without_swagger(self):
        workflow = (SCRIPT.parents[2] / ".github/workflows/platform-ci.yml").read_text()
        backend = workflow.split("        id: backend-gate\n", 1)[1].split("      - name:", 1)[0]
        self.assertIn("platform_checks == 'common-pool'", backend.splitlines()[0])
        command = backend.split("        run: |\n", 1)[1]
        stub = 'rg() { :; }\nbash() { echo "$*"; }\nmake() { echo "$*"; return "$CODE"; }\n'
        owners = "test-engine-plugin-registration test-execution-fixtures test-projection-store-ownership"
        for module in ("common-pool", "gateway", "system"):
            for code in (0, 17):
                with self.subTest(module=module, code=code):
                    result = subprocess.run(["bash", "-e", "-c", stub + command], capture_output=True,
                                            env={**os.environ, "MODULE": module, "CODE": str(code)}, text=True)
                    self.assertEqual(result.returncode, code)
                    routes = ["scripts/swagger/check-route-coverage.sh system"] if module == "system" and not code else []
                    self.assertEqual(result.stdout.splitlines(), ["rg", owners, *routes])
        self.assertIn("common-pool) result=$BACKEND ;;", workflow)

    def test_backend_platform_checks_require_one_area_and_valid_documentation(self):
        def git(*args):
            return subprocess.check_output(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                                            *args], cwd=self.repository, text=True).strip()

        output = self.repository / ".git" / "selection"
        registry = "system/backend/internal/service/module_registry_service.go"
        doc = "docs/spec/addp模块服务运行日志规范.md"
        queue = "orchestrator/backend/internal/service/execution_advance.go"
        for files, expected in (
            ((registry, doc, "system/backend/internal/middleware/logger_test.go"), "system"),
            (("system/backend/internal/repository/engine_address_mysql_test.go",
              "system/backend/internal/repository/engine_capabilities_postgres_test.go",
              "system/backend/internal/repository/engine_repository.go",
              "system/backend/internal/repository/module_registry_repository.go",
              "system/backend/internal/service/engine_service.go",
              "system/backend/internal/service/health_checker_test.go",
              "system/backend/internal/service/module_registry_observation_test.go"), "system"),
            (("common/execution/events.go", "common/execution/events_test.go",
              "transfer/backend/internal/service/execution_service.go",
              "transfer/backend/internal/service/execution_service_test.go"), "transfer"),
            (("common/execution/events.go", "common/execution/lease.go"), "full"),
            (("transfer/backend/internal/service/execution_service.go", registry), "full"),
            (("system/backend/internal/service/engine_service.go", "system/backend/internal/api/router.go"), "full"),
            ((queue, "orchestrator/backend/internal/service/execution_ownership.go"), "orchestrator"),
            ((registry, "system/backend/internal/repository/module_declaration_postgres_test.go",
              "system/backend/internal/service/module_registry_configuration_test.go",
              "system/backend/internal/service/module_registry_watch.go",
              "system/backend/internal/service/module_registry_watch_test.go"), "system"),
            (("common/engine/plugin/pool_manager.go",), "common-pool"),
            (("common/engine/plugin/pool_manager.go", "common/engine/plugin/pool_manager_test.go"), "common-pool"),
            (("common/engine/plugin/pool_manager.go", "common/engine/plugin/shared_sql_pool_config.go"), "full"),
            (("common/engine/plugin/pool_manager.go", "common/go.mod"), "full"),
            (("gateway/internal/module_discovery.go", "gateway/internal/module_renewal_test.go",
              "gateway/internal/proxy/proxy.go"), "gateway"),
            (("gateway/internal/module_discovery.go", "gateway/internal/middleware/auth.go"), "full"),
            (("gateway/internal/proxy/proxy.go", registry), "full"),
            (("business/scripts/online-raster-profile-curvature-fixture.py",
              "engines/geopython-workflow/test_online_profile_curvature_fixture.py"), "raster-curvature"),
            (("business/scripts/online-raster-curvature-fixture.py",
              "business/scripts/online-raster-profile-curvature-fixture.py",
              "business/scripts/online-raster-plan-curvature-fixture.py",
              "business/scripts/online-raster-tangential-curvature-fixture.py",
              "engines/geopython-workflow/test_online_curvature_fixture.py"), "raster-curvature"),
            (("business/scripts/online-raster-unknown-curvature-fixture.py",), "full"),
            (("business/scripts/online-raster-curvature-fixture.py",
              "engines/geopython-workflow/operators/raster_compute.py"), "full"),
            (("engines/geopython-workflow/test_online_plan_curvature_fixture.py", "common-python/pyproject.toml"), "full"),
            (("business/scripts/online-raster-profile-curvature-fixture.py", "business/scripts/start.sh"), "full"),
            (("engines/spark-workflow/spark_dependencies.py",), "preflight"),
            (("engines/spark-workflow/spark_dependencies.py", "common-python/pyproject.toml"), "full"),
            (("engines/spark-workflow/spark_dependencies.py", "scripts/test/common-spark-table-gate.sh"), "full"),
            ((registry, queue), "full"),
            ((registry, "system/backend/internal/api/router.go"), "full"),
            ((queue, "orchestrator/backend/internal/service/execution_migration.go"), "full"),
            ((registry, ".github/workflows/platform-ci.yml"), "full"),
            ((doc,), "full"),
        ):
            base = git("rev-parse", "HEAD")
            for name in files:
                path = self.repository / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(base + "\n")
                git("add", name)
            git("commit", "-qm", expected)
            env = {"ADDP_CI_PR_BASE": base, "ADDP_CI_BEFORE": base, "ADDP_CI_HEAD": "HEAD",
                   "GITHUB_OUTPUT": str(output)}
            for event in ("pull_request", "push", "schedule", "workflow_dispatch"):
                with self.subTest(files=files, event=event):
                    output.write_text("")
                    MODULE.select_platform_scope(self.repository, env | {"ADDP_CI_EVENT": event})
                    checks = expected if event in ("pull_request", "push") else "full"
                    self.assertIn("scope=full", output.read_text().splitlines())
                    self.assertIn("platform_checks=" + checks, output.read_text().splitlines())
                    targets = [line for line in output.read_text().splitlines() if line.startswith("curvature_targets=")]
                    if checks == "raster-curvature":
                        prefixes = ("profile-",) if len(files) == 2 else ("", "plan-", "profile-", "tangential-")
                        self.assertEqual(["curvature_targets=" + " ".join(
                            f"test-raster-{prefix}curvature-online-runner" for prefix in prefixes
                        )], targets)
                    else:
                        self.assertEqual([], targets)

        (self.repository / doc).write_text("[broken](missing.md)\n")
        (self.repository / registry).write_text("package service\n")
        git("commit", "-qam", "broken link")
        with self.assertRaisesRegex(MODULE.MODULE_GATE.ModuleGateError, "missing repository link"):
            MODULE.select_platform_scope(self.repository, env | {"ADDP_CI_EVENT": "push"})

    def test_frontend_platform_checks_preserve_direct_gates_and_label_consumers(self):
        def git(*args):
            return subprocess.check_output(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                                            *args], cwd=self.repository, text=True).strip()

        base = git("rev-parse", "HEAD")
        output = self.repository / "output"
        env = {"ADDP_CI_PR_BASE": base, "ADDP_CI_BEFORE": base, "ADDP_CI_HEAD": "HEAD", "GITHUB_OUTPUT": str(output)}
        for files, expected in (
            (("manager/frontend/e2e/netcdf-preview.spec.js",
              "manager/frontend/src/stores/explorer.js", "manager/frontend/src/views/DataExplorer.vue",
              "manager/frontend/tests/explorer/revealLocator.test.js",
              "manager/docs/数据预览与资源树实现规范.md"), "frontend\nmanager_labels=false"),
            (("common-frontend/basic/src/components/ImagePreview.vue",
              "common-frontend/basic/src/components/previews/OfficePreview.vue",
              "common-frontend/map/src/components/GeoJsonPreview.vue",
              "manager/frontend/src/components/explorer/NetCDFGlobePreview.vue"), "frontend\nmanager_labels=false"),
            (("manager/docs/数据预览与资源树实现规范.md", "manager/frontend/src/i18n/en.json",
              "manager/frontend/tests/explorer/netcdfGlobe.test.js"), "frontend\nmanager_labels=true"),
            (("manager/backend/main.go",), "full"),
        ):
            for name in files:
                path = self.repository / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text("fixture\n")
                git("add", name)
            git("commit", "-qm", files[0])
            for event in ("pull_request", "push"):
                output.write_text("")
                MODULE.select_platform_scope(self.repository, env | {"ADDP_CI_EVENT": event})
                self.assertEqual(f"scope=full\nbase={base}\nplatform_checks={expected}\n", output.read_text())

    def test_manager_browser_helper_keeps_shared_and_unknown_platform_inputs(self):
        def git(*args):
            return subprocess.check_output(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                                            *args], cwd=self.repository, text=True).strip()

        def add(path, text):
            target = self.repository / path
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text(text)
            git("add", path)
            git("commit", "-qm", path)

        base = git("rev-parse", "HEAD")
        with tempfile.TemporaryDirectory() as folder:
            output = Path(folder) / "scope"
            env = {"ADDP_CI_PR_BASE": base, "ADDP_CI_BEFORE": base, "ADDP_CI_HEAD": "HEAD", "GITHUB_OUTPUT": str(output)}
            for path, text, scope in (
                ("manager/frontend/e2e/tree-support.js", "export const value = 1", "full"),
                ("manager/frontend/e2e/tree.spec.js", "import './tree-support.js'", "frontend"),
                ("manager/frontend/e2e/other.spec.js", "import './tree-support.js'", "frontend"),
                ("manager/backend/main.go", "package main", "full"),
            ):
                add(path, text)
                for event in ("pull_request", "push"):
                    output.write_text("")
                    MODULE.select_platform_scope(self.repository, env | {"ADDP_CI_EVENT": event})
                    self.assertIn(f"platform_checks={scope}", output.read_text().splitlines(), (path, event))

    def test_shared_frontend_unit_files_keep_common_suite_but_not_full_platform(self):
        path = "common-frontend/basic/tests/taskOwnerUrl.test.mjs"
        initial = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()
        base = self.commit_document(path, "before\n")
        head = self.commit_document(path, "after\n")
        output = self.repository / ".git" / "scope"
        fixture = self.commit_document("common-frontend/basic/tests/fixtures/firstHeading.mjs", "fixture\n")
        mixed = self.commit_document("system/backend/main.go", "package main\n")
        for event in ("pull_request", "push"):
            for start, end, scope in ((initial, base, "full"), (base, head, "frontend"),
                                      (base, fixture, "full"), (head, mixed, "full")):
                output.write_text("")
                MODULE.select_platform_scope(self.repository, {
                    "ADDP_CI_EVENT": event, "ADDP_CI_HEAD": end, "ADDP_CI_PR_BASE": start,
                    "ADDP_CI_BEFORE": start, "GITHUB_OUTPUT": str(output),
                })
                self.assertIn("platform_checks=" + scope, output.read_text().splitlines())

    def test_frontend_platform_scope_excludes_online_discovery_and_mixed_inputs(self):
        approval = ["common-frontend/basic/src/utils/engineApprovalInitialization.mjs",
                    "common-frontend/basic/tests/engineApprovalInitialization.test.mjs",
                    "system/frontend/e2e/engine-data-authorization.e2e.js"]
        self.assertTrue(MODULE.frontend_platform_only(approval))
        for name in ("console/frontend/e2e/online/compose-public-origin.spec.js",
                     "manager/frontend/src/stores/other.js", "common-frontend/basic/src/components/previews/loader.js",
                     "console/frontend/e2e/catalog-domain-overview.spec.js",
                     "manager/frontend/e2e/geometry-preview-support.js", "manager/frontend/tests/previewGeometryWire.test.js",
                     "common-frontend/basic/src/utils/executionFailure.mjs", "common-frontend/basic/src/i18n/en.json",
                     "system/frontend/package-lock.json", "system/frontend/src/router/index.js",
                     "system/backend/internal/api/access_test.go", ".github/workflows/platform-ci.yml"):
            with self.subTest(path=name):
                self.assertFalse(MODULE.frontend_platform_only([*approval, name]))

    def test_external_format_pr_uses_only_format_platform_checks(self):
        base = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()
        paths = ["common/format/external/table.go", "docs/spec/addp外部格式插件协议.md"]
        for rel in paths:
            path = self.repository / rel
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("fixture\n", encoding="utf-8")
        subprocess.run(["git", "add", *paths], cwd=self.repository, check=True)
        subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                        "commit", "-qm", "external format"], cwd=self.repository, check=True)
        output = self.repository / "output"
        env = {"ADDP_CI_EVENT": "pull_request", "ADDP_CI_PR_BASE": base, "ADDP_CI_HEAD": "HEAD",
               "GITHUB_OUTPUT": str(output)}
        MODULE.select_platform_scope(self.repository, env)
        self.assertEqual(f"scope=full\nbase={base}\nplatform_checks=external-format\n", output.read_text())
        output.write_text("")
        MODULE.select_platform_scope(self.repository, env | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": base})
        self.assertEqual(f"scope=full\nbase={base}\nplatform_checks=full\n", output.read_text())
        for other in ("common/format/external/tenant.go", "common/client/system_format_reader.go",
                      "system/authorization/manifest.yaml",
                      "common/go.mod", ".github/workflows/platform-ci.yml"):
            with self.subTest(other=other):
                self.assertFalse(MODULE.external_table_format_only(paths + [other]))
        self.assertFalse(MODULE.external_table_format_only(paths[1:]))

    def test_root_instruction_change_uses_documentation_gate_and_checks_links(self):
        base = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()
        document = self.repository / "AGENTS.md"
        document.write_text("# 协作约定\n\n[标准入口](Makefile)\n", encoding="utf-8")
        guide = self.repository / "scripts/CLAUDE.md"
        guide.parent.mkdir(exist_ok=True)
        guide.write_text("[协作约定](../AGENTS.md#协作约定)\n")
        subprocess.run(["git", "add", "AGENTS.md", "scripts/CLAUDE.md"], cwd=self.repository, check=True)
        subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-qm", "instructions"],
                       cwd=self.repository, check=True)

        scope_output = self.repository.parent / (self.repository.name + "-scope.out")
        self.addCleanup(scope_output.unlink, missing_ok=True)
        MODULE.select_platform_scope(self.repository, {
            "ADDP_CI_EVENT": "pull_request", "ADDP_CI_PR_BASE": base, "ADDP_CI_HEAD": "HEAD",
            "GITHUB_OUTPUT": str(scope_output),
        })
        self.assertEqual(f"scope=documentation\nbase={base}\nplatform_checks=documentation\n", scope_output.read_text())

        command = [sys.executable, str(SCRIPT), "--repository", str(self.repository), "--base-ref", base]
        passed = subprocess.run(command, capture_output=True, text=True, check=True)
        self.assertIn("documentation T0", passed.stdout)
        document.write_text("# 协作约定\n\n[标准入口](missing.md)\n", encoding="utf-8")
        failed = subprocess.run(command, capture_output=True, text=True, check=False)
        self.assertEqual(1, failed.returncode)
        self.assertIn("AGENTS.md: missing repository link target missing.md", failed.stderr)

    def test_ci_scope_preserves_non_document_paths_renamed_to_documentation(self):
        base = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()
        folder = self.repository / "docs/plan"
        folder.mkdir(parents=True)
        document = folder / "大纲.md"
        document.write_text("# 大纲\n", encoding="utf-8")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-qm", "docs"],
                       cwd=self.repository, check=True)
        environment = {
            "ADDP_CI_EVENT": "pull_request", "ADDP_CI_PR_BASE": base, "ADDP_CI_HEAD": "HEAD",
            "GITHUB_OUTPUT": str(self.repository / "output"),
        }
        MODULE.select_platform_scope(self.repository, environment)
        output = Path(environment["GITHUB_OUTPUT"])
        self.assertEqual(f"scope=documentation\nbase={base}\nplatform_checks=documentation\n", output.read_text())
        output.write_text("")
        MODULE.select_platform_scope(self.repository, environment | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": base})
        self.assertEqual(f"scope=documentation\nbase={base}\nplatform_checks=documentation\n", output.read_text())
        for event in ("schedule", "workflow_dispatch", "push"):
            with self.subTest(event=event):
                output.write_text("")
                MODULE.select_platform_scope(self.repository, environment | {"ADDP_CI_EVENT": event})
                self.assertEqual("scope=full\nbase=\nplatform_checks=full\n", output.read_text())
        subprocess.run(["git", "mv", "sample/backend/go.mod", "docs/plan/旧编译输入.md"],
                       cwd=self.repository, check=True)
        files = MODULE.changed_files(self.repository, base)
        self.assertIn("sample/backend/go.mod", files)
        self.assertIn("docs/plan/旧编译输入.md", files)
        self.assertFalse(MODULE.documentation_only(files))
        subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-qm", "rename"],
                       cwd=self.repository, check=True)
        output.write_text("")
        MODULE.select_platform_scope(self.repository, environment | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": base})
        self.assertEqual(f"scope=full\nbase={base}\nplatform_checks=full\n", output.read_text())

    def test_ci_selectors_compare_the_synthetic_merge_to_its_first_parent(self):
        def git(*args):
            return subprocess.check_output(
                ["git", "-c", "user.name=Test", "-c", "user.email=test@example.com", *args],
                cwd=self.repository, text=True,
            ).strip()

        shared = self.repository / "scripts/test"
        shared.mkdir(parents=True)
        for script in (SCRIPT, SCRIPT.with_name("module-gate.py")):
            (shared / script.name).write_bytes(script.read_bytes())
        (self.repository / "common/source.go").write_text("package common\n", encoding="utf-8")
        git("add", ".")
        git("commit", "-qm", "selector fixtures")
        stale = git("rev-parse", "HEAD")
        (self.repository / "common/main-only.go").write_text("package common\n", encoding="utf-8")
        git("add", ".")
        git("commit", "-qm", "main advances")
        actual = git("rev-parse", "HEAD")

        git("switch", "-qc", "pr", stale)
        report = self.repository / "docs/plan/report.md"
        report.parent.mkdir(parents=True)
        report.write_text("# Validation\n", encoding="utf-8")
        git("add", ".")
        git("commit", "-qm", "PR report")
        git("switch", "-q", "--detach", actual)
        git("merge", "--no-ff", "-qm", "GitHub merge result", "pr")
        merged = git("rev-parse", "HEAD")
        output = self.repository / "output"
        environment = os.environ | {
            "ADDP_CI_EVENT": "pull_request", "ADDP_CI_PR_BASE": stale, "ADDP_CI_HEAD": merged,
            "GITHUB_REF": "refs/pull/44/merge", "GITHUB_OUTPUT": str(output),
        }
        ci = SCRIPT.parents[1] / "ci"
        commands = {
            "platform": [sys.executable, str(SCRIPT), "--platform-ci"],
            "module": [sys.executable, str(ci / "select-module-gate.py"), "--module", "sample"],
            "paths": ["bash", str(ci / "select-gate-by-paths.sh"), "Shared", "common/*"],
            "images": [sys.executable, str(ci / "select-image-services.py")],
        }
        for name, command in commands.items():
            with self.subTest(selector=name):
                output.write_text("")
                failed = subprocess.run(command, cwd=self.repository, capture_output=True, text=True,
                                        env=environment | {"ADDP_CI_HEAD": actual})
                self.assertNotEqual(0, failed.returncode)
                self.assertIn("expected two parents", failed.stderr)
                self.assertEqual("", output.read_text())

        def check_selection(head, scope, run, images, *, repository=self.repository):
            expectations = (f"scope={scope}\nbase={actual}\nplatform_checks={scope}\n", run, run, images)
            for (name, command), expected in zip(commands.items(), expectations, strict=True):
                with self.subTest(selector=name, scope=scope):
                    output.write_text("")
                    result = subprocess.run(command, cwd=repository, env=environment | {"ADDP_CI_HEAD": head},
                                            capture_output=True, text=True, check=True)
                    self.assertEqual(expected, result.stdout if name == "images" else output.read_text())

        check_selection(merged, "documentation", "run=false\n", "\n")
        # Reproduce the PR checkout. The event base is stale and absent in the
        # shallow clone. Depth one must fail rather than imply an empty diff.
        with tempfile.TemporaryDirectory() as directory:
            for depth in (1, 2):
                shallow = Path(directory) / str(depth)
                git("clone", "-q", "-c", "advice.detachedHead=false", "--depth", str(depth), "--no-tags", self.repository.as_uri(), str(shallow))
                if depth == 1:
                    for name, command in commands.items():
                        with self.subTest(selector=name, depth=depth):
                            output.write_text("")
                            result = subprocess.run(command, cwd=shallow, env=environment,
                                                    text=True, capture_output=True)
                            self.assertNotEqual(result.returncode, 0)
                            self.assertIn("expected two parents", result.stderr)
                            self.assertEqual(output.read_text(), "")
                else:
                    check_selection(merged, "documentation", "run=false\n", "\n", repository=shallow)
                    # test-platform-review also needs the recorded SHA:path,
                    # which can predate both parents of the tested merge.
                    source = f"{stale}:common/source.go"
                    self.assertNotEqual(0, subprocess.run(
                        ["git", "show", source], cwd=shallow, capture_output=True,
                    ).returncode)
                    git("-C", str(shallow), "fetch", "-q", "--unshallow", "origin", merged)
                    self.assertEqual(merged, git("-C", str(shallow), "rev-parse", "HEAD"))
                    self.assertEqual("package common", git("-C", str(shallow), "show", source))
        git("switch", "-q", "pr")
        git("mv", "common/source.go", "docs/plan/previous-input.md")
        git("commit", "-qm", "rename a shared input")
        git("switch", "-q", "--detach", actual)
        git("merge", "--no-ff", "-qm", "GitHub merge result with removed source", "pr")
        mixed = git("rev-parse", "HEAD")
        check_selection(mixed, "full", "run=true\n", "system-backend,sample-backend\n")
        with tempfile.TemporaryDirectory() as directory:
            git("clone", "-q", "-c", "advice.detachedHead=false", "--depth", "2", "--no-tags",
                self.repository.as_uri(), directory)
            check_selection(mixed, "full", "run=true\n", "system-backend,sample-backend\n",
                            repository=Path(directory))

    def test_documentation_gate_checks_relative_targets_anchors_and_actions_references(self):
        path = "docs/spec/testing/scenarios/业务.md"
        document = self.repository / path
        document.parent.mkdir(parents=True)
        document.write_text("# 业务\n\n[历史](#业务)\n", encoding="utf-8")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-qm", "docs"],
                       cwd=self.repository, check=True)
        good = document.read_text(encoding="utf-8") + (
            '## 5.2.4 报告\n\n<a id="exact-evidence"></a>\n\n'
            '[报告](#524-报告) [独立入口][evidence] [Make](../../../../Makefile)\n\n'
            '[evidence]: #exact-evidence\n'
            '[原始作业](https://github.com/pampa0629/addp/actions/runs/123/job/456)\n'
            '```md\n[example](untracked.md)\n```\n'
        )
        document.write_text(good, encoding="utf-8")
        MODULE.validate_documentation(self.repository, "HEAD", [path])
        document.write_text(good.replace("# 业务", "# 新标题", 1), encoding="utf-8")
        with self.assertRaisesRegex(MODULE.MODULE_GATE.ModuleGateError, "missing Markdown anchor #业务"):
            MODULE.validate_documentation(self.repository, "HEAD", [path])
        for link, diagnostic in (
            ("../../../../missing.md", "missing repository link target"),
            ("#missing-anchor", "missing Markdown anchor"),
            ("https://github.com/pampa0629/addp/actions/runs/123/job/example", "invalid Actions evidence link"),
        ):
            with self.subTest(link=link):
                document.write_text(good + f"\n[错误]({link})\n", encoding="utf-8")
                with self.assertRaisesRegex(MODULE.MODULE_GATE.ModuleGateError, diagnostic):
                    MODULE.validate_documentation(self.repository, "HEAD", [path])
        document.write_text(good + "\n末尾有空白  \n", encoding="utf-8")
        with self.assertRaises(subprocess.CalledProcessError):
            MODULE.validate_documentation(self.repository, "HEAD", [path])
        document.write_text(good, encoding="utf-8")
        untracked = "docs/plan/未暂存.md"
        new_document = self.repository / untracked
        new_document.parent.mkdir(parents=True)
        new_document.write_text("# 新文档\n", encoding="utf-8")
        MODULE.validate_documentation(self.repository, "HEAD", [path, untracked])
        new_document.write_text("# 新文档  \n", encoding="utf-8")
        with self.assertRaises(subprocess.CalledProcessError):
            MODULE.validate_documentation(self.repository, "HEAD", [path, untracked])

    def test_product_build_changes_select_frontend_registration_consumers(self):
        path = self.repository / "sample/frontend/tests/registration.test.mjs"
        path.parent.mkdir(parents=True)
        path.write_text("read('scripts/build/build-images.sh')\nread('scripts/build/push-images.sh')\n")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        for frontend in (False, True):
            for changed, expected in (
                ("scripts/build/build-images.sh", ["sample"]),
                ("scripts/build/push-images.sh", ["sample"]),
                ("scripts/build/package.sh", []),
                ("scripts/prod/release-images.py", []),
                ("scripts/docs/构建打包与推送.md", []),
            ):
                with self.subTest(path=changed, frontend=frontend):
                    self.assertEqual(expected, MODULE.affected_modules(self.repository, [changed], frontend=frontend))
        release_step = MODULE.plan_changed(self.repository, ["scripts/prod/release-images.py"])
        self.assertEqual([MODULE.MODULE_GATE.platform_step(self.repository)], release_step)

    def test_agent_model_definition_change_selects_producer_and_consumer(self) -> None:
        path = self.repository / "ontology/backend/go.mod"
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("module example.com/ontology\n")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        self.assertEqual(["agent", "ontology"], MODULE.affected_modules(
            self.repository, ["ontology/backend/internal/platform/transfer.json"]))
        self.assertEqual(["ontology"], MODULE.affected_modules(
            self.repository, ["ontology/backend/internal/platform/transfer.review.json"]))

    def test_native_gdal_preparation_selects_both_real_consumers(self):
        for relative in ("manager/backend/go.mod", "engines/duckdb/go.mod"):
            path = self.repository / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("module example.com/native\n")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        for path in ("scripts/dev/gdal-env.sh", "scripts/dev/gdal-arrow.py"):
            self.assertEqual(["engines", "manager"], MODULE.affected_modules(self.repository, [path]))
        self.assertEqual(["engines"], MODULE.affected_modules(self.repository, ["scripts/dev/geopython-workflow.sh"]))
        self.assertEqual(["engines"], MODULE.affected_modules(self.repository, ["scripts/dev/jupyter-env.sh"]))
        for path in ("engines/geopython-workflow/native/netcdf_preflight.c",
                     "business/scripts/online-netcdf-fixture.py", "business/testdata/netcdf4/nc4-int32.nc"):
            self.assertEqual(["engines"], MODULE.affected_modules(self.repository, [path]))

    def test_object_contract_fixture_selects_both_languages(self):
        modules = MODULE.affected_modules(self.repository, ["common/infra/objectstore/testdata/contract.json"])
        self.assertIn("common", modules)
        self.assertIn("common-python", modules)
        self.assertIn("common-python", MODULE.affected_modules(self.repository, ["scripts/infra/init-minio.sh"]))

    def test_common_changes_expand_to_go_consumers(self) -> None:
        self.assertEqual(
            ["common", "sample"],
            MODULE.affected_modules(self.repository, ["common/client/system.go"]),
        )

    def test_node_policy_selects_all_frontend_consumers(self) -> None:
        for path in (".node-version", "scripts/utils/node-runtime.sh"):
            self.assertEqual(["agent", "alias", "other", "sample"],
                             MODULE.affected_modules(self.repository, [path]))

    def test_common_python_health_changes_select_importing_runtime_owner(self) -> None:
        for name, content in {
            "engines/workflow/requirements.txt": "Flask==3.0.0\n",
            "engines/workflow/api_server.py": "from addp_common.workflow_runtime.health import runtime_health\n",
            "engines/runtime/CMakeLists.txt": "cmake_minimum_required(VERSION 3.20)\n",
        }.items():
            path = self.repository / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(content)
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        self.assertEqual(["agent", "common-python", "engines"], MODULE.affected_modules(
            self.repository, ["common-python/addp_common/workflow_runtime/health.py"]))

    def test_shared_browser_launcher_selects_its_package_consumers(self) -> None:
        package = self.repository / 'other/frontend/package.json'
        package.write_text('{"scripts":{"test:e2e":"node ../../scripts/test/frontend-browser-gate.mjs"}}')
        self.assertEqual(['other'], MODULE.affected_modules(self.repository, ['scripts/test/frontend-browser-gate.mjs']))

    def test_raster_physical_fixture_and_scene_changes_select_native_engine_gate(self) -> None:
        module = self.repository / 'engines/duckdb/go.mod'
        module.parent.mkdir(parents=True)
        module.write_text('module example.com/duckdb\n')
        subprocess.run(['git', 'add', '.'], cwd=self.repository, check=True)
        for path in ('business/scripts/online-vector-topology-fixture.py','business/scripts/online-raster-tri-fixture.py','business/scripts/online-raster-roughness-fixture.py','business/scripts/online-raster-surface-area-fixture.py','business/scripts/online-raster-line-of-sight-fixture.py','business/scripts/online-raster-twi-fixture.py', 'business/scripts/online-raster-spi-fixture.py', 'business/scripts/online-raster-sieve-fixture.py', 'business/scripts/online-raster-focal-percentile-fixture.py', 'business/scripts/online-raster-focal-variety-fixture.py','business/scripts/online-raster-focal-circle-fixture.py', 'business/scripts/online-raster-focal-circle-orthogonal-fixture.py', 'business/scripts/online-raster-focal-circle-weighted-fixture.py', 'business/scripts/online-raster-boundary-clean-two-rounds-fixture.py','business/scripts/online-raster-region-group-fixture.py','business/scripts/online-raster-focal-weighted-mean-fixture.py','business/scripts/online-raster-focal-weighted-stddev-fixture.py','business/scripts/online-raster-focal-weighted-sum-fixture.py','business/scripts/online-raster-proximity-rectangular-fixture.py', 'business/scripts/online-raster-proximity-orthogonal-fixture.py', 'business/scripts/online-raster-sieve-protected-fixture.py','business/scripts/online-raster-sieve-area-fixture.py','scripts/test/raster-tri-persistence-online.py','scripts/test/raster-roughness-persistence-online.py','scripts/test/raster-surface-area-persistence-online.py','scripts/test/raster-line-of-sight-persistence-online.py','scripts/test/raster-twi-persistence-online.py', 'scripts/test/raster-spi-persistence-online.py', 'scripts/test/raster-sieve-persistence-online.py', 'scripts/test/raster-focal-percentile-persistence-online.py', 'scripts/test/raster-focal-variety-persistence-online.py','scripts/test/raster-focal-circle-persistence-online.py', 'scripts/test/raster-focal-circle-orthogonal-persistence-online.py', 'scripts/test/raster-focal-circle-weighted-persistence-online.py', 'scripts/test/raster-boundary-clean-two-rounds-persistence-online.py','scripts/test/raster-region-group-persistence-online.py','scripts/test/raster-focal-weighted-mean-persistence-online.py','scripts/test/raster-focal-weighted-stddev-persistence-online.py','scripts/test/raster-focal-weighted-sum-persistence-online.py','scripts/test/raster-proximity-rectangular-persistence-online.py', 'scripts/test/raster-proximity-orthogonal-persistence-online.py', 'scripts/test/raster-sieve-protected-persistence-online.py','scripts/test/raster-sieve-area-persistence-online.py','business/scripts/online-raster-disk-pressure-fixture.py','scripts/test/raster-disk-pressure-online.py','business/scripts/online-raster-band-recommendation-fixture.py','scripts/test/raster-band-recommendation-workflow-online.py','business/scripts/online-raster-statistics-percentile-fixture.py', 'business/scripts/online-raster-statistics-percentiles-fixture.py', 'business/scripts/online-raster-zonal-percentile-fixture.py', 'business/scripts/online-raster-zonal-percentiles-fixture.py','business/scripts/online-raster-zonal-class-frequency-fixture.py','business/scripts/online-raster-zonal-weighted-fixture.py','business/scripts/online-raster-zonal-weighted-stddev-fixture.py', 'business/scripts/online-vector-zonal-percentile-fixture.py', 'business/scripts/online-vector-zonal-percentiles-fixture.py','business/scripts/online-raster-sample-points-fixture.py','business/scripts/online-raster-sample-points-bilinear-fixture.py', 'business/scripts/online-vector-zonal-class-frequency-fixture.py', 'business/scripts/online-raster-sample-lines-fixture.py', 'business/scripts/online-raster-interpolate-idw-fixture.py', 'business/scripts/online-raster-interpolate-idw-min-points-fixture.py', 'business/scripts/online-raster-interpolate-idw-max-points-fixture.py', 'business/scripts/online-raster-interpolate-idw-power-fixture.py', 'business/scripts/online-raster-point-density-fixture.py', 'business/scripts/online-raster-line-density-fixture.py', 'business/scripts/online-raster-line-density-weighted-fixture.py', 'business/scripts/online-raster-line-kernel-density-fixture.py', 'business/scripts/online-raster-point-kernel-density-fixture.py', 'business/scripts/online-raster-point-density-weighted-fixture.py', 'business/scripts/online-raster-focal-percentiles-fixture.py', 'business/scripts/online-raster-focal-square-seven-fixture.py','business/scripts/online-vector-zonal-weighted-fixture.py','business/scripts/online-vector-zonal-weighted-stddev-fixture.py','business/scripts/online-vector-zonal-area-weighted-fixture.py','business/scripts/online-vector-zonal-area-weighted-stddev-fixture.py','scripts/test/raster-statistics-percentile-workflow-online.py', 'scripts/test/raster-statistics-percentiles-workflow-online.py', 'scripts/test/raster-zonal-percentile-persistence-online.py', 'scripts/test/raster-zonal-percentiles-persistence-online.py','scripts/test/raster-zonal-class-frequency-persistence-online.py','scripts/test/raster-zonal-weighted-persistence-online.py','scripts/test/raster-zonal-weighted-stddev-persistence-online.py', 'scripts/test/vector-zonal-percentile-persistence-online.py', 'scripts/test/vector-zonal-percentiles-persistence-online.py','scripts/test/raster-sample-points-persistence-online.py','scripts/test/raster-sample-points-bilinear-persistence-online.py', 'scripts/test/vector-zonal-class-frequency-persistence-online.py', 'scripts/test/raster-sample-lines-persistence-online.py', 'scripts/test/raster-interpolate-idw-persistence-online.py', 'scripts/test/raster-interpolate-idw-min-points-persistence-online.py', 'scripts/test/raster-interpolate-idw-max-points-persistence-online.py', 'scripts/test/raster-interpolate-idw-power-persistence-online.py', 'scripts/test/raster-point-density-persistence-online.py', 'scripts/test/raster-line-density-persistence-online.py', 'scripts/test/raster-line-density-weighted-persistence-online.py', 'scripts/test/raster-line-kernel-density-persistence-online.py', 'scripts/test/raster-point-kernel-density-persistence-online.py', 'scripts/test/raster-point-density-weighted-persistence-online.py', 'scripts/test/raster-focal-percentiles-persistence-online.py','scripts/test/vector-zonal-weighted-persistence-online.py','scripts/test/vector-zonal-weighted-stddev-persistence-online.py','scripts/test/vector-zonal-area-weighted-persistence-online.py','scripts/test/vector-zonal-area-weighted-stddev-persistence-online.py','business/scripts/online-raster-nibble-capacity-fixture.py','scripts/test/raster-nibble-capacity-online.py','business/scripts/online-raster-nibble-fixture.py','scripts/test/raster-nibble-persistence-online.py','business/scripts/online-raster-fill-depressions-fixture.py','business/scripts/online-raster-flow-direction-d8-fixture.py', 'business/scripts/online-raster-flow-accumulation-d8-fixture.py', 'business/scripts/online-raster-drainage-basins-d8-fixture.py', 'business/scripts/online-raster-flow-length-d8-fixture.py', 'business/scripts/online-raster-flow-accumulation-area-d8-fixture.py', 'business/scripts/online-raster-distance-to-stream-d8-fixture.py', 'business/scripts/online-raster-hand-d8-fixture.py', 'business/scripts/online-raster-curvature-fixture.py', 'business/scripts/online-raster-profile-curvature-fixture.py', 'business/scripts/online-raster-tangential-curvature-fixture.py', 'business/scripts/online-raster-flow-length-upstream-d8-fixture.py', 'business/scripts/online-raster-stream-order-d8-fixture.py', 'business/scripts/online-raster-stream-shreve-d8-fixture.py','business/scripts/online-raster-stream-to-vector-d8-fixture.py', 'business/scripts/online-raster-stream-link-d8-fixture.py', 'business/scripts/online-raster-flow-accumulation-weighted-d8-fixture.py', 'business/scripts/online-raster-watershed-d8-fixture.py', 'business/scripts/online-raster-subcatchments-d8-fixture.py','business/scripts/online-raster-snap-pour-points-fixture.py','scripts/test/raster-fill-depressions-persistence-online.py','scripts/test/raster-flow-direction-d8-persistence-online.py', 'scripts/test/raster-flow-accumulation-d8-persistence-online.py', 'scripts/test/raster-drainage-basins-d8-persistence-online.py', 'scripts/test/raster-flow-length-d8-persistence-online.py', 'scripts/test/raster-flow-accumulation-area-d8-persistence-online.py', 'scripts/test/raster-distance-to-stream-d8-persistence-online.py', 'scripts/test/raster-hand-d8-persistence-online.py', 'scripts/test/raster-curvature-persistence-online.py', 'scripts/test/raster-profile-curvature-persistence-online.py', 'scripts/test/raster-tangential-curvature-persistence-online.py', 'scripts/test/raster-flow-length-upstream-d8-persistence-online.py', 'scripts/test/raster-stream-order-d8-persistence-online.py', 'scripts/test/raster-stream-shreve-d8-persistence-online.py','scripts/test/raster-stream-to-vector-d8-persistence-online.py', 'scripts/test/raster-stream-link-d8-persistence-online.py', 'scripts/test/raster-flow-accumulation-weighted-d8-persistence-online.py', 'scripts/test/raster-watershed-d8-persistence-online.py', 'scripts/test/raster-subcatchments-d8-persistence-online.py','scripts/test/raster-snap-pour-points-persistence-online.py','business/scripts/online-raster-thin-fixture.py','scripts/test/raster-thin-persistence-online.py','business/scripts/online-raster-boundary-clean-fixture.py','scripts/test/raster-boundary-clean-persistence-online.py','business/scripts/online-raster-focal-mode-fixture.py','scripts/test/raster-focal-mode-persistence-online.py','business/scripts/online-vector-zonal-statistics-fixture.py','scripts/test/vector-zonal-statistics-persistence-online.py','business/scripts/online-raster-proximity-fixture.py','scripts/test/raster-proximity-persistence-online.py','business/scripts/online-raster-focal-statistics-fixture.py','scripts/test/raster-focal-statistics-persistence-online.py','business/scripts/online-raster-zonal-statistics-fixture.py','scripts/test/raster-zonal-statistics-persistence-online.py','business/scripts/online-vector-rasterize-fixture.py','scripts/test/vector-rasterize-persistence-online.py','business/scripts/online-raster-polygonize-fixture.py', 'scripts/test/raster-polygonize-persistence-online.py',
                     'scripts/utils/online_vector_persistence.py', 'scripts/utils/online_nfs_fixture.py', 'business/scripts/online-raster-contour-fixture.py', 'scripts/test/raster-contour-persistence-online.py',
                     'business/scripts/online-raster-minio-fixture.py', 'scripts/test/raster-workflow-online.py',
                     'scripts/test/raster-image-export-online.py', 'scripts/test/raster-image-export-online_test.py',
                     'business/scripts/online-raster-capacity-fixture.py', 'scripts/test/raster-workflow-capacity-online.py',
                     'scripts/test/vector-topology-capacity.py', 'scripts/test/vector-topology-capacity_test.py', 'scripts/utils/capacity_resources.py'):
            with self.subTest(path=path):
                self.assertEqual(['engines'], MODULE.affected_modules(self.repository, [path]))
        self.assertEqual([], MODULE.affected_modules(self.repository, ['business/scripts/unrelated.py']))

    def test_changed_platform_uses_the_same_t2_environment_isolation(self) -> None:
        step = MODULE.plan_changed(self.repository, ["sample/backend/example.go"])[0]
        self.assertEqual(MODULE.MODULE_GATE.platform_step(self.repository), step)
        environment = MODULE.MODULE_GATE.step_environment(step, {
            "ADDP_SYSTEM_POSTGRES_TEST_DSN": "postgres://test",
            "ADDP_POSTGRES_INTEGRATION": "1",
            "UNRELATED_TEST_FLAG": "kept",
        })
        self.assertEqual({"UNRELATED_TEST_FLAG": "kept"}, environment)

    def test_owned_compose_change_selects_declared_gate_owner(self) -> None:
        path = self.repository / "scripts/test/sample-graph-gate.sh"
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("# ADDP_T2_OWNED_SERVICES=graph\n# ADDP_T2_COMPOSE_FILE=scripts/test/isolated.yml\n")
        self.assertEqual(["sample"], MODULE.affected_modules(self.repository, ["scripts/test/isolated.yml"]))

    def test_declared_external_inputs_select_gate_owner(self) -> None:
        path = self.repository / "scripts/test/sample-graph-gate.sh"
        path.parent.mkdir(parents=True, exist_ok=True)
        release = ["scripts/prod/release-images.py"]
        path.write_text("# ADDP_T2_INPUT_FILES=docker-compose.infra.yml .env.example scripts/prod/release-images.py\n")
        self.assertEqual(["sample"], MODULE.affected_modules(self.repository, ["docker-compose.infra.yml"]))
        self.assertEqual(["sample"], MODULE.affected_modules(self.repository, [".env.example"]))
        self.assertEqual(["sample"], MODULE.affected_modules(self.repository, release))
        self.assertEqual([], MODULE.affected_modules(self.repository, release, frontend=True))

    def test_mysql_platform_fixture_changes_select_existing_database_gates(self) -> None:
        repository = Path(__file__).resolve().parents[2]
        for path, owners in (
            ("scripts/test/docker-compose.local-macos-ci.yml", {"common"}),
            ("scripts/test/meta-database-restart-contract.py", {"common", "meta"}),
            ("scripts/test/common-mysql-data-protection-gate.sh", {"common", "orchestrator", "workbench"}),
            ("scripts/test/module-platform-startup.py", {"workbench"}),
        ):
            with self.subTest(path=path):
                self.assertTrue(owners.issubset(MODULE.affected_modules(repository, [path])))

    def test_system_browser_login_inputs_select_system_iam(self) -> None:
        repository = Path(__file__).resolve().parents[2]
        for path in (
            "scripts/test/system-iam-browser-login.mjs",
            "console/frontend/e2e/online/local-identity-support.mjs",
            "workbench/frontend/src/views/Login.vue",
            "portal/frontend/package-lock.json",
            "common-frontend/basic/src/components/AuthLoginFlow.vue",
        ):
            with self.subTest(path=path):
                self.assertIn("system", MODULE.affected_modules(repository, [path]))

    def test_declared_subtree_selects_owner_for_deleted_input_without_prefix_collision(self) -> None:
        path = self.repository / "scripts/test/sample-graph-gate.sh"
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("# ADDP_T2_INPUT_FILES=shared-input/\n")
        self.assertEqual(["sample"], MODULE.affected_modules(self.repository, ["shared-input/deleted.txt"]))
        self.assertEqual([], MODULE.affected_modules(self.repository, ["shared-input-other/other.txt"]))

    def test_orchestrator_changes_include_quality_reference_gate(self) -> None:
        for name in ("quality", "orchestrator"):
            path = self.repository / name / "backend" / "go.mod"
            path.parent.mkdir(parents=True)
            path.write_text("module example.com/" + name + "\n", encoding="utf-8")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        self.assertEqual(
            ["orchestrator", "quality"],
            MODULE.affected_modules(self.repository, ["orchestrator/backend/migrations/005_quality_plan_references.sql"]),
        )

    def test_common_frontend_changes_expand_to_package_and_alias_consumers(self) -> None:
        self.assertEqual(
            ["alias", "sample"],
            MODULE.affected_modules(self.repository, ["common-frontend/basic/index.js"]),
        )

    def test_common_go_consumers_do_not_expand_the_frontend_matrix(self) -> None:
        paths = ["common/execution/lease.go", "common/infra/database/queue.go", "common/execution/lease_test.go"]
        self.assertEqual(["common", "sample"], MODULE.affected_modules(self.repository, paths))
        self.assertEqual([], MODULE.affected_modules(self.repository, paths, frontend=True))
        for extra, owners in (("other/frontend/src/view.js", ["other"]),
                              ("common-frontend/basic/index.js", ["alias", "sample"])):
            with self.subTest(extra=extra):
                self.assertEqual(owners, MODULE.affected_modules(self.repository, paths + [extra], frontend=True))

    def test_frontend_uses_the_actual_backend_translation_consumer(self) -> None:
        inputs = ["common/middleware/i18n/locales/en.toml", "common/engine/plugins/geoserver/plugin.go"]
        self.assertEqual(["develop"], MODULE.affected_modules(SCRIPT.parents[2], inputs, frontend=True))
        self.assertEqual([], MODULE.affected_modules(
            SCRIPT.parents[2], ["scripts/test/module-platform-deployment.sh"], frontend=True))
        self.assertIn("service", MODULE.affected_modules(
            SCRIPT.parents[2], ["scripts/test/module-platform-deployment.sh"]))

    def test_backend_storage_changes_keep_owner_checks_without_frontend_fanout(self) -> None:
        repository = SCRIPT.parents[2]
        inputs = [
            "asset/backend/internal/repository/tables.mysql.sql",
            "graph/backend/internal/repository/prepare.go",
            "meta/backend/internal/repository/mysql_runtime.go",
            "service/backend/internal/repository/tile_service_repository.go",
            "model/backend/internal/migration/prepare.go",
            "model/backend/internal/service/platform_deployment_test.go",
            "quality/backend/internal/migration/tables.mysql.sql",
        ]
        self.assertEqual([], MODULE.affected_modules(repository, inputs, frontend=True))
        self.assertTrue({"asset", "graph", "meta", "service", "model", "quality"}.issubset(
            MODULE.affected_modules(repository, inputs)))
        self.assertIn("service", MODULE.affected_modules(
            repository, [*inputs, "service/backend/internal/api/tile_handler.go"], frontend=True))
        self.assertEqual(["console", "service"], MODULE.affected_modules(
            repository, [*inputs, "service/frontend/src/views/TileServiceDetail.vue"], frontend=True))

    def test_service_frontend_changes_include_console_query_editor_gate(self) -> None:
        for name in ("console", "service"):
            path = self.repository / name / "frontend" / "package.json"
            path.parent.mkdir(parents=True)
            path.write_text("{}\n", encoding="utf-8")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        for path in ("service/frontend/src/views/QueryServiceForm.vue", "service/frontend/e2e/query-form.js", "service/frontend/package-lock.json"):
            self.assertEqual(["console", "service"], MODULE.affected_modules(self.repository, [path]))
        self.assertEqual(["service"], MODULE.affected_modules(self.repository, ["service/backend/internal/service/query.go"]))

    def test_develop_editor_route_builder_selects_console_login_contract(self) -> None:
        for name in ("console", "develop"):
            path = self.repository / name / "frontend" / "package.json"
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("{}\n", encoding="utf-8")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        self.assertEqual(["console", "develop"], MODULE.affected_modules(self.repository,
            ["develop/frontend/src/utils/developTaskRoute.js"]))
        self.assertEqual(["console", "develop"], MODULE.affected_modules(self.repository,
            ["develop/frontend/src/utils/executionDetailRouteState.js"]))
        self.assertEqual(["console", "develop"], MODULE.affected_modules(self.repository,
            ["develop/frontend/e2e/online/acceptance.spec.js"]))
        self.assertEqual(["develop"], MODULE.affected_modules(self.repository,
            ["develop/frontend/src/views/TaskList.vue"]))
        self.assertEqual(["develop"], MODULE.affected_modules(self.repository,
            ["develop/frontend/e2e/task-management.spec.mjs"]))

    def test_unrelated_frontend_translation_does_not_select_agent(self) -> None:
        self.assertEqual(["sample"], MODULE.affected_modules(
            self.repository, ["sample/frontend/src/i18n/zh-cn.json"]))

    def test_meta_frontend_changes_include_console_manual_scan_dialog_gate(self) -> None:
        for name in ("console", "meta"):
            path = self.repository / name / "frontend" / "package.json"
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("{}\n", encoding="utf-8")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        for path in ("meta/frontend/src/components/ManualScanDialog.vue", "meta/frontend/e2e/manual-scan.js", "meta/frontend/package-lock.json"):
            self.assertEqual(["console", "meta"], MODULE.affected_modules(self.repository, [path]))
        self.assertEqual(["meta"], MODULE.affected_modules(self.repository, ["meta/backend/internal/service/scan.go"]))

    def test_catalog_frontend_changes_include_console_coverage_navigation_gate(self) -> None:
        for name in ("catalog", "console"):
            path = self.repository / name / "frontend" / "package.json"
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("{}\n", encoding="utf-8")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        for path in ("catalog/frontend/src/views/GovernanceCoverage.vue", "catalog/frontend/package-lock.json"):
            self.assertEqual(["catalog", "console"], MODULE.affected_modules(self.repository, [path]))
        self.assertEqual(["catalog"], MODULE.affected_modules(self.repository, ["catalog/backend/internal/service/governance_coverage.go"]))

    def test_system_frontend_changes_include_console_module_query_gate(self) -> None:
        for name in ("system", "console"):
            path = self.repository / name / "frontend" / "package.json"
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("{}\n", encoding="utf-8")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        for path in ("system/frontend/src/views/Modules.vue", "system/frontend/package-lock.json"):
            self.assertEqual(["console", "system"], MODULE.affected_modules(self.repository, [path]))
        self.assertEqual(["system"], MODULE.affected_modules(self.repository, ["system/backend/internal/service/module.go"]))

    def test_security_frontend_changes_include_console_authorization_refresh_gate(self) -> None:
        for name in ("security", "console"):
            path = self.repository / name / "frontend" / "package.json"
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("{}\n", encoding="utf-8")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        for path in ("security/frontend/src/views/ProtectionEnrollmentList.vue", "security/frontend/package-lock.json"):
            self.assertEqual(["console", "security"], MODULE.affected_modules(self.repository, [path]))
        self.assertEqual(["security"], MODULE.affected_modules(self.repository, ["security/backend/internal/service/enrollment.go"]))

    def test_monitor_frontend_changes_include_console_target_navigation_gate(self) -> None:
        for name in ("monitor", "console"):
            path = self.repository / name / "frontend/package.json"
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("{}\n", encoding="utf-8")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        for path in ("monitor/frontend/src/views/MonitoringTargets.vue", "monitor/frontend/e2e/monitoring-targets.fixture.js", "monitor/frontend/e2e/fixtures/monitor-manager-glb-smoke.js", "monitor/frontend/package-lock.json"):
            self.assertEqual(["console", "monitor"], MODULE.affected_modules(self.repository, [path]))
        self.assertEqual(["monitor"], MODULE.affected_modules(self.repository, ["monitor/backend/internal/service/resource_observation.go"]))

    def test_owner_frontend_changes_include_console_execution_navigation_gate(self) -> None:
        for name in ("transfer", "quality", "orchestrator", "console"):
            path = self.repository / name / "frontend/package.json"
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("{}\n", encoding="utf-8")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        for path in ("transfer/frontend/src/views/ExecutionDetail.vue", "transfer/frontend/package-lock.json"):
            self.assertEqual(["console", "transfer"], MODULE.affected_modules(self.repository, [path]))
        for owner in ("quality", "orchestrator"):
            self.assertIn("console", MODULE.affected_modules(self.repository, [f"{owner}/frontend/src/router/index.js"]))
        self.assertEqual(["transfer"], MODULE.affected_modules(self.repository, ["transfer/backend/internal/api/execution_handler.go"]))

    def test_graph_frontend_changes_include_console_ontology_navigation_gate(self) -> None:
        for name in ("graph", "console"):
            path = self.repository / name / "frontend/package.json"
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("{}\n", encoding="utf-8")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        for path in ("graph/frontend/src/views/OntologyDetail.vue", "graph/frontend/package-lock.json"):
            self.assertEqual(["console", "graph"], MODULE.affected_modules(self.repository, [path]))
        self.assertEqual(["graph"], MODULE.affected_modules(self.repository, ["graph/backend/internal/service/ontology.go"]))

    def test_agent_frontend_changes_include_console_session_navigation_gate(self) -> None:
        for name in ("agent", "console"):
            path = self.repository / name / "frontend/package.json"
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("{}\n", encoding="utf-8")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        for path in ("agent/frontend/src/views/ChatView.vue", "agent/frontend/package-lock.json"):
            self.assertEqual(["agent", "console"], MODULE.affected_modules(self.repository, [path]))
        self.assertEqual(["agent"], MODULE.affected_modules(self.repository, ["agent/backend/api/chat.py"]))

    def test_manager_frontend_changes_include_console_preview_permission_gate(self) -> None:
        for name in ("manager", "console"):
            path = self.repository / name / "frontend/package.json"
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("{}\n", encoding="utf-8")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        for path in ("manager/frontend/src/views/DataExplorer.vue", "manager/frontend/src/components/explorer/PreviewFailure.vue", "manager/frontend/package-lock.json"):
            with self.subTest(path=path):
                self.assertEqual(["console", "manager"], MODULE.affected_modules(self.repository, [path]))
        self.assertEqual(["manager"], MODULE.affected_modules(self.repository, ["manager/backend/internal/api/explorer_handler.go"]))

    def test_login_adapter_changes_select_cross_module_component_gate(self) -> None:
        for name in ("agent", "manager", "portal"):
            path = self.repository / name / "frontend/package.json"
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("{}\n", encoding="utf-8")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        for name in ("manager", "portal"):
            for suffix in ("frontend/src/views/Login.vue", "frontend/src/i18n/zh-cn.json"):
                with self.subTest(module=name, suffix=suffix):
                    self.assertEqual(["agent", name], MODULE.affected_modules(self.repository, [f"{name}/{suffix}"]))
        self.assertEqual(["manager"], MODULE.affected_modules(self.repository, ["manager/frontend/src/views/Explorer.vue"]))

    def test_console_delivery_route_changes_include_workbench_browser_gate(self) -> None:
        console_manifest = self.repository / "console/frontend/package.json"
        console_manifest.parent.mkdir(parents=True)
        console_manifest.write_text("{}\n", encoding="utf-8")
        path = self.repository / "workbench/frontend/package.json"
        path.parent.mkdir(parents=True)
        path.write_text("{}\n", encoding="utf-8")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        for changed in (
            "console/frontend/vite.config.js",
            "console/frontend/src/config/portalConfig.js",
            "console/frontend/package-lock.json",
        ):
            with self.subTest(path=changed):
                self.assertEqual(["console", "workbench"], MODULE.affected_modules(self.repository, [changed]))

    def test_consumer_scan_skips_tracked_files_deleted_from_worktree(self) -> None:
        (self.repository / "sample/frontend/package.json").unlink()
        self.assertEqual(
            ["alias"],
            MODULE.affected_modules(self.repository, ["common-frontend/basic/index.js"]),
        )

    def test_common_python_changes_expand_to_registered_consumers(self) -> None:
        self.assertEqual(
            ["agent", "common-python"],
            MODULE.affected_modules(self.repository, ["common-python/addp_common/client.py"]),
        )

    def test_platform_skill_changes_select_agent_gate(self) -> None:
        for path in (
            "skills/workflow-analysis/SKILL.md",
            "skills/workflow-analysis/references/workflow-contract.md",
            "skills/workflow-analysis/agents/addp.yaml",
        ):
            with self.subTest(path=path):
                self.assertEqual(
                    ["agent"], MODULE.affected_modules(self.repository, [path])
                )
                commands = [step.command for step in MODULE.plan_changed(self.repository, [path])]
                self.assertIn(("make", "test-agent-eval"), commands)

    def test_instruction_docs_do_not_select_agent_runtime(self) -> None:
        self.assertEqual(
            [],
            MODULE.affected_modules(
                self.repository, ["AGENTS.md", "docs/skills/addp-Skill规范.md"]
            ),
        )

    def test_evaluation_scenarios_and_gate_scripts_map_to_owner(self) -> None:
        self.assertEqual(
            ["agent"],
            MODULE.affected_modules(
                self.repository,
                ["evals/agent-scenarios/registry.json"],
            ),
        )

        gate = self.repository / "scripts/test/sample-postgres-gate.sh"
        gate.parent.mkdir(parents=True, exist_ok=True)
        gate.write_text("#!/usr/bin/env bash\n", encoding="utf-8")
        subprocess.run(["git", "add", str(gate)], cwd=self.repository, check=True)
        self.assertEqual(
            ["sample"],
            MODULE.affected_modules(
                self.repository,
                ["scripts/test/sample-postgres-gate.sh"],
            ),
        )

        mysql_gate = self.repository / "scripts/test/common-mysql-data-protection-gate.sh"
        mysql_gate.write_text("#!/usr/bin/env bash\n", encoding="utf-8")
        self.assertEqual(
            ["common"],
            MODULE.affected_modules(
                self.repository,
                ["scripts/test/common-mysql-data-protection-gate.sh"],
            ),
        )

    def test_gate_control_changes_select_all_registered_modules(self) -> None:
        self.assertEqual(
            ["agent", "alias", "common", "common-python", "other", "sample"],
            MODULE.affected_modules(self.repository, [".github/workflows/platform-ci.yml"]),
        )

    def test_independent_ci_controls_do_not_expand_module_selection(self) -> None:
        paths = [
            "scripts/ci/check-build-registration_test.py", "scripts/ci/select-image-services_test.py",
            ".github/workflows/infra-minio-cache.yml", "scripts/ci/minio-build-cache_test.py",
            "scripts/ci/check-engine-startup-isolation.py", "scripts/ci/check-engine-startup-isolation_test.py",
        ]
        for frontend in (True, False):
            with self.subTest(frontend=frontend):
                self.assertEqual([], MODULE.affected_modules(self.repository, paths, frontend=frontend))
                self.assertEqual(["sample"], MODULE.affected_modules(
                    self.repository, paths + ["sample/src/example.go"], frontend=frontend,
                ))

    def test_plan_reads_all_gate_inputs_once_and_refreshes_untracked_changes(self):
        gate = self.repository / "scripts/test/other-input-gate.sh"
        gate.parent.mkdir(parents=True)
        gate.write_text("# ADDP_T2_INPUT_FILES=sample/query.sql\n")
        paths = ["sample/query.sql"]
        with patch.object(MODULE.MODULE_GATE, "repository_files", wraps=MODULE.MODULE_GATE.repository_files) as scan:
            commands = [step.command for step in MODULE.plan_changed(self.repository, paths)]
        scan.assert_called_once()
        self.assertIn(("make", "test-other-frontend"), commands)
        self.assertIn(("make", "test-sample-frontend"), commands)
        gate.unlink()
        self.assertNotIn(("make", "test-other-frontend"),
                         [step.command for step in MODULE.plan_changed(self.repository, paths)])

    def test_changed_files_between_uses_merge_base_range(self) -> None:
        base = subprocess.run(
            ["git", "rev-parse", "HEAD"],
            cwd=self.repository,
            check=True,
            capture_output=True,
            text=True,
        ).stdout.strip()
        self.assertEqual([], MODULE.changed_files_between(self.repository, base, "HEAD"))
        (self.repository / "sample/new.go").write_text("package sample\n", encoding="utf-8")
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        subprocess.run(
            ["git", "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-qm", "change"],
            cwd=self.repository,
            check=True,
        )
        self.assertEqual(
            ["sample/new.go"],
            MODULE.changed_files_between(self.repository, base, "HEAD"),
        )
        head = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()
        with patch.object(MODULE, "git_paths", wraps=MODULE.git_paths) as diff:
            MODULE.changed_files_between(self.repository, base, head).clear()
            self.assertEqual(["sample/new.go"], MODULE.changed_files_between(self.repository, base, head))
        diff.assert_called_once()

    def test_changed_files_include_tracked_and_untracked_worktree_changes(self) -> None:
        (self.repository / "sample/backend/go.mod").write_text("changed\n", encoding="utf-8")
        untracked = self.repository / "other/frontend/new.js"
        untracked.write_text("new\n", encoding="utf-8")
        self.assertEqual(
            ["other/frontend/new.js", "sample/backend/go.mod"],
            MODULE.changed_files(self.repository, None),
        )


if __name__ == "__main__":
    unittest.main()
