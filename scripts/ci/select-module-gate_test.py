#!/usr/bin/env python3

from __future__ import annotations

import importlib.util
import io
import json
import multiprocessing
import os
import runpy
import shutil
import shlex
import subprocess
import sys
import tempfile
import textwrap
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import Mock, patch


SCRIPT = Path(__file__).resolve().with_name("select-module-gate.py")
SPEC = importlib.util.spec_from_file_location("select_module_gate", SCRIPT)
MODULE = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
sys.modules[SPEC.name] = MODULE
SPEC.loader.exec_module(MODULE)


RUNTIME_JOBS = {
    "ai_workflow", "document_workflow", "jupyter", "geopython_workflow", "math_workflow",
    "model3d_workflow", "pointcloud_workflow", "raster_mosaic_runtime", "spark_workflow", "supermap_workflow",
}


class SelectModuleGateTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        seed = tempfile.TemporaryDirectory()
        cls.addClassCleanup(seed.cleanup)
        cls.seed = Path(seed.name)
        subprocess.run(["git", "init", "-q", "-b", "fixture"], cwd=cls.seed, check=True)
        files = {
            ".gitignore": "__pycache__/\n",
            "common/go.mod": "module github.com/addp/common\n",
            "sample/backend/go.mod": "module example.com/sample\nrequire github.com/addp/common v0.0.0\n",
            "agent/backend/requirements.txt": "PyYAML\n",
            "other/frontend/package.json": '{"scripts":{"build":"vite build"}}\n',
            "Makefile": "test-sample:\n\t@true\ntest-other-frontend:\n\t@true\ntest-agent-eval:\n\t@true\n",
        }
        source_scripts = Path(__file__).parents[1] / "test"
        for script_name in ("changed-gate.py", "module-gate.py"):
            files[f"scripts/test/{script_name}"] = (source_scripts / script_name).read_text(
                encoding="utf-8"
            )
        for relative_path, content in files.items():
            path = cls.seed / relative_path
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(content, encoding="utf-8")
        cls.initial_head = cls.commit_files(cls.seed)

        # macOS /usr/bin/git locates the developer tools on every invocation.
        # Resolve the same binary once for these isolated Git fixtures.
        if sys.platform == "darwin" and shutil.which("git") == "/usr/bin/git":
            git = Path(subprocess.check_output(["/usr/bin/xcrun", "--find", "git"], text=True).strip())
            if git.is_file():
                # Expose only Git, not the rest of the toolchain.
                tools = tempfile.TemporaryDirectory()
                cls.addClassCleanup(tools.cleanup)
                (Path(tools.name) / "git").symlink_to(git)
                path = patch.dict(os.environ, PATH=tools.name + os.pathsep + os.environ["PATH"])
                path.start()
                cls.addClassCleanup(path.stop)

    def setUp(self) -> None:
        # Copy the index, refs and working files together. No test writes to the seed.
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.repository = Path(work.name).resolve() / "repo"
        shutil.copytree(self.seed, self.repository)
        self.base = self.head = self.initial_head

        # Only this test owns the imported modules. Keep fixed-revision Git
        # caches warm across consumers, never the working tree or a decision.
        original = MODULE.load_changed_gate
        # Fixture edits can have equal length and fall in one timestamp tick.
        self.enterContext(patch.object(sys, "dont_write_bytecode", True))
        sources = gate = None

        def load(repository):
            nonlocal sources, gate
            if repository != self.repository:
                return original(repository)
            current = tuple((repository / path).read_bytes() for path in
                            (MODULE.CHANGE_SELECTOR, "scripts/test/module-gate.py"))
            if sources != current:
                gate = original(repository)
                sources = current
            return gate

        self.enterContext(patch.object(MODULE, "load_changed_gate", load))

    def workflow_fixture(self):
        gate = MODULE.load_changed_gate(self.repository)
        script = self.repository / MODULE.MODULE_SELECTOR
        source = namespace = None

        def load(path):
            nonlocal source, namespace
            if Path(path) != script:
                return runpy.run_path(path)
            current = script.read_bytes()
            if current != source:
                namespace = runpy.run_path(path)
                source = current
            return namespace.copy()

        gate.runpy = SimpleNamespace(run_path=load)
        return gate

    def test_fixture_reloads_both_selection_modules(self):
        gate = MODULE.load_changed_gate(self.repository)
        self.assertIs(gate, MODULE.load_changed_gate(self.repository))
        for path in (MODULE.CHANGE_SELECTOR, "scripts/test/module-gate.py"):
            script = self.repository / path
            original = script.read_text()
            for version in (1, 2):
                script.write_text(original + f"\nfixture_version = {version}\n")
                updated = MODULE.load_changed_gate(self.repository)
                self.assertIsNot(gate, updated)
                owner = updated if path == MODULE.CHANGE_SELECTOR else updated.MODULE_GATE
                self.assertEqual(owner.fixture_version, version)
                gate = updated

    def test_yaml_fixture_reloads_changed_selector_source(self):
        self.write(MODULE.MODULE_SELECTOR, "value = 1\n")
        script = self.repository / MODULE.MODULE_SELECTOR
        gate = self.workflow_fixture()
        gate.runpy.run_path(script)["value"] = 0
        self.assertEqual(gate.runpy.run_path(script)["value"], 1)
        self.write(MODULE.MODULE_SELECTOR, "value = 2\n")
        self.assertEqual(gate.runpy.run_path(script)["value"], 2)

    def write(self, relative_path: str, content: str = "change\n") -> None:
        path = self.repository / relative_path
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content, encoding="utf-8")

    @staticmethod
    def commit_files(repository: Path) -> str:
        subprocess.run(["git", "add", "."], cwd=repository, check=True)
        subprocess.run(
            ["git", "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-qm", "fixture"],
            cwd=repository, check=True,
        )
        # The fixture owns this branch. Git normally writes a loose ref on
        # commit. Let Git resolve HEAD on other ref backends (e.g. reftable).
        branch = repository / ".git/refs/heads/fixture"
        if branch.is_file():
            return branch.read_text().strip()
        return subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=repository, text=True).strip()

    def commit(self, relative_path: str, content: str = "change\n") -> dict[str, str]:
        self.write(relative_path, content)
        self.head = self.commit_files(self.repository)
        return {
            "ADDP_CI_EVENT": "pull_request",
            "ADDP_CI_HEAD": self.head,
            "ADDP_CI_PR_BASE": self.base,
            "GITHUB_REF": "refs/pull/1/head",
        }

    def test_raster_compute_registration_preserves_frontend_references(self):
        source = "engines/geopython-workflow/operators/raster_compute.py"
        tests = "engines/geopython-workflow/test_raster_compute.py"
        self.write(tests, "def test_stack(): pass\n")
        self.base = self.commit(source, "def raster_stack(x): return x\n")["ADDP_CI_HEAD"]
        self.write(tests, "def test_stack(): assert True\n")
        event = self.commit(source, "def raster_stack(x): return x.copy()\n")
        out = self.repository / ".git" / "selection"

        def check(env, expected="standard"):
            out.write_text("")
            MODULE.select_owner_go_runners(self.repository, env | {"GITHUB_OUTPUT": str(out)})
            self.assertIn(f"frontend_scope={expected}", out.read_text().splitlines())

        check(event, "backend-only")
        check(event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": self.base}, "backend-only")
        check(event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": "0" * 40})
        check(event | {"ADDP_CI_FORCE": "true"})
        check(self.commit("other/frontend/tests/import.js", "read('raster_compute.py')\n"))
        self.base = self.head
        check(self.commit(source, "def raster_stack(x): return tuple(x)\n"))
        (self.repository / source).unlink()
        check(event | {"ADDP_CI_HEAD": self.commit_files(self.repository)})

    def test_raster_fixture_only_checks_online_and_native_consumers(self):
        path = "engines/geopython-workflow/test_online_raster_fixture.py"
        self.write(MODULE.MODULE_SELECTOR, SCRIPT.read_text())
        self.base = self.commit(path, "pass\n")["ADDP_CI_HEAD"]
        event = self.commit(path, "assert True\n")
        out = self.repository / ".git" / "selection"
        gate = MODULE.load_changed_gate(self.repository)

        def check(env, focused=False, skip=False):
            out.write_text("")
            env = env | {"GITHUB_OUTPUT": str(out)}
            gate.select_platform_scope(self.repository, env)
            MODULE.select_owner_go_runners(self.repository, env)
            values = dict(line.split("=", 1) for line in out.read_text().splitlines())
            self.assertEqual(values["platform_checks"], "online-contracts" if focused else "full")
            self.assertEqual(values.get("online_suite"), "raster-fixture" if focused else None)
            self.assertEqual(values["frontend_scope"], "backend-only" if skip else "standard")

        check(event, True, True)
        check(event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": self.base}, True, True)
        check(event | {"ADDP_CI_EVENT": "schedule"})
        check(event | {"ADDP_CI_EVENT": "workflow_dispatch"})
        check(event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": "0" * 40})
        check(self.commit("other/frontend/tests/export.js", "read('test_online_raster_fixture.py')\n"))
        self.base = self.head
        check(self.commit(path, "pass\n"), True)
        (self.repository / path).unlink()
        check(event | {"ADDP_CI_HEAD": self.commit_files(self.repository)})

    def test_redis_online_browser_needs_no_deterministic_frontend(self):
        spec = "console/frontend/e2e/online/redis-consumer-flow.spec.js"
        config = "console/frontend/playwright.config.js"
        self.write(MODULE.MODULE_SELECTOR, SCRIPT.read_text())
        self.write("console/frontend/package.json", "{}\n")
        self.write(config, (SCRIPT.parents[2] / config).read_text())
        self.base = self.commit(spec, "test('old')\n")["ADDP_CI_HEAD"]
        event = self.commit(spec, "test('new')\n")
        gate = MODULE.load_changed_gate(self.repository)
        out = self.repository / ".git" / "selection"

        def check(env, skip, suite=False):
            out.write_text("")
            env = env | {"GITHUB_OUTPUT": str(out)}
            gate.select_platform_scope(self.repository, env)
            MODULE.select_owner_go_runners(self.repository, env)
            result = dict(line.split("=", 1) for line in out.read_text().splitlines())
            self.assertEqual(result["platform_checks"], "online-contracts" if suite else "full")
            self.assertEqual(result.get("online_suite"), "redis" if suite else None)
            self.assertEqual(result["frontend_scope"], "backend-only" if skip else "standard")
            self.assertEqual(MODULE.select_module(self.repository, "console", env, frontend=True)[0], not skip)

        check(event, True, True)
        check(event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": self.base}, True, True)
        check(event | {"ADDP_CI_EVENT": "schedule", "ADDP_CI_SCHEDULE_BASE": self.base}, True)
        check(event | {"ADDP_CI_FORCE": "true"}, False, True)
        check(event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": "0" * 40}, False)
        check(event | {"ADDP_CI_EVENT": "workflow_dispatch"}, False)
        check(event | {"ADDP_CI_EVENT": "schedule"}, False)
        check(self.commit("console/frontend/e2e/online/transfer-browser-support.js"), False)
        (self.repository / spec).unlink()
        deleted = self.commit_files(self.repository)
        check(event | {"ADDP_CI_HEAD": deleted}, False)
        self.base = deleted
        check(self.commit(spec, "test('added')\n"), False)
        self.base = self.commit("console/frontend/tests/also.test.js", "import '../e2e/online/redis-consumer-flow.spec.js'\n")["ADDP_CI_HEAD"]
        check(self.commit(spec, "test('shared')\n"), False)
        self.write("console/frontend/tests/also.test.js", "")
        self.base = self.commit(config, "export default {}\n")["ADDP_CI_HEAD"]
        check(self.commit(spec, "test('local')\n"), False)

    def test_frontend_evidence_maintenance_keeps_only_consumed_registration_tests(self):
        registration = (SCRIPT.parents[2] / MODULE.FRONTEND_REGISTRATION).read_text()
        self.write(MODULE.FRONTEND_REGISTRATION, registration)
        self.base = self.commit(MODULE.MODULE_SELECTOR, SCRIPT.read_text())["ADDP_CI_HEAD"]
        changed = MODULE.load_changed_gate(self.repository)
        output = self.repository / ".git" / "selection"

        def check(event, suite):
            for kind in ("pull_request", "push"):
                output.write_text("")
                changed.select_platform_scope(self.repository, event | {
                    "ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "GITHUB_OUTPUT": str(output)})
                fields = dict(line.split("=", 1) for line in output.read_text().splitlines())
                self.assertEqual(fields.get("selector_suite"), suite)
                self.assertEqual(fields["platform_checks"], "selector" if suite else "full")

        self.write("scripts/ci/check-frontend-ci-registration_test.py")
        lookup = registration.replace("    gates = {title:", "    print('lookup')\n    gates = {title:")
        self.assertNotEqual(lookup, registration)
        check(self.commit(MODULE.FRONTEND_REGISTRATION, lookup), "frontend-registration")
        check(self.commit(MODULE.MODULE_SELECTOR, SCRIPT.read_text().replace('"common-opengauss",', '"common-new",', 1)),
              "module-source")
        check(self.commit("scripts/ci/check-online-ci-registration_test.py"), "all")
        check(self.commit(MODULE.FRONTEND_REGISTRATION, lookup.replace("entries.append(entry)", "entries.clear()")), None)

    def test_selector_workflow_maintenance_keeps_all_selector_consumers(self):
        workflow = (SCRIPT.parents[2] / MODULE.PLATFORM_WORKFLOW).read_text()
        self.write(MODULE.MODULE_SELECTOR, SCRIPT.read_text())
        self.base = self.commit(MODULE.PLATFORM_WORKFLOW, workflow)["ADDP_CI_HEAD"]
        changed = self.workflow_fixture()
        output = self.repository / ".git" / "selection"

        def check(event, expected):
            output.write_text("")
            env = event | {"GITHUB_OUTPUT": str(output)}
            changed.select_platform_scope(self.repository, env)
            MODULE.select_owner_go_runners(self.repository, env)
            fields = dict(line.split("=", 1) for line in output.read_text().splitlines())
            self.assertEqual(fields["platform_checks"], expected)
            self.assertEqual(fields.get("selector_suite"), "all" if expected == "selector" else None)
            self.assertEqual(fields["frontend_scope"], "backend-only" if expected == "selector" else "standard")

        command = workflow.replace('case "$SELECTOR_SUITE" in\n            module-test',
                                   'case "$SELECTOR_SUITE" in\n            extra|module-test')
        self.assertNotEqual(command, workflow)
        check(self.commit(MODULE.PLATFORM_WORKFLOW, command), "selector")
        rules = (self.repository / MODULE.CHANGE_SELECTOR).read_text()
        revised = rules.replace('suite = "all"', 'suite = "extra" if controls == {"example"} else "all"')
        self.assertNotEqual(rules, revised)
        self.write("scripts/test/changed-gate_test.py")
        self.write("scripts/ci/select-module-gate_test.py")
        event = self.commit(MODULE.CHANGE_SELECTOR, revised)
        check(event, "selector")
        check(event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": self.base}, "selector")
        check(event | {"ADDP_CI_EVENT": "schedule"}, "full")
        check(self.commit(MODULE.CHANGE_SELECTOR, revised.replace('scope = "full"', 'scope = "other"')), "full")
        self.write(MODULE.CHANGE_SELECTOR, revised)
        for old, new in (("id: selector-gate", "id: another-gate"),
                         ("outputs.platform_checks == 'selector'", "outputs.platform_checks != 'selector'"),
                         ("make test-platform-preflight", "make test-platform"),
                         ("contents: read", "contents: write")):
            with self.subTest(change=old):
                self.assertIn(old, command)
                check(self.commit(MODULE.PLATFORM_WORKFLOW, command.replace(old, new)), "full")
        self.write(MODULE.PLATFORM_WORKFLOW, command)
        check(self.commit("sample/backend/service.go"), "full")

    def test_release_make_helper_does_not_select_frontends_or_hide_shared_consumers(self):
        source = SCRIPT.read_text()
        changed = source.replace('if not workflow.is_file():', 'if not workflow.exists():')
        self.assertNotEqual(source, changed)
        shared = changed.replace('if frontend and not release_selection:',
                                 'if frontend and not release_selection and release_reads_make_changes:')
        self.assertNotEqual(shared, changed)
        self.base = self.commit(MODULE.MODULE_SELECTOR, source)["ADDP_CI_HEAD"]
        for variant, expected in ((changed, False), (shared, True)):
            event = self.commit(MODULE.MODULE_SELECTOR, variant)
            self.assertEqual(expected, MODULE.select_module(self.repository, "sample", event, frontend=True)[0])
            self.assertTrue(MODULE.select_module(self.repository, "sample", self.prepare_release(event))[0])

    def test_release_isolates_only_the_shared_online_pair(self):
        source = SCRIPT.read_text()
        line = '                   "test-online-core-runner", "test-online-shared-unit",'
        self.assertEqual(source.count(line), 1)
        self.base = self.commit(MODULE.MODULE_SELECTOR, source.replace(line, ""))["ADDP_CI_HEAD"]
        for replacement, selected in ((line, False), ('"test-online-core-runner",', True),
                                      (line.replace("test-online-shared-unit", "test-sample-postgres"), True)):
            event = self.commit(MODULE.MODULE_SELECTOR, source.replace(line, replacement))
            self.assertEqual(MODULE.select_module(self.repository, "sample", self.prepare_release(event))[0], selected)

    def test_release_isolates_capacity_recipe_but_not_monitor_inputs(self):
        source = SCRIPT.read_text()
        prefix, sep, helper = source.partition("def release_reads_make_changes(")
        target = '"test-vector-topology-capacity-runner",'
        before = prefix + sep + helper.replace(target, "", 1)
        marker = '"test-online-core-runner", "test-online-shared-unit",'
        after = before.replace(marker, marker + target, 1)
        self.assertNotEqual(before, after)
        self.base = self.commit(MODULE.MODULE_SELECTOR, before)["ADDP_CI_HEAD"]
        event = self.commit(MODULE.MODULE_SELECTOR, after)
        for env in (event, event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": self.base}):
            self.assertFalse(MODULE.select_module(self.repository, "sample", self.prepare_release(env))[0])
        event = self.commit(MODULE.MODULE_SELECTOR, after.replace(target, '"test-monitor-minio-observation",'))
        self.assertTrue(MODULE.select_module(self.repository, "sample", self.prepare_release(event))[0])

    def test_release_make_allowlist_does_not_hide_product_inputs(self):
        source = SCRIPT.read_text()
        prefix, sep, helper = source.partition("def release_reads_make_changes(")
        original = helper
        for target in ("test-raster-contour-fixture-unit", "test-raster-online-runner",
                       "test-vector-topology-online-runner"):
            original = original.replace(f'"{target}",', "").replace(f'"{target}"', "")
        self.assertNotEqual(original, helper)
        self.base = self.commit(MODULE.MODULE_SELECTOR, prefix + sep + original)["ADDP_CI_HEAD"]
        event = self.commit(MODULE.MODULE_SELECTOR, source)
        self.assertFalse(MODULE.select_module(self.repository, "sample", self.prepare_release(event))[0])
        mixed = self.commit("sample/backend/query.go")
        self.assertTrue(MODULE.select_module(self.repository, "sample", self.prepare_release(mixed))[0])
        self.base = mixed["ADDP_CI_HEAD"]
        product = helper.replace('"test-raster-contour-fixture-unit"', '"test-sample-postgres"')
        event = self.commit(MODULE.MODULE_SELECTOR, prefix + sep + product)
        self.assertTrue(MODULE.select_module(self.repository, "sample", self.prepare_release(event))[0])

    def test_online_fixture_extraction_still_follows_release_consumers(self):
        self.write(MODULE.RELEASE_WORKFLOW, "    run: make test-sample-postgres\n")
        go = "\t@cd system/backend && GOWORK=off go test ./cmd/online-test-fixture\n"
        for edge in ("", " test-online-runner"):
            release = f"test-sample-postgres:{edge}\n"
            self.base = self.commit("Makefile", release + "test-online-runner:\n" + go)["ADDP_CI_HEAD"]
            after = (release + "test-online-runner: test-online-core-runner test-raster-source-permissions-unit\n"
                     "test-online-core-runner: test-online-go-fixture-unit test-online-engine-registration-unit\n"
                     "test-online-go-fixture-unit:\n" + go + "test-online-engine-registration-unit:\n"
                     "test-raster-source-permissions-unit:\n" + go)
            event = self.prepare_release(self.commit("Makefile", after))
            self.assertEqual(MODULE.select_module(self.repository, "sample", event)[0], bool(edge))

    def test_quality_online_registration_test_is_not_a_shared_business_input(self):
        event = self.commit("scripts/ci/check-quality-online-ci-registration_test.py")
        self.assertFalse(MODULE.select_module(self.repository, "sample", event, frontend=True)[0])
        self.assertFalse(MODULE.select_module(self.repository, "sample", self.prepare_release(event))[0])
        mixed = self.commit("sample/backend/query.go")
        self.assertTrue(MODULE.select_module(self.repository, "sample", self.prepare_release(mixed))[0])

    def test_release_uses_make_consumers_and_keeps_explicit_inputs(self):
        workflow = "    run: make test-sample-postgres\n"
        self.write(MODULE.RELEASE_WORKFLOW, workflow)
        before = ("test-sample-postgres:\n\t@true\n"
                  "test-platform-checks:\n\t@$(MAKE) test-old\n")
        self.base = self.commit("Makefile", before)["ADDP_CI_HEAD"]
        after = before.replace("test-old", "test-new")
        event = self.commit("Makefile", after)
        gate = MODULE.load_changed_gate(self.repository)
        for kind in ("pull_request", "push", "schedule"):
            env = self.prepare_release(event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base,
                                                "ADDP_CI_SCHEDULE_BASE": self.base})
            self.assertFalse(MODULE.select_module(self.repository, "sample", env)[0])
            snapshot = MODULE.read_release_inputs(self.repository, env)
            for data in (snapshot, None):
                args = gate, self.repository, self.base, self.head
                self.assertEqual([], MODULE.release_changed_paths(*args, snapshot=data))
                self.assertEqual(["Makefile"], MODULE.release_changed_paths(*args, ("Makefile",), snapshot=data))
        mixed = self.commit("sample/backend/handler.go")
        self.assertTrue(MODULE.select_module(self.repository, "sample", self.prepare_release(mixed))[0])
        for command in ("make test-platform-checks", "make $(TARGET)", "make test-sample-postgres test-extra"):
            self.write(MODULE.RELEASE_WORKFLOW, "    run: " + command + "\n")
            self.base = self.commit("Makefile", before)["ADDP_CI_HEAD"]
            env = self.prepare_release(self.commit("Makefile", after))
            self.assertTrue(MODULE.select_module(self.repository, "sample", env)[0])
        self.write(MODULE.RELEASE_WORKFLOW, workflow)
        nested = before.replace("test-sample-postgres:", "test-sample-postgres: test-platform-checks")
        self.base = self.commit("Makefile", nested)["ADDP_CI_HEAD"]
        env = self.prepare_release(self.commit("Makefile", nested.replace("test-old", "test-new")))
        self.assertTrue(MODULE.select_module(self.repository, "sample", env)[0])

    def test_shared_contour_tests_follow_release_and_python_make_dependencies(self):
        shared = "test-raster-contour-fixture-unit"
        self.write(MODULE.RELEASE_WORKFLOW, "    run: make test-sample-postgres\n")
        self.write("common-python/pyproject.toml", "[project]\nname='common-python'\n")
        self.write("knowledge/backend/requirements.txt", "PyYAML\n")
        self.write("copilot/backend/requirements.txt", "PyYAML\n")
        targets = "test-sample-postgres:\ntest-agent-eval:\ntest-common-python:\ntest-copilot:\ntest-knowledge:\n"
        before = targets
        after = targets + f".PHONY: {shared}\n{shared}:\n\t@python3 -m unittest scripts/test/contour_test.py\n\n"
        for owner in ("test-raster-online-runner", "test-vector-topology-online-runner"):
            command = "\t@python3 -m unittest scripts/test/other_test.py"
            before += f"{owner}: syntax\n{command} scripts/test/contour_test.py\n"
            after += f"{owner}: syntax {shared}\n{command}\n"
        self.base = self.commit("Makefile", before)["ADDP_CI_HEAD"]
        self.write("scripts/ci/check-online-ci-registration_test.py")
        event = self.commit("Makefile", after)
        for kind in ("pull_request", "push", "schedule"):
            env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base}
            self.assertFalse(MODULE.select_module(self.repository, "sample", self.prepare_release(env))[0])
        self.assert_python_control_isolated(event)
        mixed = self.commit("sample/backend/service.go")
        self.assertTrue(MODULE.select_module(self.repository, "sample", self.prepare_release(mixed))[0])
        unknown = self.commit("Makefile", after + "EXTRA := changed\n")
        self.assertTrue(MODULE.select_module(self.repository, "sample", self.prepare_release(unknown))[0])
        self.assertEqual(set(MODULE.PLATFORM_PYTHON_JOBS), self.selected_platform_python(unknown))

        direct = targets.replace("test-sample-postgres:", "test-sample-postgres: test-raster-online-runner").replace(
            "test-agent-eval:", "test-agent-eval: test-vector-topology-online-runner")
        self.base = self.commit("Makefile", before.replace(targets, direct))["ADDP_CI_HEAD"]
        event = self.commit("Makefile", after.replace(targets, direct))
        self.assertTrue(MODULE.select_module(self.repository, "sample", self.prepare_release(event))[0])
        self.assertEqual({"agent"}, self.selected_platform_python(event))

    def test_release_test_registration_preserves_platform_and_real_consumers(self):
        makefile = (SCRIPT.parents[2] / "Makefile").read_text()
        self.write("scripts/test/sample-db-gate.sh", "# ADDP_T2_INPUT_FILES=Makefile\n")
        self.base = self.commit("Makefile", makefile)["ADDP_CI_HEAD"]
        test = "scripts/test/k3s-lima-watch_test.py"
        for path in ("scripts/prod/k3s-lima-watch.py", "scripts/prod/k3s-release.md", test):
            self.write(path)
        original = "\t@python3 scripts/test/k3s-release_test.py\n"
        event = self.commit("Makefile", makefile.replace(original, original + f"\t@python3 {test}\n"))
        gate = MODULE.load_changed_gate(self.repository)
        output = self.repository / ".git" / "selection"
        for kind in ("pull_request", "push", "schedule"):
            output.write_text("")
            env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base,
                           "ADDP_CI_SCHEDULE_BASE": self.base, "GITHUB_OUTPUT": str(output)}
            gate.select_platform_scope(self.repository, env)
            gate.select_go_workspace(self.repository, env)
            gate.select_runtime_jobs(self.repository, env)
            MODULE.select_owner_go_runners(self.repository, env)
            lines = output.read_text().splitlines()
            self.assertIn("platform_checks=full", lines)
            self.assertIn("frontend_scope=backend-only", lines)
            self.assertFalse([line for line in lines if line.endswith("=true")])
            self.assertFalse(MODULE.select_module(self.repository, "other", env, frontend=True)[0])
            release = self.prepare_release(env)
            self.assertFalse(MODULE.select_module(self.repository, "sample", release)[0])
            self.assertTrue(MODULE.select_module(self.repository, "sample", release,
                                                 t2_gate="sample-db", t2_execution_inputs=True)[0])
        mixed = self.commit("sample/backend/handler.go")
        self.assertTrue(MODULE.select_module(self.repository, "sample", self.prepare_release(mixed))[0])
        mixed = self.commit("other/frontend/src/App.vue")
        self.assertTrue(MODULE.select_module(self.repository, "other", mixed, frontend=True)[0])
        MODULE.select_owner_go_runners(self.repository, mixed | {"GITHUB_OUTPUT": str(output)})
        self.assertIn("frontend_scope=standard", output.read_text().splitlines())

    def test_standalone_package_retains_build_checks_without_module_fanout(self):
        before = (self.repository / "Makefile").read_text() + (
            "package-monolith-site: package-monolith\n\t@python3 monolith/deployment.py package\n\n"
            ".PHONY: package-monolith\npackage-monolith:\n\t@true\n"
        )
        self.write("monolith/go.mod", "module example.com/monolith\n")
        self.base = self.commit("Makefile", before)["ADDP_CI_HEAD"]
        after = before.replace(".PHONY: package-monolith\n", (
            ".PHONY: package-monolith-release\npackage-monolith-release: package-monolith-site ## 发行包\n"
            "\t@python3 monolith/deployment.py release\n\n.PHONY: package-monolith\n"
        ))
        changed = MODULE.load_changed_gate(self.repository)
        output = self.repository / ".git" / "selection"
        for path in ("monolith/deployment.py", "monolith/addp", changed.DEPLOYMENT_GUIDE,
                     "scripts/ci/check-build-registration.py", "scripts/ci/check-build-registration_test.py"):
            self.write(path)
        event = self.commit("Makefile", after)
        for kind in ("pull_request", "push", "schedule"):
            output.write_text("")
            env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base,
                           "ADDP_CI_SCHEDULE_BASE": self.base, "GITHUB_OUTPUT": str(output)}
            changed.select_platform_scope(self.repository, env)
            changed.select_go_workspace(self.repository, env)
            changed.select_runtime_jobs(self.repository, env)
            MODULE.select_owner_go_runners(self.repository, env)
            lines = output.read_text().splitlines()
            self.assertIn("platform_checks=" + ("full" if kind == "schedule" else "build-registration"), lines)
            self.assertIn("frontend_scope=backend-only", lines)
            self.assertFalse([line for line in lines if line.endswith("=true")])
            self.assertFalse(MODULE.select_module(self.repository, "other", env, frontend=True)[0])
            self.assertFalse(MODULE.select_module(self.repository, "sample",
                                                  env | {"ADDP_CI_RELEASE_SELECTION": "true"})[0])
        head = event["ADDP_CI_HEAD"]
        self.assertNotIn("Makefile", changed.runtime_paths_between(self.repository, self.base, head))
        self.assertIn("Makefile", MODULE.release_changed_paths(changed, self.repository, self.base, head, ("Makefile",)))
        command = [sys.executable, str(SCRIPT.parents[1] / "test/changed-gate.py"), "--repository",
                   str(self.repository), "--base-ref", self.base, "--dry-run"]
        plan = subprocess.check_output(command, text=True)
        self.assertIn("make test-build-registration", plan)
        self.assertIn("make test-dev-environment", plan)
        self.assertNotIn("make test-platform", plan)
        (self.repository / "Makefile").write_text(after + "SHELL := /bin/bash\n")
        self.assertIn("make test-platform", subprocess.check_output(command, text=True))
        mixed = self.commit("Makefile", after + "test-other-frontend: package-monolith-release\n")
        self.assertTrue(MODULE.select_module(self.repository, "other", mixed, frontend=True)[0])
        self.commit("Makefile", after)
        mixed = self.commit("sample/backend/handler.go")
        self.assertIn("Makefile", changed.runtime_paths_between(self.repository, self.base, mixed["ADDP_CI_HEAD"]))
        self.assertTrue(MODULE.select_module(self.repository, "sample", mixed | {"ADDP_CI_RELEASE_SELECTION": "true"})[0])

    def test_shell_selector_keeps_direct_consumers_without_module_fanout(self):
        gate = "scripts/ci/select-gate-by-paths.sh"
        self.base = self.commit(MODULE.MODULE_SELECTOR, SCRIPT.read_text())["ADDP_CI_HEAD"]
        event = self.commit(gate, SCRIPT.with_name("select-gate-by-paths.sh").read_text())
        output = self.repository / ".git" / "selection"
        for kind in ("pull_request", "push", "schedule"):
            env = event | dict(ADDP_CI_EVENT=kind, ADDP_CI_BEFORE=self.base, ADDP_CI_SCHEDULE_BASE=self.base)
            self.assertFalse(MODULE.select_module(self.repository, "other", env, frontend=True)[0])
            release = env | {"ADDP_CI_RELEASE_SELECTION": "true"}
            self.assertFalse(MODULE.select_module(self.repository, "sample", release)[0])
            output.write_text("")
            subprocess.run(["bash", gate, "CLI product", gate], cwd=self.repository, check=True,
                           env=os.environ | release | {"GITHUB_OUTPUT": str(output)}, capture_output=True)
            self.assertEqual(output.read_text().strip(), "run=true")
        mixed = self.commit("other/frontend/src/main.js")
        self.assertTrue(MODULE.select_module(self.repository, "other", mixed, frontend=True)[0])
        backend = self.commit("sample/backend/main.go")
        self.assertTrue(MODULE.select_module(
            self.repository, "sample", backend | {"ADDP_CI_RELEASE_SELECTION": "true"})[0])

    def test_owner_registration_only_reuses_matching_main_push(self):
        event = self.commit("sample/backend/service.go")
        output = self.repository / ".git" / "owner"
        env = os.environ | event | dict(
            ADDP_CI_EVENT="push", ADDP_CI_BEFORE=self.base, GITHUB_OUTPUT=str(output),
            GITHUB_REF="refs/heads/main", GITHUB_REPOSITORY="test/repo",
            ADDP_CI_PR_production_owner="https://github.com/test/repo/actions/runs/12/job/34",
        )
        for change in ({}, {"ADDP_CI_PR_production_owner": ""}, {"GITHUB_REPOSITORY": "other/repo"},
                       {"ADDP_CI_EVENT": "schedule"}, {"ADDP_CI_EVENT": "pull_request"},
                       {"ADDP_CI_FORCE": "true"}, {"GITHUB_REF": "refs/heads/dev"}, {"ADDP_CI_BEFORE": ""}):
            for name in ("Production owner registration", "Other"):
                with self.subTest(change=change, gate=name):
                    output.write_text("")
                    subprocess.run(["bash", str(SCRIPT.with_name("select-gate-by-paths.sh")), name, "*/backend/*"],
                                   cwd=self.repository, env=env | change, check=True, capture_output=True)
                    reuse = not change and name == "Production owner registration"
                    self.assertEqual(output.read_text().strip(), "run=false" if reuse else "run=true")

    def test_documentation_rules_do_not_expand_independent_consumers(self):
        self.base = self.commit(MODULE.MODULE_SELECTOR, SCRIPT.read_text())["ADDP_CI_HEAD"]
        path = MODULE.CHANGE_SELECTOR
        source = (self.repository / path).read_text()
        edited = source.replace('"docs/README.md",', '"docs/design.md",')
        self.assertNotEqual(source, edited)
        event = self.commit(path, edited)
        head = event["ADDP_CI_HEAD"]
        changed = MODULE.load_changed_gate(self.repository)
        self.assertTrue(MODULE.scoped_selector_unchanged(self.repository, self.base, head, path, consumer="runtime"))
        self.assertEqual([], MODULE.release_changed_paths(changed, self.repository, self.base, head))
        self.assertEqual([path], MODULE.release_changed_paths(changed, self.repository, self.base, head, (path,)))
        self.assertFalse(MODULE.select_module(self.repository, "other", event, frontend=True)[0])
        output = self.repository / ".git" / "selection"

        def check(env, go, cdc, owner):
            output.write_text("")
            env = env | {"GITHUB_OUTPUT": str(output)}
            changed.select_go_workspace(self.repository, env)
            subprocess.run(
                ["bash", str(SCRIPT.with_name("select-gate-by-paths.sh")), "Production owner registration",
                 path, "common/*", "*/backend/*"],
                cwd=self.repository, env=os.environ | env, check=True, capture_output=True,
            )
            self.assertEqual(output.read_text().splitlines(), [f"go={go}", f"cdc={cdc}", f"run={owner}"])

        for kind in ("pull_request", "push", "schedule"):
            check(event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base},
                  "false", "false", "false")
        check(self.commit("transfer/connect/test/SourceLeaseProbe.java"), "false", "true", "false")
        check(self.commit("sample/backend/service.go"), "true", "true", "true")
        mixed = self.commit("other/frontend/src/main.js")
        self.assertTrue(MODULE.select_module(self.repository, "other", mixed, frontend=True)[0])
        shared = self.commit(path, edited + "\ndef shared_rule(files):\n    return documentation_only(files)\n")
        head = shared["ADDP_CI_HEAD"]
        self.assertFalse(MODULE.frontend_change_selector_unchanged(self.repository, self.base, head, matrix=True))
        self.assertIn(path, MODULE.release_changed_paths(changed, self.repository, self.base, head))
        self.base = self.commit(path, source)["ADDP_CI_HEAD"]
        check(self.commit(path, edited.replace("path not in COMMON_GUIDES", "path not in set()")),
              "true", "true", "true")
        self.base = self.commit(path, source)["ADDP_CI_HEAD"]
        self.commit(path, edited)
        check(self.commit("common/authorization/cmd/manifest/production_owners.go", "package main\n"),
              "true", "false", "true")

    def test_reviewed_documents_keep_direct_gates_without_business_fanout(self):
        path = MODULE.CHANGE_SELECTOR
        source = (self.repository / path).read_text()
        self.base = self.commit(MODULE.MODULE_SELECTOR, SCRIPT.read_text())["ADDP_CI_HEAD"]
        doc = "manager/docs/数据预览与资源树实现规范.md"
        revised = source.replace(doc, "manager/docs/selection.md", 1)
        self.assertNotEqual(source, revised)
        change = self.commit(path, revised)
        gate = self.workflow_fixture()
        with patch.object(subprocess, "run", wraps=subprocess.run) as calls:
            for event in ("pull_request", "push", "schedule"):
                env = change | {"ADDP_CI_EVENT": event, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base}
                self.assertFalse(MODULE.select_module(self.repository, "other", env, frontend=True)[0])
                self.assertFalse(MODULE.select_module(
                    self.repository, "sample", env | {"ADDP_CI_RELEASE_SELECTION": "true"})[0])
            self.assertEqual(MODULE.runtime_selector_changes(self.repository, self.base, self.head), set())
        reads = [cmd.args[0][2] for cmd in calls.call_args_list if cmd.args[0][:2] == ["git", "show"]
                 and cmd.args[0][2].endswith(":" + path)]
        self.assertCountEqual(reads, [rev + ":" + path for rev in (self.base, self.head)])
        self.assertEqual([path], MODULE.release_changed_paths(gate, self.repository, self.base, self.head, (path,)))
        self.assertFalse(gate.selector_checks_only(self.repository, self.base, self.head, [path]))
        self.assertTrue(MODULE.frontend_change_selector_unchanged(self.repository, self.base, "HEAD", matrix=True))
        for revised in (source.replace(doc, "manager/backend/api.go", 1),
                        source.replace(doc, "manager/docs/selection.md"),
                        source.replace("return set(files).intersection(REVIEWED_MODULE_DOCS)", "return set(files)"),
                        source.replace("if reviewed:", "if not reviewed:"),
                        source + "\ndef other(files): return reviewed_module_docs(files)\n"):
            with self.subTest(change=revised[-40:]):
                self.commit(path, revised)
                self.assertFalse(MODULE.frontend_change_selector_unchanged(self.repository, self.base, "HEAD", matrix=True))
                self.assertIn(path, MODULE.release_changed_paths(gate, self.repository, self.base, self.head))
                self.assertIsNone(MODULE.runtime_selector_changes(self.repository, self.base, self.head))
        self.write(path, source.replace(doc, "manager/docs/selection.md", 1))
        self.write("engines/math-workflow/worker.py")
        mixed = self.commit("other/frontend/src/App.vue")
        self.assertTrue(MODULE.select_module(self.repository, "other", mixed, frontend=True)[0])
        output = self.repository / ".git/scope"
        gate.select_runtime_jobs(self.repository, mixed | {"GITHUB_OUTPUT": str(output)})
        self.assertEqual([line for line in output.read_text().splitlines() if line.endswith("=true")],
                         ["math_workflow=true"])

    def test_template_guide_change_is_scoped_to_directory_ownership(self):
        path = MODULE.CHANGE_SELECTOR
        source = (self.repository / path).read_text()
        guide = "orchestrator/docs/参数化模板说明.md"
        guard = "path != ORCHESTRATOR_TEMPLATE_GUIDE and "
        self.assertEqual(2, source.count(guard))
        before = source.replace(guard, "").replace(
            f'ORCHESTRATOR_TEMPLATE_GUIDE = "{guide}"\n', ""
        ).replace("        or path == ORCHESTRATOR_TEMPLATE_GUIDE\n", "")
        self.base = self.commit(path, before)["ADDP_CI_HEAD"]
        event = self.commit(path, source)
        for consumer in ("runtime", "go-workspace", "selector-suite", "frontend-matrix", "release"):
            self.assertTrue(MODULE.scoped_selector_unchanged(
                self.repository, self.base, self.head, path, consumer=consumer), consumer)
        self.assertFalse(MODULE.select_module(self.repository, "sample", event, frontend=True)[0])
        self.assertFalse(MODULE.select_module(
            self.repository, "sample", event | {"ADDP_CI_RELEASE_SELECTION": "true"})[0])
        for unsafe in (source.replace(guide, "orchestrator/backend/handler.go"),
                       source.replace(guard, "path != ORCHESTRATOR_TEMPLATE_GUIDE or "),
                       source.replace("if compose in files:", "if compose != ORCHESTRATOR_TEMPLATE_GUIDE and compose in files:")):
            head = self.commit(path, unsafe)["ADDP_CI_HEAD"]
            for consumer in ("selector-suite", "frontend-matrix", "release"):
                self.assertFalse(MODULE.scoped_selector_unchanged(
                    self.repository, self.base, head, path, consumer=consumer), consumer)

    def test_common_guides_do_not_expand_mixed_frontend_or_release_inputs(self):
        self.commit("common/CLAUDE.md")
        guides = self.commit("common/README.md")
        output = self.repository / ".git" / "owner-output"
        MODULE.select_owner_go_runners(self.repository, guides | {"GITHUB_OUTPUT": str(output)})
        self.assertIn("frontend_scope=backend-only", output.read_text().splitlines())
        event = self.commit("other/frontend/src/main.js")
        changed = MODULE.load_changed_gate(self.repository)
        for env in (event, event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": self.base},
                    event | {"ADDP_CI_EVENT": "schedule", "ADDP_CI_SCHEDULE_BASE": self.base}):
            with self.subTest(event=env["ADDP_CI_EVENT"]):
                self.assertFalse(MODULE.select_module(self.repository, "sample", env, frontend=True)[0])
                self.assertTrue(MODULE.select_module(self.repository, "other", env, frontend=True)[0])
                self.assertFalse(MODULE.select_module(
                    self.repository, "sample", env | {"ADDP_CI_RELEASE_SELECTION": "true"},
                )[0])
        self.assertEqual(["other/frontend/src/main.js"], MODULE.release_changed_paths(
            changed, self.repository, self.base, event["ADDP_CI_HEAD"],
        ))
        output = self.repository / ".git" / "common-output"
        for change, expected in ((event, "false"), (self.commit("common/logger/runtime_sql.go"), "true")):
            output.write_text("")
            subprocess.run(
                ["bash", str(SCRIPT.with_name("select-gate-by-paths.sh")), "Common", "common/*"],
                cwd=self.repository, env=os.environ | change | {"GITHUB_OUTPUT": str(output)},
                check=True, capture_output=True,
            )
            self.assertEqual(f"run={expected}\n", output.read_text())

    def test_release_schema_tests_select_declared_consumers_not_go_importers(self):
        for owner in ("meta", "security", "inference", "quality", "standard"):
            self.write(f"{owner}/backend/go.mod", f"module example.com/{owner}\nrequire github.com/addp/common v0.0.0\n")
        for gate in ("meta-pg-installation", "security-postgres", "inference-postgres"):
            path = f"scripts/test/{gate}-gate.sh"
            base = self.commit(path, (SCRIPT.parents[2] / path).read_text())
        self.base = base["ADDP_CI_HEAD"]
        self.write("scripts/test/platform-oceanbase-cluster.sh")
        event = self.commit("common/schema/oceanbase_discovery_test.go")
        release = event | {"ADDP_CI_RELEASE_SELECTION": "true"}
        for kind in ("pull_request", "push", "schedule"):
            env = self.prepare_release(release | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base,
                                                  "ADDP_CI_SCHEDULE_BASE": self.base})
            for owner in ("common", "meta", "security", "inference", "quality", "standard"):
                with self.subTest(event=kind, module=owner):
                    self.assertEqual(owner not in {"quality", "standard"}, MODULE.select_module(self.repository, owner, env)[0])
        self.assertTrue(MODULE.select_module(self.repository, "quality", event)[0])
        self.assertTrue(MODULE.select_module(self.repository, "quality", release | {"ADDP_CI_EVENT": "workflow_dispatch"})[0])
        mixed = self.commit("quality/backend/query.go") | {"ADDP_CI_RELEASE_SELECTION": "true"}
        self.assertTrue(MODULE.select_module(self.repository, "quality", mixed)[0])
        self.assertFalse(MODULE.select_module(self.repository, "standard", mixed)[0])
        changed = MODULE.load_changed_gate(self.repository)
        for source in ("common/schema/install.go", "common/schema/sub/other_test.go", "common/go.mod"):
            with self.subTest(source=source):
                files = ["common/schema/oceanbase_discovery_test.go", source]
                self.assertIn("standard", changed.affected_modules(self.repository, files, release_selection=True))

    def prepare_release(self, event):
        env_file = self.repository / ".git" / "env"
        env_file.write_text("")
        env = event | {"ADDP_CI_RELEASE_SELECTION": "true", "RUNNER_TEMP": str(env_file.parent),
                       "GITHUB_ENV": str(env_file), "GITHUB_RUN_ID": "42", "GITHUB_RUN_ATTEMPT": "1"}
        with patch.dict(os.environ, env, clear=True), patch.object(
            sys, "argv", [str(SCRIPT), "--repository", str(self.repository), "--prepare-release-inputs"],
        ):
            self.assertEqual(0, MODULE.main())
        return env | dict(line.split("=", 1) for line in env_file.read_text().splitlines())

    def test_oceanbase_cluster_registration_uses_only_its_dedicated_release_gate(self):
        event = self.commit("common/schema/oceanbase_discovery_test.go")
        release = self.prepare_release(event)
        changed = MODULE.load_changed_gate(self.repository)
        with patch.object(changed, "oceanbase_cluster_gate_only", return_value=True), \
             patch.object(MODULE, "registered_t2_inputs", return_value=("Makefile",)):
            self.assertTrue(MODULE.select_module(
                self.repository, "common", release, t2_gate="common-oceanbase-cluster", t2_inputs_only=True,
            )[0])
            self.assertFalse(MODULE.select_module(
                self.repository, "common", release, t2_gate="common-oceanbase", t2_inputs_only=True,
            )[0])
            self.assertFalse(MODULE.select_module(self.repository, "agent", release)[0])

    def test_release_preserves_image_registration_but_not_platform_coverage(self):
        image = "scripts/ci/select-image-services.py"
        original = (SCRIPT.parents[2] / image).read_text()
        self.base = self.commit(image, original)["ADDP_CI_HEAD"]
        marker = "    repository_name = os.environ.get("
        updated = original.replace(marker, "    print('platform plan')\n" + marker, 1)
        if "def platform_pr_coverage(" not in original:
            updated = updated.replace("def main() -> int:", "def platform_pr_coverage():\n    return {}\n\ndef main() -> int:")
        self.assertNotEqual(updated, original)
        event = self.commit(image, updated)
        gate = MODULE.load_changed_gate(self.repository)
        for kind in ("pull_request", "push", "schedule"):
            env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_RELEASE_SELECTION": "true",
                           "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base}
            for e in (env, self.prepare_release(env)):
                self.assertFalse(MODULE.select_module(self.repository, "sample", e)[0])
            self.assertEqual([image], MODULE.release_changed_paths(gate, self.repository, self.base, self.head, (image,)))
        mixed = self.commit("sample/backend/service.go") | {"ADDP_CI_RELEASE_SELECTION": "true"}
        self.assertTrue(MODULE.select_module(self.repository, "sample", mixed)[0])
        self.assertFalse(MODULE.select_module(self.repository, "other", mixed)[0])
        for edit in (updated.replace("return registrations", "return []", 1),
                     updated.replace("return registrations", "return added_frontend_image", 1),
                     updated.replace("if args.image_control_scope:", "if not args.image_control_scope:"),
                     updated.replace("return registrations", "return GO_STEPS", 1),
                     updated.replace(marker, "    os = None\n" + marker, 1),
                     updated.replace(marker, "    yield 0\n" + marker, 1),
                     updated + "\nshared = True\n", updated + "\ninvalid !"):
            event = self.commit(image, edit) | {"ADDP_CI_RELEASE_SELECTION": "true"}
            self.assertTrue(MODULE.select_module(self.repository, "other", event)[0])

        plan = original.replace("if len(candidates) != 1:", "if not candidates:", 1)
        self.assertNotEqual(plan, original)
        event = self.commit(image, plan) | {"ADDP_CI_RELEASE_SELECTION": "true"}
        self.assertFalse(MODULE.select_module(self.repository, "other", event)[0])

    def test_release_reads_each_fixed_selector_revision_once(self):
        path = MODULE.MODULE_SELECTOR
        source = SCRIPT.read_text()
        self.base = self.commit(path, source)["ADDP_CI_HEAD"]
        event = self.commit(path, source.replace('if isolated_plugin_inputs:', 'if isolated_plugin_inputs and files:'))
        with patch.object(subprocess, "run", wraps=subprocess.run) as calls:
            env = self.prepare_release(event)
        reads = [call.args[0][2] for call in calls.call_args_list
                 if call.args[0][:2] == ["git", "show"] and call.args[0][2].endswith(":" + path)]
        self.assertCountEqual(reads, [ref + ":" + path for ref in (self.base, event["ADDP_CI_HEAD"])])
        unchanged = MODULE.read_release_inputs(self.repository, env)["unchanged"]
        self.assertIn(path, unchanged["release"])
        self.assertNotIn(path, unchanged["isolated_plugin_inputs"])
        self.assertIn(path, unchanged["t2_execution_inputs"])

    def test_frontend_signature_reuses_parent_and_separates_consumers(self):
        source = (self.repository / MODULE.CHANGE_SELECTOR).read_text()
        first = self.commit(MODULE.CHANGE_SELECTOR, source + "\n# same rules\n")["ADDP_CI_HEAD"]
        compare = MODULE.frontend_change_selector_unchanged
        with patch.object(MODULE, "scoped_selector_tree", wraps=MODULE.scoped_selector_tree) as parse:
            self.assertTrue(compare(self.repository, self.base, "HEAD"))
            self.assertTrue(compare(self.repository, self.base, first))
            self.assertEqual(parse.call_count, 2)
            self.commit(MODULE.CHANGE_SELECTOR, source + "\nshared_rule = True\n")
            self.assertFalse(compare(self.repository, self.base, "HEAD"))
            self.assertEqual(parse.call_count, 3)
            self.assertTrue(compare(self.repository, self.base, first, matrix=True))
            self.assertEqual(parse.call_count, 5)
        self.commit(MODULE.CHANGE_SELECTOR, "broken !\n")
        self.assertFalse(compare(self.repository, self.head, self.head))

    def test_selector_comparison_follows_moving_head(self):
        path = MODULE.MODULE_SELECTOR
        source = SCRIPT.read_text()
        self.base = self.commit(path, source)["ADDP_CI_HEAD"]
        self.commit(path, source + "\n# comment\n")
        self.assertTrue(MODULE.scoped_selector_unchanged(self.repository, self.base, "HEAD", path))
        self.commit(path, source + "\nshared = same_tree_pr_jobs\n")
        self.assertFalse(MODULE.scoped_selector_unchanged(self.repository, self.base, "HEAD", path))

    def test_release_evidence_does_not_expand_selection_or_hide_real_inputs(self):
        path = MODULE.MODULE_SELECTOR
        source = SCRIPT.read_text()
        self.write("scripts/test/agent-extra-gate.sh", f"# ADDP_T2_INPUT_FILES={path}\n")
        self.base = self.commit(path, source)["ADDP_CI_HEAD"]
        edited = source.replace("if not gates:", "if not len(gates):", 1).replace(
            "if not token:", "if token is None:", 1)
        self.assertNotEqual(source, edited)
        event = self.commit(path, edited)
        for kind in ("pull_request", "push", "schedule"):
            env = self.prepare_release(event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base,
                                                "ADDP_CI_SCHEDULE_BASE": self.base})
            with self.subTest(kind=kind):
                self.assertFalse(MODULE.select_module(self.repository, "sample", env)[0])
                self.assertTrue(MODULE.select_module(self.repository, "agent", env, t2_gate="agent-extra")[0])
        release = event | {"ADDP_CI_RELEASE_SELECTION": "true"}
        self.assertFalse(MODULE.select_module(self.repository, "sample", release)[0])
        self.assertTrue(MODULE.select_module(self.repository, "sample", release | {"ADDP_CI_EVENT": "workflow_dispatch"})[0])
        for helper in ("same_tree_pr_jobs", "verified_pr_jobs", "automatic_pr", "superseding_run", "actions_api"):
            ref = self.commit(path, edited + f"\nshared = {helper}\n")
            self.assertTrue(MODULE.select_module(self.repository, "sample", self.prepare_release(ref))[0])
        self.commit(path, edited)
        mixed = self.prepare_release(self.commit("sample/backend/service.go"))
        self.assertTrue(MODULE.select_module(self.repository, "sample", mixed)[0])

    def test_release_snapshot_keeps_explicit_and_shared_owners_without_rescanning(self):
        self.base = self.commit("scripts/test/agent-extra-gate.sh",
                                "# ADDP_T2_COMPOSE_FILE=fixtures/db.yml\n# ADDP_T2_INPUT_FILES=fixtures/shared/\n")["ADDP_CI_HEAD"]
        self.commit("fixtures/db.yml")
        event = self.commit("common/internal/目录/file.go")
        for kind in ("pull_request", "push", "schedule"):
            with self.subTest(kind=kind):
                env = self.prepare_release(event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base,
                                                    "ADDP_CI_SCHEDULE_BASE": self.base})
                self.assertIn("ADDP_CI_RELEASE_INPUTS", env)
                with patch.object(subprocess, "run", side_effect=AssertionError("unexpected Git scan")):
                    for owner in ("sample", "agent", "other"):
                        self.assertEqual(owner != "other", MODULE.select_module(self.repository, owner, env)[0])
                    self.assertTrue(MODULE.select_module(self.repository, "agent", env, t2_gate="agent-extra")[0])
                self.assertTrue(MODULE.select_module(self.repository, "other", env | {"ADDP_CI_FORCE": "true"})[0])
        self.assertNotIn("ADDP_CI_RELEASE_INPUTS", self.prepare_release(event | {"ADDP_CI_EVENT": "schedule"}))
        self.assertNotIn("ADDP_CI_RELEASE_INPUTS", self.prepare_release(event | {"ADDP_CI_HEAD": "HEAD"}))

    def test_release_snapshot_rejects_changed_range_or_damaged_inputs(self):
        env = self.prepare_release(self.commit("sample/backend/service.go"))
        for key in ("ADDP_CI_HEAD", "ADDP_CI_PR_BASE", "ADDP_CI_BEFORE", "ADDP_CI_SCHEDULE_BASE",
                    "ADDP_CI_EVENT", "GITHUB_REF", "GITHUB_RUN_ID", "GITHUB_RUN_ATTEMPT"):
            with self.subTest(key=key), self.assertRaisesRegex(MODULE.SelectionError, "range changed"):
                MODULE.select_module(self.repository, "other", env | {key: "different"})
        path = Path(env["RUNNER_TEMP"]) / env["ADDP_CI_RELEASE_INPUTS"].partition(":")[0]
        path.write_text("{}")
        with self.assertRaisesRegex(MODULE.SelectionError, "inputs changed"):
            MODULE.select_module(self.repository, "other", env)
        path.unlink()
        with self.assertRaisesRegex(MODULE.SelectionError, "inputs unavailable"):
            MODULE.select_module(self.repository, "other", env)

    def test_browser_setup_only_keeps_playwright_and_iam_consumers(self):
        root = SCRIPT.parents[2]
        self.write("common-python/pyproject.toml", "[project]\nname='common-python'\n")
        self.write("knowledge/backend/requirements.txt", "PyYAML\n")
        self.write("copilot/backend/requirements.txt", "PyYAML\n")
        self.write("system/backend/go.mod", "module example.com/system\n")
        self.write("system/backend/service.go", "package service\n")
        self.write("scripts/test/system-iam-postgres-gate.sh",
                   (root / "scripts/test/system-iam-postgres-gate.sh").read_text())
        self.write("scripts/test/sample-postgres-gate.sh", "# ADDP_T2_INPUT_FILES=sample/backend/\n")
        self.write("agent/frontend/package.json", '{"scripts":{"build":"vite build","test:e2e":"playwright test"}}')
        install = f"        shell: bash --noprofile --norc ../../{MODULE.PLAYWRIGHT_INSTALLER} {{0}}\n"
        flows = {}
        for path, command in ((MODULE.PLATFORM_WORKFLOW, "        working-directory: ${{ matrix.module }}/frontend\n"
                               "        run: npx playwright install --with-deps chromium"),
                              (MODULE.RELEASE_WORKFLOW, "        working-directory: workbench/frontend\n"
                               "        run: npm exec --offline -- playwright install --with-deps chromium")):
            source = (root / path).read_text().replace(install, "")
            self.assertEqual(source.count(command), 1)
            self.write(path, source)
            flows[path] = source.replace(command, install + command)
        self.write("Makefile", "test-execution-online-ci-runner:\n\t@echo test\n")
        self.base = self.commit_files(self.repository)
        for path, workflow in flows.items():
            self.write(path, workflow)
        self.write("scripts/ci/check-frontend-ci-registration_test.py")
        self.write("docs/spec/testing/CI与交付规范.md")
        event = self.commit(MODULE.PLAYWRIGHT_INSTALLER)
        output = self.repository / ".git" / "results"
        frontend = runpy.run_path(str(SCRIPT.with_name("check-frontend-ci-registration.py")))
        online = runpy.run_path(str(SCRIPT.with_name("check-online-ci-registration.py")))

        def check(env, browsers, go=False, execution=False, sample=False):
            output.write_text("")
            env = env | {"GITHUB_OUTPUT": str(output)}
            MODULE.select_owner_go_runners(self.repository, env)
            online["select_execution_runner"](self.repository, env)
            frontend["select_frontend_matrix"](self.repository, env)
            fields = dict(line.split("=", 1) for line in output.read_text().splitlines())
            self.assertEqual({e["module"] for e in json.loads(fields["matrix"])["include"]}, browsers)
            self.assertEqual(fields["run"], str(execution).lower())
            self.assertEqual(fields["system"], str(go).lower())
            for name in ("develop", "transfer"):
                self.assertEqual(fields[name], "false")
            release = self.prepare_release(env)
            self.assertTrue(MODULE.select_module(self.repository, "system", release, t2_gate="system-iam-postgres")[0])
            self.assertFalse(MODULE.select_module(self.repository, "agent", release)[0])
            self.assertEqual(sample, MODULE.select_module(self.repository, "sample", release,
                                                        t2_gate="sample-postgres", t2_execution_inputs=True)[0])

        for change in ({}, {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": self.base},
                       {"ADDP_CI_EVENT": "schedule", "ADDP_CI_SCHEDULE_BASE": self.base}):
            check(event | change, {"agent"})
        self.assert_python_control_isolated(event)
        for env in (event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": "0" * 40},
                    {"ADDP_CI_EVENT": "schedule"}, {"ADDP_CI_EVENT": "workflow_dispatch"},
                    {"ADDP_CI_FORCE": "true"}):
            self.assertTrue(MODULE.select_module(self.repository, "other", env, frontend=True, playwright=False)[0])
        self.write("other/frontend/src/main.js")
        self.write("sample/backend/api.go")
        check(self.commit("system/backend/service.go", "package service\nvar x = 1\n"),
              {"agent", "other"}, go=True, execution=True, sample=True)
        self.base = self.head
        check(self.commit(MODULE.PLAYWRIGHT_INSTALLER, "# updated wrapper\n"), {"agent"})
        self.base = self.head
        # A change confined to the IAM step must still select IAM without a script diff.
        iam_only = self.commit(MODULE.RELEASE_WORKFLOW, flows[MODULE.RELEASE_WORKFLOW].replace(install, ""))
        release = self.prepare_release(iam_only)
        self.assertTrue(MODULE.select_module(self.repository, "system", release, t2_gate="system-iam-postgres")[0])
        self.assertFalse(MODULE.select_module(self.repository, "agent", release)[0])
        self.write("Makefile", f"test-execution-online-ci-runner:\n\t@bash {MODULE.PLAYWRIGHT_INSTALLER}\n")
        self.base = self.commit_files(self.repository)
        check(self.commit(MODULE.PLAYWRIGHT_INSTALLER, "# consumed wrapper\n"), {"agent"}, execution=True)

    def test_archive_preparation_keeps_all_owners_and_other_real_inputs(self):
        path = MODULE.PLATFORM_WORKFLOW
        current = (SCRIPT.parents[2] / path).read_text()
        guard = "matrix.module == 'console' || matrix.module == 'develop' || matrix.module == 'manager'"
        original = current.replace("Configure Console, Develop and Manager Ubuntu archive", "Configure Console and Manager Ubuntu archive")
        for name in ("console", "develop", "manager", "agent"):
            self.write(f"{name}/frontend/package.json", '{"scripts":{"build":"vite build","test:e2e":"playwright test"}}')
        self.base = self.commit(path, original.replace(guard, "matrix.module == 'console' || matrix.module == 'manager'"))["ADDP_CI_HEAD"]
        event = self.commit(path, current)

        def selected(env):
            return {name for name in ("console", "develop", "manager", "agent", "other")
                    if MODULE.select_module(self.repository, name, env, frontend=True, playwright=name != "other")[0]}

        for kind in ("pull_request", "push", "schedule"):
            env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base}
            self.assertEqual(selected(env), {"console", "develop", "manager"})
        all_owners = {"console", "develop", "manager", "agent", "other"}
        self.assertEqual(selected(event | {"ADDP_CI_EVENT": "schedule"}), all_owners)
        self.assertEqual(selected(event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": "0" * 40}), all_owners)
        for unsafe in (current.replace(guard, "always()"), current.replace("npx playwright install", "echo install"),
                       current.replace("run: make ${{ matrix.target }}", "run: true")):
            self.assertNotEqual(current, unsafe)
            self.assertEqual(selected(self.commit(path, unsafe)), all_owners)
        self.write(path, current)
        self.assertEqual(selected(self.commit("other/frontend/src/App.vue")), {"console", "develop", "manager", "other"})

    def test_browser_launcher_does_not_mask_guards_or_sibling_changes(self):
        for platform, path, marker in (
            (True, MODULE.PLATFORM_WORKFLOW, "matrix.playwright == true"),
            (False, MODULE.RELEASE_WORKFLOW, "needs.selection.outputs.system == 'true'"),
        ):
            source = (SCRIPT.parents[2] / path).read_text()
            install = f"        shell: bash --noprofile --norc ../../{MODULE.PLAYWRIGHT_INSTALLER} {{0}}\n"
            plain = source.replace(install, "")
            prefix = "        working-directory: " + ("${{ matrix.module }}" if platform else "workbench") + "/frontend\n"
            command = prefix + "        run: " + ("npx" if platform else "npm exec --offline --") + " playwright install"
            wrapped = plain.replace(command, install + command)
            self.assertNotEqual(wrapped, plain)
            for modified, expected in ((wrapped, True), (wrapped.replace(marker, "always()"), False),
                                       (wrapped.replace("actions/checkout@", "other/checkout@"), False),
                                       (wrapped.replace(install, "        shell: sh\n"), False)):
                snapshots = json.loads(MODULE.parsed_workflows((plain, modified)))
                self.assertEqual(MODULE.browser_shell_only(snapshots, platform=platform), expected)
            self.assertFalse(MODULE.browser_shell_only([None, None], platform=platform))

    def test_release_snapshot_preserves_workflow_consumers(self):
        source = (SCRIPT.parents[2] / MODULE.RELEASE_WORKFLOW).read_text()
        self.base = self.commit(MODULE.RELEASE_WORKFLOW, source)["ADDP_CI_HEAD"]
        event = self.commit(MODULE.RELEASE_WORKFLOW, source.replace(
            "run: make test-agent-postgres", "run: make test-agent-postgres EXTRA=1"))
        env = self.prepare_release(event)
        with patch.object(MODULE, "workflow_snapshots", side_effect=AssertionError("unexpected YAML parse")):
            self.assertTrue(MODULE.select_module(self.repository, "agent", env)[0])
            self.assertFalse(MODULE.select_module(self.repository, "common", env)[0])

    def test_iam_service_change_keeps_required_gate_without_sibling_databases(self):
        root = SCRIPT.parents[2]
        path = MODULE.RELEASE_WORKFLOW
        source = (root / path).read_text()
        self.write("system/backend/go.mod", "module example.com/system\n")
        for gate in ("system-iam-postgres", "system-cleanup", "common-starrocks"):
            script = f"scripts/test/{gate}-gate.sh"
            self.write(script, (root / script).read_text())
        self.base = self.commit(path, source)["ADDP_CI_HEAD"]
        service = "          POSTGRES_DB: addp_iam_test"
        edited = source.replace(service, service + "\n          TZ: UTC", 1)
        self.assertNotEqual(edited, source)
        event = self.commit(path, edited)
        for kind in ("pull_request", "push", "schedule"):
            env = self.prepare_release(event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base,
                                                "ADDP_CI_SCHEDULE_BASE": self.base})
            with self.subTest(event=kind):
                self.assertTrue(MODULE.select_module(self.repository, "system", env, t2_gate="system-iam-postgres")[0])
                self.assertFalse(MODULE.select_module(self.repository, "system", env)[0])
                self.assertFalse(MODULE.select_module(self.repository, "system", env, t2_gate="system-cleanup")[0])
                self.assertFalse(MODULE.select_module(self.repository, "agent", env)[0])
                self.assertFalse(MODULE.select_module(self.repository, "common", env, t2_gate="common-starrocks",
                                                      t2_inputs_only=True)[0])
        full = self.prepare_release(event | {"ADDP_CI_EVENT": "schedule"})
        self.assertTrue(MODULE.select_module(self.repository, "agent", full)[0])
        for ref in ("needs.selection.outputs.agent", "needs.selection.result_extra",
                    "needs.selection.result[inputs.gate]", "needs.other.result"):
            with self.subTest(reference=ref):
                changed = edited.replace("needs.selection.result }}", ref + " }}")
                env = self.prepare_release(self.commit(path, changed))
                self.assertTrue(MODULE.select_module(self.repository, "agent", env)[0])
        self.write(path, edited)
        mixed = self.prepare_release(self.commit("agent/backend/handler.py"))
        self.assertTrue(MODULE.select_module(self.repository, "agent", mixed)[0])
        self.assertTrue(MODULE.select_module(self.repository, "system", mixed, t2_gate="system-iam-postgres")[0])

    def test_release_audit_is_independent_of_other_gate_inputs(self):
        selection = {
            "outputs": {
                "audit": "${{ steps.audit.outputs.run }}",
                "common": "${{ steps.common.outputs.run }}",
            },
            "steps": [
                {"id": "audit", "name": "Select release workflow audit", "env": {"ADDP_CI_EVENT": "push"},
                 "run": 'bash scripts/ci/select-gate-by-paths.sh "Release audit" \' .github/workflows/release-and-t2-gates.yml\' \'scripts/test/workflow-security-gate.py\''},
                {"id": "common", "name": "Select Common", "env": {"ADDP_CI_EVENT": "push"},
                 "run": "python3 scripts/ci/select-module-gate.py --module common"},
            ],
        }
        scoped = MODULE.selection_inputs(selection, {"common"})
        self.assertEqual(["common"], [step["id"] for step in scoped["steps"]])

    def test_selects_only_affected_module(self) -> None:
        environment = self.commit("sample/backend/main.go")
        self.assertEqual(
            (True, "shared matrix selected sample from 1 changed files"),
            MODULE.select_module(self.repository, "sample", environment),
        )
        self.assertEqual(
            (False, "shared matrix did not select other from 1 changed files"),
            MODULE.select_module(self.repository, "other", environment),
        )

    def test_embedded_system_catalog_skips_only_unrelated_frontends(self):
        self.write("system/backend/go.mod", "module example.com/system\n")
        self.base = self.commit("system/frontend/package.json", "{}\n")["ADDP_CI_HEAD"]
        root = "system/backend/internal/migration/"
        self.write(root + "catalog_test.go")
        self.write(root + "mysql_source_grant_catalog/001_fulfillment_outcomes.sql")
        event = self.commit(root + "mysql_source_grant_catalog/002_source_grants.sql")
        output = self.repository / ".git" / "owners"

        def owners(env):
            output.write_text("")
            MODULE.select_owner_go_runners(self.repository, env | {"GITHUB_OUTPUT": str(output)})
            return dict(line.split("=", 1) for line in output.read_text().splitlines())

        for kind in ("pull_request", "push", "schedule"):
            env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base}
            result = owners(env)
            self.assertEqual("backend-only", result["frontend_scope"])
            self.assertEqual("true", result["system"])
            self.assertFalse(MODULE.select_module(self.repository, "system", env, frontend=True)[0])
        self.assertEqual("standard", owners(event | {"ADDP_CI_EVENT": "workflow_dispatch"})["frontend_scope"])
        self.assertEqual("standard", owners(self.commit(root + "catalog.go"))["frontend_scope"])
        self.base = self.commit("system/frontend/spec.mjs", "read('002_source_grants.sql')\n")["ADDP_CI_HEAD"]
        direct = self.commit(root + "mysql_source_grant_catalog/002_source_grants.sql", "updated\n")
        self.assertEqual("standard", owners(direct)["frontend_scope"])
        self.assertTrue(MODULE.select_module(self.repository, "system", direct, frontend=True)[0])

    def test_catalog_search_hit_decoding_is_not_a_frontend_response(self):
        root = "catalog/backend/internal/service/"
        adapter = root + "search_meilisearch.go"
        projection = root + "search_projection.go"
        before = ('package service\n\nfunc (i *MeilisearchCatalogIndex) SearchCatalogEntries() {\n'
                  '\tvar hits []struct {\n\t\tID string `json:"id"`\n\t}\n}\n')
        self.write(adapter, before)
        self.base = self.commit(projection, "package service\nconst catalogSearchBatchSize = 500\n")["ADDP_CI_HEAD"]
        after = before.replace("ID string", "ID json.RawMessage")
        self.write(adapter, after)
        event = self.commit(projection, "package service\n// ID batches\nconst catalogSearchBatchSize = 2000\n")
        output = self.repository / ".git" / "owner-outputs"
        for kind in ("pull_request", "push", "schedule"):
            output.write_text("")
            env = event | {"GITHUB_OUTPUT": str(output), "ADDP_CI_EVENT": kind,
                           "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base}
            MODULE.select_owner_go_runners(self.repository, env)
            self.assertIn("frontend_scope=backend-only", output.read_text().splitlines())
        for change in (after.replace("id", "display_name"), after.replace("var hits", "checkAccess()\n\tvar hits"),
                       after + "type Response struct{}\n"):
            self.commit(adapter, change)
            self.assertFalse(MODULE.private_backend_go(self.repository, self.base, self.head, adapter))
        self.write(adapter, after)
        self.commit("other/frontend/tests/read.js", 'readFile("search_meilisearch.go")')
        self.assertFalse(MODULE.private_backend_go(self.repository, self.base, self.head, adapter))

    def test_initial_push_guard_is_additive_only(self):
        source = SCRIPT.read_text()
        start = source.index('    if (frontend and module_name == "manager"')
        end = source.index('    if frontend:\n', start)
        self.base = self.commit(MODULE.MODULE_SELECTOR, source[:start] + source[end:])["ADDP_CI_HEAD"]
        for result, selected in (("True", False), ("False", True)):
            code = source[:start] + source[start:end].replace("return True,", f"return {result},") + source[end:]
            event = self.commit(MODULE.MODULE_SELECTOR, code)
            self.assertEqual(MODULE.select_module(self.repository, "sample", event, frontend=True)[0], selected)

    def test_manager_read_registry_keeps_database_and_frontend_consumers(self):
        self.write("manager/backend/go.mod", "module example.com/manager\n")
        model = "manager/backend/internal/models/protection_read.go"
        boundary = "manager/backend/internal/protection/read_boundary.go"
        integration = "manager/backend/internal/protection/read_boundary_postgres_integration_test.go"
        method = "func (b *ReadBoundary) RecoverFinished()"
        self.write(model, 'type ProtectionRead struct {\n\tID string `gorm:"primaryKey"`\n}\n')
        self.write(integration, "package protection\n")
        self.base = self.commit(boundary, method + " {\n\tb.retry()\n}\n")["ADDP_CI_HEAD"]
        self.write(model, "type ProtectionRead projectionstore.ProtectionRead\n")
        self.write(integration, "package protection\n// new database case\n")
        body = method + " {\n\tb.reads.RecoverFinished()\n}\n"
        event = self.commit(boundary, body)
        for kind in ("pull_request", "push"):
            env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base}
            self.assertFalse(MODULE.select_module(self.repository, "manager", env, frontend=True)[0])
            self.assertTrue(MODULE.select_module(self.repository, "manager", env)[0])
        initial = event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": "0" * 40}
        self.assertTrue(MODULE.select_module(self.repository, "manager", initial, frontend=True)[0])
        for code in (body.replace("Finished()", "Finished(id int)"),
                     body.replace("b.reads.RecoverFinished()", "gin.JSON()")):
            self.assertTrue(MODULE.select_module(self.repository, "manager", self.commit(boundary, code),
                                                 frontend=True)[0])
        self.write(boundary, body)
        env = self.commit("manager/frontend/tests/registry.js", "read('read_boundary.go')\n")
        self.assertTrue(MODULE.select_module(self.repository, "manager", env, frontend=True)[0])
        for left, right in ((self.base, self.head), (self.head, self.base)):
            self.assertFalse(MODULE.private_backend_go(self.repository, left, right, boundary))

    def test_private_backend_go_skips_registration_and_preserves_contracts(self) -> None:
        service = "sample/backend/internal/service/worker.go"
        repo = "sample/backend/internal/repository/queue.go"
        worker = "package service\n\nfunc (w *Worker) claimOne() {\n\tw.lock()\n}\n"
        queue = "package repository\n\nfunc Claim() {\n\tlock()\n}\n"
        self.write(service, worker)
        logger = "meta/backend/internal/repository/gorm_logger.go"
        self.write(logger, "package repository\n")
        self.base = self.commit(repo, queue)["ADDP_CI_HEAD"]
        (self.repository / logger).unlink()
        self.write("common/CLAUDE.md")
        self.write(service, worker.replace("w.lock()", "w.next()"))
        self.write(repo, queue.replace("lock()", "next()"))
        self.write("sample/backend/internal/service/worker_test.go")
        self.write("common/infra/database/queue.go")
        event = self.commit("docs/plan/queue.md")

        def registration(env):
            output = self.repository / ".git" / "owner-outputs"
            output.write_text("")
            MODULE.select_owner_go_runners(self.repository, env | {"GITHUB_OUTPUT": str(output)})
            return dict(line.split("=", 1) for line in output.read_text().splitlines())["frontend_scope"]

        for kind in ("pull_request", "push", "schedule"):
            env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base}
            self.assertEqual("backend-only", registration(env))
            self.assertFalse(MODULE.select_module(self.repository, "sample", env, frontend=True)[0])
            self.assertTrue(MODULE.select_module(self.repository, "sample", env)[0])
        for kind in ("workflow_dispatch", "schedule"):
            self.assertEqual("standard", registration(event | {"ADDP_CI_EVENT": kind}))

        mixed = self.commit("other/frontend/src/view.js")
        self.assertEqual("standard", registration(mixed))
        self.assertTrue(MODULE.select_module(self.repository, "other", mixed, frontend=True)[0])
        self.assertFalse(MODULE.select_module(self.repository, "sample", mixed, frontend=True)[0])
        for path, content in (
            (service, worker.replace("w.lock()", "w.CheckPermission()")),
            (service, worker + 'type Result struct { ID int `json:"id"` }\n'),
            (service, worker.replace("claimOne", "ClaimOne")),
            ("sample/backend/internal/api/queue_handler.go", "package api\n"),
            ("sample/backend/internal/iam/permission.go", "package iam\n"),
            ("sample/backend/internal/models/queue.go", "package models\n"),
        ):
            with self.subTest(path=path, content=content):
                self.base = mixed["ADDP_CI_HEAD"]
                mixed = self.commit(path, content)
                self.assertEqual("standard", registration(mixed))
                self.assertTrue(MODULE.select_module(self.repository, "sample", mixed, frontend=True)[0])

    def test_workflow_comparisons_share_only_fixed_inputs_and_keep_independent_jobs(self):
        path = MODULE.PLATFORM_WORKFLOW
        head = self.commit(path, "jobs: {probe: {name: yes}}\n")["ADDP_CI_HEAD"]
        args = self.repository, head, head, path
        with patch.object(subprocess, "run", wraps=subprocess.run) as run:
            left, right = MODULE.workflow_snapshots(*args)
            left.pop("jobs")
            self.assertEqual("yes", right["jobs"]["probe"]["name"])
            right["jobs"].clear()
            self.assertEqual("yes", MODULE.workflow_snapshots(*args)[0]["jobs"]["probe"]["name"])
        commands = [call.args[0] for call in run.call_args_list]
        self.assertEqual(1, sum(cmd[0] == "ruby" for cmd in commands))
        self.assertEqual(1, sum(cmd[:2] == ["git", "merge-base"] for cmd in commands))
        self.assertEqual(head, MODULE.merge_base(self.repository, "HEAD", "HEAD"))
        later = self.commit(path, "jobs: {probe: {name: on}}\n")["ADDP_CI_HEAD"]
        self.assertEqual(later, MODULE.merge_base(self.repository, "HEAD", "HEAD"))
        before, after = MODULE.workflow_snapshots(self.repository, head, "HEAD", path)
        self.assertEqual("yes", before["jobs"]["probe"]["name"])
        self.assertEqual("on", after["jobs"]["probe"]["name"])
        self.assertEqual([None, None], MODULE.workflow_snapshots(self.repository, self.base, head, path))

    def test_only_registered_selector_checkout_preserves_downstream_inputs(self):
        for path, selector in ((MODULE.PLATFORM_WORKFLOW, "platform-build-scope"),
                               (MODULE.RELEASE_WORKFLOW, "selection")):
            prefix, rest = (SCRIPT.parents[2] / path).read_text().split(f"  {selector}:\n", 1)
            prefix += f"  {selector}:\n"
            depth = rest.split("fetch-depth: ", 1)[1].splitlines()[0]
            full = prefix + rest.replace(depth, "0", 1)
            base = self.commit(path, full)["ADDP_CI_HEAD"]
            head = self.commit(path, prefix + rest)["ADDP_CI_HEAD"]
            before, after = MODULE.workflow_snapshots(self.repository, base, head, path)
            self.assertEqual(before, after)
            self.assertEqual(depth, after["jobs"][selector]["steps"][0]["with"]["fetch-depth"])
            self.assertEqual("0", MODULE.workflow_snapshots(self.repository, base, base, path)[0]
                             ["jobs"][selector]["steps"][0]["with"]["fetch-depth"])
            for changed in (rest.replace("&& 2 || 0", "&& 1 || 0", 1),
                            rest.replace("&& 2 || 0", "&& 2 || 2", 1),
                            rest.replace("actions/checkout@", "actions/checkout@v", 1),
                            rest.replace("persist-credentials: false", "persist-credentials: true", 1),
                            rest.replace("id: image_control", "id: altered", 1)):
                with self.subTest(selector=selector, change=changed[:120]):
                    self.assertNotEqual(changed, rest)
                    old, new = json.loads(MODULE.parsed_workflows((full, prefix + changed)))
                    left, right = MODULE.compare_selector_checkouts(path, [old, new])
                    self.assertNotEqual(left, right)

    def test_selector_checkout_comparison_keeps_shared_parsing_and_other_callers(self):
        source = SCRIPT.read_text()
        call = "compare_selector_checkouts(path, json.loads(parsed_workflows(tuple(sources))))"
        original = source.replace(call, "json.loads(parsed_workflows(tuple(sources)))")
        original = original[:original.index("def compare_selector_checkouts(")] + original[original.index("def connect_switch_inputs("):]
        base = self.commit(MODULE.MODULE_SELECTOR, original)["ADDP_CI_HEAD"]
        for modified, expected in ((source, True),
                                   (source.replace("YAML.safe_load(tree.yaml)", "nil"), False),
                                   (source + "\nother = compare_selector_checkouts\n", False)):
            head = self.commit(MODULE.MODULE_SELECTOR, modified)["ADDP_CI_HEAD"]
            for consumer in ("frontend", "module", "release", "without-pr-evidence"):
                self.assertEqual(expected, MODULE.scoped_selector_unchanged(
                    self.repository, base, head, MODULE.MODULE_SELECTOR, consumer=consumer), consumer)

    def test_platform_jobs_follow_their_own_workflow_and_shared_selection(self) -> None:
        workflow = (SCRIPT.parents[2] / MODULE.PLATFORM_WORKFLOW).read_text()
        source = SCRIPT.read_text()
        self.write(MODULE.MODULE_SELECTOR, source)
        self.base = self.commit(MODULE.PLATFORM_WORKFLOW, workflow)["ADDP_CI_HEAD"]
        changed = self.workflow_fixture()

        def selected(event):
            output = self.repository / ".git" / "selection"
            output.write_text("")
            env = event | {"GITHUB_OUTPUT": str(output)}
            MODULE.select_owner_go_runners(self.repository, env)
            changed.select_runtime_jobs(self.repository, env)
            changed.select_go_workspace(self.repository, env)
            return {line.split("=")[0] for line in output.read_text().splitlines() if line.endswith("=true")}

        all_jobs = selected({"ADDP_CI_EVENT": "workflow_dispatch", "ADDP_CI_HEAD": self.base})
        self.assertEqual(RUNTIME_JOBS | {"system", "develop", "transfer", "go", "cdc"}, all_jobs)
        frontend = workflow.replace("id: frontends\n        env:", "id: frontends\n        env:\n          ONLY_FRONTEND: yes")
        self.assertNotEqual(workflow, frontend)
        self.write(MODULE.PLATFORM_WORKFLOW, frontend)
        self.write("docs/spec/testing/CI与交付规范.md")
        self.write("scripts/ci/check-frontend-ci-registration.py")
        self.write("scripts/ci/check-frontend-ci-registration_test.py")
        self.write("scripts/ci/select-module-gate_test.py")
        event = self.commit(MODULE.MODULE_SELECTOR, source.replace(
            "    parents = subprocess.check_output(", "    evidence = True\n    parents = subprocess.check_output(", 1))
        for kind in ("pull_request", "push", "schedule"):
            self.assertEqual(set(), selected(event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base,
                                                        "ADDP_CI_SCHEDULE_BASE": self.base}))
        for old, new, expected in (
            ("Run System Go T1", "Run updated System Go T1", {"system"}),
            ("Run all tracked Go module tests", "Run updated Go tests", {"go", "cdc"}),
            ("Run production owner registration gate", "Run owner check", {"go"}),
            ("name: AI Workflow GDAL tests", "name: AI Workflow native", {"ai_workflow"}),
            ("make test-supermap-workflow", "make test-supermap-workflow V=1", {"supermap_workflow"}),
            ("name: Document Workflow tests", "name: Document native", {"document_workflow"}),
            ("name: Jupyter Runtime deterministic tests", "name: Jupyter runtime", {"jupyter"}),
            ("contents: read", "contents: write", all_jobs),
            ("name: Select affected jobs", "name: Select jobs", all_jobs),
        ):
            with self.subTest(change=old):
                self.assertIn(old, frontend)
                event = self.commit(MODULE.PLATFORM_WORKFLOW, frontend.replace(old, new))
                self.assertEqual(expected, selected(event))
        self.commit(MODULE.PLATFORM_WORKFLOW, frontend)
        event = self.commit("sample/backend/main.go")
        self.assertEqual({"go"}, selected(event))
        event = self.commit("engines/math-workflow/api_server.py")
        self.assertEqual({"math_workflow", "go"}, selected(event))
        event = self.commit(MODULE.MODULE_SELECTOR, source.replace("go_roots = set()", "go_roots = set([])"))
        self.assertEqual({"math_workflow", "go", "system", "develop", "transfer"}, selected(event))

    def test_supermap_manual_entry_checked_before_runtime_allocation(self) -> None:
        changed = MODULE.load_changed_gate(self.repository)
        output = self.repository / ".git" / "selection"
        for suffix in ("yml", "yaml"):
            path = f".github/workflows/other.{suffix}"
            event = self.commit(path, "name: Other\n")
            output.write_text("")
            changed.select_runtime_jobs(self.repository, event | {"GITHUB_OUTPUT": str(output)})
            self.assertIn("supermap_workflow=false\n", output.read_text())
            self.assertFalse(any(line.endswith("=true") for line in output.read_text().splitlines()))
            event = self.commit(path, "run: make test-engines-supermap-sgm\n")
            output.write_text("")
            with self.assertRaisesRegex(changed.MODULE_GATE.ModuleGateError, "test-engines-supermap-sgm"):
                changed.select_runtime_jobs(self.repository, event | {"GITHUB_OUTPUT": str(output)})
            self.assertEqual("", output.read_text())
            self.commit(path, "name: Other\n")

    def test_platform_consumers_follow_their_selector_outputs(self) -> None:
        path = MODULE.PLATFORM_WORKFLOW
        workflow = (SCRIPT.parents[2] / path).read_text()
        self.write(MODULE.MODULE_SELECTOR, SCRIPT.read_text())
        self.base = self.commit(path, workflow)["ADDP_CI_HEAD"]
        changed = MODULE.load_changed_gate(self.repository)
        output = self.repository / ".git" / "selection"
        connect = workflow.replace("ADDP_CI_OUTPUT_KEY=connect", "connect_force=false\n          ADDP_CI_OUTPUT_KEY=connect")
        event = self.commit(path, connect)
        for kind in ("pull_request", "push", "schedule"):
            env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base,
                           "ADDP_CI_SCHEDULE_BASE": self.base, "GITHUB_OUTPUT": str(output)}
            output.write_text("")
            changed.select_runtime_jobs(self.repository, env)
            self.assertFalse(any(line.endswith("=true") for line in output.read_text().splitlines()))
            self.assertFalse(MODULE.select_module(self.repository, "other", env, frontend=True)[0])
            self.assertNotIn("connect-cdc-authorization", MODULE.unchanged_platform_jobs(
                self.repository, self.base, event["ADDP_CI_HEAD"]))
        for old, new, frontend, runtime in (
            ("name: Select affected runtime jobs", "name: Select runtime inputs", True, False),
            ("steps.selection.outputs.frontend_scope", "steps.selection.outputs.system", False, True),
            ("--owner-go-runners", "--new-owners", False, False),
            ("connect_force=false", 'echo data >> "$GITHUB_ENV"', False, False),
            ("name: Find the last successful Platform schedule", "name: Resolve base", False, False),
            ("name: Frontend CI registration", "name: Frontend registration", False, True),
            ("name: AI Workflow GDAL tests", "name: Updated AI tests", True, True),
            ("name: Document Workflow tests", "name: Updated Document tests", True, False),
        ):
            with self.subTest(change=old):
                self.assertIn(old, connect)
                head = self.commit(path, connect.replace(old, new))["ADDP_CI_HEAD"]
                self.assertEqual(frontend, MODULE.frontend_workflow_unchanged(self.repository, self.base, head))
                self.assertEqual(runtime, "document-workflow-tests" in MODULE.unchanged_platform_jobs(
                    self.repository, self.base, head))
        self.commit(path, connect)
        event = self.commit("other/frontend/src/main.js")
        self.assertTrue(MODULE.select_module(self.repository, "other", event, frontend=True)[0])
        event = self.commit("engines/math-workflow/api_server.py")
        output.write_text("")
        changed.select_runtime_jobs(self.repository, event | {"GITHUB_OUTPUT": str(output)})
        self.assertIn("math_workflow=true", output.read_text())

    def test_frontend_registration_and_monitor_dispatch_keep_direct_consumers(self):
        # A frontend entry in the aggregate does not change the Go or engine commands.
        target = "test-sample-frontend"
        marker = ".PHONY: test-other-frontend\n"
        before = ("test-module: check-node-runtime\n\t@true\n\n" + marker +
                  "test-other-frontend: check-node-runtime\n\t@true\n\n"
                  "test: check-node-runtime test-go \\\n\ttest-other-frontend ## all\n")
        block = (f".PHONY: {target}\n{target}: check-node-runtime ## frontend\n"
                 "\t@cd sample/frontend && npm test\n\t@cd sample/frontend && npm run test:e2e\n"
                 "\t@cd sample/frontend && npm run build\n\n")
        after = before.replace(marker, block + marker).replace(" ## all", f" {target} ## all")
        owners = {"system", "develop", "transfer"}
        for owner in owners:
            self.write(f"{owner}/backend/go.mod", f"module example.com/{owner}\n")
        self.write("sample/frontend/package.json", "{}\n")
        source = SCRIPT.read_text()
        old = source[:source.index("def monitor_service_only(")] + source[source.index("def prepare_release_inputs("):]
        old = old.replace("and monitor_service_only(repository, gate, snapshot)", "and False")
        self.write(MODULE.MODULE_SELECTOR, old.replace("superseded before matrix expansion", "prior run"))
        self.base = self.commit("Makefile", before)["ADDP_CI_HEAD"]
        self.write(MODULE.MODULE_SELECTOR, source)
        event = self.commit("Makefile", after)
        gate = MODULE.load_changed_gate(self.repository)

        def selected(selector, env):
            output = self.repository / ".git" / "selected"
            output.write_text("")
            selector(self.repository, env | {"GITHUB_OUTPUT": str(output)})
            return {s.split("=")[0] for s in output.read_text().splitlines() if s.endswith("=true")}

        self.assertTrue(MODULE.select_module(self.repository, "sample", event, frontend=True)[0])
        self.assertFalse(MODULE.select_module(self.repository, "other", event, frontend=True)[0])
        self.assertFalse(selected(gate.select_runtime_jobs, event))
        self.assertFalse(selected(MODULE.select_owner_go_runners, event))
        self.write("scripts/dev/ports.sh")
        self.write("engines/model3d-workflow/docker/converter/Dockerfile")
        mixed = self.commit("system/backend/migration.go")
        for kind in ("pull_request", "push", "schedule"):
            env = mixed | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base}
            self.assertEqual({"system"}, selected(MODULE.select_owner_go_runners, env))
            self.assertEqual({"model3d_workflow", "pointcloud_workflow"}, selected(gate.select_runtime_jobs, env))
        for unsafe in (after + "SHELL := /bin/false\n", after.replace("npm test", "npm start"),
                       after.replace("test-go ", "test-platform "), after.replace("sample/frontend", "other/frontend")):
            env = self.commit("Makefile", unsafe)
            self.assertEqual(RUNTIME_JOBS, selected(gate.select_runtime_jobs, env))
            self.assertEqual(owners, selected(MODULE.select_owner_go_runners, env))
        for caller in ("test-module:test\n", "test-module:\n\t@$(MAKE) -s test\n"):
            base = self.commit("Makefile", before + caller)["ADDP_CI_HEAD"]
            head = self.commit("Makefile", after + caller)["ADDP_CI_HEAD"]
            self.assertFalse(gate.scoped_make_changes(self.repository, base, head))

    def test_go_dispatch_keeps_shared_bindings_and_entry_changes(self):
        source = SCRIPT.read_text()
        self.base = self.commit(MODULE.MODULE_SELECTOR, source)["ADDP_CI_HEAD"]
        for old, new in (("if args.owner_go_runners:", "if args.owner_go_runners and repository:"),
                         ("if args.mysql_cases:", "if monitor_service_only and args.mysql_cases:"),
                         ("if args.release_paths:", "os = None\n        if args.release_paths:"),
                         ("if args.release_paths:", "yield\n        if args.release_paths:")):
            event = self.commit(MODULE.MODULE_SELECTOR, source.replace(old, new))
            self.assertFalse(MODULE.scoped_selector_unchanged(
                self.repository, self.base, event["ADDP_CI_HEAD"], MODULE.MODULE_SELECTOR,
                consumer="without-pr-evidence"))

    def test_owner_go_runners_use_go_inputs_and_consumed_fixtures(self) -> None:
        owners = ("system", "develop", "transfer")
        for owner in owners:
            self.write(f"{owner}/backend/go.mod", f"module example.com/{owner}\n")
        locale = "system/frontend/src/i18n/en.json"
        messages = {"system": {"iam": {"roles": {"actions": {"read": "Read"}, "resources": {}}}}}
        self.commit(locale, json.dumps(messages))

        def selected(environment):
            output = self.repository / "go-output"
            output.write_text("")
            MODULE.select_owner_go_runners(self.repository, environment | {"GITHUB_OUTPUT": str(output)})
            return {line.split("=")[0] for line in output.read_text().splitlines() if line.endswith("=true")}

        cases = (
            ("system/CLAUDE.md", "updated owner notes\n", set()),
            ("common/CLAUDE.md", "shared notes\n", set()),
            ("common/format/README.md", "format contract\n", set(owners)),
            (MODULE.RELEASE_WORKFLOW, "jobs: {}\n", set()),
            ("scripts/ci/check-t2-ci-registration_test.py", "# fixture\n", set()),
            ("scripts/ci/check-online-ci-registration.py", "# registration\n", set()),
            ("scripts/ci/check-online-ci-registration_test.py", "# tests\n", set()),
            ("common/authorization/cmd/manifest/production_owners.go", "package main\n", set()),
            ("develop/frontend/e2e/query-workbench.spec.mjs", "frontend only\n", set()),
            ("system/frontend/src/components/engines/EngineFilterBar.vue", "<template/>\n", set()),
            (locale, json.dumps(messages | {"engineFilter": "Filter by name"}), set()),
            (locale, json.dumps({"system": {"iam": {"roles": {"actions": {}, "resources": {}}}}}), {"system"}),
            (locale, "{", {"system"}),
            ("system/backend/internal/iam/role.go", "package iam\n", {"system"}),
            ("console/frontend/e2e/online/execution-navigation-local-support.mjs", "navigation\n", {"develop"}),
            ("scripts/test/transfer-relational-sql-etl-online.py", "fixture\n", {"transfer"}),
            ("common/authorization/registry.go", "package authorization\n", set(owners)),
        )
        for path, content, expected in cases:
            with self.subTest(path=path):
                self.base = self.head
                event = self.commit(path, content)
                self.assertEqual(expected, selected(event))
                self.assertEqual(expected, selected(event | {
                    "ADDP_CI_EVENT": "schedule", "ADDP_CI_SCHEDULE_BASE": self.base,
                }))
        makefile = (
            "test-module: check-node-runtime\n\t@true\n"
            "check-node-runtime:\n\t@true\n"
            "test-sample-db:\n\t@bash scripts/test/sample-db-gate.sh\n"
        )
        self.base = self.commit("Makefile", makefile)["ADDP_CI_HEAD"]
        registration = self.commit("scripts/ci/check-build-registration.py", "# platform preflight\n")
        quality = self.commit("scripts/ci/check-quality-online-ci-registration_test.py", "# Quality Online\n")
        image = self.commit("scripts/ci/select-image-services.py", "# image plan\n")
        revised = makefile.replace("sample-db-gate.sh", "sample-db-review-gate.sh")
        isolated = self.commit("Makefile", revised)
        mixed = self.commit("develop/backend/internal/service/runner.go", "package service\n")
        shared = self.commit("Makefile", revised + "SHELL := /bin/bash\n")
        for change, expected in ((registration, set()), (quality, set()), (image, set()), (isolated, set()),
                                 (mixed, {"develop"}), (shared, set(owners))):
            for kind in ("pull_request", "push", "schedule"):
                with self.subTest(kind=kind, expected=expected):
                    self.assertEqual(expected, selected(change | {
                        "ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base,
                    }))
        for parent in ("test-module", "check-node-runtime"):
            with self.subTest(parent=parent):
                dependency = f"{parent}: test-sample-db"
                self.base = self.commit("Makefile", makefile.replace(f"{parent}:", dependency))["ADDP_CI_HEAD"]
                event = self.commit("Makefile", revised.replace(f"{parent}:", dependency))
                self.assertEqual(set(owners), selected(event))
        self.assertEqual(set(owners), selected(event | {"ADDP_CI_EVENT": "schedule"}))
        self.assertEqual(set(owners), selected(event | {"ADDP_CI_EVENT": "workflow_dispatch"}))

    def test_main_push_base_uses_workflow_success_on_first_parent_not_api_order(self):
        covered = self.commit("sample/backend/checked.go")["ADDP_CI_HEAD"]
        before = self.commit("sample/backend/unverified.go")["ADDP_CI_HEAD"]
        head = self.commit("docs/current.md")["ADDP_CI_HEAD"]
        output, export = (self.repository / ".git" / name for name in ("out", "env"))
        env = dict(ADDP_CI_BEFORE=before, ADDP_CI_HEAD=head, GITHUB_EVENT_NAME="push",
                   GITHUB_REF="refs/heads/main", GITHUB_RUN_ID="99", GITHUB_REPOSITORY="addp/test",
                   ADDP_CI_FORCED="false", GITHUB_OUTPUT=str(output), GITHUB_ENV=str(export))
        run = dict(event="push", status="completed", conclusion="success", head_branch="main",
                   path=MODULE.PLATFORM_WORKFLOW, head_repository={"full_name": "addp/test"})
        runs = [dict(run, id=1, head_sha=self.base), dict(run, id=2, head_sha=covered),
                dict(run, id=3, head_sha=head), dict(run, id=4, head_sha="f" * 40)]
        for invalid in (dict(event="schedule"), dict(conclusion="failure"), dict(conclusion="cancelled"),
                        dict(status="in_progress"), dict(path=MODULE.RELEASE_WORKFLOW), dict(head_branch="topic"),
                        dict(id=99), dict(head_repository={"full_name": "other/test"})):
            runs.append(dict(run, head_sha=before, id=5) | invalid)

        def resolve(expected, source):
            output.write_text("")
            export.write_text("")
            MODULE.resolve_main_push_base(self.repository, env, "platform-ci.yml")
            self.assertEqual(f"base={expected}\nsource_run={source}\n", output.read_text())
            self.assertEqual(f"ADDP_CI_MAIN_BASE={expected}\n", export.read_text())

        command = subprocess.check_output
        api = Mock()

        def lookup(args, **kwargs):
            if args[:2] == ["gh", "api"]:
                return api(args[-1])
            return command(args, **kwargs)

        with patch.object(subprocess, "check_output", side_effect=lookup):
            api.return_value = json.dumps({"workflow_runs": runs})
            resolve(covered, "2")
            api.assert_called_once_with("repos/addp/test/actions/workflows/platform-ci.yml/runs"
                                        "?branch=main&event=push&status=success&per_page=100")
            api.return_value = json.dumps({"workflow_runs": [dict(run, id=6, head_sha=before)]})
            resolve(before, "6")
            api.return_value = '{"workflow_runs":[]}'
            resolve("0" * 40, "full")
            api.side_effect = subprocess.TimeoutExpired("gh", 15)
            resolve("0" * 40, "full")
            api.reset_mock()
            env["ADDP_CI_FORCED"] = "true"
            resolve("0" * 40, "full")
            env["ADDP_CI_FORCED"] = "false"
            for kind, ref in (("schedule", "refs/heads/main"), ("workflow_dispatch", "refs/heads/main"),
                              ("push", "refs/tags/v1"), ("pull_request", "refs/pull/1/merge")):
                export.write_text("")
                output.write_text("")
                MODULE.resolve_main_push_base(self.repository, dict(env, GITHUB_EVENT_NAME=kind, GITHUB_REF=ref),
                                              "platform-ci.yml")
                self.assertEqual(("", ""), (export.read_text(), output.read_text()))
            api.assert_not_called()

    def test_main_push_carries_prior_inputs_into_module_path_and_runtime_selection(self):
        self.commit("sample/backend/new.go")
        before = self.commit("scripts/dev/lifecycle-lock.sh")["ADDP_CI_HEAD"]
        head = self.commit("docs/followup.md")["ADDP_CI_HEAD"]
        output = self.repository / ".git" / "out"
        gate = MODULE.load_changed_gate(self.repository)
        for base, expected in ((before, False), (self.base, True), ("0"*40, True)):
            env = dict(ADDP_CI_EVENT="push", ADDP_CI_BEFORE=before, ADDP_CI_HEAD=head, GITHUB_REF="refs/heads/main",
                       ADDP_CI_MAIN_BASE=base, GITHUB_OUTPUT=str(output))
            with self.subTest(base=base):
                self.assertEqual(expected, MODULE.select_module(self.repository, "sample", env)[0])
                output.write_text("")
                subprocess.run(["bash", str(SCRIPT.with_name("select-gate-by-paths.sh")), "sample", "sample/backend/*"],
                               cwd=self.repository, env=os.environ | env, check=True, capture_output=True)
                self.assertEqual(f"run={str(expected).lower()}\n", output.read_text())
                gate.select_runtime_jobs(self.repository, dict(env, ADDP_CI_PR_ai_workflow="latest-PR-only"))
                self.assertIn(f"ai_workflow={str(expected).lower()}\n", output.read_text())
                self.assertIn(f"jupyter={str(base == '0'*40).lower()}\n", output.read_text())
        self.assertEqual(head, gate.ci_change_base(self.repository, dict(env, ADDP_CI_BEFORE=head,
                                                                        ADDP_CI_MAIN_BASE=self.base)))

    def test_main_push_workflows_share_one_base_before_image_and_job_selection(self):
        for path, selector in ((MODULE.PLATFORM_WORKFLOW, "platform-build-scope"), (MODULE.RELEASE_WORKFLOW, "selection")):
            workflow = json.loads(MODULE.parsed_workflows(((SCRIPT.parents[2] / path).read_text(),)))[0]
            jobs = workflow["jobs"]
            steps = jobs[selector]["steps"]
            self.assertEqual(["main_base", "image_control"], [step["id"] for step in steps[1:3]])
            self.assertEqual(f"python3 scripts/ci/select-module-gate.py --main-push-base {Path(path).name}", steps[1]["run"])
            self.assertEqual("${{ github.event_name == 'push' && github.ref == 'refs/heads/main' && github.token || '' }}",
                             steps[1]["env"]["GH_TOKEN"])
            if path == MODULE.PLATFORM_WORKFLOW:
                self.assertEqual("${{ steps.main_base.outputs.base }}", jobs[selector]["outputs"]["main_base"])
                for owner in ("platform-consistency", "execution-online-ci-runner", "frontend-ci-registration",
                              "geopython-workflow-tests"):
                    consumers = [step["env"] for step in jobs[owner]["steps"] if "ADDP_CI_BEFORE" in step.get("env", {})]
                    self.assertTrue(consumers)
                    for inputs in consumers:
                        self.assertEqual("${{ needs.platform-build-scope.outputs.main_base }}", inputs["ADDP_CI_MAIN_BASE"])

    def test_release_schedule_base_uses_latest_successful_first_parent(self) -> None:
        covered = self.commit("sample/backend/checked.go")["ADDP_CI_HEAD"]
        failed = self.commit("sample/backend/failed.go")["ADDP_CI_HEAD"]
        head = self.commit("docs/current.md")["ADDP_CI_HEAD"]
        lookup = MODULE.subprocess.check_output
        runs = [
            (1, self.base, "schedule", "success"),
            (2, covered, "schedule", "success"),
            (3, failed, "schedule", "failure"),
            (4, failed, "schedule", "cancelled"),
            (5, head, "push", "success"),
            (6, head, "schedule", "success"),
            (7, "0" * 40, "schedule", "success"),
        ]

        def command(arguments, **kwargs):
            if arguments[:2] == ["gh", "api"]:
                self.assertIn("release-and-t2-gates.yml/runs?branch=main&event=schedule", arguments[-1])
                return json.dumps({"workflow_runs": [
                    {"id": run_id, "head_sha": sha, "event": event, "status": "completed", "conclusion": result}
                    for run_id, sha, event, result in runs
                ]})
            return lookup(arguments, **kwargs)

        environment = {"ADDP_CI_HEAD": head, "GITHUB_REPOSITORY": "addp/test", "GITHUB_RUN_ID": "6"}
        with patch.object(MODULE.subprocess, "check_output", side_effect=command):
            self.assertEqual(covered, MODULE.release_schedule_base(self.repository, environment))
            runs.clear()
            self.assertEqual("", MODULE.release_schedule_base(self.repository, environment))

    def test_schedule_reuses_only_the_exact_main_push_steps(self):
        head = self.base
        env = {"GITHUB_JOB": "platform-build-scope", "GITHUB_REF": "refs/heads/main",
               "GITHUB_EVENT_NAME": "schedule", "GITHUB_REPOSITORY": "org/repo", "ADDP_CI_HEAD": head}
        run = {"id": 52, "run_attempt": 2, "head_branch": "main", "head_sha": head, "event": "push",
               "path": ".github/workflows/platform-ci.yml", "head_repository": {"full_name": "org/repo"}}
        job = {"id": 53, "run_id": 52, "run_attempt": 2, "head_sha": head, "runner_id": 3,
               "name": "Go workspace tests", "labels": ["ubuntu-24.04"], "status": "completed",
               "conclusion": "success", "steps": [{"name": name, "conclusion": "success"} for name in (
                   "Check out repository", "Set up Go", "Summarize Go workspace gate", "Run all tracked Go module tests")]}
        job["steps"].append({"name": "Verify the CDC source lease with the JVM receiver", "conclusion": "skipped"})

        def covered(push=run, candidate=job, role="platform-build-scope", workflow="platform-ci.yml"):
            replies = [json.dumps({"workflow_runs": [push]}), json.dumps({"total_count": 1, "jobs": [candidate]})]
            with patch.object(MODULE, "actions_api", side_effect=replies):
                return MODULE.schedule_push_coverage(self.repository, env | {"GITHUB_JOB": role}, workflow)

        self.assertEqual(covered(), {"go": "https://github.com/org/repo/actions/runs/52/job/53"})
        for change in ({"head_sha": "f"*40}, {"event": "pull_request"}, {"head_branch": "preview"},
                       {"head_repository": {"full_name": "fork/repo"}}, {"path": ".github/workflows/other.yml"}):
            self.assertFalse(covered(push=run | change))
        for change in ({"run_attempt": 1}, {"run_id": 42}, {"runner_id": 0}, {"labels": ["macos-15"]},
                       {"steps": job["steps"][:3]}, {"head_sha": "a"*40}, {"status": "in_progress"},
                       {"conclusion": "failure"}, {"conclusion": "cancelled"}):
            self.assertFalse(covered(candidate=job | change))
        frontend = job | {"name": "Manager frontend (test, build)", "steps": [
            {"name": name, "conclusion": "success"} for name in ("Check out repository",
                "Prepare Manager frontend environment", "Run Manager frontend gate", "Summarize Manager frontend gate")]}
        self.assertEqual(set(covered(candidate=frontend, role="frontend-ci-registration")), {"manager"})
        frontend["steps"].append({"name": "Install Chromium for Manager Playwright tests", "conclusion": "success"})
        self.assertIn("manager_browser", covered(candidate=frontend, role="frontend-ci-registration"))
        scoped = "System [module-runtime-logs.e2e.js]"
        partial = json.loads(json.dumps(frontend).replace("Manager", scoped))
        self.assertFalse(covered(candidate=partial, role="frontend-ci-registration"))
        release = "release-and-t2-gates.yml"
        inputs = self.commit(MODULE.RELEASE_WORKFLOW, (SCRIPT.parents[2] / MODULE.RELEASE_WORKFLOW).read_text())
        env["ADDP_CI_HEAD"] = inputs["ADDP_CI_HEAD"]
        push = run | {"path": MODULE.RELEASE_WORKFLOW, "head_sha": env["ADDP_CI_HEAD"]}
        rust = MODULE.workflow_snapshots(self.repository, "HEAD", "HEAD", MODULE.RELEASE_WORKFLOW)[0]["jobs"]["common-rustfs"]
        steps = [{"name": s["name"], "conclusion": "success"} for s in rust["steps"] if "run" in s]
        gate = job | {"name": rust["name"], "head_sha": env["ADDP_CI_HEAD"], "steps": job["steps"][:1] + steps}
        self.assertEqual(set(covered(push, gate, "selection", release)), {"common-rustfs"})
        steps[-1]["conclusion"] = "skipped"
        self.assertFalse(covered(push, gate, "selection", release))
        with patch.object(MODULE, "actions_api", side_effect=OSError()):
            MODULE.record_push_coverage(self.repository, env, "platform-ci.yml")

    def test_queued_pr_defers_only_to_newer_same_pr_and_workflow(self):
        head = self.commit("monitor/backend/main.go")["ADDP_CI_HEAD"]
        merge = subprocess.check_output(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
            "commit-tree", "HEAD^{tree}", "-p", self.base, "-p", head, "-m", "merge"],
            cwd=self.repository, text=True).strip()
        event, output = self.repository / "pr.json", self.repository / "env"
        repo = {"full_name": "example/test"}
        pr = dict(head=dict(repo=repo, sha=head), base=dict(repo=repo, ref="main"))
        event.write_text(json.dumps(dict(action="synchronize", number=7, pull_request=pr)))
        env = dict(ADDP_CI_GH_TOKEN="fixture", GITHUB_REPOSITORY=repo["full_name"], GITHUB_REF="refs/pull/7/merge",
                   GITHUB_EVENT_NAME="pull_request", ADDP_CI_EVENT="pull_request", GITHUB_RUN_ATTEMPT="1",
                   GITHUB_RUN_NUMBER="20", ADDP_CI_HEAD=merge, GITHUB_SHA=merge, GITHUB_EVENT_PATH=str(event),
                   ADDP_CI_RELEASE_SELECTION="true", GITHUB_ENV=str(output))
        latest = "b"*40
        ref = dict(ref="refs/pull/7/head", object=dict(type="commit", sha=latest))
        successors = dict(id=33, head_sha=latest, head_repository=repo, path=MODULE.RELEASE_WORKFLOW,
                          run_number=21, event="pull_request", run_attempt=1, status="queued", conclusion=None,
                          pull_requests=[dict(number=7, head=dict(sha=latest), base=dict(ref="main"))])
        compare = dict(status="ahead", merge_base_commit={"sha": head})

        def check(**changes):
            replies = [json.dumps(ref), json.dumps({"workflow_runs": [successors]}), json.dumps(compare)]
            with patch.object(MODULE, "actions_api", side_effect=replies):
                return MODULE.superseding_run(self.repository, env | changes, "release-and-t2-gates.yml")

        self.assertEqual(check(), "https://github.com/example/test/actions/runs/33")
        for updates in (dict(GITHUB_RUN_ATTEMPT="2"), dict(ADDP_CI_FORCE="true"), dict(GITHUB_REF="refs/heads/main"),
                        dict(ADDP_CI_EVENT="push"), dict(ADDP_CI_EVENT="schedule"), dict(ADDP_CI_GH_TOKEN="")):
            self.assertFalse(check(**updates))
        for change in (dict(status="completed", conclusion="failure"), dict(status="cancelled"), dict(run_number=20),
                       dict(run_attempt=2), dict(head_repository=None), dict(pull_requests=[]),
                       dict(pull_requests=[dict(number=8)]), dict(path=MODULE.PLATFORM_WORKFLOW)):
            with patch.dict(successors, change):
                self.assertFalse(check())
        with patch.dict(compare, status="diverged"):
            self.assertFalse(check())
        with patch.dict(ref["object"], sha=head):
            self.assertFalse(check())
        with patch.object(MODULE, "actions_api", side_effect=OSError):
            MODULE.record_release_pr_coverage(self.repository, env)
            self.assertFalse(output.exists())
        with patch.object(MODULE, "superseding_run", return_value=check()):
            MODULE.record_release_pr_coverage(self.repository, env)
        key, value = output.read_text().strip().split("=")
        for case, gate, expected in ((None, "monitor-metrics", False), ("node-recovery", "monitor-metrics", True),
                                     ("directory-publication", "monitor-metrics", True), (None, "system-iam-postgres", True)):
            args = [str(SCRIPT), "--repository", str(self.repository), "--module", gate.split("-")[0], "--t2-gate", gate]
            if case:
                args.extend(["--t2-case", case])
            output.write_text("")
            with patch.dict(os.environ, env | {key: value, "GITHUB_OUTPUT": str(output)}, clear=True), patch.object(
                    sys, "argv", args), patch.object(MODULE, "select_module", return_value=(True, "hit")):
                self.assertEqual(MODULE.main(), 0)
            self.assertEqual(output.read_text().strip(), f"run={str(expected).lower()}")

    def test_pr_log_download_keeps_credentials_and_redirects_private(self) -> None:
        endpoint = "repos/addp/test/actions/jobs/900/logs"
        env = {"ADDP_CI_GH_TOKEN": "test-credential"}
        with patch.object(MODULE.subprocess, "run") as run:
            run.return_value = subprocess.CompletedProcess([], 0, "test body", "200 1")
            self.assertEqual("test body", MODULE.actions_api(endpoint, env))
            args, kwargs = run.call_args
            self.assertEqual("15", args[0][args[0].index("--max-time") + 1])
            self.assertIn("--location", args[0])
            self.assertNotIn("--location-trusted", args[0])
            self.assertEqual("=https", args[0][args[0].index("--proto") + 1])
            self.assertNotIn("test-credential", str(args))
            self.assertEqual("Authorization: Bearer test-credential\n", kwargs["input"])
            run.reset_mock()
            with patch("sys.stderr", new_callable=io.StringIO) as errors:
                self.assertEqual("", MODULE.actions_api(endpoint, {}))
                run.assert_not_called()
                for code, info, expected in (
                    (0, "403 0", "api, HTTP 403"), (0, "404 1", "storage, HTTP 404"),
                    (28, "200 1", "curl 28"), (0, "200 1 https://storage.invalid/?sig=test-credential", "unknown"),
                ):
                    run.return_value = subprocess.CompletedProcess([], code, "private response", info)
                    self.assertEqual("", MODULE.actions_api(endpoint, env))
                    self.assertIn(expected, errors.getvalue())
                self.assertNotRegex(errors.getvalue(), "test-credential|storage.invalid|private response")

    def test_combined_image_and_workspace_evidence_runs_all_selector_checks(self):
        self.base = self.commit(MODULE.MODULE_SELECTOR, SCRIPT.read_text())["ADDP_CI_HEAD"]
        changed = MODULE.load_changed_gate(self.repository)
        source = (self.repository / MODULE.CHANGE_SELECTOR).read_text()
        self.commit("scripts/ci/select-image-services.py")
        self.commit("scripts/ci/select-image-services_test.py")
        marker = "def select_go_workspace(repository: Path, environment: dict[str, str]) -> None:"
        event = self.commit(MODULE.CHANGE_SELECTOR, source.replace(marker, marker + "\n    print('workspace')"))
        output = self.repository / ".git" / "selection"
        changed.select_platform_scope(self.repository, event | {"GITHUB_OUTPUT": str(output)})
        self.assertIn("selector_suite=all", output.read_text().splitlines())
        mixed = self.commit("sample/backend/service.go")
        output.write_text("")
        changed.select_platform_scope(self.repository, mixed | {"GITHUB_OUTPUT": str(output)})
        self.assertIn("platform_checks=full", output.read_text().splitlines())

    def test_database_coverage_requires_actual_iam_recovery_and_exact_mysql_plan(self):
        source = SCRIPT.parents[2]
        head = self.commit(MODULE.RELEASE_WORKFLOW, (source / MODULE.RELEASE_WORKFLOW).read_text())["ADDP_CI_HEAD"]
        workflow = MODULE.workflow_snapshots(self.repository, head, head, MODULE.RELEASE_WORKFLOW)[0]
        event = self.repository / "event.json"
        env = dict(GITHUB_EVENT_PATH=str(event), ADDP_CI_HEAD=head, ADDP_CI_BEFORE=self.base,
                   ADDP_CI_EVENT="push", GITHUB_REF="refs/heads/main", GITHUB_OUTPUT=str(self.repository / "output"))
        payload = dict(ref=env["GITHUB_REF"], forced=False, before=self.base, after=head)
        for mutation in (dict(forced=True), dict(before="wrong"), dict(after="wrong"), dict(ref="refs/tags/v1")):
            event.write_text(json.dumps(payload | mutation))
            self.assertFalse(MODULE.normal_main_push(env))
        event.write_text(json.dumps(payload))
        self.assertTrue(MODULE.normal_main_push(env))
        gates = MODULE.database_pr_gates(workflow)
        self.assertEqual(len(gates), 2)
        stamp = "2026-12-22T07:00:00Z "
        for job_id, title, required in gates.values():
            iam = job_id.startswith("system-")
            service = "postgres" if iam else "mysql"
            job = workflow["jobs"][job_id]
            steps = [{"name": t["name"], "conclusion": "success" if t["name"] in required else "skipped"}
                     for t in job["steps"]]
            record = dict(job=job_id, workflow=workflow["name"], gate_outcome="success" if iam else None)
            lines = ["##[command]/usr/bin/docker pull " + job["services"][service]["image"],
                     f"{service} service is healthy.", "go version go" + ("1.24.7" if iam else "1.24.2") + " linux/amd64"]
            if iam:
                self.assertIn("Require verification evidence", required)
                self.assertIn("Verify native database preparation and explicit checksum recovery", required)
                lines += ["node: v24.22.3", "Successfully set up CPython (3.12.16)",
                          "##[group]Run make test-system-iam-postgres", "##[group]Run make test-dev-platform-database",
                          "Verified native preparation, read-only repeat, missing checksum rejection and explicit recovery.",
                          "System IAM PostgreSQL completed successfully."]
            else:
                steps[-2]["conclusion"] = "success"
                lines += ["##[group]Run make test-model-mysql"]

            def verify(rows):
                return MODULE.verified_database_cases(source, workflow, dict(steps=steps), record,
                                                     "".join(stamp + row + "\n" for row in rows))

            self.assertEqual(verify(lines), ["system-iam-postgres"] if iam else ["model-mysql"])
            for index in range(len(lines)):
                self.assertFalse(verify(lines[:index] + lines[index+1:]))
            if not iam:
                steps[-2]["conclusion"] = "skipped"
                self.assertFalse(verify(lines))
                steps[-2]["conclusion"] = "cancelled"
                self.assertFalse(verify(lines))

        script = "scripts/test/common-mysql-data-protection-gate.sh"
        self.base = self.commit(script, (source / script).read_text())["ADDP_CI_HEAD"]
        event = self.commit("model/backend/internal/service/metric_test.go")
        env = event | dict(ADDP_CI_BEFORE=self.base, GITHUB_REF="refs/heads/main", ADDP_CI_EVENT="push",
                           ADDP_CI_PR_common_mysql_data_protection="url", ADDP_CI_PR_mysql_cases="model-mysql")
        self.assertEqual(MODULE.select_mysql_cases(self.repository, env), [])
        for change in (dict(ADDP_CI_EVENT="pull_request"), dict(ADDP_CI_PR_mysql_cases="data-protection"),
                       dict(ADDP_CI_PR_common_mysql_data_protection="")):
            self.assertEqual(MODULE.select_mysql_cases(self.repository, env | change), ["model-mysql"])
        self.assertEqual(set(MODULE.select_mysql_cases(self.repository, env | dict(ADDP_CI_FORCE="true"))),
                         set(MODULE.MYSQL_TEST_PACKAGES))
        env["ADDP_CI_HEAD"] = self.commit("common/schema/schema_test.go")["ADDP_CI_HEAD"]
        self.assertEqual(MODULE.select_mysql_cases(self.repository, env),
                         ["platform-execution", "platform-database", "model-mysql"])

    def test_release_pr_coverage_requires_same_tree_and_complete_job_evidence(self) -> None:
        def git(*args):
            return subprocess.check_output(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com", *args],
                                           cwd=self.repository, text=True).strip()

        branch = self.commit(MODULE.RELEASE_WORKFLOW, (SCRIPT.parents[2] / MODULE.RELEASE_WORKFLOW).read_text())["ADDP_CI_HEAD"]
        tree = git("rev-parse", f"{branch}^{{tree}}")
        merge = git("commit-tree", tree, "-p", self.base, "-p", branch, "-m", "merged PR")
        tested_sha = "a" * 40
        env = {"ADDP_CI_EVENT": "push", "GITHUB_REF": "refs/heads/main", "GITHUB_REPOSITORY": "addp/test",
               "ADDP_CI_BEFORE": self.base, "ADDP_CI_HEAD": merge}

        output = self.repository / "env"
        env["GITHUB_ENV"] = str(output)
        gates = MODULE.release_gate_steps(self.repository, merge, for_pr=True)
        extra = {"common-opengauss", "common-doris-decimal", "common-clickhouse-decimal",
                 "common-oceanbase", "monitor-redis-source", "common-nfs-publication",
                 "business-redis", "monitor-minio-observation"}
        self.assertEqual({entry[0] for entry in gates.values()}, set(MODULE.REUSABLE_RELEASE_GATES)
                         | extra | {"common-spark-table", "common-spark-federation"})
        scheduled = MODULE.release_gate_steps(self.repository, merge, for_pr=False)
        self.assertEqual({entry[0] for entry in scheduled.values()}, set(MODULE.REUSABLE_RELEASE_GATES))
        runs = {"id": 100, "run_attempt": 1, "head_sha": branch, "event": "pull_request",
                "head_repository": {"full_name": "addp/test"}}
        jobs, logs = {}, {}
        for i, (gate, title, steps) in enumerate(gates.values()):
            jobs[gate] = {"id": i, "name": title, "status": "completed", "conclusion": "success",
                          "runner_id": 123, "labels": ["ubuntu-24.04"],
                          "steps": [{"name": step, "conclusion": "success"} for step in steps]}
            record = {"schema_version": 1, "event": "pull_request", "run_id": "100", "run_attempt": "1",
                      "job": gate, "gate": title, "selected": True, "job_status": "success", "workflow_sha": tested_sha}
            stamp = "2026-12-11T01:00:00.0000000Z"
            logs[i] = (f"{stamp} [command]/usr/bin/git log -1 --format=%H\r\n{stamp} {tested_sha}\r\n"
                       f"{stamp} ADDP_CI_GATE_RESULT {json.dumps(record)}\r\n")

        def coverage(*, tested_tree=tree, parents=(self.base, branch), run=runs, latest=None, previous=None):
            output.write_text("")
            def api(endpoint, environment):
                if "/workflows/release-and-t2-gates.yml/runs?" in endpoint:
                    return json.dumps({"workflow_runs": [run]})
                if "/runs/100/attempts/2/jobs?" in endpoint:
                    return json.dumps({"total_count": len(latest), "jobs": latest})
                if "/runs/100/attempts/1/jobs?" in endpoint:
                    if previous is not None:
                        return json.dumps(previous)
                    return json.dumps({"total_count": len(jobs), "jobs": list(jobs.values())})
                if endpoint.endswith("/logs"):
                    return logs[int(endpoint.split("/")[-2])]
                if endpoint.endswith(f"/git/commits/{tested_sha}"):
                    return json.dumps({"tree": {"sha": tested_tree}, "parents": [{"sha": sha} for sha in parents]})
                self.fail(endpoint)
            with patch.object(MODULE, "actions_api", side_effect=api) as requests:
                MODULE.record_release_pr_coverage(self.repository, env)
            self.assertLessEqual(requests.call_count, len(jobs) + 3)
            return dict(line.split("=", 1) for line in output.read_text().splitlines())

        def key(gate):
            return "ADDP_CI_PR_" + gate.replace("-", "_")

        expected = {key(gate): f"https://github.com/addp/test/actions/runs/100/job/{job['id']}"
                    for gate, job in jobs.items()}
        self.assertEqual(coverage(), expected)
        with patch.dict(env, ADDP_CI_MAIN_BASE="b" * 40):
            self.assertEqual(coverage(), {})
        with patch.dict(env, ADDP_CI_MAIN_BASE=self.base):
            self.assertEqual(coverage(), expected)

        # A partial rerun copies a completed Redis job while actually rerunning TiDB.
        source = jobs["common-redis"] | {
            "run_id": 100, "run_attempt": 1, "head_sha": branch,
            "started_at": "2026-12-11T01:00:00Z", "completed_at": "2026-12-11T01:02:00Z",
        }
        copy = source | {"run_attempt": 2, "id": 101, "created_at": "2026-12-11T01:05:00Z"}
        rerun = jobs["common-tidb"] | {"run_id": 100, "run_attempt": 2, "head_sha": branch, "id": 102}
        logs[101] = logs[source["id"]]
        logs[102] = logs[jobs["common-tidb"]["id"]].replace('"run_attempt": "1"', '"run_attempt": "2"')
        direct = {key("common-tidb"): "https://github.com/addp/test/actions/runs/100/job/102"}

        def retry(current=copy, originals=(source,), **overrides):
            previous = {"total_count": len(originals), "jobs": originals} | overrides
            return coverage(run=runs | {"run_attempt": 2}, latest=[current, rerun], previous=previous)

        self.assertEqual(retry(), direct | {key("common-redis"): expected[key("common-redis")]})
        for change in ({"runner_id": 45}, {"head_sha": "0" * 40}, {"completed_at": None},
                       {"run_attempt": 2}, {"run_id": 101}, {"conclusion": "failure"},
                       {"steps": source["steps"] + [{"name": "Other", "conclusion": "success"}]}):
            with self.subTest(change=change):
                self.assertEqual(retry(originals=[source | change]), direct)
        self.assertEqual(retry(current=copy | {"conclusion": "cancelled"}), direct)
        self.assertEqual(retry(current=copy | {"created_at": source["started_at"]}), direct)
        self.assertEqual(retry(originals=[]), direct)
        self.assertEqual(retry(originals=[source, source]), direct)
        self.assertEqual(retry(total_count=101), direct)
        logs[101] += "different log"
        self.assertEqual(retry(), direct)
        self.assertFalse(coverage(tested_tree="0" * 40))
        self.assertFalse(coverage(parents=(branch, self.base)))
        self.assertFalse(coverage(run=runs | {"head_repository": {"full_name": "fork/test"}}))
        notebook = next(step for step in jobs["common-rustfs"]["steps"] if "Notebook" in step["name"])
        notebook["conclusion"] = "skipped"
        jobs["common-redis"]["conclusion"] = "failure"
        jobs["common-hdfs"]["conclusion"] = "cancelled"
        jobs["common-neo4j"]["runner_id"] = 0
        jobs["common-tidb"]["labels"] = ["macos-15"]
        logs[jobs["monitor-traces"]["id"]] = ""
        for gate, old, new in (("common-spark-federation", tested_sha, "b" * 40),
                               ("common-spark-table", '"run_attempt": "1"', '"run_attempt": "2"')):
            index = jobs[gate]["id"]
            logs[index] = logs[index].replace(old, new, 1)
        for gate, step_name in (("common-nfs-publication", "Upload NFS publication evidence"),
                                ("monitor-minio-observation", "Prepare fixed MinIO build"),
                                ("business-redis", "Run Business Redis gate")):
            with self.subTest(gate=gate):
                step = next(step for step in jobs[gate]["steps"] if step["name"] == step_name)
                step["conclusion"] = "skipped"
                step_result = coverage()
                self.assertNotIn(key(gate), step_result)
                step["conclusion"] = "success"
        jobs["common-oceanbase"]["steps"][0]["conclusion"] = "skipped"
        remaining = {"common-redis-core", "common-falkordb", "manager-mongodb-security"} | (extra - {"common-oceanbase"})
        self.assertEqual(coverage(), {key(g): expected[key(g)] for g in remaining})
        output.write_text("")
        with patch.object(MODULE, "actions_api", side_effect=subprocess.TimeoutExpired("gh", 8)) as api:
            for change in ({"ADDP_CI_EVENT": "schedule"}, {"ADDP_CI_EVENT": "pull_request"},
                           {"GITHUB_REF": "refs/tags/v1"}, {"ADDP_CI_BEFORE": branch}):
                MODULE.record_release_pr_coverage(self.repository, env | change)
            api.assert_not_called()
            MODULE.record_release_pr_coverage(self.repository, env)
            self.assertEqual(output.read_text(), "")

    def test_provider_pr_reuse_requires_each_database_and_direct_tests(self):
        source = SCRIPT.parents[2]
        workflow = MODULE.workflow_snapshots(source, "HEAD", "HEAD", MODULE.RELEASE_WORKFLOW)[0]
        gates = MODULE.provider_pr_gates(workflow)
        self.assertEqual(len(gates), 13)
        script = "scripts/test/service-postgres-gate.sh"
        self.write(script, (source / script).read_text())
        for module, owner, installed, direct in (
            ("service", "service", ["ServiceCatalog", "PeriodicTakeover", "MapPublicationTakeover"],
             ["Test" + name + "AgainstPostgres" for name in (
                 "PostGISTableRead", "SQLOutputContractNullability", "TileServiceGlobalName",
                 "ServiceExecuteProtection", "ServiceRoleChoice", "AnalyticalPublicationMigration",
                 "CatalogQueryServiceChangeFeed", "ConsumerCatalog", "MetricSourcePublication",
                 "AnalyticalQueryExecution", "SQLRoleSelection", "QueryServiceConsumerContractMigration",
                 "QueryServiceMetricReferences", "QueryServiceVersion")]),
            ("monitor", "monitor", ["ActiveAlertUniqueness"], ["TestIntegrationPostgres" + name for name in (
                "ExecutionRuntimeMetricsRetryAndRecovery", "ExecutionTraceOwnerRead", "AlertRuleLifecycleAndRoutedOutbox",
                "PlatformLogSubscriptionsRejectEscalation", "WebhookDeliveryClaimAndDispatch")]),
            ("standard", "standard", ["ElementPublication", "MetricDependencyTransactions"], [
                "TestStandardAreaAgainstMinIO", "TestDatabaseStartupAgainstPostgres", "TestMigrateAgainstPostgres",
                "TestPostgresStandardReferenceDeletionRestoresAfterForeignKeyFailure",
                "TestDocumentFileLifecycleAgainstPostgresAndS3", "TestStandardObjectstoreCutoverAgainstPostgres"]),
            ("model", "model", ["ModelEntity"], ["TestExecutionAuthorizationFactsMigrationAgainstPostgres",
                "TestPostgresModelDatabaseStartup", "TestPostgresDomainStandardReferencesKeepFrozenEvidenceAndTenantBoundary",
                "TestPostgresMaterializationExecutionLifecycle", "TestPostgresPhysicalCleanupDeletesOnlyTargetTenantAtomically"]),
            ("orchestrator", "orchestrator", [], ["TestIntegration" + name for name in (
                "ApplySQLMigrationsDropsLegacyStepOrchestrations", "PostgresQualityPlanReferences",
                "PostgresExecutionReliability", "PostgresSupervisorProcess", "PostgresSupervisorAbruptExit",
                "OrchestrationExecutionTraceTransactions")]),
            ("common", "graph", ["GraphOntology"], ["TestIntegrationPostgresCatalogPreciseReadOnlySDXDatasets",
                "TestIntegrationPostgresSharedSQLPool", "TestIntegrationPostgresPartitionedTableChangeApplyIsMonotonic"]),
            ("develop", "develop", ["DevelopTask"], ["TestProductionPairAgainstPostgres/" + case
                                                     for case in ("query", "workflow", "workflow-write")]),
            ("catalog", "catalog", ["CatalogFulfillment", "CatalogSharingDecision"],
             ["TestPostgresFulfillmentProtectsCurationAndSyncCheckpoint"]),
            ("asset", "asset", ["AssetCategories"], [f"Test{name}AgainstPostgres" for name in (
                "AssetSchemaMigration", "ApplicationConcurrency", "DashboardStats", "AssetKeywordSearchCurrentFacts",
                "GrantFulfillmentClaim", "AssetPublicationDuringConcurrentEdit", "CategoryServiceSubtree")]),
            ("quality", "quality", ["QualityStorage"], ["TestIntegrationPostgres" + name for name in (
                "QualityPlanMigration", "AcceptanceMigrationPreservesManualHistory", "QualityExecutionEvents",
                "PlanCopiesParentAuthorizationLineage", "QualityPlanReferences")]),
            ("transfer", "transfer", ["TransferStorage", "TransferApproval"], ["TestIntegrationPostgres" + name for name in (
                "ExportArtifactProtection", "BoundedExportMasksBeforeTargetWrite", "InitialAuthorizationContinuation",
                "RunApprovalAtomicity", "TransferExecutionReadIsolation", "ProductionReceiptRead")]),
        ):
            with self.subTest(module=module):
                gate = module + "-postgres"
                spec = workflow["jobs"][gate]
                required = gates[spec["name"]][2]
                self.assertTrue({"Initialize containers", "Stop containers"} <= required)
                if module == "common":
                    self.assertIn("Prepare PostgreSQL snapshot client", required)
                self.write("common/go.mod" if module == "common" else f"{module}/backend/go.mod",
                           "go 1.24.2\ntoolchain go1.24.7\n")
                record = dict(job=gate, workflow=workflow["name"])
                image = spec["services"]["postgres"]["image"]
                lines = [f"##[command]/usr/bin/docker pull {image}", "postgres service is healthy.",
                         "go version go1.24.7 linux/amd64"]
                extra = {
                    "service": ["TestConsumerCatalogAgainstMySQL"],
                    "model": ["TestModelRepositoryReadsAgainstMySQL"],
                    "monitor": ["TestMonitorRuntimeMetricsAgainstMySQL", "TestMonitorNotificationLeasesAgainstMySQL"],
                    "standard": ["TestStandardKeywordSearchAgainstMySQL", "TestElementPublicationAgainstMySQL"],
                }
                install = "execution" if module == "orchestrator" else "install"
                if module in extra:
                    case = "runtime" if module == "monitor" else "repository"
                    lines.append(f"##[group]Run make test-common-mysql-data-protection COMMON_MYSQL_TEST_ARGS='--local-disposable --test platform-{owner}-{case}'")
                    lines.extend(f"--- PASS: {name} (0.2s)" for name in extra[module])
                for engine, command in (
                    ("mysql", f"make test-common-mysql-data-protection COMMON_MYSQL_TEST_ARGS='--local-disposable --test platform-{owner}-{install}'"),
                    ("postgres", f'bash scripts/test/module-platform-deployment.sh "$PLATFORM_CI_PG_ID" {owner}'),
                ):
                    lines.append("##[group]Run " + command)
                    lines.extend(f"{engine}: runtime cycle {n} exited normally; Common and {owner} schema SHA-256 {'a'*64}"
                                 for n in (1, 2))
                    lines.extend(f"--- PASS: TestInstalled{name} (0.2s)" for name in installed)
                    if module == "orchestrator" and engine == "mysql":
                        lines.append("--- PASS: TestMySQLOrchestratorExecutionReliability (0.2s)")
                lines.append(f"##[group]Run make test-{gate}")
                if module == "monitor":
                    lines.append("Monitor PostgreSQL case: all")
                if module == "common":
                    lines.append("  COMMON_POSTGRES_TEST_ARGS: ")
                lines.extend(f"--- PASS: {name} (0.2s)" for name in direct)
                logs = "".join("2026-12-22T12:00:00Z " + line + "\n" for line in lines)

                def verify(text):
                    return MODULE.verified_provider_cases(self.repository, workflow, {}, record, text)

                self.assertEqual(verify(logs), ["common", "sdx_catalog"] if module == "common" else [module])
                for marker in (image, "go1.24.7", "postgres service is healthy", "mysql: runtime cycle 2",
                               "postgres: runtime cycle 1", "a"*64, "TestInstalled" + installed[-1] if installed else "TestMySQLOrchestratorExecutionReliability",
                               "--local-disposable", direct[-1]):
                    self.assertEqual(verify(logs.replace(marker, "b"*64, 1)), [], marker)
                if module == "common":
                    self.assertFalse(verify(logs.replace("ARGS: ", "ARGS: --test sdx-catalog")))
                if module in extra:
                    for name in extra[module]:
                        # A pass in the following installation step cannot replace the MySQL business test.
                        self.assertFalse(verify(logs.replace(name, "Other") + f"2026-12-22T12:00:01Z --- PASS: {name} (0.1s)\n"))
                if module == "monitor":
                    self.assertFalse(verify(logs.replace("case: all", "case: cdc-performance")))
                if module in {*extra, "orchestrator"}:
                    self.assertFalse(verify(logs + "2026-12-22T12:00:01Z --- SKIP: TestCase (0.2s)\n"))
                if module in {"asset", "quality", "transfer", *extra, "orchestrator"}:
                    self.assertFalse(verify(logs.replace("make test-" + gate, "make test-" + gate + " FILTER=one")))
                    self.assertFalse(verify(logs.replace(direct[0], "OtherTest")))
                    duplicate = workflow["jobs"] | {"another": {"if": spec["if"]}}
                    self.assertNotIn(spec["name"], MODULE.provider_pr_gates({"jobs": duplicate}))

    def test_search_pr_reuse_separates_full_and_provider_only_results(self):
        names = ["Run Elasticsearch and distributed Spark contracts", "Run Catalog search providers",
                 "Run Manager search providers"]
        scope = "PLATFORM_SEARCH_SCOPE_PASS catalog_and_asset_indexes=isolated cluster_admin=denied key_admin=denied"
        clean = "ELASTICSEARCH_T2_CLEANUP_PASS project=addp-elasticsearch-t2-123-456 containers=0 volumes=0 networks=0"
        spark = "ES_SPARK_PASS rows=25 amount_sum=562.5 empty=true multi_shard=true distributed=true"
        for indexes in ((0,), (1,), (2,), (1, 2)):
            full = indexes == (0,)
            job = dict(name="Elasticsearch 9.5.4 and distributed Spark contracts" if full else
                       "Elasticsearch and Meilisearch provider contracts",
                       steps=[dict(name=name, conclusion="success" if i in indexes else "skipped")
                              for i, name in enumerate(names)])
            expected = ["elasticsearch", "catalog_search", "manager_search"] if full else [
                ("catalog_search" if i == 1 else "manager_search") for i in indexes]
            lines, commands = [], []
            for i in indexes:
                command = "make test-common-elasticsearch"
                if not full:
                    command += " COMMON_ELASTICSEARCH_TEST_ARGS='--test platform-" + ("catalog" if i == 1 else "manager") + "'"
                commands.append(command)
                lines.append(scope)
                for n, name in enumerate(("PlatformAssetSearchProviders", "PlatformCatalogSearchProviders",
                                          "PlatformManagerCandidateIdentityIndexes")):
                    if full or i == n:
                        lines.extend(f"--- PASS: Test{name}/{engine} (0.1s)" for engine in ("elasticsearch", "meilisearch"))
                if full or i == 2:
                    lines.extend(f"--- PASS: TestElasticsearchManagerDeliveryProof/{case} (0.1s)" for case in
                                 ("lost_response_write_purge_delete", "partial_bulk_isolated", "whole_index_maintenance"))
                if full:
                    lines.extend([spark, "ELASTICSEARCH_T2_PASS plugin, consumers and distributed Spark contracts"])
                lines.append(clean)
            logs = "".join("2026-12-22T12:00:00Z " + line + "\n" for line in lines)
            self.assertEqual(MODULE.verified_search_cases(job, logs, commands), expected)
            for marker in [scope, clean, "/meilisearch"] + ([spark] if full else []):
                self.assertFalse(MODULE.verified_search_cases(job, logs.replace(marker, ""), commands))
            self.assertFalse(MODULE.verified_search_cases(job, logs, commands[:-1]))
            job["steps"][indexes[0]]["conclusion"] = "cancelled"
            self.assertFalse(MODULE.verified_search_cases(job, logs, commands))

    def test_provider_pr_reuse_only_applies_after_release_selection_on_normal_main_push(self):
        event, output = self.repository / "push", self.repository / "out"
        env = dict(ADDP_CI_EVENT="push", GITHUB_REF="refs/heads/main", ADDP_CI_RELEASE_SELECTION="true",
                   ADDP_CI_BEFORE=self.base, ADDP_CI_HEAD="b"*40, GITHUB_OUTPUT=str(output),
                   GITHUB_EVENT_PATH=str(event), ADDP_CI_PR_provider_catalog_search="https://example.com/job")
        payload = dict(ref=env["GITHUB_REF"], before=self.base, after=env["ADDP_CI_HEAD"], forced=False)
        event.write_text(json.dumps(payload))

        def selected(case="platform-catalog", module="common", gate=None, **changes):
            argv = [str(SCRIPT), "--repository", str(self.repository), "--module", module]
            if gate:
                argv += ["--t2-gate", gate]
            if module == "common":
                argv += ["--t2-gate", "common-elasticsearch", "--t2-execution-inputs"]
            if case:
                argv += ["--t2-case", case]
            output.write_text("")
            with patch.dict(os.environ, env | changes, clear=True), patch.object(sys, "argv", argv), \
                    patch.object(MODULE, "select_module", return_value=(True, "hit")), patch("sys.stdout", io.StringIO()):
                self.assertEqual(MODULE.main(), 0)
            return output.read_text().strip()

        self.assertEqual(selected(), "run=false")
        monitor = {"ADDP_CI_PR_provider_monitor": "https://example.com/job"}
        self.assertEqual(selected(None, "monitor", "monitor-postgres", **monitor), "run=false")
        for gate in (None, "monitor-traces", "monitor-metrics", "monitor-redis-source"):
            self.assertEqual(selected(None, "monitor", gate, **monitor), "run=true")
        for module in ("asset", "quality", "transfer", "model", "standard", "orchestrator"):
            evidence = {"ADDP_CI_PR_provider_" + module: "https://example.com/job"}
            self.assertEqual(selected(None, module), "run=true")
            self.assertEqual(selected(None, module, **evidence), "run=false")
            self.assertEqual(selected(None, module, ADDP_CI_EVENT="schedule", **evidence), "run=true")
            self.assertEqual(selected(None, module, ADDP_CI_FORCE="true", **evidence), "run=true")
        for case in (None, "platform-manager"):
            self.assertEqual(selected(case), "run=true")
        for kind in ("pull_request", "workflow_dispatch", "schedule"):
            self.assertEqual(selected(ADDP_CI_EVENT=kind), "run=true")
        for changes in (dict(ADDP_CI_BEFORE="0"*40), dict(ADDP_CI_FORCE="true"), dict(GITHUB_REF="refs/tags/v1"),
                        dict(ADDP_CI_RELEASE_SELECTION=""), dict(ADDP_CI_PR_provider_catalog_search="")):
            self.assertEqual(selected(**changes), "run=true")
        event.write_text(json.dumps(dict(payload, forced=True)))
        self.assertEqual(selected(), "run=true")

    def test_monitor_pr_reuse_requires_nine_real_cases_and_successful_aggregate(self):
        source = SCRIPT.parents[2]
        self.write("common/go.mod", "module example.com/common\ngo 1.24.2\n")
        head = self.commit(MODULE.RELEASE_WORKFLOW, (source / MODULE.RELEASE_WORKFLOW).read_text())["ADDP_CI_HEAD"]
        workflow = MODULE.workflow_snapshots(self.repository, head, head, MODULE.RELEASE_WORKFLOW)[0]
        gates = MODULE.monitor_pr_gates(workflow, service_only=False)
        self.assertEqual(len(gates), 10)
        title = "Monitor metrics infrastructure"
        self.assertNotIn(title + " (node-recovery)", gates)
        self.assertNotIn(title + " (directory-publication)", gates)
        tree = subprocess.check_output(["git", "rev-parse", "HEAD^{tree}"], cwd=self.repository, text=True).strip()
        merge = subprocess.check_output(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                                         "commit-tree", tree, "-p", self.base, "-p", head, "-m", "merge"],
                                        cwd=self.repository, text=True).strip()
        output, event = self.repository / "env", self.repository / "event"
        env = dict(ADDP_CI_EVENT="push", GITHUB_REF="refs/heads/main", ADDP_CI_BEFORE=self.base,
                   ADDP_CI_HEAD=merge, GITHUB_REPOSITORY="addp/test", GITHUB_ENV=str(output),
                   GITHUB_EVENT_PATH=str(event))
        payload = dict(ref=env["GITHUB_REF"], before=self.base, after=merge, forced=False)
        run = dict(id=100, head_sha=head, event="pull_request", run_attempt=1,
                   head_repository={"full_name": "addp/test"})
        jobs, logs = [], {}
        for index, (name, (gate, _, required)) in enumerate(gates.items(), 1):
            jobs.append(dict(id=index, name=name, run_attempt=1, run_id=100, head_sha=head, runner_id=123,
                             labels=["ubuntu-24.04"], status="completed", conclusion="success",
                             steps=[dict(name=s, conclusion="success") for s in required]))
            record = dict(schema_version=1, workflow_sha=merge, workflow=workflow["name"], run_id="100",
                          run_attempt="1", event="pull_request", job=gate, gate=name, selected=True, job_status="success")
            lines = ["[command]/usr/bin/git log -1 --format=%H", merge, "ADDP_CI_GATE_RESULT " + json.dumps(record)]
            if name == title:
                lines += ["  METRICS_SELECTED: true", "  METRICS_SELECTION_RESULT: success",
                          "  METRICS_CASES_RESULT: success", title + " completed successfully."]
            else:
                case = name.split("(")[1][:-1]
                lines += ["go version go1.24.2 linux/amd64", "##[group]Run make test-monitor-metrics",
                          "  MONITOR_METRICS_TEST_ARGS: --case=" + case]
                if case == "http-quality":
                    http = index
                    report = dict(case=case, result="passed", inputs_unchanged=True, exit_code=0,
                                  cleanup_verified=True, private_directory_removed=True)
                    lines += ["HTTP functional budget result: " + json.dumps(report),
                              "Artifact monitor-http-budget-100-1 successfully finalized. Artifact ID 42"]
            logs[index] = "".join(f"2026-12-22T11:00:00Z {line}\r\n" for line in lines)

        def coverage(candidates=jobs, forced=False):
            def api(url, environment):
                if "/workflows/" in url:
                    return json.dumps({"workflow_runs": [run]})
                if "/attempts/1/jobs?" in url:
                    return json.dumps(dict(total_count=len(candidates), jobs=candidates))
                if "/git/commits/" in url:
                    return json.dumps(dict(tree=dict(sha=tree), parents=[dict(sha=self.base), dict(sha=head)]))
                return logs[int(url.split("/")[-2])]
            event.write_text(json.dumps(payload | {"forced": forced}))
            output.write_text("")
            with patch.object(MODULE, "actions_api", side_effect=api), patch("sys.stdout", new_callable=io.StringIO):
                MODULE.record_release_pr_coverage(self.repository, env)
            return output.read_text()

        self.assertEqual(coverage(), "ADDP_CI_PR_monitor_metrics=https://github.com/addp/test/actions/runs/100/job/1\n")
        self.assertFalse(coverage(forced=True))
        scoped = MODULE.monitor_pr_gates(workflow, service_only=True)
        four = [job for job in jobs if job["name"] in scoped]
        self.assertEqual(len(four), 5)  # four cases and the aggregate
        self.assertFalse(coverage(four))
        with patch.object(MODULE, "read_release_inputs", return_value={"monitor_service_only": True}):
            self.assertEqual(coverage(four), "ADDP_CI_PR_monitor_metrics_service=https://github.com/addp/test/actions/runs/100/job/1\n")
            for omitted in four:
                self.assertFalse(coverage([job for job in four if job != omitted]))
        for missing in (jobs[1:], jobs[:-1], jobs + jobs[:1]):
            self.assertFalse(coverage(missing))
        for job, change in [(jobs[0], dict(conclusion="failure")), (jobs[-1], dict(conclusion="cancelled")),
                            (jobs[1], dict(run_attempt=2)), (jobs[2], dict(runner_id=0)),
                            (jobs[http-1], dict(steps=[s for s in jobs[http-1]["steps"] if "Preserve" not in s["name"]]))]:
            with self.subTest(change=change), patch.dict(job, change):
                self.assertFalse(coverage())
        for old, new in (("1.24.2", "1.24.3"), ("--case=http-quality", "--case=target-budget"),
                         ("make test-monitor-metrics", "make other"), ("monitor-http-budget-100-1", "other"),
                         ('"cleanup_verified": true', '"cleanup_verified": false'),
                         ('"result": "passed"', '"result": "failed"'), ("result: {", "result: {invalid")):
            with self.subTest(old=old), patch.dict(logs, {http: logs[http].replace(old, new)}):
                self.assertFalse(coverage())
        matrix = next(s for s in workflow["jobs"]["selection"]["steps"] if s.get("id") == "monitor_metrics_matrix")
        with patch.dict(matrix, run=matrix["run"].replace("cdc-native)", "cdc-native another)")):
            self.assertFalse(MODULE.monitor_pr_gates(workflow, service_only=False))

    def test_release_pr_evidence_only_applies_to_selected_main_gate(self):
        self.commit("scripts/test/common-redis-core-gate.sh", "# ADDP_T2_INPUT_FILES=common/cache.go\n")
        event = self.commit("common/cache.go")
        output, summary = self.repository / "out", self.repository / "summary"
        source = "https://github.com/addp/test/actions/runs/100/job/900"
        main = event | {"ADDP_CI_EVENT": "push", "GITHUB_REF": "refs/heads/main", "ADDP_CI_BEFORE": self.base}
        args = [str(SCRIPT), "--repository", str(self.repository), "--module", "common",
                "--t2-gate", "common-redis-core", "--t2-execution-inputs"]
        for env, key, expected in ((event, "common_redis_core", "true"),
                                   (main, "common_redis", "true"),
                                   (main | {"GITHUB_REF": "refs/tags/v1"}, "common_redis_core", "true"),
                                   (main, "common_redis_core", "false")):
            output.write_text("")
            summary.write_text("")
            with patch.dict(os.environ, env | {"GITHUB_OUTPUT": str(output), "GITHUB_STEP_SUMMARY": str(summary),
                                              "ADDP_CI_PR_" + key: source}, clear=True), patch.object(sys, "argv", args):
                self.assertEqual(MODULE.main(), 0)
            self.assertEqual(output.read_text(), f"run={expected}\n")
            self.assertEqual(source in summary.read_text(), expected == "false")

    def test_schedule_selectors_reuse_push_paths_over_cumulative_inputs(self) -> None:
        self.commit("sample/backend/new.go")
        head = self.commit("docs/followup.md")["ADDP_CI_HEAD"]
        selector = SCRIPT.with_name("select-gate-by-paths.sh")
        output = self.repository / "output"
        cases = ((self.base, True), (head, False), ("", True))
        for base, expected in cases:
            with self.subTest(base=base):
                environment = {
                    "ADDP_CI_EVENT": "schedule",
                    "ADDP_CI_HEAD": head,
                    "ADDP_CI_SCHEDULE_BASE": base,
                    "GITHUB_OUTPUT": str(output),
                }
                self.assertEqual(expected, MODULE.select_module(self.repository, "sample", environment)[0])
                output.write_text("", encoding="utf-8")
                subprocess.run(
                    ["bash", str(selector), "sample", "sample/backend/*"],
                    cwd=self.repository, env=os.environ | environment, check=True, capture_output=True,
                )
                self.assertEqual(f"run={str(expected).lower()}\n", output.read_text(encoding="utf-8"))

    def test_selector_maintenance_keeps_only_consumers_of_changed_options(self):
        source = SCRIPT.read_text()
        gate = "sample-metrics"
        self.commit("scripts/test/sample-metrics-gate.sh",
                    "# ADDP_T2_INPUT_FILES=sample/probe.py\n# ADDP_T2_CASE_INPUT_FILES[special]=sample/case.py\n")
        self.base = self.commit(MODULE.MODULE_SELECTOR, source)["ADDP_CI_HEAD"]
        plugin = source.replace('plugins += ("common/format/plugins/",)', 'plugins += ("common/format/plugins/test/",)')
        self.assertNotEqual(plugin, source)
        owner = plugin.replace("skip_registration = internal or", "skip_registration =")
        self.assertNotEqual(owner, plugin)
        self.commit(MODULE.MODULE_SELECTOR, owner.replace('help="select engine plugins', 'help="only select engine plugins'))
        event = self.commit("scripts/ci/select-module-gate_test.py")

        def selected(env, **kwargs):
            return MODULE.select_module(self.repository, "sample", env, **kwargs)[0]

        for kind in ("pull_request", "push", "schedule"):
            env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base}
            self.assertFalse(selected(env))
            self.assertFalse(MODULE.select_module(self.repository, "other", env, frontend=True)[0])
            release = env | {"ADDP_CI_RELEASE_SELECTION": "true"}
            self.assertFalse(selected(release))
            self.assertFalse(selected(release, t2_gate=gate, t2_case="special"))
            self.assertTrue(selected(release, t2_gate=gate, isolated_plugin_inputs=True))
        mixed = self.commit("sample/case.py") | {"ADDP_CI_RELEASE_SELECTION": "true"}
        self.assertTrue(selected(mixed, t2_gate=gate, t2_case="special"))
        self.assertEqual([MODULE.MODULE_SELECTOR], MODULE.release_changed_paths(
            MODULE.load_changed_gate(self.repository), self.repository, self.base, event["ADDP_CI_HEAD"],
            (MODULE.MODULE_SELECTOR,)))
        self.commit("sample/backend/main.go")
        self.assertTrue(selected(self.commit("docs/plan/mixed.md") | {"ADDP_CI_RELEASE_SELECTION": "true"}))

    def test_selector_self_filter_does_not_expand_business_inputs(self):
        source = SCRIPT.read_text()
        self.base = self.commit(MODULE.MODULE_SELECTOR, source)["ADDP_CI_HEAD"]
        start = source.index("    if not release_selection and not t2_gate:")
        end = source.index("    if frontend:", start)
        changed = source[:start] + source[end:]
        changed = changed.replace("    tree = ast.parse(source)\n", "    tree = ast.parse(source, mode='exec')\n", 1)
        self.commit(MODULE.MODULE_SELECTOR, changed)
        event = self.commit("scripts/ci/select-module-gate_test.py")
        for kind in ("pull_request", "push", "schedule"):
            env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base}
            self.assertFalse(MODULE.select_module(self.repository, "other", env, frontend=True)[0])
            self.assertFalse(MODULE.select_module(
                self.repository, "sample", env | {"ADDP_CI_RELEASE_SELECTION": "true"})[0])
        mixed = self.commit("other/frontend/src/App.vue")
        self.assertTrue(MODULE.select_module(self.repository, "other", mixed, frontend=True)[0])
        self.base = mixed["ADDP_CI_HEAD"]
        unsafe = self.commit(MODULE.MODULE_SELECTOR, source.replace(
            "files.remove(MODULE_SELECTOR)", "files.clear()"))
        self.assertTrue(MODULE.select_module(self.repository, "other", unsafe, frontend=True)[0])

    def test_orchestrator_lifecycle_changes_preserve_frontend_contract_checks(self):
        server = "orchestrator/backend/cmd/server/main.go"
        worker = "orchestrator/backend/internal/service/execution_supervisor.go"
        repo = "orchestrator/backend/internal/repository/repository.go"
        main = "package main\nfunc main() {\n\tstop()\n}\n"
        supervisor = "package service\nfunc (s *ExecutionSupervisor) Run(ctx context.Context) {\n\twait()\n}\n"
        query = "package repository\nfunc (r *OrchestrationRepository) GetByIDInternal(id uint) (*models.Orchestration, error) {\n}\n"
        self.write(server, main)
        self.write(worker, supervisor)
        self.base = self.commit(repo, query)["ADDP_CI_HEAD"]
        self.write(server, main.replace("stop()", "stopRuntime()"))
        self.write(worker, supervisor.replace("ctx context.Context", "ctx context.Context, stop func()"))
        event = self.commit(repo, query.replace("id uint", "ctx context.Context, id uint"))
        for path in (server, worker, repo):
            self.assertTrue(MODULE.private_backend_go(self.repository, self.base, event["ADDP_CI_HEAD"], path))
        for code in ('router.GET("/new", list)', 'CheckPermission()', 'checkAccess()', 'api.RegisterRoutes()',
                     'type DTO struct { ID int `json:"id"` }'):
            with self.subTest(code=code):
                event = self.commit(server, main.replace("stop()", code))
                self.assertFalse(MODULE.private_backend_go(self.repository, self.base, event["ADDP_CI_HEAD"], server))

    def test_queue_worker_changes_skip_frontend_without_hiding_contracts(self):
        advance = "orchestrator/backend/internal/service/execution_advance.go"
        ownership = "orchestrator/backend/internal/service/execution_ownership.go"
        executor = ("package service\nfunc (e *Executor) Advance(ctx context.Context, lease execution.Lease) error {\n"
                    "\titem := load()\n\treturn run(ctx, item)\n}\n")
        owner = 'package service\nimport (\n\t"context"\n)\n\n'
        claim = "func (s *ExecutionService) ClaimNext() {\n\tclaim()\n}\n"
        helper = ("// Check before claiming.\n"
                  "func (s *ExecutionService) queueActivity(ctx context.Context) (pending, running bool, err error) {\n"
                  "\treturn read(ctx)\n}\n\n")
        self.commit(advance, executor)
        self.base = self.commit(ownership, owner + claim)["ADDP_CI_HEAD"]
        bounded = executor.replace("\treturn run", "\tctx, cancel := context.WithDeadline(ctx, *item.LeaseExpiresAt)\n"
                                   "\tdefer cancel()\n\treturn run")
        self.commit(advance, bounded)
        event = self.commit(ownership, owner + helper + claim)
        output = self.repository / ".git" / "owner-outputs"

        def scope(env):
            output.write_text("")
            MODULE.select_owner_go_runners(self.repository, env | {"GITHUB_OUTPUT": str(output)})
            return dict(line.split("=", 1) for line in output.read_text().splitlines())["frontend_scope"]

        for kind in ("pull_request", "push", "schedule"):
            env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base}
            self.assertEqual(scope(env), "backend-only")
        for path, contents in (
            (advance, bounded.replace("Advance(", "Dispatch(")),
            (advance, bounded.replace("run(ctx, item)", "CheckPermission(ctx)")),
            (ownership, owner + helper.replace("queueActivity", "QueueActivity") + claim),
            (ownership, owner + helper + claim.replace("claim()", "dispatch()")),
            (ownership, owner + helper + claim + 'type Result struct { ID int `json:"id"` }\n'),
            ("other/frontend/src/queue.js", "export const active = true\n"),
        ):
            with self.subTest(path=path, contents=contents):
                mixed = self.commit(path, contents)
                self.assertEqual(scope(mixed), "standard")
                if path in (advance, ownership):
                    self.commit(path, bounded if path == advance else owner + helper + claim)

    def test_transfer_replay_keeps_backend_gates_and_public_contracts(self):
        path = "transfer/backend/internal/continuous/data_runner.go"
        runner = ('package continuous\nimport (\n\t"context"\n)\n'
                  'func (r *DataSessionRunner) Run(ctx context.Context) error {\n\treturn commit()\n}\n')
        self.write("transfer/backend/go.mod", "module example.com/transfer\n")
        self.write("transfer/frontend/package.json", '{"scripts":{"build":"vite build"}}\n')
        self.base = self.commit(path, runner)["ADDP_CI_HEAD"]
        self.commit(path.replace(".go", "_test.go"))
        replay = runner.replace('"context"', '"context"\n\tpluginshared "example.com/shared"').replace(
            "return commit()", "return commit(pluginshared.KafkaNextOffset())")
        for code, private in (
            (replay, True),
            (replay.replace("Run(ctx", "Run(input string, ctx"), False),
            (replay.replace("return commit", "checkAccess()\n\treturn commit"), False),
            (replay.replace("return commit", "r.ProtectionGate.RequireSourceConfig()\n\treturn commit"), False),
            (replay.replace("return commit", "r.Progress.RecordDiagnostics()\n\treturn commit"), False),
            (replay.replace("return commit", "RecordsWritten: count,\n\treturn commit"), False),
            (replay + 'type Response struct { ID int `json:"id"` }\n', False),
        ):
            event = self.commit(path, code)
            for kind in ("pull_request", "push", "schedule"):
                with self.subTest(kind=kind, code=code):
                    output = self.repository / ".git" / "go"
                    output.write_text("")
                    env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base,
                                   "ADDP_CI_SCHEDULE_BASE": self.base, "GITHUB_OUTPUT": str(output)}
                    MODULE.select_owner_go_runners(self.repository, env)
                    self.assertIn("transfer=true", output.read_text().splitlines())
                    self.assertIn("frontend_scope=" + ("backend-only" if private else "standard"),
                                  output.read_text().splitlines())
                    self.assertEqual(MODULE.select_module(self.repository, "transfer", env, frontend=True)[0],
                                     not private)
        self.commit(path, replay)
        mixed = self.commit("transfer/frontend/src/table.js")
        self.assertTrue(MODULE.select_module(self.repository, "transfer", mixed, frontend=True)[0])

    def test_manager_claim_loop_keeps_public_worker_and_access_changes_visible(self):
        path = "manager/backend/internal/worker/bounded_execution_supervisor.go"
        worker = ("package worker\nfunc (s *BoundedExecutionSupervisor) Run() {\n\ts.claimAvailable()\n}\n"
                  "func (s *BoundedExecutionSupervisor) claimAvailable() {\n\tclaim()\n}\n")
        self.base = self.commit(path, worker)["ADDP_CI_HEAD"]
        self.commit(path.replace(".go", "_test.go"))
        updated = worker.replace("s.claimAvailable()", "s.claimAvailable(true)").replace(
            "claimAvailable() {", "claimAvailable(ready bool) {")
        for code, scope in (
            (updated, "backend-only"),
            (updated.replace("Run()", "Run(ctx context.Context)"), "standard"),
            (updated.replace("claim()", "checkAccess()"), "standard"),
            (updated + "type Result struct {}\n", "standard"),
        ):
            with self.subTest(code=code):
                env = self.commit(path, code)
                output = self.repository / ".git" / "owner-outputs"
                output.write_text("")
                MODULE.select_owner_go_runners(self.repository, env | {"GITHUB_OUTPUT": str(output)})
                self.assertIn("frontend_scope=" + scope, output.read_text().splitlines())

    def test_monitor_database_and_minio_do_not_inherit_sibling_inputs(self):
        self.write("monitor/backend/go.mod", "module example.com/monitor\n")
        gates = ("monitor-postgres", "monitor-minio-observation", "monitor-traces", "monitor-metrics")
        for gate in gates:
            path = f"scripts/test/{gate}-gate.sh"
            self.write(path, (SCRIPT.parents[2] / path).read_text())
        self.base = self.head = self.commit_files(self.repository)

        def selected(env):
            release = self.prepare_release(env)
            return {gate for gate in gates if MODULE.select_module(
                self.repository, "monitor", release, t2_gate=gate,
                isolated_plugin_inputs=gate == "monitor-metrics")[0]}

        for path, expected in (
            ("scripts/infra/trace-query.conf", {"monitor-traces"}),
            ("scripts/test/metrics-deployment-config_test.py", {"monitor-metrics"}),
            ("scripts/test/monitor-postgres-gate.sh", {"monitor-postgres"}),
            ("scripts/test/minio-observation-probe.py", {"monitor-minio-observation"}),
        ):
            with self.subTest(path=path):
                content = (SCRIPT.parents[2] / path).read_text() + "\n# fixture\n"
                event = self.commit(path, content)
                self.assertEqual(selected(event), expected)
                self.base = event["ADDP_CI_HEAD"]
        self.commit("common/format/plugins/csv/plugin.go")
        event = self.commit("common/format/plugins/csv/plugin_test.go")
        self.assertFalse(selected(event))
        self.assertFalse(selected(event | {"ADDP_CI_EVENT": "schedule", "ADDP_CI_SCHEDULE_BASE": self.base}))
        self.assertEqual(selected(self.commit("scripts/infra/trace-query.conf", "# mixed")), {"monitor-traces"})
        self.assertEqual(selected({"ADDP_CI_EVENT": "workflow_dispatch", "ADDP_CI_HEAD": self.base}), set(gates))
        self.assertEqual(selected({"ADDP_CI_EVENT": "schedule", "ADDP_CI_HEAD": self.base}), set(gates))

    def test_selector_scope_preserves_shared_and_unknown_changes(self):
        source = SCRIPT.read_text()
        self.base = self.commit(MODULE.MODULE_SELECTOR, source)["ADDP_CI_HEAD"]
        for old, new in (
            ('"common/engine/plugins/tidb",', '"common/engine/plugins/tidb/new",'),
            ('isolated_plugin_inputs: bool = False', 'isolated_plugin_inputs: bool = True'),
            ('if isolated_plugin_inputs:', 'if isolated_plugin_inputs or frontend:'),
            ('if isolated_plugin_inputs:', 'if isolated_plugin_inputs:\n        pass\n    else:'),
            ('scope.add_argument("--isolated-plugin-inputs",', 'scope.add_argument("--other",'),
            ('def selection_range(', 'def changed_range('),
            ('def selection_range(', 'external_reader = _selector_source\ndef selection_range('),
            ('def selection_range(', 'external_scope = _selector_signature\ndef selection_range('),
            ('def select_module(', 'broken syntax ('),
        ):
            with self.subTest(change=new):
                changed = source.replace(old, new)
                self.assertNotEqual(source, changed)
                env = self.commit(MODULE.MODULE_SELECTOR, changed)
                packages_only = "tidb/new" in new
                for args in ({}, {"ADDP_CI_RELEASE_SELECTION": "true"}):
                    self.assertEqual(not packages_only, MODULE.select_module(self.repository, "sample", env | args)[0])
                self.assertEqual(not packages_only, MODULE.select_module(self.repository, "other", env, frontend=True)[0])

    def test_frontend_ignores_only_release_branches_without_fallback(self):
        source = (self.repository / MODULE.CHANGE_SELECTOR).read_text()
        marker = '    if "common" in roots:'
        self.assertIn(marker, source)
        guard = '    if release_selection:\n        affected.add("sample")\n'
        for branch, expected in ((guard, False), (guard + '    else:\n        affected.add("other")\n', True),
                                 (guard.replace("release_selection", "frontend"), True)):
            event = self.commit(MODULE.CHANGE_SELECTOR, source.replace(marker, branch + marker))
            self.assertEqual(expected, MODULE.select_module(self.repository, "sample", event, frontend=True)[0])

    def test_release_guide_exclusions_keep_explicit_inputs_and_mixed_code(self):
        path = MODULE.CHANGE_SELECTOR
        source = (self.repository / path).read_text()
        rule = 'and path not in {"security/CLAUDE.md", "transfer/CLAUDE.md", "workbench/CLAUDE.md"}'
        self.assertIn(rule, source)
        self.base = self.commit(path, source.replace(rule, ""))["ADDP_CI_HEAD"]
        event = self.commit(path, source) | {"ADDP_CI_RELEASE_SELECTION": "true"}
        gate = MODULE.load_changed_gate(self.repository)
        for consumer in ("release", "isolated_plugin_inputs", "t2_execution_inputs"):
            self.assertEqual([], MODULE.release_changed_paths(
                gate, self.repository, self.base, self.head, consumer=consumer))
            self.assertEqual([path], MODULE.release_changed_paths(
                gate, self.repository, self.base, self.head, (path,), consumer=consumer))
        self.assertFalse(MODULE.scoped_selector_unchanged(
            self.repository, self.base, self.head, path, consumer="selector-suite"))
        self.assertFalse(MODULE.select_module(self.repository, "sample", event)[0])
        with self.assertRaisesRegex(MODULE.SelectionError, "ADDP_CI_PR_BASE"):
            MODULE.select_module(self.repository, "sample", event | {"ADDP_CI_PR_BASE": ""})
        self.write(path, source.replace("security/CLAUDE.md", "asset/CLAUDE.md"))
        mixed = self.commit("sample/backend/service.go") | {"ADDP_CI_RELEASE_SELECTION": "true"}
        for env in (mixed, mixed | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": self.base},
                    mixed | {"ADDP_CI_EVENT": "schedule", "ADDP_CI_SCHEDULE_BASE": self.base}):
            self.assertTrue(MODULE.select_module(self.repository, "sample", env)[0])
            self.assertFalse(MODULE.select_module(self.repository, "other", env)[0])
        for other in ('"unknown/CLAUDE.md"', '"agent/fixtures/CLAUDE.md"', '"security/backend/auth.go"', "variable"):
            changed = self.commit(path, source.replace('"security/CLAUDE.md"', other))
            self.assertFalse(MODULE.scoped_selector_unchanged(
                self.repository, self.base, changed["ADDP_CI_HEAD"], path), other)

    def test_release_owner_rules_do_not_change_independent_platform_inputs(self):
        path = MODULE.CHANGE_SELECTOR
        source = (self.repository / path).read_text()
        marker = 'if not path.startswith("business/trino/")'
        self.assertIn(marker, source)
        edited = source.replace(marker, marker + ' and path != "security/CLAUDE.md"')
        head = self.commit(path, edited)["ADDP_CI_HEAD"]
        consumers = ("runtime", "go-workspace", "platform-checks", "platform-python",
                     "frontend-paths", "frontend-matrix")
        for consumer in consumers:
            self.assertTrue(MODULE.scoped_selector_unchanged(self.repository, self.base, head, path,
                                                            consumer=consumer), consumer)
        self.assertEqual(set(), MODULE.runtime_selector_changes(self.repository, self.base, head))
        self.assertTrue(MODULE.frontend_change_selector_unchanged(self.repository, self.base, head))
        for consumer in ("release", "t2_execution_inputs", "selector-suite"):
            self.assertFalse(MODULE.scoped_selector_unchanged(self.repository, self.base, head, path,
                                                             consumer=consumer), consumer)
        for guard in ("if not release_selection:", "if frontend:",
                      "if release_selection:\n        pass\n    else:"):
            other = self.commit(path, edited.replace("if release_selection:", guard, 1))["ADDP_CI_HEAD"]
            for consumer in consumers:
                self.assertFalse(MODULE.scoped_selector_unchanged(self.repository, self.base, other, path,
                                                                 consumer=consumer), (guard, consumer))

    def test_backend_and_packaging_selector_maintenance_keeps_frontend_consumers(self):
        source = SCRIPT.read_text()
        self.base = self.commit(MODULE.MODULE_SELECTOR, source)["ADDP_CI_HEAD"]
        changed = source.replace("bounded_execution_supervisor.go", "new_worker.go")
        self.commit(MODULE.MODULE_SELECTOR, changed)
        self.commit("scripts/ci/select-image-services.py")
        self.commit("scripts/ci/check-build-registration.py")
        online = self.commit("scripts/ci/check-online-ci-registration.py")
        self.assertFalse(MODULE.select_module(self.repository, "sample", online, frontend=True)[0])
        control = (self.repository / MODULE.CHANGE_SELECTOR).read_text()
        event = self.commit(MODULE.CHANGE_SELECTOR, control + "\ndef standalone_example():\n    return True\n")
        # An unknown helper still selects the matrix.
        self.assertTrue(MODULE.select_module(self.repository, "sample", event, frontend=True)[0])
        packaging = control.replace('target = b"package-monolith-release"', 'target = b"package-site"')
        self.assertNotEqual(packaging, control)
        event = self.commit(MODULE.CHANGE_SELECTOR, packaging)
        for kind in ("pull_request", "push", "schedule"):
            env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base}
            self.assertFalse(MODULE.select_module(self.repository, "sample", env, frontend=True)[0])
        mixed = self.commit("other/frontend/src/App.vue")
        self.assertFalse(MODULE.select_module(self.repository, "sample", mixed, frontend=True)[0])
        self.assertTrue(MODULE.select_module(self.repository, "other", mixed, frontend=True)[0])
        unsafe = self.commit(MODULE.CHANGE_SELECTOR, control.replace(
            "if standalone_package_only(repository, files, base, head):", "if files:\n        return files[:-1]\n    if False:"))
        self.assertTrue(MODULE.select_module(self.repository, "sample", unsafe, frontend=True)[0])
        self.assertTrue(MODULE.select_module(self.repository, "sample", {"ADDP_CI_EVENT": "schedule"}, frontend=True)[0])

    def test_selector_preflight_owns_registration_only_for_unchanged_frontend_inputs(self):
        source = SCRIPT.read_text()
        self.base = self.commit(MODULE.MODULE_SELECTOR, source)["ADDP_CI_HEAD"]
        changed = MODULE.load_changed_gate(self.repository)
        output = self.repository / ".git" / "selection"

        def check(event, platform, frontend):
            env = event | {"GITHUB_OUTPUT": str(output)}
            output.write_text("")
            changed.select_platform_scope(self.repository, env)
            MODULE.select_owner_go_runners(self.repository, env)
            self.assertIn("platform_checks=" + platform, output.read_text().splitlines())
            self.assertIn("frontend_scope=" + frontend, output.read_text().splitlines())

        self.commit("docs/spec/testing/CI与交付规范.md")
        check(self.commit("scripts/ci/check-online-ci-registration.py"), "selector", "backend-only")
        check(self.commit("scripts/ci/check-online-ci-registration_test.py"), "selector", "backend-only")
        tests = self.commit("scripts/ci/select-module-gate_test.py")
        check(tests, "selector", "backend-only")
        check(self.commit("scripts/test/changed-gate_test.py"), "selector", "backend-only")
        rules = (self.repository / MODULE.CHANGE_SELECTOR).read_text()
        docs = rules.replace('"docs/README.md",', '"docs/design.md",')
        check(self.commit(MODULE.CHANGE_SELECTOR, docs), "selector", "backend-only")
        check(self.commit(MODULE.CHANGE_SELECTOR, docs.replace('scope = "full"', 'scope = "other"')),
              "full", "standard")
        before_maintenance = self.commit(MODULE.CHANGE_SELECTOR, rules)["ADDP_CI_HEAD"]
        maintenance = self.commit(MODULE.MODULE_SELECTOR, source.replace('"common-opengauss",', '"common-new",', 1))
        check(maintenance, "selector", "backend-only")
        # The original base includes Online registration edits. The immediate
        # parent isolates the exact same module change from that mixed diff.
        self.assertIn("selector_suite=all", output.read_text().splitlines())
        check(maintenance | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": self.base}, "selector", "backend-only")
        for event in ("pull_request", "push"):
            check(maintenance | {"ADDP_CI_EVENT": event, "ADDP_CI_BEFORE": before_maintenance,
                                 "ADDP_CI_PR_BASE": before_maintenance}, "selector", "backend-only")
            self.assertIn("selector_suite=module-source", output.read_text().splitlines())
        check(maintenance | {"ADDP_CI_EVENT": "workflow_dispatch"}, "full", "standard")
        check(maintenance | {"ADDP_CI_EVENT": "schedule"}, "full", "standard")
        check(self.commit(MODULE.MODULE_SELECTOR, source.replace("if frontend:", "if not frontend:")),
              "full", "standard")
        self.commit(MODULE.MODULE_SELECTOR, source)
        check(self.commit("sample/frontend/src/main.js"), "full", "standard")
        self.base = self.commit("docs/guide/addp部署和开发步骤.md")["ADDP_CI_HEAD"]
        check(self.commit("monolith/Dockerfile.prebuilt"), "full", "backend-only")
        self.base = self.commit("docs/plan/prior.md")["ADDP_CI_HEAD"]
        self.commit("docs/guide/addp部署和开发步骤.md", "site installation guide")
        self.commit("scripts/ci/check-build-registration_test.py")
        check(self.commit("monolith/deployment.py"), "build-registration", "backend-only")
        check(self.commit("other/frontend/src/App.vue"), "full", "standard")

    def test_connect_only_change_keeps_its_gate_and_scopes_platform_checks(self):
        path = MODULE.CHANGE_SELECTOR
        source = (self.repository / path).read_text()
        guard = 'if os.environ.get("ADDP_CI_OUTPUT_KEY") == "connect":'
        self.assertEqual(source.count(guard), 1)
        self.write("system/backend/go.mod", "module example.com/system\n")
        self.base = self.commit(MODULE.MODULE_SELECTOR, SCRIPT.read_text())["ADDP_CI_HEAD"]
        changed = self.workflow_fixture()
        output = self.repository / ".git" / "selection"

        def select(event):
            output.write_text("")
            env = event | {"GITHUB_OUTPUT": str(output)}
            MODULE.select_owner_go_runners(self.repository, env)
            changed.select_platform_scope(self.repository, env)
            return dict(line.split("=", 1) for line in output.read_text().splitlines())

        edit = source.replace(guard, guard + '\n                files = list(files)')
        self.write("scripts/ci/check-online-ci-registration.py")
        self.write("scripts/ci/check-online-ci-registration_test.py")
        self.write("scripts/ci/select-module-gate_test.py")
        event = self.commit(path, edit)
        for kind in ("pull_request", "push"):
            selected = select(event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base})
            self.assertEqual(selected["platform_checks"], "selector")
            self.assertEqual(selected["selector_suite"], "all")
            self.assertEqual(selected["frontend_scope"], "backend-only")
            for owner in ("system", "develop", "transfer"):
                self.assertEqual(selected[owner], "false")
        self.assertTrue(MODULE.scoped_selector_unchanged(
            self.repository, self.base, self.head, path, consumer="platform-checks"))
        # Connect compares the unmasked branch to select its own integration job.
        self.assertFalse(MODULE.frontend_change_selector_unchanged(self.repository, self.base, self.head))
        for mutation in (edit.replace(guard, guard.replace("==", "!=")),
                         edit.replace("if args.runtime_paths:", "if not args.runtime_paths:"),
                         edit.replace("files = list(files)", "print = list(files)"),
                         edit.replace("files = list(files)", "yield files"),
                         edit.replace("elif not os.environ.get", "elif os.environ.get"),
                         edit.replace("runtime_paths_between(repository, *args.runtime_paths)", "[]")):
            self.assertNotEqual(mutation, edit)
            selected = select(self.commit(path, mutation))
            self.assertEqual(selected["system"], "true")
            self.assertEqual(selected["platform_checks"], "full")
            self.assertFalse(MODULE.scoped_selector_unchanged(
                self.repository, self.base, self.head, path, consumer="platform-checks"))
        self.write(path, edit)
        selected = select(self.commit("system/backend/service.go"))
        self.assertEqual(selected["system"], "true")
        self.assertEqual(selected["platform_checks"], "full")
        self.assertEqual(select(event | {"ADDP_CI_EVENT": "schedule"})["transfer"], "true")

    def test_platform_suite_keeps_independent_commands_and_shared_inputs_separate(self):
        self.base = self.commit(MODULE.MODULE_SELECTOR, SCRIPT.read_text())["ADDP_CI_HEAD"]
        changed = self.workflow_fixture()
        path = MODULE.CHANGE_SELECTOR
        source = (self.repository / path).read_text()
        output = self.repository / ".git" / "selection"

        def check(event, expected):
            output.write_text("")
            env = event | {"GITHUB_OUTPUT": str(output)}
            changed.select_platform_scope(self.repository, env)
            MODULE.select_owner_go_runners(self.repository, env)
            fields = dict(line.split("=", 1) for line in output.read_text().splitlines())
            self.assertEqual(fields["platform_checks"], expected)
            self.assertEqual(fields.get("selector_suite"), "change-source" if expected == "selector" else None)
            self.assertEqual(fields["frontend_scope"], "backend-only" if expected == "selector" else "standard")

        self.commit("docs/spec/testing/CI与交付规范.md")
        self.commit("scripts/ci/select-module-gate_test.py")
        # Compare both insertion and removal against the registered unit-only branch.
        fallback = "            elif frontend_platform_only(files):"
        unit = r"""            elif (files and environment["ADDP_CI_EVENT"] in {"pull_request", "push"}
                  and all(re.fullmatch(r"common-frontend/(basic|chart|map|graph)/tests/[A-Za-z0-9_-]+\.test\.mjs", path)
                          for path in files)
                  and all(row.startswith(":100644 100644 ") for row in git_paths(
                      repository, ["diff", "--raw", "--no-renames", "-z", base, head, "--"])[::2])):
                # These direct test files run in test-common-frontend. Subdirectories
                # include cross-module browser fixtures and retain the full gate.
                platform_checks = "frontend"
"""
        self.assertEqual(source.count(fallback), 1)
        without = source.replace(unit, "")
        with_unit = without.replace(fallback, unit + fallback)
        event = self.commit(path, without if source == with_unit else with_unit)
        check(event, "selector")
        check(event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": self.base}, "selector")
        check(event | {"ADDP_CI_EVENT": "schedule"}, "full")
        for unsafe in (unit.replace('row.startswith(":100644 100644 ")', 'True'),
                       unit.replace('platform_checks = "frontend"', 'platform_checks = "preflight"')):
            check(self.commit(path, without.replace(fallback, unsafe + fallback)), "full")
        marker = "def platform_online_targets(files: list[str]) -> list[str]:"
        edit = source.replace(marker, marker + "\n        return ['test-online-registration-unit']")
        self.assertNotEqual(edit, source)
        event = self.commit(path, edit)
        check(event, "selector")
        check(event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": self.base}, "selector")
        check(event | {"ADDP_CI_EVENT": "schedule"}, "full")
        check(self.commit(path, edit.replace("platform_online_targets(files)", "platform_online_targets([])")), "full")
        check(self.commit(path, edit.replace(marker, marker.replace("-> list[str]", "-> tuple[str]"))), "full")
        check(self.commit(path, edit.replace('platform_checks == "full" and (targets :=',
                                             'platform_checks != "full" and (targets :=')), "full")
        for flag in ("go_workspace", "runtime_jobs"):
            name = f"select_{flag}"
            marker = f"def {name}(repository: Path, environment: dict[str, str]) -> None:"
            edit = source.replace(marker, marker + "\n    print('changed')")
            self.assertNotEqual(edit, source)
            event = self.commit(path, edit)
            check(event, "selector")
            check(event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": self.base}, "selector")
            check(event | {"ADDP_CI_EVENT": "schedule"}, "full")
            # The independent selector still sees its own implementation change.
            output.write_text("")
            getattr(changed, name)(self.repository, event | {"GITHUB_OUTPUT": str(output)})
            self.assertIn("go=true" if flag == "go_workspace" else "geopython_workflow=true",
                          output.read_text().splitlines())
            self.assertFalse(MODULE.scoped_selector_unchanged(
                self.repository, self.base, event["ADDP_CI_HEAD"], path, consumer="platform-checks"))
            check(self.commit(path, edit + f"\nshared = {name}\n"), "full")
            check(self.commit(path, edit.replace(f"if args.{flag}:", f"if not args.{flag}:")), "full")
            check(self.commit(path, edit.replace(marker, marker.replace(" -> None", " -> int"))), "full")
        check(self.commit(path, edit.replace("print('changed')", "select_go_workspace(repository, environment)")), "full")
        self.commit(path, edit)
        check(self.commit("sample/backend/service.go"), "full")

    def test_frontend_registration_routing_does_not_expand_business_matrix(self):
        # Both forms use the upstream image detector and the same matrix command.
        workflow = (SCRIPT.parents[2] / MODULE.PLATFORM_WORKFLOW).read_text()
        prefix, rest = workflow.split("  frontend-ci-registration:\n", 1)
        registrar, suffix = rest.split("  platform-consistency:\n", 1)
        detector = workflow.split("      - name: Select image-only CI scope\n")[-1].split("\n\n", 1)[0]
        detector = "      - name: Select image-only CI scope\n" + detector + "\n\n"
        guard = " && needs.platform-build-scope.outputs.image_control != 'true'"
        plain = registrar.replace(detector, "").replace(guard, "")
        for key, value, original in (("EVENT", "'push'", "github.event_name"),
                                     ("BEFORE", "github.sha", "github.event.before")):
            plain = plain.replace("ADDP_CI_" + key + ": ${{ steps.image_control.outputs.only == 'true' && "
                                  + value + " || " + original + " }}", "ADDP_CI_" + key + ": ${{ " + original + " }}")
        legacy = plain.replace("      - name: Run Frontend CI registration", detector + "      - name: Run Frontend CI registration")
        start, env = legacy.split("        id: frontends", 1)
        env = env.replace("${{ github.event.before }}", "${{ steps.image_control.outputs.only == 'true' && github.sha || github.event.before }}")
        env = env.replace("${{ github.event_name }}", "${{ steps.image_control.outputs.only == 'true' && 'push' || github.event_name }}")
        old = start + "        id: frontends" + env
        new = plain.replace("outputs.frontend_scope != 'backend-only'", "outputs.frontend_scope != 'backend-only'" + guard)

        def version(job):
            return prefix + "  frontend-ci-registration:\n" + job + "  platform-consistency:\n" + suffix

        registration = (SCRIPT.parents[2] / MODULE.FRONTEND_REGISTRATION).read_text()
        self.write(MODULE.FRONTEND_REGISTRATION, registration)
        self.base = self.commit(MODULE.PLATFORM_WORKFLOW, version(old))["ADDP_CI_HEAD"]
        self.write(MODULE.FRONTEND_REGISTRATION, registration.replace("if not matrix:", "if not matrix or not jobs:"))
        event = self.commit(MODULE.PLATFORM_WORKFLOW, version(new))
        for kind in ("pull_request", "push", "schedule"):
            env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base}
            self.assertFalse(MODULE.select_module(self.repository, "other", env, frontend=True)[0])
        # A schedule can span both the guard move and an unrelated selector edit.
        start, execution = version(new).split("        id: execution_online\n", 1)
        combined = start + "        id: execution_online\n" + execution.replace(
            "          ADDP_CI_GH_TOKEN:", "          ADDP_CI_PREVIOUS_TOKEN:", 1)
        self.assertNotEqual(combined, version(new))
        event = self.commit(MODULE.PLATFORM_WORKFLOW, combined)
        self.assertTrue(MODULE.frontend_workflow_unchanged(self.repository, self.base, event["ADDP_CI_HEAD"]))
        for kind in ("pull_request", "push", "schedule"):
            env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base}
            self.assertFalse(MODULE.select_module(self.repository, "other", env, frontend=True)[0])
        for original, replacement in (
            ("steps.main_base.outputs.base", "steps.scope.outputs.base"),
            ("steps.selection.outputs.frontend_scope", "steps.selection.outputs.system"),
            ("steps.image_control.outputs.only }}", "steps.execution_online.outputs.run }}"),
            ("--select-execution-runner", "--other-runner"),
            ("name: Find the last successful Platform schedule", "name: Changed baseline"),
        ):
            with self.subTest(change=original):
                altered = combined.replace(original, replacement)
                self.assertNotEqual(altered, combined)
                head = self.commit(MODULE.PLATFORM_WORKFLOW, altered)["ADDP_CI_HEAD"]
                self.assertFalse(MODULE.frontend_workflow_unchanged(self.repository, self.base, head))
        self.commit(MODULE.PLATFORM_WORKFLOW, combined)
        mixed = self.commit("other/frontend/src/view.js")
        self.assertTrue(MODULE.select_module(self.repository, "other", mixed, frontend=True)[0])
        self.assertFalse(MODULE.select_module(self.repository, "sample", mixed, frontend=True)[0])
        for marker in ("github.event.before", "matrix.target", "steps.frontends.outputs.matrix", "github.event.pull_request.base.sha"):
            with self.subTest(marker=marker):
                broken = version(new).replace(marker, "wrong")
                self.assertNotEqual(version(new), broken)
                event = self.commit(MODULE.PLATFORM_WORKFLOW, broken)
                self.assertTrue(MODULE.select_module(self.repository, "sample", event, frontend=True)[0])

    def test_system_browser_filter_preserves_matrix_selection(self):
        source = (SCRIPT.parents[2] / MODULE.FRONTEND_REGISTRATION).read_text()
        self.base = self.commit(MODULE.FRONTEND_REGISTRATION, source)["ADDP_CI_HEAD"]
        for old, new, expands in (
            ("module-log-sources.e2e.js", "module-log-detail.e2e.js", False),
            ('module == "system" and entry.get', 'module == "other" and entry.get', True),
            ("selected.append(entry)", "selected.clear()", True),
            ("def main()", "other = system_browser_entry\n\ndef main()", True),
        ):
            with self.subTest(old=old):
                changed = source.replace(old, new)
                self.assertNotEqual(source, changed)
                env = self.commit(MODULE.FRONTEND_REGISTRATION, changed)
                self.assertEqual(MODULE.select_module(self.repository, "other", env, frontend=True)[0], expands)

    def test_reuse_and_workspace_maintenance_preserves_real_frontend_inputs(self):
        registration = (SCRIPT.parents[2] / MODULE.FRONTEND_REGISTRATION).read_text()
        change = (self.repository / MODULE.CHANGE_SELECTOR).read_text()
        source = SCRIPT.read_text()
        self.commit(MODULE.FRONTEND_REGISTRATION, registration)
        self.base = self.commit(MODULE.MODULE_SELECTOR, source)["ADDP_CI_HEAD"]
        self.commit(MODULE.MODULE_SELECTOR, source.replace('"common-opengauss",', '"common-new",', 1))
        self.commit(MODULE.FRONTEND_REGISTRATION, registration.replace(
            '    gates = {title:', '    print("lookup")\n    gates = {title:', 1))
        self.commit("scripts/ci/check-frontend-ci-registration_test.py")
        changed = MODULE.load_changed_gate(self.repository)
        self.assertTrue(changed.selector_checks_only(self.repository, self.base, self.head,
                                                     changed.changed_files_between(self.repository, self.base, self.head)))
        marker = "def select_go_workspace(repository: Path, environment: dict[str, str]) -> None:"
        event = self.commit(MODULE.CHANGE_SELECTOR, change.replace(marker, marker + "\n    print('workspace')"))
        for kind in ("pull_request", "push", "schedule"):
            env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base}
            self.assertFalse(MODULE.select_module(self.repository, "sample", env, frontend=True)[0])
            self.assertFalse(MODULE.select_module(self.repository, "sample", env | {"ADDP_CI_RELEASE_SELECTION": "true"})[0])
        mixed = self.commit("other/frontend/src/App.vue")
        self.assertFalse(MODULE.select_module(self.repository, "sample", mixed, frontend=True)[0])
        self.assertTrue(MODULE.select_module(self.repository, "other", mixed, frontend=True)[0])
        for path, content in (
            (MODULE.FRONTEND_REGISTRATION, registration.replace("entries.append(entry)", "entries.clear()")),
            (MODULE.CHANGE_SELECTOR, change + "\nother_entry = select_go_workspace\n"),
            (MODULE.MODULE_SELECTOR, source + "\nother_entry = release_gate_steps\n"),
        ):
            with self.subTest(path=path):
                changed = self.commit(path, content)
                self.assertTrue(MODULE.select_module(self.repository, "sample", changed, frontend=True)[0])
                self.commit(path, {MODULE.FRONTEND_REGISTRATION: registration, MODULE.CHANGE_SELECTOR: change,
                                   MODULE.MODULE_SELECTOR: source}[path])

    def test_release_only_selector_maintenance_does_not_expand_frontend(self) -> None:
        source = SCRIPT.read_text(encoding="utf-8")
        self.base = self.commit(MODULE.MODULE_SELECTOR, source)["ADDP_CI_HEAD"]
        release_source = source.replace('    jobs = workflow.get("jobs", {})',
                                        '    jobs = workflow.get("jobs", {}).copy()', 1)
        self.assertNotEqual(source, release_source)
        self.commit(MODULE.MODULE_SELECTOR, release_source)
        event = self.commit("scripts/ci/select-module-gate_test.py")
        self.assertFalse(MODULE.select_module(self.repository, "other", event, frontend=True)[0])
        event = self.commit("other/frontend/src/App.vue")
        self.assertTrue(MODULE.select_module(self.repository, "other", event, frontend=True)[0])

    def test_release_paths_keep_consumed_inputs_with_frontend_selector_maintenance(self) -> None:
        path = MODULE.CHANGE_SELECTOR
        source = (self.repository / path).read_text(encoding="utf-8")
        frontend_source = source.replace("    if frontend:\n", "    if frontend:\n        files = list(files)\n", 1)
        self.assertNotEqual(source, frontend_source)
        self.write(path, frontend_source)
        self.write(MODULE.PLATFORM_WORKFLOW)
        self.write("scripts/ci/select-module-gate_test.py")
        event = self.commit("business/README.md")
        self.assertTrue(MODULE.select_module(
            self.repository, "sample", event | {"ADDP_CI_BACKEND_SELECTION": "true"},
        )[0])
        self.assertFalse(MODULE.select_module(
            self.repository, "sample", event | {"ADDP_CI_RELEASE_SELECTION": "true"},
        )[0])
        self.commit("business/scripts/trino.sh")
        event = self.commit("sample/backend/输入\nfixture.go") | {"ADDP_CI_RELEASE_SELECTION": "true"}
        self.assertTrue(MODULE.select_module(self.repository, "sample", event)[0])
        output = subprocess.check_output([
            sys.executable, str(SCRIPT), "--repository", str(self.repository), "--release-paths", self.base, "HEAD",
        ])
        self.assertEqual("business/scripts/trino.sh\0sample/backend/输入\nfixture.go\0".encode(), output)
        shared_source = frontend_source.replace("include_t2_inputs: bool = True", "include_t2_inputs: bool = False")
        self.assertNotEqual(frontend_source, shared_source)
        event = self.commit(path, shared_source)
        changed = MODULE.release_changed_paths(MODULE.load_changed_gate(self.repository), self.repository,
                                               self.base, event["ADDP_CI_HEAD"])
        self.assertIn(path, changed)

    def test_go_workspace_ignores_only_independent_platform_scope(self):
        self.base = self.commit(MODULE.MODULE_SELECTOR, SCRIPT.read_text())["ADDP_CI_HEAD"]
        path = MODULE.CHANGE_SELECTOR
        source = (self.repository / path).read_text()
        changed = self.workflow_fixture()
        output = self.repository / ".git" / "workspace"

        def check(event, go, cdc):
            output.write_text("")
            changed.select_go_workspace(self.repository, event | {"GITHUB_OUTPUT": str(output)})
            self.assertEqual(output.read_text().splitlines(), [f"go={go}", f"cdc={cdc}"])

        marker = "def select_platform_scope(repository: Path, environment: dict[str, str]) -> None:"
        edited = source.replace(marker, marker + "\n    print('platform only')")
        event = self.commit(path, edited)
        self.assertFalse(changed.selector_checks_only(self.repository, self.base, self.head, [path]))
        for kind in ("pull_request", "push", "schedule"):
            check(event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base,
                           "ADDP_CI_SCHEDULE_BASE": self.base}, "false", "false")
        check(self.commit(path, edited + "\nshared = select_platform_scope\n"), "true", "true")
        check(self.commit(path, edited.replace("if args.go_workspace:", "if not args.go_workspace:")), "true", "true")
        runtime = marker.replace("select_platform_scope", "select_runtime_jobs")
        edited = source.replace(runtime, runtime + "\n    print('runtime only')")
        self.assertNotEqual(edited, source)
        event = self.commit(path, edited)
        for kind in ("pull_request", "push", "schedule"):
            check(event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base,
                           "ADDP_CI_SCHEDULE_BASE": self.base}, "false", "false")
        check(self.commit(path, edited + "\nshared = select_runtime_jobs\n"), "true", "true")
        check(self.commit(path, edited.replace("if args.runtime_jobs:", "if not args.runtime_jobs:")), "true", "true")
        cli = source.replace("if args.runtime_paths:", "if args.runtime_paths:\n            print('shell only')")
        self.assertNotEqual(cli, source)
        event = self.commit(path, cli)
        for kind in ("pull_request", "push", "schedule"):
            check(event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base,
                           "ADDP_CI_SCHEDULE_BASE": self.base}, "false", "false")
        check(event | {"ADDP_CI_EVENT": "schedule"}, "true", "true")
        check(self.commit(path, cli.replace("if args.runtime_paths:", "if not args.runtime_paths:")), "true", "true")
        check(self.commit(path, cli.replace("if args.go_workspace:", "if not args.go_workspace:")), "true", "true")
        self.commit(path, edited.replace("if args.runtime_paths:", "if args.runtime_paths:\n            print('shell only')"))
        check(self.commit("transfer/connect/test/SourceLeaseProbe.java"), "false", "true")
        check(self.commit("sample/backend/service.go"), "true", "true")

    def test_module_ignores_frontend_comparison_only_inside_frontend_branch(self):
        source = SCRIPT.read_text()
        self.base = self.commit(MODULE.MODULE_SELECTOR, source)["ADDP_CI_HEAD"]
        marker = 'def frontend_workflow_unchanged(repository: Path, base: str, head: str, *, skip_archive: bool = False) -> bool:'
        self.assertIn(marker, source)
        changed = source.replace(marker, marker + "\n    print('frontend comparison')")
        event = self.commit(MODULE.MODULE_SELECTOR, changed)
        for kind in ("pull_request", "push", "schedule"):
            env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base}
            self.assertFalse(MODULE.select_module(self.repository, "agent", env)[0])
        event = self.commit(MODULE.MODULE_SELECTOR, changed + "\nshared = frontend_workflow_unchanged\n")
        self.assertTrue(MODULE.select_module(self.repository, "agent", event)[0])
        self.write(MODULE.MODULE_SELECTOR, changed)
        event = self.commit("agent/backend/worker.py")
        self.assertTrue(MODULE.select_module(self.repository, "agent", event)[0])

    def test_runtime_self_filter_cannot_remove_business_inputs(self):
        path = MODULE.CHANGE_SELECTOR
        source = (self.repository / path).read_text()
        marker = 'matches.remove(selector_path)' if 'matches.remove(selector_path)' in source else (
            'files.remove("scripts/test/changed-gate.py")')
        self.assertIn(marker, source)
        for replacement in ("pass", 'files.remove("engines/math-workflow/api_server.py")'):
            event = self.commit(path, source.replace(marker, replacement))
            self.assertFalse(MODULE.scoped_selector_unchanged(
                self.repository, self.base, event["ADDP_CI_HEAD"], path, consumer="runtime"))

    def test_runtime_retains_shared_inputs_and_ignores_only_other_commands(self):
        self.base = self.commit(MODULE.MODULE_SELECTOR, SCRIPT.read_text())["ADDP_CI_HEAD"]
        path = MODULE.CHANGE_SELECTOR
        source = (self.repository / path).read_text()
        changed = self.workflow_fixture()
        output = self.repository / ".git" / "runtime"

        def selected(event):
            output.write_text("")
            changed.select_runtime_jobs(self.repository, event | {"GITHUB_OUTPUT": str(output)})
            return {line.split("=")[0] for line in output.read_text().splitlines() if line.endswith("=true")}

        parser = source.replace("scripts/test/[a-z0-9-]+-gate", "scripts/test/[a-z0-9_-]+-gate", 1)
        self.assertNotEqual(source, parser)
        parser = parser.replace("for recipe in TEST_RECIPE.finditer(source):",
                                "TEST_RECIPE.fullmatch(source)\n        for recipe in TEST_RECIPE.finditer(source):")
        event = self.commit(path, parser)
        for kind in ("pull_request", "push", "schedule"):
            scoped = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base}
            self.assertEqual(set(), selected(scoped))
            self.assertFalse(MODULE.select_module(self.repository, "other", scoped, frontend=True)[0])
        shared = self.commit(path, parser + "\nshared = TEST_RECIPE\n")
        self.assertEqual(RUNTIME_JOBS, selected(shared))
        self.assertTrue(MODULE.select_module(self.repository, "other", shared, frontend=True)[0])
        self.commit(path, parser)
        original = (self.repository / "Makefile").read_text()
        mixed = self.commit("Makefile", original + "SHELL := /bin/bash\n")
        self.assertEqual(RUNTIME_JOBS, selected(mixed))
        self.assertTrue(MODULE.select_module(self.repository, "other", mixed, frontend=True)[0])
        self.commit("Makefile", original)

        def edit(function):
            marker = f"def {function}(repository: Path, environment: dict[str, str]) -> None:"
            self.assertIn(marker, source)
            return self.commit(path, source.replace(marker, marker + "\n    print('test')"))

        for function in ("select_go_workspace", "select_platform_scope"):
            event = edit(function)
            for kind in ("pull_request", "push", "schedule"):
                self.assertEqual(set(), selected(event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base,
                                                         "ADDP_CI_SCHEDULE_BASE": self.base}))
        cli = source.replace("if args.runtime_paths:", "if args.runtime_paths:\n            print('path gate')")
        event = self.commit(path, cli)
        self.assertEqual(set(), selected(event))
        self.assertFalse(MODULE.select_module(self.repository, "other", event, frontend=True)[0])
        self.assertFalse(MODULE.frontend_change_selector_unchanged(self.repository, self.base, event["ADDP_CI_HEAD"]))
        event = self.commit(path, cli.replace("if args.runtime_paths:", "if not args.runtime_paths:"))
        self.assertEqual(RUNTIME_JOBS, selected(event))
        self.assertTrue(MODULE.select_module(self.repository, "other", event, frontend=True)[0])
        runtime, rest = source.split("def select_go_workspace(", 1)
        for marker, expected in (
            ("scripts/dev/jupyter-env.sh", {"jupyter"}),
            ("scripts/dev/ai-workflow.sh", {"ai_workflow"}),
            ("scripts/dev/document-workflow.sh", {"document_workflow"}),
            ("scripts/dev/gdal-env.sh", {"ai_workflow", "geopython_workflow", "raster_mosaic_runtime"}),
            ("engines/spark-workflow/*", {"spark_workflow"}),
            ("scripts/test/supermap-sgm-*.py", {"supermap_workflow"}),
            ("test-pointcloud-native", {"pointcloud_workflow"}),
            ("test-engines-supermap-sgm", RUNTIME_JOBS),
            ("business/testdata/netcdf4/", {"geopython_workflow"}),
            ("common-python/*", RUNTIME_JOBS),
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, source)
                event = self.commit(path, runtime.replace(marker, marker + "-changed") + "def select_go_workspace(" + rest)
                for kind in ("pull_request", "push", "schedule"):
                    self.assertEqual(expected, selected(event | {
                        "ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base,
                    }))
        event = self.commit(path, source.replace('"math-workflow": ()', '"math-workflow": tuple()'))
        self.assertEqual(RUNTIME_JOBS, selected(event))
        self.commit(path, source.replace("scripts/dev/jupyter-env.sh", "scripts/dev/environment.sh", 1))
        self.assertEqual({"jupyter", "math_workflow"}, selected(self.commit("engines/math-workflow/api_server.py")))
        self.commit(path, source)
        self.assertEqual({"math_workflow"}, selected(self.commit("engines/math-workflow/api_server.py", "second edit")))
        self.assertEqual(RUNTIME_JOBS, selected(edit("select_runtime_jobs")))
        self.assertEqual(RUNTIME_JOBS, selected(self.commit(path, source.replace("if args.runtime_jobs:", "if not args.runtime_jobs:"))))
        self.assertEqual(RUNTIME_JOBS, selected(self.commit(path, source + "\nshared = True\n")))

    def test_platform_output_helpers_do_not_expand_frontend_consumers(self):
        path = MODULE.CHANGE_SELECTOR
        source = (self.repository / path).read_text()
        marker = "        return list(PLATFORM_SWAGGER_MODULES)\n"
        self.assertIn(marker, source)
        self.base = self.head
        changed = source.replace(marker, "        return sorted(PLATFORM_SWAGGER_MODULES)\n", 1)
        head = self.commit(path, changed)["ADDP_CI_HEAD"]
        self.assertTrue(MODULE.frontend_change_selector_unchanged(self.repository, self.base, head))
        self.assertTrue(MODULE.frontend_change_selector_unchanged(
            self.repository, self.base, head, matrix=True,
        ))
        self.assertTrue(MODULE.scoped_selector_unchanged(
            self.repository, self.base, head, path, consumer="release",
        ))
        event = {"ADDP_CI_EVENT": "pull_request", "ADDP_CI_PR_BASE": self.base,
                 "ADDP_CI_HEAD": head, "GITHUB_REF": "refs/pull/1/head"}
        self.assertFalse(MODULE.select_module(self.repository, "sample", event, frontend=True)[0])

    def test_local_test_dispatch_is_independent_of_product_selection(self):
        path = MODULE.CHANGE_SELECTOR
        source = (self.repository / path).read_text()
        start = source.index('        if files and all(path.startswith("scripts/")', source.index("def main()"))
        end = source.index("        if book_only(files):", start)
        self.base = self.commit(path, source[:start] + source[end:])["ADDP_CI_HEAD"]
        head = self.commit(path, source)["ADDP_CI_HEAD"]
        self.assertEqual(MODULE.runtime_selector_changes(self.repository, self.base, head), set())
        self.assertTrue(MODULE.frontend_change_selector_unchanged(self.repository, self.base, head, matrix=True))
        for consumer in ("release", "go-workspace", "platform-python"):
            self.assertTrue(MODULE.scoped_selector_unchanged(self.repository, self.base, head, path,
                                                              consumer=consumer))
        for edit in (source.replace("if run_local(", "if unknown_call("),
                     source.replace("def main() -> int:", "def main() -> int:\n    run_local()"),
                     source.replace("def main() -> int:", "def main() -> int:\n    print('new dispatch')")):
            changed = self.commit(path, edit)["ADDP_CI_HEAD"]
            self.assertIsNone(MODULE.runtime_selector_changes(self.repository, self.base, changed))
            self.assertFalse(MODULE.frontend_change_selector_unchanged(self.repository, self.base, changed))
            self.assertFalse(MODULE.scoped_selector_unchanged(self.repository, self.base, changed, path))

    def test_release_manual_check_is_local_to_documentation(self):
        path = MODULE.CHANGE_SELECTOR
        source = (self.repository / path).read_text()
        start = source.index("            if DEPLOYMENT_GUIDE in files and not build:")
        end = source.index("            if build:", start)
        old = self.commit(path, source[:start] + source[end:])["ADDP_CI_HEAD"]
        head = self.commit(path, source)["ADDP_CI_HEAD"]
        for consumer in ("selector-suite", "go-workspace", "release", "runtime", "frontend-matrix"):
            self.assertTrue(MODULE.scoped_selector_unchanged(self.repository, old, head, path, consumer=consumer))
        for edit in (source.replace("in files and not build:", "in files or not build:"),
                     source.replace("test_release_unpacked_commands_and_optional_extensions", "test_other")):
            new = self.commit(path, edit)["ADDP_CI_HEAD"]
            self.assertFalse(MODULE.scoped_selector_unchanged(self.repository, old, new, path, consumer="selector-suite"))

    def test_release_ignores_only_platform_entrypoints(self) -> None:
        source = SCRIPT.read_text()
        before = source.replace('RELEASE_OTHER_CI_FILES = frozenset({\n    "scripts/ci/check-build-registration.py",',
                                'RELEASE_OTHER_CI_FILES = frozenset({')
        self.assertNotEqual(before, source)
        self.base = self.commit(MODULE.MODULE_SELECTOR, before)["ADDP_CI_HEAD"]
        path = MODULE.CHANGE_SELECTOR
        source = (self.repository / path).read_text()
        for function in ("select_go_workspace", "select_runtime_jobs"):
            marker = f"def {function}(repository: Path, environment: dict[str, str]) -> None:"
            self.assertIn(marker, source)
            source = source.replace(marker, marker + "\n    print('platform only')")
        self.commit(path, source)
        selector = SCRIPT.read_text().replace("    if frontend:\n        files =",
                                              "    if frontend:\n        print('frontend')\n        files =")
        self.assertNotEqual(selector, SCRIPT.read_text())
        self.write(MODULE.MODULE_SELECTOR, selector)
        self.write("scripts/ci/check-frontend-ci-registration.py")
        self.write("scripts/ci/check-frontend-ci-registration_test.py")
        build = "scripts/ci/check-build-registration.py"
        self.commit(build)
        registration = "scripts/ci/check-t2-ci-registration_test.py"
        event = self.commit(registration) | {"ADDP_CI_RELEASE_SELECTION": "true"}
        for kind in ("pull_request", "push", "schedule"):
            env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base}
            self.assertFalse(MODULE.select_module(self.repository, "sample", env)[0])
        changed = MODULE.load_changed_gate(self.repository)
        self.assertEqual([build, registration], MODULE.release_changed_paths(
            changed, self.repository, self.base, event["ADDP_CI_HEAD"], (build, registration,)))
        self.assertTrue(MODULE.select_module(self.repository, "sample", event | {"ADDP_CI_EVENT": "schedule"})[0])
        mixed = self.commit("sample/backend/migrate.go") | {"ADDP_CI_RELEASE_SELECTION": "true"}
        self.assertTrue(MODULE.select_module(self.repository, "sample", mixed)[0])
        self.assertFalse(MODULE.select_module(self.repository, "agent", mixed)[0])
        unsafe = self.commit(MODULE.MODULE_SELECTOR, selector.replace(
            'RELEASE_OTHER_CI_FILES = frozenset({', 'RELEASE_OTHER_CI_FILES = frozenset({"sample/backend/migrate.go",'))
        self.assertTrue(MODULE.select_module(self.repository, "agent", unsafe | {"ADDP_CI_RELEASE_SELECTION": "true"})[0])
        self.commit(MODULE.MODULE_SELECTOR, selector)
        for change in (source + "\nshared = select_go_workspace\n", source + "\ninvalid !\n",
                       source.replace("if args.go_workspace:", "if not args.go_workspace:")):
            event = self.commit(path, change) | {"ADDP_CI_RELEASE_SELECTION": "true"}
            self.assertIn(path, MODULE.release_changed_paths(changed, self.repository, self.base, event["ADDP_CI_HEAD"]))

    def test_release_module_keeps_every_consumer_and_shared_settings(self) -> None:
        path = MODULE.RELEASE_WORKFLOW
        source = (SCRIPT.parents[2] / path).read_text()
        self.commit("ontology/backend/go.mod", "module example.com/ontology\n")
        self.base = self.commit(path, source)["ADDP_CI_HEAD"]
        for marker, expected in (
            ("run: make test-agent-postgres", (True, False)),
            ("run: make test-ontology-postgres", (False, True)),
            ("run: make test-ontology-falkor", (False, True)),
            ("- name: Check out repository", (True, True)),
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, source)
                event = self.commit(path, source.replace(marker, marker + " updated", 1))
                event["ADDP_CI_RELEASE_SELECTION"] = "true"
                self.assertEqual(expected, tuple(MODULE.select_module(self.repository, module, event)[0]
                                                 for module in ("agent", "ontology")))
        self.commit(path, source.replace("run: make test-agent-postgres", "run: make test-agent-postgres EXTRA=1"))
        event = self.commit("ontology/backend/handler.go") | {"ADDP_CI_RELEASE_SELECTION": "true"}
        self.assertTrue(MODULE.select_module(self.repository, "ontology", event)[0])

    def test_release_module_compares_its_own_selection_and_every_dependency(self):
        path = MODULE.RELEASE_WORKFLOW
        workflow = (SCRIPT.parents[2] / path).read_text()
        self.base = self.commit(path, workflow)["ADDP_CI_HEAD"]
        command = "--module monitor --t2-gate monitor-minio-observation"
        switch = "needs.selection.outputs.monitor_minio == 'true'"
        for old, new, expected in (
            ("--t2-case platform-manager --t2-execution-inputs", "--t2-case provider --t2-execution-inputs", False),
            ("--t2-case platform-manager --t2-execution-inputs", "--t2-case provider --unknown", True),
            (command, "--module monitor", False),
            (switch, "needs.selection.outputs.monitor == 'true'", False),
            (switch, "needs.selection.outputs.agent == 'true'", True),
            (switch, "needs.selection.outputs[inputs.gate] == 'true'", True),
            ("--module agent", "--module agent --t2-gate agent-postgres", True),
            (command, "--module monitor\n          echo unknown", True),
        ):
            with self.subTest(new=new):
                self.assertIn(old, workflow)
                event = self.commit(path, workflow.replace(old, new, 1))
                event["ADDP_CI_RELEASE_SELECTION"] = "true"
                self.assertEqual(expected, MODULE.select_module(self.repository, "agent", event)[0])

    def test_monitor_matrix_preserves_its_inputs_without_sibling_search_jobs(self):
        path = MODULE.RELEASE_WORKFLOW
        workflow = (SCRIPT.parents[2] / path).read_text()
        self.base = self.commit(path, workflow)["ADDP_CI_HEAD"]
        for old, new, unchanged in (
            ("--t2-case platform-manager --t2-execution-inputs", "--t2-case other --t2-execution-inputs", True),
            ("--t2-case directory-publication", "--t2-case other", False),
            ("steps.monitor_metrics.outputs.run", "steps.manager_search.outputs.run", False),
            ("steps.monitor_metrics_matrix.outputs.cases", "steps.monitor_metrics_matrix.outputs.run", False),
            ("- name: Check out repository", "- name: Prepare repository", False),
        ):
            with self.subTest(change=old):
                head = self.commit(path, workflow.replace(old, new, 1))["ADDP_CI_HEAD"]
                snapshots = MODULE.workflow_snapshots(self.repository, self.base, head, path)
                self.assertEqual(unchanged, MODULE.release_consumers_unchanged(snapshots, "monitor", "monitor-metrics"))

    def test_release_path_selectors_ignore_only_unrelated_workflow_jobs(self) -> None:
        path = MODULE.RELEASE_WORKFLOW
        workflow = textwrap.dedent("""\
            on: pull_request
            jobs:
              selection:
                runs-on: ubuntu-24.04
                steps:
                  - uses: actions/checkout@v7
              cli-product-macos-verification:
                needs: selection
                runs-on: macos-15
              duckdb-postgres-scanner:
                needs: selection
                runs-on: ubuntu-24.04
                timeout-minutes: 60
              service-postgres:
                needs: selection
                runs-on: ubuntu-24.04
                services:
                  pg:
                    image: postgres:15
            """)
        base = self.commit(path, workflow)["ADDP_CI_HEAD"]
        output = self.repository / "selection-output"
        selector = SCRIPT.with_name("select-gate-by-paths.sh")
        cases = (
            (workflow.replace("postgres:15", "postgis/postgis:15-3.4"), None, (False, False, True)),
            (workflow.replace("macos-15", "macos-16"), None, (True, False, False)),
            (workflow.replace("timeout-minutes: 60", "timeout-minutes: 50"), None, (False, True, False)),
            (workflow.replace("checkout@v7", "checkout@v8"), None, (True, True, True)),
            (workflow.replace("postgres:15", "postgis/postgis:15-3.4"), "common-python/example.py", (True, False, True)),
            (workflow.replace("macos-15", "macos-16"), "common/authorization/runtime.go", (True, False, True)),
        )
        for source, direct_change, expected in cases:
            head = self.commit(path, source)["ADDP_CI_HEAD"]
            if direct_change:
                head = self.commit(direct_change)["ADDP_CI_HEAD"]
            for job, direct, selected in zip(("cli-product-macos-verification", "duckdb-postgres-scanner", "service-postgres"),
                                             ("common-python/*", "engines/duckdb/*", "common/*"), expected):
                with self.subTest(job=job, selected=selected):
                    output.write_text("", encoding="utf-8")
                    subprocess.run(
                        ["bash", str(selector), job, direct, path], cwd=self.repository, check=True,
                        env=os.environ | {"ADDP_CI_EVENT": "push", "ADDP_CI_HEAD": head, "ADDP_CI_BEFORE": base,
                                          "ADDP_CI_RELEASE_WORKFLOW_JOB": job, "GITHUB_OUTPUT": str(output)},
                        capture_output=True,
                    )
                    self.assertEqual(f"run={str(selected).lower()}\n", output.read_text())

    def test_independent_release_job_selects_its_wiring_and_real_inputs(self) -> None:
        path = MODULE.RELEASE_WORKFLOW
        # Keep this fixture in sync with the real selection/consumer contract.
        source = (SCRIPT.parents[2] / path).read_text()
        gate = "monitor-traces"
        self.write("scripts/test/monitor-traces-gate.sh", "# ADDP_T2_INPUT_FILES=monitor/backend/trace.go\n")
        self.write("monitor/backend/go.mod", "module example.com/monitor\n")
        baseline = self.commit(path, source)
        self.base = baseline["ADDP_CI_HEAD"]
        event = self.commit("scripts/ci/check-t2-ci-registration_test.py")
        self.assertFalse(MODULE.select_module(self.repository, "monitor", event, t2_gate=gate)[0])
        for marker, replacement, expected in (
            ("- name: Select doris-decimal Provider inputs", "- name: Select sibling database inputs", False),
            ("- name: Select Monitor HTTP trace integration inputs", "- name: Select Trace inputs", True),
            ("run: make test-monitor-traces\n", "run: make test-monitor-traces TRACE_DEBUG=1\n", True),
            ("  contents: read", "  contents: write", True),
            ("- name: Check out repository", "- name: Prepare repository", True),
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, source)
                event = self.commit(path, source.replace(marker, replacement, 1))
                self.assertEqual(expected, MODULE.select_module(self.repository, "monitor", event, t2_gate=gate)[0])
        self.commit(path, source)
        mixed = self.commit("monitor/backend/trace.go")
        self.assertTrue(MODULE.select_module(self.repository, "monitor", mixed, t2_gate=gate)[0])

    def test_release_wiring_only_selects_actual_frontend_changes(self) -> None:
        self.commit(MODULE.RELEASE_WORKFLOW)
        event = self.commit("scripts/ci/check-t2-ci-registration_test.py")
        self.assertFalse(MODULE.select_module(self.repository, "other", event, frontend=True)[0])
        mixed = self.commit("other/frontend/src/App.vue")
        self.assertTrue(MODULE.select_module(self.repository, "other", mixed, frontend=True)[0])
        self.assertFalse(MODULE.select_module(self.repository, "sample", mixed, frontend=True)[0])

    def test_gate_control_change_selects_every_module(self) -> None:
        environment = self.commit(".github/workflows/platform-ci.yml")
        self.assertTrue(MODULE.select_module(self.repository, "sample", environment)[0])
        self.assertTrue(MODULE.select_module(self.repository, "other", environment)[0])

    def test_ontology_model_fixture_definition_selects_agent_ci(self) -> None:
        environment = self.commit("ontology/backend/internal/platform/transfer.json")
        self.assertTrue(MODULE.select_module(self.repository, "agent", environment)[0])
        self.assertFalse(MODULE.select_module(self.repository, "other", environment)[0])

    def push(self, relative_path: str, content: str = "change\n") -> dict[str, str]:
        before = self.head
        return {
            **self.commit(relative_path, content),
            "ADDP_CI_EVENT": "push",
            "ADDP_CI_BEFORE": before,
        }

    def test_running_and_queued_code_pushes_retain_selection_after_docs_push(self) -> None:
        running = self.push("sample/backend/first.go")
        queued = self.push("sample/backend/second.go")
        docs = self.push("docs/acceptance.md")
        # Use each immutable event range after the branch advances. A skipped
        # docs run is valid only while both earlier runs retain their evidence.
        for event, selected in ((running, True), (queued, True), (docs, False)):
            with self.subTest(head=event["ADDP_CI_HEAD"]):
                self.assertEqual(selected, MODULE.select_module(self.repository, "sample", event)[0])
                self.assertFalse(MODULE.select_module(self.repository, "other", event)[0])

    def test_shared_dependency_push_selects_consumer_after_docs_push(self) -> None:
        shared = self.push("common/client/meta.go")
        docs = self.push("docs/shared.md")
        for owner in ("common", "sample"):
            with self.subTest(owner=owner):
                self.assertTrue(MODULE.select_module(self.repository, owner, shared)[0])
                self.assertFalse(MODULE.select_module(self.repository, owner, docs)[0])
        self.assertFalse(MODULE.select_module(self.repository, "other", shared)[0])

    def test_push_uses_full_event_range_for_multiple_commits(self) -> None:
        self.commit("sample/backend/main.go")
        event = self.push("docs/latest.md")
        self.assertFalse(MODULE.select_module(self.repository, "sample", event)[0])
        event["ADDP_CI_BEFORE"] = self.base
        self.assertTrue(MODULE.select_module(self.repository, "sample", event)[0])

    def test_cli_code_pushes_retain_selection_after_docs_push(self) -> None:
        running = self.push("common-python/first.py")
        queued = self.push("common-python/second.py")
        docs = self.push("docs/cli.md")
        selector = SCRIPT.with_name("select-gate-by-paths.sh")
        output = self.repository / "selection-output"
        for event, selected in ((running, True), (queued, True), (docs, False)):
            with self.subTest(head=event["ADDP_CI_HEAD"]):
                output.write_text("", encoding="utf-8")
                result = subprocess.run(
                    ["bash", str(selector), "CLI product", "common-python/*"],
                    cwd=self.repository,
                    env={**os.environ, **event, "GITHUB_OUTPUT": str(output)},
                    capture_output=True, text=True,
                )
                self.assertEqual(0, result.returncode, result.stderr)
                self.assertEqual(f"run={str(selected).lower()}\n", output.read_text(encoding="utf-8"))

    def test_t2_declared_frontend_input_selects_only_the_gate_that_consumes_it(self) -> None:
        gates = self.repository / "scripts/test"
        gates.joinpath("common-spark-table-gate.sh").write_text("# ADDP_T2_INPUT_FILES=engines/spark-workflow/\n")
        gates.joinpath("common-spark-federation-gate.sh").write_text("# ADDP_T2_INPUT_FILES=common/client/\n")
        gates.joinpath("common-rustfs-gate.sh").write_text("# ADDP_T2_INPUT_FILES=common-frontend/basic/src/\n")
        gates.joinpath("sample-iam-gate.sh").write_text("# ADDP_T2_INPUT_FILES=common-frontend/basic/src/\n")
        self.commit("docs/start.md")
        frontend = self.push("common-frontend/basic/src/panel.mjs")
        self.assertTrue(MODULE.select_module(self.repository, "common", frontend)[0])
        self.assertTrue(MODULE.select_module(self.repository, "sample", frontend)[0])
        for gate in ("common-spark-table", "common-spark-federation"):
            with self.subTest(gate=gate):
                self.assertFalse(MODULE.select_module(self.repository, "common", frontend, t2_gate=gate)[0])
                for event in ("schedule", "workflow_dispatch"):
                    self.assertTrue(MODULE.select_module(self.repository, "common", {"ADDP_CI_EVENT": event}, t2_gate=gate)[0])
        self.assertTrue(MODULE.select_module(self.repository, "common", frontend, t2_gate="common-rustfs")[0])
        self.assertTrue(MODULE.select_module(self.repository, "sample", frontend, t2_gate="sample-iam")[0])
        backend = self.push("common/client/spark.go") | {"ADDP_CI_BEFORE": frontend["ADDP_CI_BEFORE"]}
        self.assertTrue(MODULE.select_module(self.repository, "common", backend, t2_gate="common-spark-table")[0])
        with self.assertRaisesRegex(MODULE.SelectionError, "registered inputs are required"):
            MODULE.select_module(self.repository, "common", frontend, t2_gate="common-missing")

    def test_direct_input_only_t2_gate_does_not_use_shared_module_fallback(self) -> None:
        self.write("system/backend/go.mod", "module example.com/system\n")
        self.write(
            "scripts/test/system-runtime-log-gate.sh",
            "# ADDP_T2_INPUT_FILES=common/runtimelog/\n"
            "# ADDP_T2_DIRECT_INPUTS_ONLY=true\n",
        )
        self.base = self.commit_files(self.repository)

        unrelated = self.commit("common/dataprotection/document_text.go")
        self.assertFalse(MODULE.select_module(
            self.repository, "system", unrelated, t2_gate="system-runtime-log",
        )[0])

        self.base = unrelated["ADDP_CI_HEAD"]
        direct = self.commit("common/runtimelog/reader.go")
        self.assertTrue(MODULE.select_module(
            self.repository, "system", direct, t2_gate="system-runtime-log",
        )[0])

        self.base = direct["ADDP_CI_HEAD"]
        control = self.commit(".github/workflows/release-and-t2-gates.yml")
        self.assertTrue(MODULE.select_module(
            self.repository, "system", control, t2_gate="system-runtime-log",
            t2_inputs_only=True,
        )[0])

    def test_service_postgres_selects_only_its_inputs(self) -> None:
        workflow = SCRIPT.parents[2] / ".github/workflows/release-and-t2-gates.yml"
        step = workflow.read_text(encoding="utf-8").split("      - name: Select Service PostgreSQL gate\n", 1)[1]
        step = step.split("\n      - name:", 1)[0]
        self.assertIn("ADDP_CI_RELEASE_WORKFLOW_JOB: service-postgres", step)
        run = step.split("        run: |\n", 1)[1]
        command = shlex.split(run.replace("\\\n", ""))
        self.assertEqual(command[:2], ["bash", "scripts/ci/select-gate-by-paths.sh"])
        command[1] = str(SCRIPT.with_name("select-gate-by-paths.sh"))
        output = self.repository / "selection-output"
        cases = (
            ("service/frontend/src/views/MapServices.vue", False),
            ("console/frontend/e2e/service-navigation.spec.js", False),
            ("common-frontend/components/Map.vue", False),
            ("docs/acceptance.md", False),
            ("service/backend/internal/service/map_service.go", True),
            ("system/backend/cmd/online-test-fixture/main.go", False),
            ("system/backend/internal/auditarchive/receiver_postgres_test.go", False),
            ("system/backend/internal/auditarchive/testdata/start-audit-source.sh", False),
            ("system/backend/internal/auditarchive/receiver.go", True),
            ("system/backend/cmd/server/main.go", True),
            ("system/backend/internal/migration/sql/map_publish.up.sql", True),
            ("common/infra/bootstrap/startup.go", True),
            ("common/authorization/cmd/manifest/production_owners.go", False),
            ("common/authorization/cmd/manifest/production_owners_test.go", False),
            ("common/authorization/runtime.go", True),
            ("scripts/test/module-platform-deployment.sh", True),
            ("scripts/test/docker-compose.local-macos-ci.yml", True),
            ("scripts/infra/ports.sh", True),
            ("scripts/test/changed-gate.py", True),
        )
        events = []
        for path, selected in cases:
            content = "change\n"
            if path == MODULE.CHANGE_SELECTOR:
                selector = self.repository / path
                content = selector.read_text(encoding="utf-8") + "\nrelease_fixture_change = True\n"
            event = self.push(path, content)
            events.append((path, event, selected))
            events.append((path, {
                **event, "ADDP_CI_EVENT": "pull_request", "ADDP_CI_PR_BASE": event["ADDP_CI_BEFORE"],
                "GITHUB_REF": "refs/pull/1/head",
            }, selected))
            events.append((path, {
                **event, "ADDP_CI_EVENT": "schedule", "ADDP_CI_SCHEDULE_BASE": event["ADDP_CI_BEFORE"],
            }, selected))
        self.write("system/backend/cmd/online-test-fixture/main.go", "package main\n")
        mixed = self.push("system/backend/internal/service/grant.go")
        events.append(("mixed fixture and System service", mixed, True))
        for event in ("schedule", "workflow_dispatch"):
            events.append((event, {**events[0][1], "ADDP_CI_EVENT": event}, True))

        proof = dict(GITHUB_REPOSITORY="example/test", GITHUB_REF="refs/heads/main",
                     ADDP_CI_PR_provider_service="https://github.com/example/test/actions/runs/12/job/33")
        events.extend([("verified Service only", mixed | proof, False),
                       ("different repository", mixed | proof | {"GITHUB_REPOSITORY": "other/repo"}, True),
                       ("forced", mixed | proof | {"ADDP_CI_FORCE": "true"}, True),
                       ("no PR override", mixed | proof | {"ADDP_CI_EVENT": "pull_request",
                                                           "ADDP_CI_PR_BASE": mixed["ADDP_CI_BEFORE"]}, True)])
        for path, event, selected in events:
            with self.subTest(path=path, event=event["ADDP_CI_EVENT"]):
                output.write_text("", encoding="utf-8")
                result = subprocess.run(
                    command, cwd=self.repository,
                    env={**os.environ, **event, "GITHUB_OUTPUT": str(output), "ADDP_CI_RELEASE_SELECTION": "true",
                         "ADDP_CI_RELEASE_WORKFLOW_JOB": "service-postgres"},
                    capture_output=True, text=True,
                )
                self.assertEqual(0, result.returncode, result.stderr)
                self.assertEqual(f"run={str(selected).lower()}\n", output.read_text(encoding="utf-8"))

    def test_release_runtime_selectors_ignore_registration_only_changes(self) -> None:
        self.commit("scripts/test/common-sample-gate.sh", "# ADDP_T2_INPUT_FILES=common/authorization/\n")
        self.base = self.commit("docs/start.md")["ADDP_CI_HEAD"]
        release = {"ADDP_CI_RELEASE_SELECTION": "true"}
        for path in ("common/authorization/cmd/manifest/production_owners.go",
                     "common/authorization/cmd/manifest/production_owners_test.go",
                     "scripts/ci/check-online-ci-registration.py",
                     "scripts/ci/check-online-ci-registration_test.py"):
            event = self.commit(path) | release
            self.assertFalse(MODULE.select_module(self.repository, "common", event)[0], path)
            self.assertFalse(MODULE.select_module(self.repository, "common", event, t2_gate="common-sample")[0], path)
        mixed = self.commit("common/authorization/runtime.go") | release
        self.assertTrue(MODULE.select_module(self.repository, "common", mixed)[0])
        self.assertTrue(MODULE.select_module(self.repository, "common", mixed, t2_gate="common-sample")[0])

    def test_resource_tree_matrix_tracks_wrappers_and_both_revisions(self) -> None:
        picker = "common-frontend/basic/src/components/ResourceTreePicker.vue"
        owner = "sample/frontend/src/Selector.vue"
        self.write("other/frontend/package.json", '{"dependencies":{"common-frontend":"file:../../common-frontend"}}\n')
        self.write("console/frontend/package.json", '{"scripts":{"build":"vite build"}}\n')
        self.write(owner, "<ResourceTreeSelect />\n")
        self.base = self.commit(picker, "<template><div /></template>\n")["ADDP_CI_HEAD"]
        self.commit(owner, "<UnrelatedComponent />\n")
        event = self.commit(picker, "<template><section /></template>\n")
        for module, selected in (("sample", True), ("console", True), ("other", False)):
            self.assertEqual(selected, MODULE.select_module(self.repository, module, event, frontend=True)[0])
        mixed = self.commit("common-frontend/basic/src/components/Other.vue")
        self.assertTrue(MODULE.select_module(self.repository, "other", mixed, frontend=True)[0])

    def test_resource_tree_unregistered_shared_wrapper_keeps_shared_matrix(self) -> None:
        picker = "common-frontend/basic/src/components/ResourceTreePicker.vue"
        self.write("other/frontend/package.json", '{"dependencies":{"common-frontend":"file:../../common-frontend"}}\n')
        self.write("sample/frontend/src/Editor.vue", "<ExecutionParameterForm />\n")
        self.write("common-frontend/basic/src/components/ExternalWrapper.vue", "<resource-tree-picker />\n")
        self.base = self.commit(picker, "<template><div /></template>\n")["ADDP_CI_HEAD"]
        event = self.commit(picker, "<template><section /></template>\n")
        self.assertTrue(MODULE.select_module(self.repository, "other", event, frontend=True)[0])

    def test_release_limits_sdx_table_files_to_explicit_consumers(self) -> None:
        self.write("system/backend/go.mod", "module example.com/system\n")
        self.write("scripts/test/common-broad-gate.sh", "# ADDP_T2_INPUT_FILES=common/\n")
        self.base = self.commit(
            "scripts/test/common-direct-gate.sh",
            "# ADDP_T2_INPUT_FILES=common/engine/plugins/supermap_workflow/\n",
        )["ADDP_CI_HEAD"]
        self.commit("system/CLAUDE.md")
        event = self.commit("common/engine/plugins/supermap_workflow/table_session.go")
        output = self.repository / ".git" / "runtime-output"
        for invocation in (
            event,
            event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": self.base},
            event | {"ADDP_CI_EVENT": "schedule", "ADDP_CI_SCHEDULE_BASE": self.base},
        ):
            with self.subTest(event=invocation["ADDP_CI_EVENT"]):
                release = invocation | {"ADDP_CI_RELEASE_SELECTION": "true"}
                self.assertFalse(MODULE.select_module(self.repository, "system", release)[0])
                self.assertFalse(MODULE.select_module(self.repository, "common", release)[0])
                self.assertFalse(MODULE.select_module(self.repository, "common", release, t2_gate="common-broad")[0])
                self.assertTrue(MODULE.select_module(self.repository, "common", release, t2_gate="common-direct")[0])
                output.write_text("", encoding="utf-8")
                MODULE.load_changed_gate(self.repository).select_runtime_jobs(
                    self.repository, invocation | {"GITHUB_OUTPUT": str(output)},
                )
                self.assertIn("supermap_workflow=true\n", output.read_text(encoding="utf-8"))
        self.commit("common/engine/plugin/table_session.go")
        mixed = self.commit("system/backend/internal/iam/catalog.go") | {"ADDP_CI_RELEASE_SELECTION": "true"}
        self.assertTrue(MODULE.select_module(self.repository, "system", mixed)[0])
        self.assertTrue(MODULE.select_module(self.repository, "common", mixed, t2_gate="common-broad")[0])

    def test_audit_receiver_fixtures_keep_the_archive_and_direct_consumers(self):
        self.write("system/backend/go.mod", "module github.com/addp/system\n")
        for gate in ("system-iam-postgres", "system-cleanup", "system-audit-archive",
                     "common-redis", "common-redis-core", "common-mysql-data-protection"):
            script = f"scripts/test/{gate}-gate.sh"
            self.write(script, (SCRIPT.parents[2] / script).read_text())
        self.base = self.commit_files(self.repository)
        root = "system/backend/internal/auditarchive/"
        fixture = root + "testdata/start-audit-source.sh"
        self.write(fixture)
        self.write(root + "receiver_postgres_test.go")
        self.write("system/docs/tables/audit_logs表.md")
        event = self.commit("scripts/test/system-audit-archive-gate.sh",
                            (self.repository / "scripts/test/system-audit-archive-gate.sh").read_text() + "\n")

        def selected(env, owner, gate=None):
            return MODULE.select_module(self.repository, owner, env | {"ADDP_CI_RELEASE_SELECTION": "true"},
                                        t2_gate=gate, t2_execution_inputs=owner == "common" and bool(gate))[0]

        def check(env):
            self.assertTrue(selected(env, "system"))
            self.assertTrue(selected(env, "system", "system-audit-archive"))
            for gate in ("system-iam-postgres", "system-cleanup"):
                self.assertFalse(selected(env, "system", gate))
            for gate in (None, "common-redis", "common-redis-core"):
                self.assertFalse(selected(env, "common", gate))
            self.assertEqual([], MODULE.select_mysql_cases(self.repository, env))
            self.assertFalse(MODULE.select_module(self.repository, "system", env, frontend=True)[0])

        for env in (event, event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": self.base},
                    event | {"ADDP_CI_EVENT": "schedule", "ADDP_CI_SCHEDULE_BASE": self.base}):
            check(env)
        for env in ({"ADDP_CI_FORCE": "true"}, {"ADDP_CI_EVENT": "schedule"},
                    {"ADDP_CI_EVENT": "workflow_dispatch"}):
            self.assertTrue(selected(env, "system", "system-iam-postgres"))
            self.assertTrue(MODULE.select_mysql_cases(self.repository, env))

        mixed = self.commit(root + "receiver.go")
        self.assertTrue(selected(mixed, "system", "system-iam-postgres"))
        self.assertTrue(selected(mixed, "system", "system-cleanup"))
        self.assertTrue(selected(mixed, "common", "common-redis"))
        self.assertTrue(MODULE.select_mysql_cases(self.repository, mixed))
        self.assertTrue(MODULE.select_module(self.repository, "system", mixed, frontend=True)[0])
        for runner in ("system-iam-postgres", "common-extra"):
            self.write(f"scripts/test/{runner}-gate.sh", f"# ADDP_T2_INPUT_FILES={fixture}\n")
        self.base = self.commit_files(self.repository)
        direct = self.commit(fixture, "updated")
        self.assertTrue(selected(direct, "system", "system-iam-postgres"))
        self.assertTrue(selected(direct, "common"))

    def test_release_cleanup_uses_its_registered_inputs_without_selecting_all_system_jobs(self) -> None:
        self.commit("system/backend/go.mod", "module example.com/system\n")
        runner = "scripts/test/system-cleanup-gate.sh"
        source = (SCRIPT.parents[2] / runner).read_text()
        self.base = self.commit(runner, source)["ADDP_CI_HEAD"]
        observer = "scripts/test/transfer-continuous-events-online.py"
        event = self.commit(observer)
        self.assertTrue(MODULE.select_module(self.repository, "system", event)[0])
        for kind in ("pull_request", "push", "schedule"):
            env = event | {"ADDP_CI_RELEASE_SELECTION": "true", "ADDP_CI_EVENT": kind,
                           "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base}
            self.assertFalse(MODULE.select_module(self.repository, "system", env)[0])
            self.assertTrue(MODULE.select_module(self.repository, "system", env, t2_gate="system-cleanup")[0])
        self.base = event["ADDP_CI_HEAD"]
        script = self.commit(runner, source + "\n") | {"ADDP_CI_RELEASE_SELECTION": "true"}
        self.assertFalse(MODULE.select_module(self.repository, "system", script)[0])
        self.assertTrue(MODULE.select_module(self.repository, "system", script, t2_gate="system-cleanup")[0])
        self.base = script["ADDP_CI_HEAD"]
        migration = self.commit("system/backend/internal/migration/sql/cleanup.up.sql")
        for gate in (None, "system-cleanup"):
            self.assertTrue(MODULE.select_module(self.repository, "system",
                            migration | {"ADDP_CI_RELEASE_SELECTION": "true"}, t2_gate=gate)[0])
        shared = self.commit("scripts/test/system-other-gate.sh", f"# ADDP_T2_INPUT_FILES={observer}\n")
        self.base = shared["ADDP_CI_HEAD"]
        event = self.commit(observer, "shared") | {"ADDP_CI_RELEASE_SELECTION": "true"}
        self.assertTrue(MODULE.select_module(self.repository, "system", event)[0])

    def test_release_keeps_direct_and_mixed_manager_and_business_inputs(self) -> None:
        self.commit("manager/backend/go.mod", "module example.com/manager\n")
        self.commit("business/redis/go.mod", "module example.com/business\n")
        document = "manager/docs/数据预览与资源树实现规范.md"
        runner = "scripts/test/manager-direct-gate.sh"
        self.base = self.commit(runner, f"# ADDP_T2_INPUT_FILES={document}\n")["ADDP_CI_HEAD"]
        self.commit("manager/frontend/src/Preview.vue")
        event = self.commit(document) | {"ADDP_CI_RELEASE_SELECTION": "true"}
        self.assertTrue(MODULE.select_module(self.repository, "manager", event, t2_gate="manager-direct")[0])
        self.assertTrue(MODULE.select_module(self.repository, "manager", event)[0])
        self.base = self.commit(runner, "# ADDP_T2_INPUT_FILES=manager/backend/\n")["ADDP_CI_HEAD"]
        self.commit("manager/frontend/e2e/netcdf-preview.spec.js")
        self.commit(document, "new text")
        mixed = self.commit("business/trino/MySqlPlugin.java") | {"ADDP_CI_RELEASE_SELECTION": "true"}
        for owner in ("manager", "business"):
            self.assertFalse(MODULE.select_module(self.repository, owner, mixed)[0])
        self.commit("manager/docs/docs.go")
        mixed = self.commit("business/docker-compose.yml") | {"ADDP_CI_RELEASE_SELECTION": "true"}
        for owner in ("manager", "business"):
            self.assertTrue(MODULE.select_module(self.repository, owner, mixed)[0])

    def test_elasticsearch_execution_inputs_exclude_sibling_and_selector_changes(self) -> None:
        gate = "common-elasticsearch"
        file = MODULE.RELEASE_WORKFLOW
        source = (SCRIPT.parents[2] / file).read_text(encoding="utf-8")
        runner = f"scripts/test/{gate}-gate.sh"
        self.commit(runner, (SCRIPT.parents[2] / runner).read_text(encoding="utf-8"))
        service_binding = "          ADDP_CI_RELEASE_WORKFLOW_JOB: service-postgres\n"
        self.base = self.commit(file, source.replace(service_binding, ""))["ADDP_CI_HEAD"]

        def selected(event, case=None):
            return MODULE.select_module(self.repository, "common", event, t2_gate=gate,
                                        t2_case=case, t2_execution_inputs=True)[0]

        event = self.commit(file, source)
        event = self.commit("scripts/test/changed-gate.py", (self.repository / "scripts/test/changed-gate.py").read_text() + "\n")
        self.assertFalse(selected(event))
        self.assertFalse(selected(event, "platform-catalog"))
        self.assertFalse(selected(event, "platform-manager"))
        self.assertFalse(selected({"ADDP_CI_EVENT": "schedule", "ADDP_CI_HEAD": event["ADDP_CI_HEAD"],
                                   "ADDP_CI_SCHEDULE_BASE": self.base}))
        self.assertTrue(selected({"ADDP_CI_EVENT": "schedule"}))
        self.assertTrue(selected({"ADDP_CI_EVENT": "workflow_dispatch"}))
        self.assertTrue(selected({"ADDP_CI_FORCE": "true"}))
        for path in ("common/engine/plugins/elasticsearch/plugin.go", "manager/backend/internal/preview/document.go",
                     "manager/backend/internal/repository/index.go", "meta/backend/internal/scanruntime/reader.go",
                     "asset/backend/internal/search/index.go",
                     "engines/spark-workflow/spark_dependencies.py", "scripts/test/docker-compose.elasticsearch-t2.yml"):
            with self.subTest(path=path):
                self.base = self.head
                self.assertTrue(selected(self.commit(path)))

        self.base = self.head
        catalog = self.commit("catalog/backend/internal/repository/oceanbase/guard.sql")
        self.assertFalse(selected(catalog))
        self.assertTrue(selected(catalog, "platform-catalog"))
        self.assertFalse(selected(catalog, "platform-manager"))
        scheduled = {"ADDP_CI_EVENT": "schedule", "ADDP_CI_HEAD": catalog["ADDP_CI_HEAD"],
                     "ADDP_CI_SCHEDULE_BASE": self.base}
        self.assertFalse(selected(scheduled))
        self.assertTrue(selected(scheduled, "platform-catalog"))
        self.assertTrue(selected({"ADDP_CI_EVENT": "schedule"}, "platform-catalog"))

        self.base = catalog["ADDP_CI_HEAD"]
        self.commit("manager/backend/internal/worker/bounded_execution_supervisor.go")
        manager = self.commit("manager/backend/internal/service/search_candidate_index.go")
        for kind in ("pull_request", "push", "schedule"):
            env = manager | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base,
                             "ADDP_CI_RELEASE_SELECTION": "true"}
            with self.subTest(event=kind):
                self.assertTrue(selected(env, "platform-manager"))
                self.assertFalse(selected(env, "platform-catalog"))
                self.assertFalse(selected(env))
        mixed = self.commit("catalog/backend/internal/service/search.go")
        self.assertTrue(selected(mixed, "platform-manager"))
        self.assertTrue(selected(mixed, "platform-catalog"))
        self.assertFalse(selected(mixed))
        self.assertTrue(selected(self.commit("engines/spark-workflow/spark_dependencies.py", "update")))

        self.base = self.head
        for old, new in (("Elasticsearch 9.5.4 and distributed Spark contracts", "Elasticsearch changed"),
                         ("&& 2 || 0", "&& 1 || 0")):
            with self.subTest(config=old):
                self.assertTrue(selected(self.commit(file, source.replace(old, new, 1))))

    def test_iam_keeps_its_own_controls_and_skips_independent_execution_packages(self) -> None:
        gate = "system-iam-postgres"
        runner = f"scripts/test/{gate}-gate.sh"
        self.write("system/backend/go.mod", "module example.com/system\nrequire github.com/addp/common v0.0.0\n")
        self.write(runner, (SCRIPT.parents[2] / runner).read_text())
        selector = SCRIPT.read_text()
        workflow = (SCRIPT.parents[2] / MODULE.RELEASE_WORKFLOW).read_text()
        self.write(MODULE.MODULE_SELECTOR, selector)
        self.base = self.commit(MODULE.RELEASE_WORKFLOW, workflow)["ADDP_CI_HEAD"]

        def selected(env):
            return MODULE.select_module(self.repository, "system", env | {"ADDP_CI_RELEASE_SELECTION": "true"},
                                        t2_gate=gate)[0]

        # A sibling package list and selection step can change together.
        sibling = workflow.replace("Select TiDB provider", "Select affected TiDB provider")
        self.assertNotEqual(sibling, workflow)
        self.write(MODULE.RELEASE_WORKFLOW, sibling)
        changed = selector.replace('"common-tidb": {', '"common-tidb": {"common/other",')
        self.assertNotEqual(changed, selector)
        self.write(MODULE.MODULE_SELECTOR, changed)
        self.write("common/client/other_test.go")
        event = self.commit("system/backend/internal/service/cdc_metrics_identity_test.go")
        for env in (event, event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": self.base},
                    event | {"ADDP_CI_EVENT": "schedule", "ADDP_CI_SCHEDULE_BASE": self.base}):
            self.assertFalse(selected(env))
        for env in ({"ADDP_CI_EVENT": "workflow_dispatch"}, {"ADDP_CI_FORCE": "true"},
                    {"ADDP_CI_EVENT": "schedule"}):
            self.assertTrue(selected(env))

        for old, new in (("make test-system-iam-postgres", "make test-other"),
                         ("Select System IAM PostgreSQL gate", "Select changed IAM gate"),
                         ("steps.system.outputs.run", "steps.other.outputs.run"),
                         ("contents: read", "contents: write")):
            with self.subTest(change=old):
                self.assertTrue(selected(self.commit(MODULE.RELEASE_WORKFLOW, sibling.replace(old, new))))
        self.commit(MODULE.RELEASE_WORKFLOW, sibling)
        self.assertTrue(selected(self.commit(MODULE.MODULE_SELECTOR, changed.replace(
            "t2_execution_inputs: bool = False", "t2_execution_inputs: bool = True"))))
        self.commit(MODULE.MODULE_SELECTOR, changed)
        for path in ("common/authorization/grant.go", "system/backend/internal/migration/iam.go",
                     "system/backend/internal/service/cdc_metrics_identity.go", "system/backend/internal/api/iam_test.go",
                     "scripts/test/dev-platform-database-gate.sh", "scripts/test/system-iam-browser-login.mjs",
                     "scripts/infra/install-knowledge-execution-scope.sql", "scripts/test/knowledge-execution-scope.sql",
                     "scripts/infra/install-knowledge-git-sync.sql",
                     "scripts/infra/install-knowledge-git-history.sql", "scripts/test/knowledge-git-sync.sql",
                     "knowledge/backend/migrations/000011_git_refresh.sql", "knowledge/backend/schema.sql"):
            with self.subTest(path=path):
                self.assertTrue(selected(self.commit(path)))
                self.base = self.commit("docs/plan/notes.md", path)["ADDP_CI_HEAD"]

    def test_release_suites_use_own_contracts_and_preserve_explicit_full_runs(self) -> None:
        gate_paths = {
            "common-ftp": "business/ftp/admission.py",
            "common-iceberg-rest": "engines/duckdb/internal/duckdb/iceberg.go",
            "common-neo4j": "scripts/test/docker-compose.neo4j-t2.yml",
            "common-falkordb": "common/query/cypherread/query.go",
            "common-spark-federation": "scripts/test/docker-compose.spark-federation-t2.yml",
            "common-spark-table": "scripts/test/spark-table-publication-contract.py",
        }
        source = (SCRIPT.parents[2] / MODULE.RELEASE_WORKFLOW).read_text(encoding="utf-8")
        for gate in gate_paths:
            runner = f"scripts/test/{gate}-gate.sh"
            self.write(runner, (SCRIPT.parents[2] / runner).read_text(encoding="utf-8"))
        self.base = self.commit(MODULE.RELEASE_WORKFLOW, source)["ADDP_CI_HEAD"]
        head = self.commit("meta/backend/internal/service/scan_refresh_scope.go")
        sibling_change = source.replace("      - name: Select HDFS", "      - name: Select related HDFS")
        self.assertNotEqual(source, sibling_change)
        event = self.commit(MODULE.RELEASE_WORKFLOW, sibling_change)
        positive_base = event["ADDP_CI_HEAD"]
        for gate, direct_input in gate_paths.items():
            with self.subTest(gate=gate):
                def select(environment):
                    return MODULE.select_module(self.repository, "common", environment,
                                                t2_gate=gate, t2_execution_inputs=True)[0]

                self.assertFalse(select(head))
                self.assertFalse(select(event))
                self.assertFalse(select({"ADDP_CI_EVENT": "schedule", "ADDP_CI_HEAD": event["ADDP_CI_HEAD"],
                                         "ADDP_CI_SCHEDULE_BASE": self.base}))
                self.assertTrue(select({"ADDP_CI_EVENT": "schedule"}))
                self.assertTrue(select({"ADDP_CI_EVENT": "workflow_dispatch"}))
                self.assertTrue(select({"ADDP_CI_FORCE": "true"}))
                positive = self.commit(direct_input) | {"ADDP_CI_PR_BASE": positive_base}
                self.assertTrue(select(positive))
                positive_base = positive["ADDP_CI_HEAD"]

    def test_frontend_wrapper_preserves_go_and_cdc_consumers(self):
        self.write(MODULE.MODULE_SELECTOR, SCRIPT.read_text())
        changed = MODULE.load_changed_gate(self.repository)
        output = self.repository / ".git" / "job-scopes"
        shell = "test-%-frontend: SHELL := /bin/bash scripts/utils/node-runtime.sh --frontend\n"
        base = ("test-go:\n\t@go test ./...\n\ntest-transfer-cdc-source-guard:\n\t@javac Receiver.java\n")
        self.base = self.commit("Makefile", base)["ADDP_CI_HEAD"]
        self.commit("scripts/dev/node-dependencies.sh")
        event = self.commit("Makefile", base + shell)

        def check(event, go, cdc):
            output.write_text("")
            changed.select_go_workspace(self.repository, event | {"GITHUB_OUTPUT": str(output)})
            self.assertEqual(output.read_text().splitlines(), [f"go={go}", f"cdc={cdc}"])

        for kind in ("pull_request", "push", "schedule"):
            check(event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base,
                           "ADDP_CI_SCHEDULE_BASE": self.base}, "false", "false")
        check(event | {"ADDP_CI_EVENT": "schedule"}, "true", "true")
        check(self.commit("Makefile", base + shell + "SHELL := /bin/sh\n"), "true", "true")
        check(self.commit("Makefile", base + shell.replace("test-%-frontend", "test-%")), "true", "true")
        self.commit("Makefile", base + shell)
        check(self.commit("transfer/connect/test/SourceLeaseProbe.java"), "false", "true")
        check(self.commit("sample/backend/service.go"), "true", "true")
        self.base = self.commit("sample/backend/fixture_test.go", 'const input = "start.sh"')["ADDP_CI_HEAD"]
        check(self.commit("scripts/dev/start.sh"), "true", "false")
        self.base = self.head
        check(self.commit("scripts/dev/new-build-step.sh"), "true", "false")
        for extra in ("test-go: test-other-frontend", "test-go:\n\t@$(MAKE) test-sql-pool-online-runner"):
            dependency = base.replace("test-go:", extra)
            self.base = self.commit("Makefile", dependency)["ADDP_CI_HEAD"]
            check(self.commit("Makefile", dependency + shell), "true", "true")

    def test_direct_execution_ignores_only_isolated_frontend_make_commands(self):
        gate = "common-spark-table"
        target = f"test-{gate}"
        script = f"scripts/test/{gate}-gate.sh"
        self.write(script, (SCRIPT.parents[2] / script).read_text())
        command = "cd console/frontend && npm exec -- playwright test e2e/online/pool.spec.js --list"
        shell = "test-%-frontend: SHELL := /bin/bash scripts/utils/node-runtime.sh --frontend\n"
        base = (f"{target}:\n\t@bash {script}\n\n"
                f"test-sql-pool-online-runner: check-node-runtime\n\t@{command}\n\n"
                "test-other-frontend: check-node-runtime\n\t@npm test\n")
        self.base = self.commit("Makefile", base)["ADDP_CI_HEAD"]
        wrapped = base.replace(command, f"bash scripts/utils/node-runtime.sh --frontend -c '{command}'")
        after = wrapped + "# Frontend only\n" + shell

        def selected(event):
            return MODULE.select_module(self.repository, "common", event, t2_gate=gate, t2_execution_inputs=True)[0]

        event = self.commit("Makefile", after)
        for kind in ("pull_request", "push", "schedule"):
            self.assertFalse(selected(self.prepare_release(event | {
                "ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base,
            })))
        self.assertTrue(MODULE.select_module(self.repository, "other", event, frontend=True)[0])
        self.assertTrue(selected(event | {"ADDP_CI_FORCE": "true"}))
        self.assertTrue(selected({"ADDP_CI_EVENT": "workflow_dispatch"}))
        for unsafe in (after + "SHELL := /bin/bash\n", after.replace("test-%-frontend:", "test-%:"),
                       after.replace(script, script + " --other"), after.replace("--list", "--changed"),
                       after.replace(shell, shell.rstrip() + " $(shell echo side-effect)\n"),
                       after.replace("check-node-runtime", "test-extra")):
            with self.subTest(edit=unsafe):
                self.assertTrue(selected(self.commit("Makefile", unsafe)))
        self.assertFalse(selected(self.commit("Makefile", wrapped)))
        self.assertTrue(selected(self.commit("engines/spark-workflow/spark_dependencies.py")))
        self.assertTrue(selected(self.commit(script, "# ADDP_T2_INPUT_FILES=Makefile\n")))

    def test_hdfs_execution_selects_its_declared_publication_and_format_inputs(self) -> None:
        gate = "common-hdfs"
        runner = f"scripts/test/{gate}-gate.sh"
        self.base = self.commit(runner, (SCRIPT.parents[2] / runner).read_text(encoding="utf-8"))["ADDP_CI_HEAD"]

        def selected(event):
            return MODULE.select_module(self.repository, "common", event, t2_gate=gate, t2_execution_inputs=True)[0]

        self.write("common/engine/plugins/geoserver/plugin.go")
        self.write("service/backend/internal/geoserver/publication.go")
        self.assertFalse(selected(self.commit("common/format/plugins/fbx/plugin.go")))
        for path in ("common/engine/plugins/hdfs/client.go", "business/hdfs/init.py",
                     "common/format/provider_registry.go", "common/format/plugins/csv/reader.go",
                     "common/format/plugins/json/reader.go", "common/format/plugins/parquet/reader.go",
                     "engines/spark-workflow/storage_adapters.py", "scripts/infra/minio-observation/policy.json",
                     "scripts/test/docker-compose.hdfs-t2.yml", "scripts/test/hdfs-spark-contract.py"):
            with self.subTest(path=path):
                self.base = self.head
                self.assertTrue(selected(self.commit(path)))

    def test_business_fixture_selects_only_its_storage_consumers(self):
        redis = {"business-redis", "monitor-redis-source"}
        minio = {"monitor-minio-observation"}
        gates = redis | minio
        self.commit("monitor/backend/go.mod", "module example.com/monitor\n")
        for gate in sorted(gates):
            path = f"scripts/test/{gate}-gate.sh"
            base = self.commit(path, (SCRIPT.parents[2] / path).read_text())["ADDP_CI_HEAD"]

        def selected(env):
            selection = self.prepare_release(env)
            return {gate for gate in gates if MODULE.select_module(
                self.repository, gate.split("-")[0], selection,
                t2_gate=gate, t2_execution_inputs=gate in redis)[0]}

        self.push("business/scripts/online-raster-profile-curvature-fixture.py")
        head = self.push("engines/geopython-workflow/test_online_profile_curvature_fixture.py")["ADDP_CI_HEAD"]
        for event in ("pull_request", "push", "schedule"):
            env = {"ADDP_CI_EVENT": event, "ADDP_CI_HEAD": head, "ADDP_CI_PR_BASE": base,
                   "ADDP_CI_BEFORE": base, "ADDP_CI_SCHEDULE_BASE": base}
            self.assertEqual(selected(env), set())
            self.assertEqual(selected(env | {"ADDP_CI_FORCE": "true"}), gates)
        self.assertEqual(selected({"ADDP_CI_EVENT": "schedule"}), gates)
        for path, expected in (
            ("business/redis/init.sh", redis), ("business/minio/init.sh", minio),
            ("business/scripts/start.sh", gates), ("business/scripts/ports.sh", gates),
            ("business/docker-compose.yml", gates), ("business/.env.example", gates),
            ("scripts/test/business-redis-contract.py", {"business-redis"}),
        ):
            with self.subTest(path=path):
                change = self.push(path)
                self.assertEqual(selected(change), expected)
        self.assertEqual(selected(change | {"ADDP_CI_BEFORE": base}), gates)

    def test_monitor_redis_gate_uses_its_own_fixture_and_compilation_inputs(self) -> None:
        gate = "monitor-redis-source"
        self.commit("monitor/backend/go.mod", "module github.com/addp/monitor\n")
        runner = f"scripts/test/{gate}-gate.sh"
        self.base = self.commit(runner, (SCRIPT.parents[2] / runner).read_text(encoding="utf-8"))["ADDP_CI_HEAD"]

        def selected(event):
            return MODULE.select_module(self.repository, "monitor", event, t2_gate=gate, t2_execution_inputs=True)[0]

        self.commit("common/format/plugins/netcdf/plugin.go")
        unrelated = self.commit("business/trino/README.md")
        self.assertFalse(selected(unrelated))
        self.assertFalse(selected({"ADDP_CI_EVENT": "schedule", "ADDP_CI_HEAD": unrelated["ADDP_CI_HEAD"],
                                   "ADDP_CI_SCHEDULE_BASE": self.base}))
        self.assertTrue(selected({"ADDP_CI_EVENT": "schedule"}))
        self.assertTrue(selected({"ADDP_CI_FORCE": "true"}))
        for path in ("monitor/backend/internal/metricsdiscovery/source.go", "common/query/plan/plan.go",
                     "scripts/test/docker-compose.redis-t2.yml", "scripts/test/redis-metrics-lifecycle-probe.py"):
            with self.subTest(path=path):
                self.base = self.head
                self.assertTrue(selected(self.commit(path)))

    def test_tidb_and_mongodb_select_only_their_suite_inputs(self) -> None:
        tidb, mongo = "common-tidb", "manager-mongodb-security"
        gates = {tidb, mongo}
        self.write("manager/backend/go.mod", "module example.com/manager\n")
        for gate in sorted(gates):
            path = f"scripts/test/{gate}-gate.sh"
            self.write(path, (SCRIPT.parents[2] / path).read_text())
        path = MODULE.RELEASE_WORKFLOW
        workflow = (SCRIPT.parents[2] / path).read_text()
        self.base = self.commit(path, workflow)["ADDP_CI_HEAD"]

        def selected(env):
            selection = self.prepare_release(env)
            return {gate for gate in gates if MODULE.select_module(
                self.repository, gate.split("-")[0], selection,
                t2_gate=gate, t2_execution_inputs=True,
            )[0]}

        for name, expected in (
            ("develop/backend/internal/service/federated_query_service.go", set()),
            ("scripts/test/iceberg-table-seed.py", set()),
            ("scripts/test/polaris-catalog.py", set()),
            ("common/engine/plugins/iceberg/reader_test.go", set()),
            ("manager/frontend/src/Preview.vue", set()),
            ("scripts/test/docker-compose.tidb-t2.yml", {tidb}),
            ("business/scripts/online-tidb-consumer-fixture.sh", {tidb}),
            ("common/engine/plugins/tidb/integration_test.go", {tidb}),
            ("transfer/backend/internal/executor/tidb_watermark_integration_test.go", {tidb}),
            ("model/backend/internal/service/metric_plan_tidb_integration_test.go", {tidb}),
            ("meta/backend/internal/scanadapter/tidb_authorization_facts_integration_test.go", {tidb}),
            ("service/backend/internal/service/query_analytical_tidb_test.go", {tidb}),
            ("manager/backend/internal/api/preview_protection_mongodb_integration_test.go", {mongo}),
            ("common/engine/plugins/mongodb/nosql_test.go", {mongo}),
            ("transfer/backend/internal/protection/gate_mongodb_integration_test.go", {mongo}),
            ("transfer/backend/internal/service/execution_engine_service_test.go", {mongo}),
            ("common/dataprotection/policy.go", gates),
            ("transfer/backend/go.sum", gates),
        ):
            event = self.push(name)
            with self.subTest(path=name):
                self.assertEqual(expected, selected(event))
                self.assertEqual(expected, selected(event | {"ADDP_CI_EVENT": "schedule",
                                                             "ADDP_CI_SCHEDULE_BASE": event["ADDP_CI_BEFORE"]}))
        self.assertEqual(gates, selected(event | {"ADDP_CI_EVENT": "workflow_dispatch"}))
        self.assertEqual(gates, selected(event | {"ADDP_CI_EVENT": "schedule"}))
        self.base = event["ADDP_CI_HEAD"]
        self.commit("scripts/test/iceberg-table-read-online.py")
        mixed = self.commit("manager/backend/internal/api/preview.go")
        self.assertEqual({mongo}, selected(mixed))
        self.base = mixed["ADDP_CI_HEAD"]
        self.assertEqual({tidb}, selected(self.commit(path, workflow.replace("Run Common TiDB gate", "Run TiDB"))))

    def test_mysql_and_rustfs_select_execution_inputs_without_module_fanout(self) -> None:
        mysql = "common-mysql-data-protection"
        rustfs = "common-rustfs"
        for name in (mysql, rustfs):
            script = f"scripts/test/{name}-gate.sh"
            self.write(script, (SCRIPT.parents[2] / script).read_text())
        workflow = (SCRIPT.parents[2] / MODULE.RELEASE_WORKFLOW).read_text()
        self.base = self.commit(MODULE.RELEASE_WORKFLOW, workflow)["ADDP_CI_HEAD"]

        def selected(env):
            env = env | {"ADDP_CI_RELEASE_SELECTION": "true"}
            result = {mysql} if MODULE.select_mysql_cases(self.repository, env) else set()
            if MODULE.select_module(self.repository, "common", env, t2_gate=rustfs, t2_execution_inputs=True)[0]:
                result.add(rustfs)
            return result

        for path in ("scripts/test/transfer-continuous-events-online.py", "manager/docs/preview.md",
                     "manager/frontend/src/Preview.vue", "business/trino/Dockerfile",
                     "develop/backend/internal/trino/coordinator.go", "system/backend/cmd/online-test-fixture/main.go"):
            event = self.commit(path)
        self.assertEqual(set(), selected(event))
        self.assertEqual(set(), selected(event | {"ADDP_CI_EVENT": "schedule", "ADDP_CI_SCHEDULE_BASE": self.base}))
        self.assertEqual({mysql}, selected(self.commit("develop/backend/internal/protection/gate.go")))
        self.assertEqual({mysql, rustfs}, selected(self.commit("manager/backend/internal/preview/rustfs_integration_test.go")))
        for path, expected in (
            ("system/backend/internal/api/cdc_source_replication_test.go", {mysql}),
            ("manager/backend/internal/preview/rustfs_provider_test.go", {rustfs}),
            ("common/engine/plugins/rustfs/client_test.go", {rustfs}),
            ("common/infra/objectstore/bootstrap/area_test.go", {rustfs}),
            ("common/engine/plugins/mysql/fixture_test.go", {mysql}),
            ("common/exportartifact/session_test.go", {mysql, rustfs}),
            ("common/engine/plugin/http_runtime_test.go", set()),
            ("common/client/system_preview_read_test.go", set()),
            ("common/authorization/cmd/manifest/main.go", set()),
            ("common/cmd/runtime-log/observe.go", set()),
            ("manager/backend/internal/preview/worker.go", {mysql, rustfs}),
            ("model/backend/internal/service/metric_plan_mysql_integration_test.go", {mysql}),
            ("scripts/test/model-mysql-gate.sh", {mysql}),
            ("scripts/test/mysql-meta-install-contract.sh", {mysql}),
            ("security/backend/internal/repository/runtime.go", {mysql}),
            ("service/backend/internal/protection/gate.go", {mysql}),
            ("scripts/infra/rustfs-platform.yml", {rustfs}),
            ("scripts/infra/ports.sh", {rustfs}),
            ("business/.env.example", {rustfs}),
            ("common-python/tests/notebook_storage_probe.py", {rustfs}),
            ("standard/backend/internal/service/document_service.go", {rustfs}),
            ("common/go.sum", {mysql, rustfs}),
            ("system/backend/internal/migration/mysql_iam/schema.sql", {mysql, rustfs}),
            ("meta/backend/internal/scanruntime/scan.go", {mysql, rustfs}),
            ("transfer/backend/internal/planner/plan.go", {mysql, rustfs}),
        ):
            with self.subTest(path=path):
                self.assertEqual(expected, selected(self.push(path)))
        self.commit("Makefile", "test-model-mysql:\n\t@bash scripts/test/model-mysql-gate.sh\n")
        model = self.push("Makefile", "test-model-mysql:\n\t@bash scripts/test/model-new-gate.sh\n")
        self.assertEqual({mysql}, selected(model))
        self.assertEqual(["model-mysql"], MODULE.select_mysql_cases(self.repository, model))
        self.base = model["ADDP_CI_HEAD"]
        for marker, expected in (
            ("- name: Run RustFS gate", {rustfs}),
            ("- name: Run Model MySQL metric gate", {mysql}),
            ("- name: Select MySQL protection and Model metric inputs", {mysql}),
            ("- name: Select Redis core cache inputs", set()),
            ("  contents: read", {mysql, rustfs}),
        ):
            with self.subTest(marker=marker):
                self.assertIn(marker, workflow)
                replacement = "  contents: write" if marker == "  contents: read" else marker + " changed"
                event = self.commit(MODULE.RELEASE_WORKFLOW, workflow.replace(marker, replacement, 1))
                self.assertEqual(expected, selected(event))
        for env in ({"ADDP_CI_EVENT": "schedule"}, {"ADDP_CI_EVENT": "workflow_dispatch"}, {"ADDP_CI_FORCE": "true"}):
            self.assertEqual({mysql, rustfs}, selected(env))

    def test_mysql_projection_store_keeps_direct_cases_and_combines_other_inputs(self):
        script = "scripts/test/common-mysql-data-protection-gate.sh"
        self.write(script, (SCRIPT.parents[2] / script).read_text())
        store = "common/dataprotection/projectionstore/read_registry.go"
        reference = 'import "github.com/addp/common/dataprotection/projectionstore"\n'
        self.write("common/dataprotection/conformance/query_output.go", reference)
        self.write("manager/backend/internal/repository/database.go", reference)
        self.write("system/backend/cmd/online-test-fixture/protection_readiness.go", reference)
        self.base = self.commit("common/engine/plugins/mysql/query_output_rewrite_integration_test.go",
                                'import "github.com/addp/common/dataprotection/conformance"\n')["ADDP_CI_HEAD"]
        cases = {"platform-execution", "platform-manager-storage", "platform-projection-store", "data-protection"}
        all_cases = set(MODULE.MYSQL_TEST_PACKAGES)
        event = self.commit(store, "package projectionstore\n")
        for env in (event, event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": self.base},
                    event | {"ADDP_CI_EVENT": "schedule", "ADDP_CI_SCHEDULE_BASE": self.base}):
            self.assertEqual(cases, set(MODULE.select_mysql_cases(self.repository, env)))
        self.assertEqual(all_cases, set(MODULE.select_mysql_cases(
            self.repository, event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": "0" * 40})))
        self.write("manager/backend/internal/protection/read_boundary.go")
        self.write("service/backend/internal/protection/gate.go")
        event = self.commit("develop/frontend/src/WorkflowEditor.vue")
        self.assertEqual(cases, set(MODULE.select_mysql_cases(self.repository, event)))
        event = self.commit("scripts/test/mysql-source-grant-boundary.sh")
        self.assertEqual(cases | {"platform-source-grant-boundary"}, set(MODULE.select_mysql_cases(self.repository, event)))
        for path in ("common/schema/shared.go", "common/dataprotection/projectionstore/schema.sql"):
            self.assertEqual(all_cases, set(MODULE.select_mysql_cases(self.repository, self.push(path))))
        consumer = "system/backend/internal/service/reader.go"
        for imported in ("common/dataprotection/projectionstore", "common/dataprotection/conformance", "manager/pkg"):
            self.write(consumer, f'import "github.com/addp/{imported}"\n')
            event = self.push(store, f"package projectionstore // {imported}\n")
            self.assertEqual(all_cases, set(MODULE.select_mysql_cases(self.repository, event)))
            (self.repository / consumer).unlink()
            self.assertEqual(all_cases, set(MODULE.select_mysql_cases(self.repository, self.push(store))))

    def test_mysql_plugin_inputs_follow_both_trees(self):
        script = "scripts/test/common-mysql-data-protection-gate.sh"
        self.write(script, (SCRIPT.parents[2] / script).read_text())
        independent = {"platform-inference-install", "platform-projection-store",
                       "platform-cleanup-results", "platform-database"}
        roots = {"inference/backend/cmd/server"}.union(*(MODULE.MYSQL_TEST_PACKAGES[k] for k in independent))
        for root in roots:
            self.write(root + "/entry.go", 'import "github.com/addp/common/client"\n')
        plugin = "common/engine/plugins/shared/mysql_compatible_query_read_set.go"
        self.write("common/client/client.go", 'import "github.com/addp/common/engine/plugin"\n')
        self.base = self.commit(plugin, "package shared")["ADDP_CI_HEAD"]
        self.write("system/backend/internal/config/config.go")
        self.write("common/engine/plugins/doris/plugin.go")
        self.write("common/engine/plugins/starrocks/plugin.go")
        event = self.commit(plugin, "package shared // session")
        full = set(MODULE.MYSQL_TEST_PACKAGES)
        for env in (event, event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": self.base},
                    event | {"ADDP_CI_EVENT": "schedule", "ADDP_CI_SCHEDULE_BASE": self.base}):
            self.assertEqual(full - independent, set(MODULE.select_mysql_cases(self.repository, env)))
        for extra in ({"ADDP_CI_EVENT": "schedule"}, {"ADDP_CI_FORCE": "true"},
                      {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": "0" * 40}):
            self.assertEqual(full, set(MODULE.select_mysql_cases(self.repository, event | extra)))
        self.write("common/cleanup/result_mysql_test.go")
        mixed = self.commit("inference/backend/internal/repository/db.go")
        self.assertEqual(full - {"platform-projection-store", "platform-database"},
                         set(MODULE.select_mysql_cases(self.repository, mixed)))
        self.assertEqual(full, set(MODULE.select_mysql_cases(self.repository, self.commit("common/schema/table.go"))))
        # An indirect import can be added or removed outside the plugin diff.
        bridge = "common/client/client.go"
        self.base = self.head
        self.write(bridge, 'import _ "github.com/addp/common/engine/plugins/builtin/all"\n')
        with_import = self.commit(plugin, "package shared // new")
        self.assertEqual(full, set(MODULE.select_mysql_cases(self.repository, with_import)))
        self.base = self.head
        self.assertEqual(full, set(MODULE.select_mysql_cases(self.repository, self.commit(plugin, "package shared"))))
        self.write(bridge, 'import "github.com/addp/common/engine/plugin"\n')
        self.base = self.commit_files(self.repository)
        self.write("common/cleanup/special_test.go", 'import "github.com/addp/common/engine/plugins/shared"\n')
        self.base = self.commit_files(self.repository)
        self.assertEqual(full, set(MODULE.select_mysql_cases(self.repository, self.commit(plugin, "package shared // test"))))

    def test_mysql_selector_body_is_private_to_its_command(self):
        source = SCRIPT.read_text()
        self.base = self.commit(MODULE.MODULE_SELECTOR, source)["ADDP_CI_HEAD"]
        updated = source.replace('gate = "common-mysql-data-protection"', 'gate = "common-other"', 1)
        self.assertNotEqual(source, updated)
        event = self.commit(MODULE.MODULE_SELECTOR, updated)
        self.assertFalse(MODULE.select_module(self.repository, "other", event, frontend=True)[0])
        gate = MODULE.load_changed_gate(self.repository)
        self.assertTrue(gate.selector_checks_only(self.repository, self.base, self.head, [MODULE.MODULE_SELECTOR]))
        for mutation in (updated + "\ndef other(): return select_mysql_cases\n",
                         updated.replace("if args.mysql_cases:", "if not args.mysql_cases:"),
                         updated.replace("def suite_input(", "def changed_suite_input(")):
            self.commit(MODULE.MODULE_SELECTOR, mutation)
            self.assertFalse(MODULE.scoped_selector_unchanged(
                self.repository, self.base, self.head, MODULE.MODULE_SELECTOR, consumer="frontend"))

    def test_mysql_step_selection_and_full_events(self) -> None:
        script = "scripts/test/common-mysql-data-protection-gate.sh"
        self.base = self.commit(script, (SCRIPT.parents[2] / script).read_text())["ADDP_CI_HEAD"]
        for path, expected in (
            ("system/backend/internal/api/cdc_source_replication_test.go", {"platform-system-install"}),
            ("common/execution/retention_test.go", {"platform-execution"}),
            ("common/schema/schema_test.go", {"platform-execution", "platform-database"}),
            ("system/backend/internal/engineaccess/grant_test.go",
             {"platform-system-request", "platform-source-grant-boundary"}),
            ("scripts/test/mysql-system-startup.py", {"platform-system-install"}),
            ("scripts/test/mysql-source-grant-boundary.sh", {"platform-source-grant-boundary"}),
            ("scripts/test/model-mysql-gate.sh", {"model-mysql"}),
            ("meta/backend/internal/service/meta.go", {"platform-meta-scan"}),
            ("common/domainreference/reference_test.go", {"platform-database"}),
            ("common/dataprotection/projectionstore/store_test.go", {"platform-projection-store"}),
            ("common/cleanup/result_mysql_test.go", {"platform-cleanup-results"}),
            ("common/exportartifact/session_test.go", {"platform-export-store"}),
            ("model/backend/internal/service/metric_test.go", {"model-mysql"}),
            ("develop/backend/internal/protection/gate.go", {"data-protection"}),
            ("scripts/test/mysql-manager-install-contract.sh", {"platform-execution"}),
            ("inference/backend/internal/repository/db.go", {"platform-inference-install"}),
            ("docker-compose.infra.yml", {"platform-manager-storage"}),
            ("common/go.sum", set(MODULE.MYSQL_TEST_PACKAGES)),
        ):
            with self.subTest(path=path):
                event = self.push(path)
                self.assertEqual(expected, set(MODULE.select_mysql_cases(self.repository, event)))
        self.base = event["ADDP_CI_HEAD"]
        self.commit("common/client/reader_test.go")
        self.commit("common/cleanup/cleanup_test.go")
        event = self.commit("scripts/test/mysql-source-grant-boundary.sh", "updated")
        for env in (event, event | {"ADDP_CI_EVENT": "schedule", "ADDP_CI_SCHEDULE_BASE": self.base}):
            self.assertEqual({"platform-cleanup-results", "platform-source-grant-boundary"},
                             set(MODULE.select_mysql_cases(self.repository, env)))
        declared = [line.split("[", 1)[1].split("]", 1)[0] for line in (self.repository / script).read_text().splitlines()
                    if line.startswith("# ADDP_T2_CASE_INPUT_FILES[")]
        for env in ({"ADDP_CI_EVENT": "schedule"}, {"ADDP_CI_EVENT": "workflow_dispatch"}, {"ADDP_CI_FORCE": "true"}):
            self.assertCountEqual(declared, MODULE.select_mysql_cases(self.repository, env))
        with self.assertRaises(MODULE.SelectionError):
            MODULE.select_mysql_cases(self.repository, event | {"ADDP_CI_PR_BASE": ""})

    def test_redis_gates_track_execution_inputs(self) -> None:
        selectors = {
            "redis_keys": ("common-redis", None),
            "redis_core": ("common-redis-core", None),
        }
        for gate in {gate for gate, _ in selectors.values()}:
            runner = f"scripts/test/{gate}-gate.sh"
            self.base = self.commit(runner, (SCRIPT.parents[2] / runner).read_text(encoding="utf-8"))["ADDP_CI_HEAD"]

        def selected(event):
            return {name for name, (gate, case) in selectors.items()
                    if MODULE.select_module(self.repository, "common", event, t2_gate=gate,
                                            t2_case=case, t2_execution_inputs=True)[0]}

        for path, expected in (
            ("develop/backend/internal/trino/coordinator.go", set()),
            ("system/backend/cmd/online-test-fixture/main.go", set()),
            ("meta/backend/internal/service/resource_tree_visibility.go", {"redis_core"}),
            ("meta/backend/internal/service/resource_tree_expanded_batches_test.go", {"redis_core"}),
            ("meta/backend/internal/scanruntime/redis_test.go", set(selectors)),
            ("meta/backend/internal/scanadapter/adapter.go", set(selectors)),
            ("meta/backend/internal/metatest/fixtures.go", set(selectors)),
            ("meta/backend/migrations/install.sql", set(selectors)),
            ("scripts/test/redis-core-identity.patch", {"redis_core"}),
            ("scripts/test/docker-compose.redis-t2.yml", {"redis_keys", "redis_core"}),
            ("system/backend/internal/middleware/auth.go", set(selectors)),
            ("common/format/plugins/netcdf/plugin.go", set(selectors)),
        ):
            with self.subTest(path=path):
                self.assertEqual(expected, selected(self.commit(path)))
                self.base = self.head
        for event in ({"ADDP_CI_EVENT": "schedule"}, {"ADDP_CI_EVENT": "workflow_dispatch"}, {"ADDP_CI_FORCE": "true"}):
            self.assertEqual(set(selectors), selected(event))

    def test_path_selector_rejects_a_failed_diff_without_recording_skip(self) -> None:
        environment = self.commit("docs/说明.md") | {"ADDP_CI_PR_BASE": "missing-base"}
        output = self.repository / "selection-output"
        result = subprocess.run(
            ["bash", str(SCRIPT.with_name("select-gate-by-paths.sh")), "CLI product", "common-python/*"],
            cwd=self.repository, env={**os.environ, **environment, "GITHUB_OUTPUT": str(output)},
            capture_output=True, text=True,
        )
        self.assertNotEqual(0, result.returncode)
        self.assertIn("missing-base", result.stderr)
        self.assertFalse(output.exists())

    def test_path_selector_matches_unicode_paths_and_both_sides_of_a_rename(self) -> None:
        environment = self.commit("common-python/测试\nfixture.py")
        self.base = environment["ADDP_CI_HEAD"]
        (self.repository / "docs").mkdir()
        subprocess.run(["git", "mv", "common-python/测试\nfixture.py", "docs/旧输入.md"],
                       cwd=self.repository, check=True)
        renamed = self.commit("docs/说明.md")
        output = self.repository / "selection-output"
        for event in (environment, renamed):
            with self.subTest(head=event["ADDP_CI_HEAD"]):
                output.write_text("", encoding="utf-8")
                subprocess.run(
                    ["bash", str(SCRIPT.with_name("select-gate-by-paths.sh")), "CLI product", "common-python/*"],
                    cwd=self.repository, env={**os.environ, **event, "GITHUB_OUTPUT": str(output)},
                    capture_output=True, text=True, check=True,
                )
                self.assertEqual("run=true\n", output.read_text(encoding="utf-8"))

    def selected_platform_python(self, env):
        return {name for name in MODULE.PLATFORM_PYTHON_JOBS if MODULE.select_module(
            self.repository, name, env | {"ADDP_CI_BACKEND_SELECTION": str(name != "common-python").lower()},
        )[0]}

    def assert_python_control_isolated(self, event):
        for kind in ("pull_request", "push", "schedule"):
            with self.subTest(kind=kind):
                env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": self.base, "ADDP_CI_SCHEDULE_BASE": self.base}
                self.assertEqual(set(), self.selected_platform_python(env))
        unbased = event | {"ADDP_CI_EVENT": "schedule"}
        self.assertEqual(set(MODULE.PLATFORM_PYTHON_JOBS), self.selected_platform_python(unbased))
        self.assertEqual({"copilot"}, self.selected_platform_python(self.commit("copilot/backend/worker.py")))
        previous = self.head
        knowledge = self.commit("knowledge/backend/flow.py") | {"ADDP_CI_PR_BASE": previous}
        self.assertEqual({"knowledge"}, self.selected_platform_python(knowledge))

    def test_platform_python_ignores_shell_path_output_but_keeps_shared_inputs(self):
        self.commit("common-python/pyproject.toml", "[project]\nname='common-python'\n")
        self.commit("knowledge/backend/requirements.txt", "PyYAML\n")
        self.base = self.commit("copilot/backend/requirements.txt", "PyYAML\n")["ADDP_CI_HEAD"]
        source = (self.repository / MODULE.CHANGE_SELECTOR).read_text()
        cli = source.replace("if args.runtime_paths:", "if args.runtime_paths:\n            print('paths')")
        self.commit("scripts/ci/check-build-registration.py")
        event = self.commit(MODULE.CHANGE_SELECTOR, cli)

        self.assert_python_control_isolated(event)
        shared = cli.replace("if standalone_package_only(repository, files, base, head):",
                             "if files and standalone_package_only(repository, files, base, head):")
        self.assertNotEqual(cli, shared)
        self.assertEqual(set(MODULE.PLATFORM_PYTHON_JOBS), self.selected_platform_python(self.commit(MODULE.CHANGE_SELECTOR, shared)))

    def test_platform_python_ignores_image_evidence_only(self):
        self.commit("common-python/pyproject.toml", "[project]\nname='common-python'\n")
        self.commit("knowledge/backend/requirements.txt", "PyYAML\n")
        self.commit("copilot/backend/requirements.txt", "PyYAML\n")
        image = "scripts/ci/select-image-services.py"
        original = (SCRIPT.parents[2] / image).read_text()
        self.base = self.commit(image, original)["ADDP_CI_HEAD"]
        updated = original.replace('names = [*RUNTIME_SUITES,', 'names = [*RUNTIME_SUITES, "extra-job",', 1)
        self.assertNotEqual(updated, original)
        self.commit("scripts/ci/select-image-services_test.py")
        event = self.commit(image, updated)

        self.assert_python_control_isolated(event)
        for edit in (updated.replace("if args.image_control_scope:", "if not args.image_control_scope:"),
                     updated.replace("return registrations", "return []", 1), updated + "\ninvalid !"):
            self.assertEqual(set(MODULE.PLATFORM_PYTHON_JOBS), self.selected_platform_python(self.commit(image, edit)))

    def test_platform_python_filter_only_affects_module_selection(self):
        source = SCRIPT.read_text()
        self.base = self.commit(MODULE.MODULE_SELECTOR, source)["ADDP_CI_HEAD"]
        before, guard, body = source.partition(
            "if not (frontend or release_selection or t2_gate) and module_name in PLATFORM_PYTHON_JOBS:")
        event = self.commit(MODULE.MODULE_SELECTOR, before + guard + body.replace(
            '"scripts/ci/check-build-registration.py",', "", 1))
        self.assertTrue(MODULE.select_module(self.repository, "agent", event)[0])
        self.assertFalse(MODULE.select_module(self.repository, "other", event, frontend=True)[0])
        for consumer in ("without-pr-evidence", "release"):
            self.assertTrue(MODULE.scoped_selector_unchanged(
                self.repository, self.base, event["ADDP_CI_HEAD"], MODULE.MODULE_SELECTOR, consumer=consumer,
            ))

    def test_platform_python_reuses_only_matching_main_push_evidence(self):
        self.write("common-python/pyproject.toml", "[project]\nname='common-python'\n")
        self.write("knowledge/backend/requirements.txt", "PyYAML\n")
        self.write("copilot/backend/requirements.txt", "PyYAML\n")
        self.base = self.commit("Makefile", "test-agent-eval:\n\t@true\ntest-copilot:\n\t@true\ntest-knowledge:\n\t@true\ntest-common-python:\n\t@true\n")["ADDP_CI_HEAD"]
        for module, path in (("agent", "agent/backend/service.py"), ("copilot", "copilot/backend/service.py"),
                             ("common-python", "common-python/addp/utils.py")):
            with self.subTest(module=module):
                pr = self.commit(path)
                key = "ADDP_CI_PR_python_" + module.replace("-", "_")
                env = dict(pr, ADDP_CI_BEFORE=self.base, ADDP_CI_EVENT="push", GITHUB_REF="refs/heads/main")
                if module != "common-python":
                    env["ADDP_CI_BACKEND_SELECTION"] = "true"
                self.assertTrue(MODULE.select_module(self.repository, module, env)[0])
                env[key] = "url/" + module
                run, reason = MODULE.select_module(self.repository, module, env)
                self.assertFalse(run)
                self.assertIn(env[key], reason)
                for change in (pr, {"GITHUB_REF": "refs/heads/topic"}, {"ADDP_CI_EVENT": "schedule"},
                               {"ADDP_CI_FORCE": "true"}):
                    self.assertTrue(MODULE.select_module(self.repository, module, env | change)[0], change)

    def test_release_native_setup_is_not_a_platform_python_input(self):
        self.write("common-python/pyproject.toml", "[project]\nname='common-python'\n")
        self.write("knowledge/backend/requirements.txt", "PyYAML\n")
        self.write("copilot/backend/requirements.txt", "PyYAML\n")
        root = SCRIPT.parents[2]
        platform = (root / MODULE.PLATFORM_WORKFLOW).read_text()
        release = (root / MODULE.RELEASE_WORKFLOW).read_text()
        nfs = "scripts/test/common-nfs-publication-gate.sh"
        self.write(nfs, (root / nfs).read_text())
        self.write(MODULE.PLATFORM_WORKFLOW, platform)
        self.base = self.commit(MODULE.RELEASE_WORKFLOW, release)["ADDP_CI_HEAD"]
        self.write("scripts/ci/check-build-registration_test.py")
        self.write(MODULE.PLATFORM_WORKFLOW, platform.replace(
            "gdal-bin libgdal-dev pkg-config", "gdal-bin libgdal-dev pkg-config extra", 1))
        revised = release.replace("nfs-kernel-server nfs-common", "nfs-kernel-server nfs-common extra", 1)
        self.assertNotEqual(release, revised)
        event = self.commit(MODULE.RELEASE_WORKFLOW, revised)
        self.assertTrue(MODULE.select_module(
            self.repository, "common", self.prepare_release(event),
            t2_gate="common-nfs-publication", t2_inputs_only=True,
        )[0])
        self.assert_python_control_isolated(event)

    def test_platform_python_keeps_own_job_shared_controls_and_mixed_inputs(self):
        workflow = (SCRIPT.resolve().parents[2] / MODULE.PLATFORM_WORKFLOW).read_text()
        self.base = self.commit(MODULE.PLATFORM_WORKFLOW, workflow)["ADDP_CI_HEAD"]
        self.commit("scripts/ci/check-build-registration.py")
        self.commit("scripts/ci/check-build-registration_test.py")
        self.commit("scripts/ci/check-frontend-ci-registration.py")
        self.commit("scripts/test/changed-gate_test.py")
        for token, expected in (("Run System Go T1", False), ("make test-agent-eval", True),
                                ("contents: read", True)):
            with self.subTest(token=token):
                self.assertIn(token, workflow)
                event = self.commit(MODULE.PLATFORM_WORKFLOW, workflow.replace(token, token + " changed", 1))
                self.assertEqual(expected, MODULE.select_module(self.repository, "agent", event)[0])
        self.commit(MODULE.PLATFORM_WORKFLOW, workflow)
        mixed = self.commit("agent/backend/worker.py")
        self.assertTrue(MODULE.select_module(self.repository, "agent", mixed)[0])

    def test_connect_filters_only_unrelated_make_recipes(self):
        makefile = ("test-platform-checks:\n\t@$(MAKE) test-format-documentation\n"
                    "test-transfer-connect-management:\n\t@bash scripts/test/transfer-connect-management-gate.sh\n")
        self.base = self.commit("Makefile", makefile)["ADDP_CI_HEAD"]
        output = self.repository / ".git" / "selection"

        def check(event, expected, key="connect", **settings):
            output.write_text("")
            env = {k: v for k, v in os.environ.items() if not k.startswith("ADDP_CI_")}
            env.update(event, ADDP_CI_BEFORE=self.base, ADDP_CI_OUTPUT_KEY=key, GITHUB_OUTPUT=str(output))
            env.update(settings)
            subprocess.run(["bash", str(SCRIPT.with_name("select-gate-by-paths.sh")),
                            "Connect CDC authorization", "Makefile", "transfer/connect/*"],
                           cwd=self.repository, env=env, check=True, capture_output=True)
            self.assertEqual(output.read_text().strip(), f"{key}={expected}")

        platform = makefile.replace("test-format-documentation", "test-book")
        unrelated = self.commit("Makefile", platform)
        check(unrelated, "false")
        check(unrelated, "false", ADDP_CI_EVENT="push", GITHUB_REF="refs/heads/main")
        check(unrelated, "true", key="run")
        check(unrelated, "true", ADDP_CI_FORCE="true")
        check(self.commit("Makefile", platform.replace("management-gate.sh", "other-gate.sh")), "true")
        check(self.commit("Makefile", "SHELL := /bin/bash\n" + platform), "true")
        self.write("Makefile", platform)
        check(self.commit("transfer/connect/Dockerfile"), "true")

    def test_platform_go_and_connect_selection_runs_before_runner_allocation(self) -> None:
        workflow = (SCRIPT.resolve().parents[2] / ".github/workflows/platform-ci.yml").read_text()
        step = workflow.split("      - name: Select affected jobs\n", 1)[1].split("\n      - name:", 1)[0]
        shell = textwrap.dedent(step.split("        run: |\n", 1)[1])
        selector = SCRIPT.with_name("select-gate-by-paths.sh")
        self.write("scripts/ci/select-gate-by-paths.sh", selector.read_text())
        self.write("scripts/ci/select-module-gate.py", SCRIPT.read_text())
        for owner in ("system", "develop", "transfer"):
            self.write(f"{owner}/backend/go.mod", f"module example.com/{owner}\n")
        self.head = self.commit_files(self.repository)
        keys = {"system", "develop", "transfer", "connect"}
        go_jobs = keys - {"connect"}
        cases = (
            ("common/engine/plugin/workflow_input_diagnostic.go", go_jobs),
            ("common/engine/plugin/workflow_input_diagnostic_test.go", set()),
            ("common/execution/failure_diagnostic.go", go_jobs),
            ("common/execution/failure_diagnostic_test.go", set()),
            ("scripts/ci/check-build-registration_test.py", set()),
            ("scripts/ci/select-image-services_test.py", set()),
            ("common/cmd/runtime-log/main.go", {"connect"}),
            ("common/client/system_preview_read_test.go", {"connect"}),
            ("common/execution/failure_diagnostic_neighbors.go", keys),
            ("system/backend/internal/api/cdc_source_replication_test.go", {"system", "connect"}),
            ("system/backend/internal/api/cdc_source_signer.go", {"system", "connect"}),
            ("develop/backend/internal/service/workflow.go", {"develop"}),
            ("transfer/backend/internal/capture/postgres_resume_offset.go", {"transfer", "connect"}),
            ("common/client/system_cdc_source.go", keys),
            ("transfer/connect/Dockerfile", {"connect"}),
            ("transfer/connect/control/io/addp/cdc/ConnectManagementAccess.java", {"connect"}),
            ("scripts/prod/connect-access.py", {"connect"}),
            ("scripts/test/transfer-connect-management-gate.sh", {"connect"}),
        )
        with tempfile.TemporaryDirectory() as work:
            output = Path(work) / "github-output"

            def select(environment, *, image_only=False):
                output.unlink(missing_ok=True)
                if image_only:
                    environment = environment | {"ADDP_CI_BEFORE": environment["ADDP_CI_HEAD"], "ADDP_CI_EVENT": "push"}
                return subprocess.run(
                    ["bash", "-e", "-c", shell], cwd=self.repository,
                    env=os.environ | {"ADDP_CI_FORCE": "false", "GITHUB_OUTPUT": str(output)} | environment,
                    text=True, capture_output=True, timeout=10,
                )

            def selected_outputs(*, registration=True):
                outputs = dict(line.split("=", 1) for line in output.read_text().splitlines())
                self.assertEqual(outputs.pop("frontend_scope"), "standard" if registration else "backend-only")
                return outputs

            for relative_path, expected in cases:
                event = self.push(relative_path)
                event |= {"ADDP_CI_EVENT": "pull_request", "ADDP_CI_PR_BASE": event["ADDP_CI_BEFORE"],
                          "GITHUB_REF": "refs/pull/1/head"}
                with self.subTest(path=relative_path):
                    result = select(event)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    backend_only = relative_path.startswith("common/") or relative_path in {
                        "scripts/ci/check-build-registration_test.py", "scripts/ci/select-image-services_test.py",
                    }
                    outputs = selected_outputs(registration=not backend_only)
                    self.assertEqual(outputs, {key: str(key in expected).lower() for key in keys})

            shell_change = self.push("scripts/ci/select-gate-by-paths.sh", selector.read_text() + "\n# path edit\n")
            result = select(shell_change)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(selected_outputs(), {key: str(key == "connect").lower() for key in keys})

            covered = self.push("common/client/transfer_cdc_covered.go")
            summary = Path(work) / "summary"
            covered.update(GITHUB_REF="refs/heads/main", GITHUB_STEP_SUMMARY=str(summary),
                           ADDP_CI_PR_BASE=covered["ADDP_CI_BEFORE"],
                           ADDP_CI_PR_system_go="url/system", ADDP_CI_PR_connect="url/connect")
            for updates, expected in (
                ({}, {"develop", "transfer"}),
                ({"ADDP_CI_PR_connect": ""}, {"develop", "transfer", "connect"}),
                ({"ADDP_CI_PR_system_go": ""}, go_jobs),
                ({"ADDP_CI_BEFORE": "0" * 40}, keys),
                ({"GITHUB_REF": "refs/heads/other"}, keys),
                ({"ADDP_CI_EVENT": "pull_request"}, keys),
                ({"ADDP_CI_EVENT": "schedule"}, keys),
                ({"ADDP_CI_EVENT": "workflow_dispatch"}, keys),
            ):
                with self.subTest(coverage=updates):
                    summary.unlink(missing_ok=True)
                    result = select(covered | updates)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    outputs = dict(line.split("=", 1) for line in output.read_text().splitlines())
                    self.assertEqual({key for key in keys if outputs[key] == "true"}, expected)
                    report = summary.read_text() if summary.exists() else ""
                    for key in ("system", "connect"):
                        self.assertEqual("url/" + key in report, key not in expected)

            release_change = self.push("scripts/prod/release-images.py")
            release_change["ADDP_CI_PR_BASE"] = release_change["ADDP_CI_BEFORE"]
            for event_name, expected in (
                ("pull_request", set()), ("push", set()), ("schedule", keys), ("workflow_dispatch", keys),
            ):
                with self.subTest(event=event_name):
                    ref = "refs/pull/1/head" if event_name == "pull_request" else "refs/heads/main"
                    result = select(release_change | {"ADDP_CI_EVENT": event_name, "GITHUB_REF": ref})
                    self.assertEqual(result.returncode, 0, result.stderr)
                    outputs = selected_outputs()
                    self.assertEqual(outputs, {key: str(key in expected).lower() for key in keys})

            for path, expected in (
                ("system/frontend/e2e/engine-data-authorization.e2e.js", False),
                ("develop/backend/internal/service/file_workflow_definition.go", False),
                ("common/client/transfer_cdc_target.go", True),
                ("system/backend/internal/api/cdc_source_signer.go", True),
                ("transfer/backend/internal/capture/postgres_resume_offset.go", True),
            ):
                with self.subTest(push_path=path):
                    result = select(self.push(path, "push update\n"))
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertIn(f"connect={str(expected).lower()}", output.read_text().splitlines())

            # A push can include a recovery change before an unrelated final commit.
            before = self.push("transfer/backend/internal/capture/resume_test.go")["ADDP_CI_BEFORE"]
            last = self.push("docs/guide.md")
            for event, expected in (
                (last, False),
                (last | {"ADDP_CI_BEFORE": before}, True),
                (last | {"ADDP_CI_BEFORE": ""}, True),
                (last | {"ADDP_CI_BEFORE": "0" * 40}, True),
                (release_change | {"ADDP_CI_BEFORE": last["ADDP_CI_HEAD"]}, True),
                (last | {"ADDP_CI_EVENT": "schedule", "ADDP_CI_SCHEDULE_BASE": last["ADDP_CI_BEFORE"]}, True),
            ):
                with self.subTest(event=event):
                    result = select(event)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    self.assertIn(f"connect={str(expected).lower()}", output.read_text().splitlines())

            image_change = self.push("scripts/ci/select-image-services.py")
            result = select(image_change, image_only=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            outputs = selected_outputs()
            self.assertEqual(outputs, dict.fromkeys(keys, "false"))

            for path in ("AGENTS.md", "docs/plan/receipt.md", "docs/books/数据治理100问/tools/validate.py",
                         "business/README.md", "docs/spec/workflow/栅格算子契约.md"):
                event = self.push(path)
                base = event["ADDP_CI_BEFORE"]
                for kind in ("pull_request", "push", "schedule"):
                    with self.subTest(documentation_path=path, event=kind):
                        result = select(event | {"ADDP_CI_EVENT": kind, "ADDP_CI_PR_BASE": base,
                                                 "ADDP_CI_SCHEDULE_BASE": base})
                        self.assertEqual(result.returncode, 0, result.stderr)
                        outputs = selected_outputs(registration=False)
                        self.assertEqual(outputs, dict.fromkeys(keys, "false") | {"connect": str(kind == "schedule").lower()})

            for path in ("other/frontend/src/view.js", ".github/workflows/platform-ci.yml"):
                base = self.push("docs/plan/receipt.md", path)["ADDP_CI_BEFORE"]
                result = select(self.push(path) | {"ADDP_CI_BEFORE": base})
                self.assertEqual(result.returncode, 0, result.stderr)
                selected_outputs(registration=True)

            self.commit("common/execution/failure_diagnostic.go", "diagnostic update\n")
            mixed = self.commit("scripts/prod/connect-access.py", "credential update\n")
            result = select(mixed | {"ADDP_CI_PR_BASE": release_change["ADDP_CI_HEAD"]})
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(selected_outputs(),
                             {key: "true" for key in keys})

            result = select(release_change | {"ADDP_CI_EVENT": "pull_request", "ADDP_CI_PR_BASE": "missing-base",
                                             "GITHUB_REF": "refs/pull/1/head"})
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("missing-base", result.stderr)
            self.assertFalse(output.exists())

            # A platform preflight edit cannot select Connect. Its own job,
            # common setup or another matching path in the same diff still can.
            self.commit(MODULE.PLATFORM_WORKFLOW, workflow)
            baseline = self.push("scripts/ci/check-build-registration_test.py", "revised test")["ADDP_CI_BEFORE"]
            for token, expected in (("Run System Go T1", False), ("make test-transfer-connect-management", True),
                                    ("contents: read", True)):
                self.assertIn(token, workflow)
                event = self.push(MODULE.PLATFORM_WORKFLOW, workflow.replace(token, token + " changed", 1))
                for kind in ("pull_request", "push"):
                    with self.subTest(token=token, kind=kind):
                        result = select(event | {"ADDP_CI_EVENT": kind, "ADDP_CI_PR_BASE": baseline,
                                                 "ADDP_CI_BEFORE": baseline})
                        self.assertEqual(result.returncode, 0, result.stderr)
                        self.assertEqual(selected_outputs()["connect"], str(expected).lower())
            self.commit(MODULE.PLATFORM_WORKFLOW, workflow.replace("Run System Go T1", "Updated System Go T1"))
            result = select(self.push("transfer/connect/Dockerfile", "new image") | {"ADDP_CI_BEFORE": baseline})
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(selected_outputs()["connect"], "true")

            change = (self.repository / MODULE.CHANGE_SELECTOR).read_text()
            for marker, expected in (("def select_platform_scope", False), ("def runtime_paths_between", True)):
                start = change.index("\n", change.index(marker))
                event = self.push(MODULE.CHANGE_SELECTOR, change[:start] + "\n    probe = True" + change[start:])
                result = select(event)
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertEqual(selected_outputs()["connect"], str(expected).lower())

    def test_reporter_refuses_missing_or_unsuccessful_selected_verification(self) -> None:
        reporter = SCRIPT.with_name("report-selected-gate.sh")
        cases = [
            ("true", "success", "success", 0),
            ("false", "success", "skipped", 0),
            ("true", "success", "failure", 1),
            ("true", "success", "cancelled", 1),
            ("true", "success", "skipped", 1),
            ("true", "success", "", 1),
            ("false", "failure", "skipped", 1),
            ("false", "cancelled", "skipped", 1),
            ("false", "success", "success", 1),
            ("", "success", "skipped", 1),
        ]
        for selected, selection, verification, expected in cases:
            with self.subTest(selected=selected, selection=selection, verification=verification):
                result = subprocess.run(
                    ["bash", str(reporter), "gate", selected, selection, verification],
                    capture_output=True, text=True,
                )
                self.assertEqual(expected, result.returncode, result.stdout + result.stderr)

    def test_skill_change_selects_agent_for_pull_request_and_push(self) -> None:
        environment = self.commit("skills/workflow-analysis/SKILL.md")
        for event in ("pull_request", "push"):
            with self.subTest(event=event):
                event_environment = {
                    **environment,
                    "ADDP_CI_EVENT": event,
                    "ADDP_CI_BEFORE": self.base,
                }
                self.assertTrue(
                    MODULE.select_module(self.repository, "agent", event_environment)[0]
                )
                self.assertFalse(
                    MODULE.select_module(self.repository, "other", event_environment)[0]
                )

    def test_manual_event_and_force_select_without_diff(self) -> None:
        self.assertEqual(
            (True, "workflow_dispatch event"),
            MODULE.select_module(
                self.repository,
                "sample",
                {"ADDP_CI_EVENT": "workflow_dispatch"},
            ),
        )
        self.assertEqual(
            (True, "forced by caller"),
            MODULE.select_module(
                self.repository,
                "sample",
                {"ADDP_CI_FORCE": "true"},
            ),
        )

    def test_shared_locales_plugins_and_mixed_changes_select_the_actual_gate(self) -> None:
        gates = self.repository / "scripts/test"
        (gates / "sample-iam-gate.sh").write_text(
            "# ADDP_T2_INPUT_FILES=common-frontend/basic/src/i18n/\n")
        (gates / "common-apache-kafka-gate.sh").write_text(
            "# ADDP_T2_INPUT_FILES=common/engine/plugins/kafka/\n"
            "# ADDP_T2_COMPOSE_FILE=scripts/test/kafka-compose.yml\n")
        (gates / "common-sql-gate.sh").write_text(
            "# ADDP_T2_INPUT_FILES=scripts/test/module-platform-deployment.sh\n")
        (self.repository / "sample/frontend").mkdir()
        (self.repository / "sample/frontend/package.json").write_text(
            '{"dependencies":{"@addp/common-frontend":"file:../../common-frontend"}}\n')
        self.commit("docs/baseline.md")
        samples = (
            ("common-frontend/basic/src/i18n/en.json", True, False, True, False),
            ("common/engine/plugins/geoserver/plugin.go", False, True, True, False),
            ("common/engine/plugins/builtin/general/init.go", False, True, True, False),
            ("common/engine/plugins/kafka/change_stream.go", False, True, True, True),
            ("common/engine/plugin/stream.go", False, True, True, True),
        )
        for path, frontend, backend, iam, kafka in samples:
            with self.subTest(path=path):
                event = self.push(path) | {"ADDP_CI_BACKEND_SELECTION": "true"}
                self.assertEqual(frontend, MODULE.select_module(self.repository, "sample", event, frontend=True)[0])
                self.assertEqual(backend, MODULE.select_module(self.repository, "sample", event)[0])
                self.assertEqual(iam, MODULE.select_module(self.repository, "sample", event, t2_gate="sample-iam")[0])
                self.assertEqual(kafka, MODULE.select_module(self.repository, "common", event, t2_gate="common-apache-kafka",
                                                           isolated_plugin_inputs=True)[0])
        before = self.push("common-frontend/basic/src/i18n/zh-cn.json")
        mixed = self.push("common/engine/plugins/geoserver/new.go") | {
            "ADDP_CI_BACKEND_SELECTION": "true", "ADDP_CI_BEFORE": before["ADDP_CI_BEFORE"]}
        self.assertTrue(MODULE.select_module(self.repository, "sample", mixed, frontend=True)[0])
        self.assertTrue(MODULE.select_module(self.repository, "sample", mixed)[0])
        self.assertFalse(MODULE.select_module(self.repository, "common", mixed, t2_gate="common-apache-kafka",
                                              isolated_plugin_inputs=True)[0])
        foreign_fixture = self.push("scripts/test/module-platform-deployment.sh")
        self.assertTrue(MODULE.select_module(self.repository, "common", foreign_fixture)[0])
        self.assertFalse(MODULE.select_module(
            self.repository, "common", foreign_fixture, t2_gate="common-apache-kafka",
            isolated_plugin_inputs=True,
        )[0])
        kafka_compose = self.push("scripts/test/kafka-compose.yml")
        self.assertTrue(MODULE.select_module(
            self.repository, "common", kafka_compose, t2_gate="common-apache-kafka",
            isolated_plugin_inputs=True,
        )[0])

    def test_monitor_service_dependency_across_pushes_and_combined_pr(self):
        script = "scripts/test/monitor-metrics-gate.sh"
        self.commit("monitor/backend/go.mod", "module example.com/monitor\nrequire github.com/addp/common v0.0.0\n")
        base = self.commit(script, (SCRIPT.parents[2] / script).read_text())["ADDP_CI_HEAD"]

        def service(event):
            env = self.prepare_release(event)
            self.assertTrue(MODULE.select_module(self.repository, "monitor", env, t2_gate="monitor-metrics",
                                                 isolated_plugin_inputs=True)[0])
            return env.get("ADDP_CI_MONITOR_SERVICE_ONLY") == "true"

        def pr(path):
            return self.push(path) | {"ADDP_CI_EVENT": "pull_request", "ADDP_CI_PR_BASE": base}

        self.assertTrue(service(pr("common/client/system_develop_query_read.go")))
        self.assertTrue(service(pr("common/engine/plugins/doris/plugin.go")))
        self.assertTrue(service(pr("business/trino/OrdinaryRelations.java")))
        self.assertTrue(service(pr("common/dataitem/authorizationfacts/facts_query.go")))
        mixed = pr("system/backend/internal/engineaccess/authorization_facts.go")
        self.assertTrue(service(mixed))
        push = mixed | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": base, "ADDP_CI_PR_BASE": "",
                        "GITHUB_REF": "refs/heads/main", "ADDP_CI_FORCED": "false"}
        self.assertTrue(service(push))
        self.assertFalse(service(push | {"ADDP_CI_FORCED": "true"}))
        output = self.repository / ".git" / "output"
        args = [str(SCRIPT), "--repository", str(self.repository), "--module", "monitor",
                "--t2-gate", "monitor-metrics", "--isolated-plugin-inputs"]
        prepared = self.prepare_release(push)
        for key, expected in (("monitor_metrics_service", "false"), ("monitor_metrics", "true")):
            output.write_text("")
            with patch.dict(os.environ, prepared | {"GITHUB_OUTPUT": str(output),
                                                      "ADDP_CI_PR_" + key: "verified"}, clear=True), patch.object(
                    sys, "argv", args):
                self.assertEqual(MODULE.main(), 0)
            self.assertEqual(output.read_text(), f"run={expected}\n")
        for event in ("schedule", "workflow_dispatch", "push"):
            self.assertFalse(service(mixed | {"ADDP_CI_EVENT": event, "ADDP_CI_BEFORE": base,
                                              "ADDP_CI_SCHEDULE_BASE": base}))
        self.assertFalse(service(mixed | {"ADDP_CI_FORCE": "true"}))
        for path in ("common/client/system_runtime_instances.go", "common/go.mod", "common/processmetrics/a.go",
                     "monitor/backend/internal/service/alert.go", "scripts/test/monitor-metrics-probe.py",
                     "common/unclassified/new.go"):
            pair = self.push("common/dataitem/authorizationfacts/facts_query.go", path)["ADDP_CI_BEFORE"]
            with self.subTest(path=path):
                self.assertFalse(service(pr(path) | {"ADDP_CI_PR_BASE": pair}))

    def test_monitor_metrics_excludes_only_undeclared_plugins(self):
        script = "scripts/test/monitor-metrics-gate.sh"
        self.commit("monitor/backend/go.mod", "module example.com/monitor\nrequire github.com/addp/common v0.0.0\n")
        self.commit(script, (SCRIPT.parents[2] / script).read_text())

        def metrics(event, case=None):
            return MODULE.select_module(
                self.repository, "monitor", event | {"ADDP_CI_RELEASE_SELECTION": "true"},
                t2_gate="monitor-metrics", isolated_plugin_inputs=case is None, t2_case=case,
            )[0]

        before = self.push("common/engine/plugins/icebergrest/facts.go")["ADDP_CI_BEFORE"]
        self.push("common/format/plugins/iceberg/structure.go")
        self.push("gateway/internal/module_discovery.go")
        self.push("gateway/internal/module_renewal_test.go")
        self.push("gateway/internal/proxy/proxy.go")
        event = self.push("monitor/frontend/e2e/host-resource-filters.spec.js")
        for kind in ("pull_request", "push", "schedule"):
            env = event | {"ADDP_CI_EVENT": kind, "ADDP_CI_BEFORE": before,
                           "ADDP_CI_PR_BASE": before, "ADDP_CI_SCHEDULE_BASE": before}
            for case in (None, "node-recovery", "directory-publication"):
                self.assertFalse(metrics(env, case))
            self.assertTrue(MODULE.select_module(self.repository, "monitor", env)[0])
        for path in ("gateway/internal/metricscontrol/server.go", "gateway/internal/config/config.go",
                     "gateway/go.mod", "gateway/go.sum", "scripts/prod/gateway-metrics-control.yml",
                     "common/processmetrics/sample_linux.go", "common/engine/plugin/plugin.go",
                     "scripts/test/docker-compose.monitor-metrics-t2.yml", "scripts/infra/node-recovery.py"):
            change = self.push(path)
            self.assertTrue(metrics(change))
            self.assertTrue(metrics(change | {"ADDP_CI_BEFORE": before}))
        self.assertTrue(metrics(change, "node-recovery"))
        self.assertTrue(metrics(change, "directory-publication"))
        self.push(script, "# ADDP_T2_INPUT_FILES=common/format/plugins/iceberg/\n")
        self.assertTrue(metrics(self.push("common/format/plugins/iceberg/reader.go")))
        for kind in ("workflow_dispatch", "schedule"):
            self.assertTrue(metrics({"ADDP_CI_EVENT": kind}))

    def test_native_gates_use_their_own_input_declarations(self) -> None:
        providers = ("common-doris-decimal", "common-oceanbase", "common-opengauss", "common-gaussdb")
        source = SCRIPT.parents[1] / "test"
        target = self.repository / "scripts/test"
        for gate in providers:
            script = f"{gate}-gate.sh"
            (target / script).write_bytes((source / script).read_bytes())
        (target / "sample-metrics-gate.sh").write_bytes((source / "monitor-metrics-gate.sh").read_bytes())
        baseline = self.commit("docs/scoped.md")["ADDP_CI_HEAD"]
        paths = (
            ("scripts/test/platform-oceanbase-cluster.sh", (False, True, False, False), False),
            ("scripts/test/platform-oceanbase-local-vm.sh", (False, False, False, False), False),
            ("common/engine/plugins/geoserver/plugin.go", (False, True, False, False), False),
            ("common/engine/plugins/builtin/general/init.go", (False, True, False, False), False),
            ("common/middleware/i18n/locales/en.toml", (True, True, True, True), False),
            ("service/backend/internal/service/map_service.go", (False, False, False, False), False),
            ("scripts/test/module-platform-deployment.sh", (False, False, False, False), False),
            ("scripts/lib/opengauss-official-media.sh", (False, False, True, False), False),
            ("common/engine/plugins/doris/plugin.go", (True, True, False, False), False),
            ("common/engine/plugins/gaussdb/guarded.go", (False, True, False, True), False),
            ("common/engine/plugins/postgresql/reader.go", (False, True, True, True), False),
            ("business/gaussdb/init.sql", (False, False, False, True), False),
            ("business/scripts/online-gaussdb-consumer-fixture.py", (False, False, False, True), False),
            ("scripts/lib/gaussdb-official-media.sh", (False, False, False, True), False),
            ("transfer/backend/internal/executor/legacy.go", (False, False, False, False), False),
            ("scripts/infra/node-recovery.py", (False, False, False, False), True),
            ("scripts/utils/deployment-inventory.py", (False, False, False, False), True),
            ("scripts/test/docker-compose.monitor-metrics-t2.yml", (False, False, False, False), False),
        )
        for path, expected, node in paths:
            with self.subTest(path=path):
                # As in the Release job, all provider gates consume one immutable event.
                pushed = self.push(path)
                event = self.prepare_release(pushed)
                self.assertEqual(expected, tuple(MODULE.select_module(
                    self.repository, "common", event, t2_gate=gate, t2_inputs_only=True,
                )[0] for gate in providers))
                self.assertEqual(node, MODULE.select_module(
                    self.repository, "sample", event, t2_gate="sample-metrics", t2_case="node-recovery",
                )[0])
                directory = path in {
                    "scripts/infra/node-recovery.py", "scripts/utils/deployment-inventory.py",
                    "scripts/test/docker-compose.monitor-metrics-t2.yml",
                }
                self.assertEqual(directory, MODULE.select_module(
                    self.repository, "sample", event, t2_gate="sample-metrics", t2_case="directory-publication",
                )[0])
        # Keep the standalone path for mixed, invalid and forced ranges.
        mixed = pushed | {"ADDP_CI_BEFORE": baseline}
        for gate in providers:
            self.assertTrue(MODULE.select_module(
                self.repository, "common", mixed, t2_gate=gate, t2_inputs_only=True,
            )[0])
        for event_name in ("schedule", "workflow_dispatch"):
            self.assertTrue(MODULE.select_module(
                self.repository, "common", {"ADDP_CI_EVENT": event_name},
                t2_gate="common-gaussdb", t2_inputs_only=True,
            )[0])
            self.assertTrue(MODULE.select_module(
                self.repository, "sample", {"ADDP_CI_EVENT": event_name},
                t2_gate="sample-metrics", t2_case="node-recovery",
            )[0])
        with self.assertRaisesRegex(MODULE.SelectionError, "registered inputs are required"):
            MODULE.select_module(self.repository, "sample", mixed, t2_gate="sample-metrics", t2_case="missing")
        with self.assertRaises(subprocess.CalledProcessError):
            MODULE.select_module(
                self.repository, "common", mixed | {"ADDP_CI_BEFORE": "missing"},
                t2_gate=providers[0], t2_inputs_only=True,
            )

    def test_only_plain_new_messages_for_other_engines_are_deferred(self) -> None:
        catalog = "common/middleware/i18n/locales/en.toml"
        old = '["err.forbidden"]\nother = "Forbidden"\n'
        gate = "common-doris-decimal"
        (self.repository / f"scripts/test/{gate}-gate.sh").write_text(
            "# ADDP_T2_INPUT_FILES=common/middleware/i18n/ common/engine/plugins/doris/\n",
        )
        base = self.commit(catalog, old)["ADDP_CI_HEAD"]
        added = '\n["engine.geoserver.unavailable"]\nother = "Unavailable"\n'
        def selected(event, **options):
            return MODULE.select_module(self.repository, "common", event, t2_gate=gate,
                                        t2_inputs_only=True, **options)[0]

        cases = (
            (old + added, False),
            (old + added.replace("geoserver", "doris"), True),
            (old + added.replace("engine.geoserver.", "auth."), True),
            (old + added.replace("Unavailable", "{{.Template}}"), True),
            (old + added + 'one = "Unexpected plural"\n', True),
            (old.replace("Forbidden", "Access denied") + added, True),
            (added, True),
            (old + '[invalid', True),
        )
        for text, expected in cases:
            with self.subTest(catalog=text):
                event = self.commit(catalog, text) | {"ADDP_CI_PR_BASE": base}
                self.assertEqual(selected(event, runtime_engine_messages=("doris",)), expected)
                self.assertTrue(selected(event))
        self.commit(catalog, old + added)
        mixed = self.commit("common/engine/plugins/doris/new.go") | {"ADDP_CI_PR_BASE": base}
        self.assertTrue(selected(mixed, runtime_engine_messages=("doris",)))
        self.assertTrue(selected({"ADDP_CI_EVENT": "schedule"}, runtime_engine_messages=("doris",)))

    def test_additive_module_registration_selects_console_owner_and_readers(self):
        root = "common-frontend/basic/"
        ports, origin = (root + "src/utils/" + name for name in ("moduleFrontend.mjs", "consoleOrigin.js"))
        test = root + "tests/moduleFrontend.test.mjs"
        route = MODULE.SHARED_ROUTE_ACCESS
        rules = ("const anyOf = (context, ...permissions) => ({ context, permissions })\n"
                 "export const CONSOLE_ROUTE_ACCESS = {\n}\n")
        self.write(route, rules)
        self.write(test)
        self.write(ports, "const frontendPorts = {\n  system: 5173\n}\n")
        self.write("sample/frontend/package.json", '{"dependencies":{"@addp/common-frontend":"file:../../common-frontend"}}')
        self.write("other/frontend/src/link.js", "resolveConsoleOrigin(location)")
        self.base = self.commit(origin, "numericPort <= 5173")["ADDP_CI_HEAD"]
        self.write("catalog/frontend/vite.config.js", "withModuleFrontend('catalog', process.env.CATALOG_FE_PORT || 5174)")
        self.write("catalog/frontend/src/router/index.js", "{ path: '/items' },\n")
        self.write(route, rules.replace("\n}\n", "\n  '/catalog/items': [anyOf('tenant', 'catalog.read', 'catalog.create')],\n}\n"))
        self.write(test, "assert(5174)")
        table = "const frontendPorts = {\n  system: 5173, catalog: 5174\n}\n"
        self.write(ports, table)
        env = self.commit(origin, "numericPort <= 5174")
        for event in (env, env | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": self.base}):
            for name in ("other", "sample"):
                self.assertEqual(name == "other", MODULE.select_module(self.repository, name, event, frontend=True)[0])
        paths = [origin, ports, route, test, "agent/frontend/src/App.vue"]
        self.assertEqual(set(MODULE.registration_frontend_inputs(self.repository, self.base, self.head, paths)),
                         {"console/frontend/", "catalog/frontend/", "other/frontend/", paths[-1]})
        for extra in ({"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": "0" * 40},
                      {"ADDP_CI_EVENT": "schedule", "ADDP_CI_SCHEDULE_BASE": self.base}):
            self.assertTrue(MODULE.select_module(self.repository, "sample", env | extra, frontend=True)[0])
        for path, value in ((ports, table.replace("5173", "5190")), (ports, table + "sideEffect()\n"),
                            (origin, "numericPort <= 5175"), (root + "src/unexpected.js", "resolveConsoleOrigin()")):
            self.write(ports, table)
            self.write(origin, "numericPort <= 5174")
            event = self.commit(path, value)
            self.assertTrue(MODULE.select_module(self.repository, "sample", event, frontend=True)[0], path)

    def test_shared_node_tests_preserve_references_and_shared_fixtures(self):
        path = "common-frontend/basic/tests/sample.test.mjs"
        self.write("sample/frontend/package.json", '{"dependencies":{"@addp/common-frontend":"file:../../common-frontend"}}')
        self.write("other/frontend/src/fixture.js", "import 'sample.test.mjs'")
        self.base = self.commit(path, "before")["ADDP_CI_HEAD"]
        event = self.commit(path, "after")
        self.assertFalse(MODULE.select_module(self.repository, "sample", event, frontend=True)[0])
        self.assertTrue(MODULE.select_module(self.repository, "other", event, frontend=True)[0])
        mixed = self.commit("common-frontend/basic/tests/fixtures/helper.mjs")
        self.assertTrue(MODULE.select_module(self.repository, "sample", mixed, frontend=True)[0])
        source = SCRIPT.read_text()
        self.base = self.commit(MODULE.MODULE_SELECTOR, source)["ADDP_CI_HEAD"]
        for helper in ("registration_consumers", "registration_frontend_inputs", "added_authorization_route_consumers"):
            env = self.commit(MODULE.MODULE_SELECTOR, source + f"\nextra = {helper}\n")
            self.assertTrue(MODULE.select_module(self.repository, "sample", env, frontend=True)[0])

    def test_runtime_role_translations_require_paired_plain_registered_addition(self):
        en, zh = sorted(MODULE.SHARED_FRONTEND_CATALOGS)
        self.write("sample/frontend/package.json", '{"dependencies":{"@addp/common-frontend":"file:../../common-frontend"}}')
        self.write("other/frontend/src/login.js", "resolveRoleDescription()")
        old = '{"roles":{"platform":{}}}'
        new = '{"roles":{"platform":{"demo_runtime":{"name":"Demo","description":"Register"}}}}'
        self.write(en, old)
        self.base = self.commit(zh, old)["ADDP_CI_HEAD"]
        def selected(event):
            return MODULE.select_module(self.repository, "sample", event, frontend=True)[0]
        self.assertTrue(selected(self.commit(en, new)))
        self.assertTrue(selected(self.commit(zh, new)))
        event = self.commit("system/authorization/builtin_roles.yaml",
                            "  - key: platform.demo_runtime\n    role_type: platform_builtin\n"
                            "    name_i18n_key: roles.platform.demo_runtime.name\n"
                            "    description_i18n_key: roles.platform.demo_runtime.description\n")
        self.assertFalse(selected(event))
        self.assertTrue(MODULE.select_module(self.repository, "other", event, frontend=True)[0])
        for bad in (new.replace("Demo", "{user}"), new.replace("demo_runtime", "other_runtime"),
                    new.replace('"Demo"', '"Demo","name":"Duplicate"'), new.replace('"platform"', '"extra":1,"platform"')):
            self.assertTrue(selected(self.commit(en, bad)))
        self.write(en, new)
        self.assertTrue(selected(self.commit("common-frontend/basic/src/roles.js", "resolveRoleName()")))

    def test_frontend_batch_evidence_keeps_actual_matrix_changes(self):
        source = (SCRIPT.parents[2] / MODULE.FRONTEND_REGISTRATION).read_text()
        legacy = source[:source.index("def batch_service_source")] + source[source.index("def reused_frontends"):]
        legacy = legacy[:legacy.index("    if selected and (newer :=")] + legacy[legacy.index("    reused = reused_frontends"):]
        legacy = legacy[:legacy.index("    source_kind =")] + legacy[legacy.index("    for module, url in reused.items()"):]
        self.base = self.commit(MODULE.FRONTEND_REGISTRATION, legacy)["ADDP_CI_HEAD"]
        for version, expected in ((source, False), (source.replace("selected.append(entry)", "selected.clear()"), True),
                                  (source.replace("if selected and (newer", "if True and (newer"), True),
                                  (source + "\nextra = batch_service_source\n", True)):
            env = self.commit(MODULE.FRONTEND_REGISTRATION, version)
            self.assertEqual(expected, MODULE.select_module(self.repository, "sample", env, frontend=True)[0])
        workflow = (SCRIPT.parents[2] / MODULE.PLATFORM_WORKFLOW).read_text()
        push = "github.event_name == 'push' && github.ref == 'refs/heads/main'"
        token = f"(({push}) || (github.event_name == 'pull_request' && github.run_attempt == 1))"
        self.base = self.commit(MODULE.PLATFORM_WORKFLOW, workflow.replace(token, push))["ADDP_CI_HEAD"]
        for version, expected in ((workflow, True), (workflow.replace(token, "true"), False),
                                  (workflow.replace("--select-matrix", "--other"), False)):
            self.commit(MODULE.PLATFORM_WORKFLOW, version)
            self.assertEqual(expected, MODULE.frontend_workflow_unchanged(self.repository, self.base, self.head))

    def test_additive_authorization_route_only_selects_its_frontend_consumers(self) -> None:
        path = MODULE.SHARED_ROUTE_ACCESS
        before = (
            "export const CONSOLE_ROUTE_ACCESS = {\n"
            "  '/sample/existing': [platform('sample.read')],\n"
            "}\n"
        )
        added = "  '/sample/format-plugins': [platform('sample.update'), tenant('sample.activate')],\n"
        base = self.commit(path, before)["ADDP_CI_HEAD"]
        inserted = before.replace("}\n", added + "}\n")
        route = self.commit(path, inserted)["ADDP_CI_HEAD"]
        self.assertEqual(frozenset(), MODULE.added_authorization_route_consumers(self.repository, base, route))
        self.commit("sample/frontend/src/router/index.js", "const routes = [\n  { path: 'format-plugins' },\n]\n")
        head = self.commit("other/frontend/src/access.js", "export const route = '/sample/format-plugins'\n")["ADDP_CI_HEAD"]
        self.assertEqual(frozenset({"console", "sample", "other"}),
                         MODULE.added_authorization_route_consumers(self.repository, base, head))
        changed = self.commit(path, inserted.replace("'sample.read'", "'sample.manage'"))["ADDP_CI_HEAD"]
        self.assertEqual(frozenset(), MODULE.added_authorization_route_consumers(self.repository, base, changed))
        self.commit(path, inserted)
        shared = self.commit("common-frontend/basic/src/new-link.js", "export const route = '/sample/format-plugins'\n")
        self.assertEqual(frozenset(), MODULE.added_authorization_route_consumers(
            self.repository, base, shared["ADDP_CI_HEAD"],
        ))

    def test_console_scope_is_private_to_the_exact_frontend_caller(self):
        source = SCRIPT.read_text()
        self.base = self.commit(MODULE.MODULE_SELECTOR, source)["ADDP_CI_HEAD"]
        caller = 'if module_name == "console":'
        for updated, expected in (
            (source.replace('"""Console mounts', '"""Only Console mounts'), False),
            (source.replace(caller, 'if module_name != "console":'), True),
            (source + "\nextra_consumer = console_frontend_inputs\n", True),
        ):
            self.assertNotEqual(source, updated)
            change = self.commit(MODULE.MODULE_SELECTOR, updated)
            self.assertEqual(expected, MODULE.select_module(self.repository, "other", change, frontend=True)[0])

    def test_console_keeps_mounted_modules_but_not_their_private_browser_specs(self):
        for owner in ("system", "manager", "develop", "console"):
            self.write(f"{owner}/frontend/package.json", "{}")
        self.base = self.commit("docs/browser.md")["ADDP_CI_HEAD"]
        for owner, spec in (("system", "module-runtime-logs.e2e.js"), ("manager", "netcdf-preview.spec.js"),
                            ("develop", "query-workbench.spec.mjs")):
            event = self.commit(f"{owner}/frontend/e2e/{spec}")
            self.assertTrue(MODULE.select_module(self.repository, owner, event, frontend=True)[0])
            self.assertFalse(MODULE.select_module(self.repository, "console", event, frontend=True)[0])
        with patch.object(MODULE, "frontend_literal_consumers", return_value=None):
            self.assertTrue(MODULE.select_module(self.repository, "console", event, frontend=True)[0])
        for path in ("system/frontend/e2e/module-query.fixture.js", "manager/frontend/src/preview.vue",
                     "develop/frontend/e2e/online/acceptance.spec.js", "console/frontend/src/page.js"):
            self.write(path)
            mixed = self.commit_files(self.repository)
            self.assertTrue(MODULE.select_module(self.repository, "console", event | {"ADDP_CI_HEAD": mixed}, frontend=True)[0])
            (self.repository / path).unlink()
        reference = "console/frontend/e2e/navigation.spec.js"
        self.base = self.commit(reference, "import '../../../system/frontend/e2e/module-runtime-logs.e2e'")["ADDP_CI_HEAD"]
        used = self.commit("system/frontend/e2e/module-runtime-logs.e2e.js", "updated")
        self.assertTrue(MODULE.select_module(self.repository, "console", used, frontend=True)[0])

    def test_manager_browser_helper_requires_only_local_spec_consumers(self):
        root = "manager/frontend/e2e/"
        helper = root + "tree-support.js"
        spec = root + "tree.spec.js"
        for owner in ("manager", "console"):
            self.write(f"{owner}/frontend/package.json", "{}")
        self.base = self.commit("docs/browser.md")["ADDP_CI_HEAD"]
        self.write(helper, "export const shared = true")
        event = self.commit(spec, "import './tree-support.js'")
        self.assertTrue(MODULE.select_module(self.repository, "manager", event, frontend=True)[0])
        self.assertFalse(MODULE.select_module(self.repository, "console", event, frontend=True)[0])
        self.assertTrue(MODULE.console_frontend_inputs(self.repository, self.base, self.head, [helper]))
        for path in ("console/frontend/e2e/online/chart.spec.js", "scripts/test/runner.py",
                     "manager/frontend/src/main.js", root + "online/chart.spec.js"):
            self.write(path, "tree-support")
            used = self.commit_files(self.repository)
            self.assertTrue(MODULE.console_frontend_inputs(self.repository, self.base, used, [helper, spec]), path)
            (self.repository / path).unlink()
            clean = self.commit_files(self.repository)
            self.assertTrue(MODULE.console_frontend_inputs(self.repository, used, clean, [helper, spec]), path)

        for path in ("scripts/test/reader.py", root + "second.spec.js"):
            self.write(path, "tree.spec" if path.endswith(".py") else "tree-support")
            used = self.commit_files(self.repository)
            self.assertTrue(MODULE.console_frontend_inputs(self.repository, self.base, used, [helper, spec]))
            (self.repository / path).unlink()
            self.commit_files(self.repository)
        (self.repository / helper).chmod(0o755)
        executable = self.commit_files(self.repository)
        self.assertTrue(MODULE.console_frontend_inputs(self.repository, self.base, executable, [helper, spec]))
        (self.repository / helper).unlink()
        deleted = self.commit(spec, "updated")["ADDP_CI_HEAD"]
        self.assertTrue(MODULE.console_frontend_inputs(self.repository, event["ADDP_CI_HEAD"], deleted, [helper, spec]))

    def test_engine_approval_helper_selects_current_and_former_frontend_consumers(self) -> None:
        source = MODULE.ENGINE_APPROVAL_SOURCE
        helper = "export function readApproval() { return true }\n"
        self.write(source, helper)
        self.write("other/frontend/src/approval.js", "import { readApproval } from '@common-ui'\n")
        self.write("sample/frontend/package.json", '{"dependencies":{"@addp/common-frontend":"file:../../common-frontend"}}')
        self.write("common-frontend/basic/tests/approval.test.mjs", "readApproval()\n")
        base = self.commit("common-frontend/docs/approval.md", "`readApproval()`\n")["ADDP_CI_HEAD"]
        event = self.commit(source, helper.replace("true", "false")) | {"ADDP_CI_PR_BASE": base}

        def selected(owner, event):
            return MODULE.select_module(self.repository, owner, event, frontend=True)[0]

        self.assertTrue(selected("other", event))
        self.assertFalse(selected("sample", event))
        event = self.commit("other/frontend/src/approval.js", "export const approval = false\n") | {"ADDP_CI_PR_BASE": base}
        self.assertTrue(selected("other", event))
        self.assertFalse(selected("sample", event))
        event = self.commit("sample/frontend/src/page.js") | {"ADDP_CI_PR_BASE": base}
        self.assertTrue(selected("sample", event))
        event = self.commit("common-frontend/basic/src/shared.js", "export const current = readApproval()\n") | {"ADDP_CI_PR_BASE": base}
        self.assertEqual(frozenset(), MODULE.engine_approval_consumers(self.repository, base, event["ADDP_CI_HEAD"]))
        self.assertTrue(selected("sample", event))

    def test_execution_messages_keep_consumers_and_other_paths(self):
        en, zh = sorted(MODULE.SHARED_FRONTEND_CATALOGS)
        test = "common-frontend/basic/tests/executionFailure.test.mjs"
        self.write("sample/frontend/package.json", '{"dependencies":{"@addp/common-frontend":"file:../../common-frontend"}}')
        self.write("other/frontend/src/result.vue", "<ExecutionResultPage />")
        self.write("agent/frontend/src/login.js", "import messages from '../../../common-frontend/basic/src/i18n/en.json'")
        old = json.dumps({"common": {"executionFailure": {
            "reasons": {"timeout": "Expired"}, "actions": {"timeout": "Retry"}}, "save": "Save"}})
        new = old.replace("Expired", "Too late").replace("Retry", "Try again")
        self.write(test, "assert(old)")
        self.write(en, old)
        self.base = self.commit(zh, old)["ADDP_CI_HEAD"]
        self.write(test, "assert(new)")
        self.write(en, new)
        event = self.commit(zh, new)

        def selected(owner, change):
            return MODULE.select_module(self.repository, owner, change, frontend=True)[0]

        for change in (event, event | {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": self.base}):
            self.assertTrue(selected("other", change))
            self.assertTrue(selected("agent", change))
            self.assertFalse(selected("sample", change))
        for extra in ({"ADDP_CI_EVENT": "schedule", "ADDP_CI_SCHEDULE_BASE": self.base},
                      {"ADDP_CI_EVENT": "push", "ADDP_CI_BEFORE": "0" * 40}, {"ADDP_CI_FORCE": "true"}):
            self.assertTrue(selected("sample", event | extra))
        for invalid in (old, new.replace("Save", "Submit"), new.replace("Too late", "{user}"),
                        new.replace("Try again", "Retry"), new.replace("timeout", "another"),
                        new.replace('"Too late"', '"bad", "timeout": "Too late"'), "{"):
            with self.subTest(invalid=invalid):
                self.assertTrue(selected("sample", self.commit(zh, invalid)))
        self.write(zh, new)
        self.assertTrue(selected("sample", self.commit("common-frontend/basic/src/extra.js")))
        (self.repository / "common-frontend/basic/src/extra.js").unlink()
        self.assertTrue(selected("sample", self.commit("sample/frontend/src/edit.js")))

    def test_unknown_shared_diagnostic_wrappers_and_extra_selector_callers_stay_visible(self):
        en, zh = sorted(MODULE.SHARED_FRONTEND_CATALOGS)
        old = '{"common":{"executionFailure":{"reasons":{"timeout":"Expired"},"actions":{}}}}'
        self.write("other/frontend/src/result.vue", "<ExecutionResultPage />")
        self.write("common-frontend/basic/src/other.vue", "<ExecutionFailure />")
        self.write(en, old)
        self.base = self.commit(zh, old)["ADDP_CI_HEAD"]
        self.write(en, old.replace("Expired", "Timeout"))
        self.commit(zh, old.replace("Expired", "Timeout"))
        self.assertFalse(MODULE.diagnostic_consumers(self.repository, self.base, self.head, False))
        source = SCRIPT.read_text()
        self.base = self.commit(MODULE.MODULE_SELECTOR, source)["ADDP_CI_HEAD"]
        for updated, expected in (
            (source.replace("Narrow only paired", "Narrow paired"), False),
            (source.replace("if SHARED_FRONTEND_CATALOGS.issubset(files) and (", "if True and ("), True),
            (source + "\nextra_consumer = diagnostic_consumers\n", True),
        ):
            self.assertNotEqual(source, updated)
            change = self.commit(MODULE.MODULE_SELECTOR, updated)
            for frontend in (True, False):
                self.assertEqual(expected, MODULE.select_module(self.repository, "other", change, frontend=frontend)[0])

    def test_bilingual_additive_engine_labels_use_their_frontend_consumers(self) -> None:
        en = "common-frontend/basic/src/i18n/en.json"
        zh = "common-frontend/basic/src/i18n/zh-cn.json"
        key = "fixtureWorkspace"
        label = f"storageEngine.{key}"
        self.write("common/engine/plugins/fixture/plugin.go", f'Field{{ LabelKey: "{label}" }}\n')
        self.write("other/frontend/src/editor.js", f't("{label}")\n')
        self.write("sample/frontend/package.json", '{"dependencies":{"@addp/common-frontend":"file:../../common-frontend"}}')
        old = {"storageEngine": {"host": "Host"}, "auth": {"title": "Sign in"}}
        self.write(en, json.dumps(old))
        base = self.commit(zh, json.dumps(old))["ADDP_CI_HEAD"]
        local = {"storageEngine": {"host": "Host", key: "Workspace"}, "auth": {"title": "Sign in"}}

        def event_with_catalogs(english, chinese):
            (self.repository / en).write_text(english, encoding="utf-8")
            (self.repository / zh).write_text(chinese, encoding="utf-8")
            return self.commit("docs/catalog-snapshot.md", english + "\n" + chinese) | {"ADDP_CI_PR_BASE": base}

        def selected(owner, event):
            return MODULE.select_module(self.repository, owner, event, frontend=True)[0]

        event = event_with_catalogs(json.dumps(local), json.dumps(local))
        for owner in ("agent", "other"):
            self.assertTrue(selected(owner, event))
        self.assertFalse(selected("sample", event))
        self.assertTrue(selected("sample", {"ADDP_CI_EVENT": "schedule"}))
        self.assertTrue(selected("sample", {"ADDP_CI_EVENT": "workflow_dispatch"}))

        for english, chinese in (
            (json.dumps(local), json.dumps(old)),
            (json.dumps(local), json.dumps(local).replace(key, "differentWorkspace")),
            (json.dumps(local).replace(key, "unregisteredWorkspace"), json.dumps(local).replace(key, "unregisteredWorkspace")),
            (json.dumps(local).replace("Host", "Database host"), json.dumps(local)),
            (json.dumps(local).replace("Sign in", "Log in"), json.dumps(local)),
            (json.dumps(local).replace('"Workspace"', '"{name}"'), json.dumps(local)),
            ('{"storageEngine":{"host":"wrong","host":"Host","fixtureWorkspace":"Workspace"}, "auth":{"title":"Sign in"}}',
             json.dumps(local)),
        ):
            with self.subTest(english=english, chinese=chinese):
                self.assertTrue(selected("sample", event_with_catalogs(english, chinese)))

        event_with_catalogs(json.dumps(local), json.dumps(local))
        event = self.commit("sample/frontend/src/form.js") | {"ADDP_CI_PR_BASE": base}
        self.assertTrue(selected("sample", event))

    def test_develop_keeps_the_existing_backend_export_message_input(self) -> None:
        self.commit("develop/frontend/package.json", '{"scripts":{"build":"vite build"}}')
        path = "common/middleware/i18n/locales/en.toml"
        old = '[export.protection_changed]\nother = "Rules changed"\n'
        base = self.commit(path, old)["ADDP_CI_HEAD"]
        additions = '\n["engine.fixture.configuration"]\nother = "Check connection"\n'
        event = self.commit(path, old + additions) | {"ADDP_CI_PR_BASE": base}
        self.assertFalse(MODULE.select_module(self.repository, "develop", event, frontend=True)[0])
        event = self.commit(path, old.replace("Rules changed", "Protection changed") + additions) | {"ADDP_CI_PR_BASE": base}
        self.assertTrue(MODULE.select_module(self.repository, "develop", event, frontend=True)[0])


def run_group(names, cursor, counts, worker):
    # Keep one unittest lifecycle per process so the Git seed is built once.
    # Claim only the next case under the lock, never run tests while holding it.
    class AssignedTests(unittest.TestSuite):
        _cleanup = False  # The iterator owns no stored list of cases.

        def __iter__(self):
            while True:
                with cursor.get_lock():
                    index = cursor.value
                    if index >= len(names):
                        return
                    cursor.value += 1
                yield unittest.defaultTestLoader.loadTestsFromName(names[index], sys.modules[__name__])

    result = unittest.TextTestRunner().run(AssignedTests())
    counts[worker] = result.testsRun
    if not result.wasSuccessful():
        sys.exit(1)


if __name__ == "__main__":
    if len(sys.argv) > 1 or (os.cpu_count() or 1) < 2:
        unittest.main()
    suite = unittest.defaultTestLoader.loadTestsFromModule(sys.modules[__name__])
    names = [case.id().removeprefix("__main__.") for group in suite for case in group]
    if len(names) < 2:
        unittest.main()
    context = multiprocessing.get_context("spawn")
    cursor = context.Value("i", 0)
    counts = context.Array("i", 2)
    workers = [context.Process(target=run_group, args=(names, cursor, counts, i)) for i in range(2)]
    for worker in workers:
        worker.start()
    for worker in workers:
        worker.join()
    if any(worker.exitcode != 0 for worker in workers) or sum(counts) != len(names):
        sys.exit(1)
