#!/usr/bin/env python3

from __future__ import annotations

import importlib.util
import json
import os
import re
import subprocess
import tempfile
import textwrap
import unittest
from pathlib import Path
from unittest.mock import patch


SCRIPT = Path(__file__).with_name("check-frontend-ci-registration.py")
SPEC = importlib.util.spec_from_file_location("frontend_ci_registration", SCRIPT)
MODULE = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(MODULE)


class FrontendCIRegistrationTest(unittest.TestCase):
    def setUp(self) -> None:
        self.temporary_directory = tempfile.TemporaryDirectory()
        self.repository = Path(self.temporary_directory.name)
        subprocess.run(["git", "init", "-q"], cwd=self.repository, check=True)
        frontend = self.repository / "sample/frontend"
        frontend.mkdir(parents=True)
        (frontend / "package.json").write_text(
            '{"scripts":{"build":"vite build","test":"vitest run"},'
            '"dependencies":{"@addp/common-frontend":"file:../../common-frontend"}}\n',
            encoding="utf-8",
        )
        (self.repository / ".github/workflows").mkdir(parents=True)
        (self.repository / "Makefile").write_text(
            "test: test-sample-frontend\n\n"
            "test-sample-frontend:\n\t@cd sample/frontend && npm test\n",
            encoding="utf-8",
        )
        self.workflow = self.repository / ".github/workflows/platform-ci.yml"
        self.workflow.write_text(
            "jobs:\n"
            "  platform-build-scope:\n"
            "    outputs:\n"
            "      frontend_scope: ${{ steps.selection.outputs.frontend_scope }}\n"
            "  frontend-ci-registration:\n"
            "    needs: platform-build-scope\n"
            "    if: needs.platform-build-scope.outputs.frontend_scope != 'backend-only' && needs.platform-build-scope.outputs.image_control != 'true'\n"
            "    outputs:\n"
            "      frontend_matrix: ${{ steps.frontends.outputs.matrix }}\n"
            "      frontend_selected: ${{ steps.frontends.outputs.selected }}\n"
            "    steps:\n"
            "      - name: Check out\n"
            "        with:\n"
            "          fetch-depth: 0\n"
            "      - name: Select affected frontend matrix\n"
            "        id: frontends\n"
            "        env:\n"
            "          ADDP_CI_BEFORE: ${{ github.event.before }}\n"
            "          ADDP_CI_EVENT: ${{ github.event_name }}\n"
            "          ADDP_CI_HEAD: ${{ github.sha }}\n"
            "          ADDP_CI_PR_BASE: ${{ github.event.pull_request.base.sha }}\n"
            "        run: python3 scripts/ci/check-frontend-ci-registration.py --select-matrix\n"
            "  frontend-deterministic:\n"
            "    needs: frontend-ci-registration\n"
            "    if: needs.frontend-ci-registration.outputs.frontend_selected == 'true'\n"
            "    timeout-minutes: ${{ matrix.timeout_minutes || 20 }}\n"
            "    strategy:\n"
            "      matrix: ${{ fromJSON(needs.frontend-ci-registration.outputs.frontend_matrix) }}\n"
            "    steps:\n"
            "      - name: Prepare frontend\n"
            "        uses: ./.github/actions/prepare-frontend-gate\n"
            "      - name: Run frontend gate\n"
            "        env:\n"
            "          TMPDIR: ${{ runner.temp }}\n"
            "        run: make ${{ matrix.target }}\n",
            encoding="utf-8",
        )
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)

    def tearDown(self) -> None:
        self.temporary_directory.cleanup()

    def test_accepts_complete_registration(self) -> None:
        self.assertEqual([], MODULE.validate_registration(self.repository))

    def enable_browser_suite(self) -> None:
        self.write_isolated_fixture()
        path = self.repository / "sample/frontend/package.json"
        package = json.loads(path.read_text())
        package["scripts"]["test:e2e"] = MODULE.BROWSER_LAUNCHER
        path.write_text(json.dumps(package), encoding="utf-8")
        makefile = self.repository / "Makefile"
        makefile.write_text(makefile.read_text() + "\t@cd sample/frontend && npm run test:e2e\n", encoding="utf-8")
        workflow = self.workflow.read_text()
        if "Install Chromium" not in workflow:
            workflow = workflow.replace(
                "      - name: Run frontend gate\n",
                "      - name: Install Chromium\n"
                "        if: matrix.playwright == true\n"
                "        run: npx playwright install --with-deps chromium\n"
                "      - name: Run frontend gate\n",
            ) + (
                "      - name: Upload browser failure evidence\n"
                "        if: failure() && matrix.playwright == true\n"
                "        uses: actions/upload-artifact@fixed-test-ref\n"
                "        with:\n"
                "          path: ${{ runner.temp }}/addp-${{ matrix.module }}-playwright-results-*/\n"
            )
        self.workflow.write_text(workflow, encoding="utf-8")

    def write_isolated_fixture(self) -> None:
        frontend = self.repository / "sample/frontend"
        self.vite = frontend / "vite.config.js"
        self.vite.write_text(
            "import { withFrontendTestIsolation } from '../../common-frontend/basic/src/utils/viteTestIsolation.mjs'\n"
            "export default defineConfig(withFrontendTestIsolation('sample', {\n"
            "  server: { port: Number(process.env.SAMPLE_FE_PORT || 5199) }\n"
            "}))\n"
        )
        self.playwright = frontend / "playwright.config.js"
        self.playwright.write_text(
            "import { withBrowserTestIsolation } from '../../common-frontend/basic/src/utils/browserTestIsolation.mjs'\n"
            "export default defineConfig(withBrowserTestIsolation('sample', {\n  use: { headless: true },\n}))\n"
        )
        package_path = frontend / "package.json"
        package = json.loads(package_path.read_text())
        package["scripts"]["dev"] = "vite"
        package["addpBrowserTest"] = {"fixtures": [{"module": "sample", "readyPath": "/login", "base": "/"}]}
        package_path.write_text(json.dumps(package))
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)

    def test_public_module_entry_preserves_shared_browser_isolation(self) -> None:
        self.enable_browser_suite()
        self.write_isolated_fixture()
        self.vite.write_text(self.vite.read_text().replace(
            "defineConfig(withFrontendTestIsolation('sample', {",
            "defineConfig(withModuleFrontend('sample', withFrontendTestIsolation('sample', {",
        ).replace("}))", "})))"))
        self.assertEqual([], MODULE.validate_browser_isolation(self.repository))
        self.vite.write_text(self.vite.read_text().replace(
            "withFrontendTestIsolation('sample', {", "{",
        ))
        self.assertTrue(MODULE.validate_browser_isolation(self.repository))

    def test_cross_frontend_fixture_requires_its_own_locked_ci_installation(self) -> None:
        self.enable_browser_suite()
        other = self.repository / "other/frontend"
        other.mkdir(parents=True)
        (other / "package.json").write_text('{"scripts":{"dev":"vite"}}')
        (other / "vite.config.js").write_text(self.vite.read_text().replace("'sample'", "'other'"))
        package_path = self.repository / "sample/frontend/package.json"
        package = json.loads(package_path.read_text())
        package["addpBrowserTest"]["fixtures"].append({"module": "other", "readyPath": "/login"})
        package_path.write_text(json.dumps(package))
        errors = MODULE.validate_registration(self.repository)
        self.assertTrue(any("other/frontend lacks locked CI dependency installation" in error for error in errors), errors)
        install = "      - name: Install iframe owner\n        if: matrix.module == 'sample'\n        working-directory: other/frontend\n        run: npm ci\n"
        original = self.workflow.read_text()
        self.workflow.write_text(original + install)
        self.assertEqual([], MODULE.validate_registration(self.repository))
        self.workflow.write_text(original + install.replace("matrix.module == 'sample'", "matrix.module == 'another'"))
        self.assertTrue(any("other/frontend lacks locked CI dependency installation" in error for error in MODULE.validate_registration(self.repository)))

    def test_browser_failure_evidence_matches_the_gate_and_matrix(self) -> None:
        self.enable_browser_suite()
        original = self.workflow.read_text()
        self.assertEqual([], MODULE.validate_registration(self.repository))
        for old, new, message in [
            ("          TMPDIR: ${{ runner.temp }}\n", "", "TMPDIR must match"),
            ("TMPDIR: ${{ runner.temp }}", "TMPDIR: /tmp", "TMPDIR must match"),
            ("matrix.playwright == true", "matrix.module == 'security'", "cover the Playwright matrix"),
            ("uses: actions/upload-artifact@fixed-test-ref", "run: true", "must upload browser failure evidence"),
        ]:
            with self.subTest(message=message, replacement=new):
                self.workflow.write_text(original.replace(old, new))
                self.assertTrue(any(message in error for error in MODULE.validate_registration(self.repository)))

    def test_worktree_browser_config_is_checked_before_staging(self) -> None:
        self.enable_browser_suite()
        subprocess.run(["git", "reset", "-q", "--", "sample/frontend/playwright.config.js"], cwd=self.repository, check=True)
        self.assertEqual([], MODULE.validate_browser_isolation(self.repository))
        self.playwright.write_text(self.playwright.read_text().replace("headless: true", "headless: true, webServer: {}"))
        self.assertTrue(MODULE.validate_browser_isolation(self.repository))

    def test_rejects_unsafe_browser_isolation(self) -> None:
        cases = [
            ("playwright", "withBrowserTestIsolation('sample', {", "{", "shared withBrowserTestIsolation"),
            ("playwright", "headless: true", "headless: true, baseURL: 'http://127.0.0.1:4199'", "overrides"),
            ("playwright", "headless: true", "headless: true, webServer: {}", "overrides"),
            ("playwright", "headless: true", "headless: true, outputDir: '/tmp/shared'", "overrides"),
            ("vite", "withFrontendTestIsolation('sample', {", "{", "shared withFrontendTestIsolation"),
            ("vite", "server: {", "server: { hmr: isE2E ? false : true,", "test HMR"),
            ("vite", "server: {", "cacheDir: 'node_modules/.vite-e2e', server: {", "module-owned"),
        ]
        for file_name, old, new, message in cases:
            with self.subTest(message=message):
                self.enable_browser_suite()
                path = getattr(self, file_name)
                path.write_text(path.read_text().replace(old, new))
                self.assertTrue(any(message in error for error in MODULE.validate_registration(self.repository)))

    def test_checks_cross_module_fixture_servers(self) -> None:
        self.enable_browser_suite()
        other = self.repository / "other/frontend"
        other.mkdir(parents=True)
        (other / "package.json").write_text('{"scripts":{"dev":"vite"}}')
        (other / "vite.config.js").write_text('export default defineConfig({})')
        package_path = self.repository / "sample/frontend/package.json"
        package = json.loads(package_path.read_text())
        package["addpBrowserTest"]["fixtures"].append({"module": "other", "readyPath": "/"})
        package_path.write_text(json.dumps(package))
        self.assertTrue(any("shared withFrontendTestIsolation" in error
                            for error in MODULE.validate_browser_isolation(self.repository)))

    def test_rejects_legacy_launcher_and_fixed_origins(self) -> None:
        self.enable_browser_suite()
        package_path = self.repository / "sample/frontend/package.json"
        package = json.loads(package_path.read_text())
        package["scripts"]["test:e2e"] = "playwright test"
        package_path.write_text(json.dumps(package))
        self.assertTrue(any("shared frontend-browser-gate launcher" in error for error in MODULE.validate_registration(self.repository)))
        package["scripts"]["test:e2e"] = MODULE.BROWSER_LAUNCHER
        package_path.write_text(json.dumps(package))
        tests = self.repository / "sample/frontend/e2e"
        tests.mkdir()
        (tests / "fixed.spec.js").write_text("page.goto('http://127.0.0.1:4199/login')")
        self.assertTrue(any("fixed browser fixture origins" in error for error in MODULE.validate_registration(self.repository)))

    def test_browser_routes_cannot_use_personal_development_ports(self) -> None:
        self.enable_browser_suite()
        tests = self.repository / "sample/frontend/e2e"
        tests.mkdir()
        path = tests / "route.spec.js"
        for source in ["page.route('http://127.0.0.1:5176/**', handler)",
                       'context.route("http://localhost:5185/**", handler)']:
            path.write_text(source)
            self.assertTrue(any("fixed browser fixture origins" in error
                                for error in MODULE.validate_browser_isolation(self.repository)))
        path.write_text("const endpoint = 'https://127.0.0.1:19091/metrics'; context.route('**/module-ui/sample/**', handler)")
        self.assertEqual([], MODULE.validate_browser_isolation(self.repository))

    def test_rejects_invalid_or_duplicate_fixture_declarations(self) -> None:
        self.enable_browser_suite()
        package_path = self.repository / "sample/frontend/package.json"
        package = json.loads(package_path.read_text())
        for fixtures in [[], [{"module": "sample", "readyPath": "//external.invalid/"}],
                         [{"module": 123, "readyPath": "/"}],
                         [{"module": "sample", "readyPath": "/", "port": 4199}],
                         [{"module": "sample", "readyPath": "/"}] * 2]:
            package["addpBrowserTest"]["fixtures"] = fixtures
            package_path.write_text(json.dumps(package))
            self.assertTrue(MODULE.validate_registration(self.repository), fixtures)

    def test_online_cannot_borrow_the_deterministic_launcher(self) -> None:
        self.enable_browser_suite()
        path = self.repository / 'scripts/test/sample-online.py'
        path.parent.mkdir(parents=True)
        path.write_text('["npm", "run", "test:e2e", "--", "--config=playwright.online.config.js"]')
        self.assertTrue(any('Online must use explicit Playwright' in error for error in MODULE.validate_registration(self.repository)))

    def test_rejects_missing_browser_config(self) -> None:
        self.enable_browser_suite()
        self.playwright.unlink()
        subprocess.run(["git", "rm", "--cached", "sample/frontend/playwright.config.js"],
                       cwd=self.repository, check=True, capture_output=True)
        self.assertIn("sample: deterministic Playwright config is missing",
                      MODULE.validate_registration(self.repository))

    def test_accepts_registered_browser_suite(self) -> None:
        self.enable_browser_suite()
        self.assertEqual([], MODULE.validate_registration(self.repository))

    def test_rejects_browser_suite_missing_from_root_gate(self) -> None:
        self.enable_browser_suite()
        path = self.repository / "Makefile"
        path.write_text(path.read_text().replace(" && npm run test:e2e", " && npm test"))
        self.assertIn("sample: root frontend gate must run a declared Playwright suite", MODULE.validate_registration(self.repository))

    def test_rejects_missing_browser_installation(self) -> None:
        self.enable_browser_suite()
        self.workflow.write_text(self.workflow.read_text().replace("npx playwright install --with-deps chromium", "true"))
        self.assertIn("sample: frontend CI job must install Chromium", MODULE.validate_registration(self.repository))

    def test_browser_matrix_metadata_comes_from_the_declared_suite(self) -> None:
        self.assertNotIn("playwright", MODULE.frontend_matrix_entries(self.repository)[0])
        self.enable_browser_suite()
        self.assertIs(MODULE.frontend_matrix_entries(self.repository)[0]["playwright"], True)
        self.workflow.write_text(self.workflow.read_text().replace("if: matrix.playwright == true", "if: false"))
        self.assertIn("sample: frontend CI matrix must enable Playwright installation", MODULE.validate_registration(self.repository))

    def test_schedule_requires_push_browser_evidence_and_baseline(self):
        selected = [{"module": "manager", "playwright": True}, {"module": "graph"}]
        env = {"ADDP_CI_EVENT": "schedule", "ADDP_CI_PUSH_graph": "graph-link", "ADDP_CI_PUSH_manager": "manager-link"}
        self.assertEqual(MODULE.reused_frontends(self.repository, env, selected, {}), {})
        env["ADDP_CI_SCHEDULE_BASE"] = "base"
        self.assertEqual(MODULE.reused_frontends(self.repository, env, selected, {}), {"graph": "graph-link"})
        env["ADDP_CI_PUSH_manager_browser"] = "manager-link"
        self.assertEqual(MODULE.reused_frontends(self.repository, env, selected, {}),
                         {"graph": "graph-link", "manager": "manager-link"})

    def test_system_log_scope_uses_only_one_existing_independent_spec(self):
        (self.repository / ".gitignore").write_text("__pycache__/\n")

        def commit():
            subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
            subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                            "commit", "-qm", "system spec"], cwd=self.repository, check=True)
            return subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()

        scripts = self.repository / "scripts/test"
        scripts.mkdir(parents=True)
        for name in ("changed-gate.py", "module-gate.py"):
            (scripts / name).write_bytes((SCRIPT.parents[1] / "test" / name).read_bytes())
        directory = self.repository / "system/frontend/e2e"
        directory.mkdir(parents=True)
        (directory.parent / "package.json").write_text(json.dumps({
            "scripts": {"build": "vite build", "test:e2e": MODULE.BROWSER_LAUNCHER}}))
        output = self.repository / ".git/matrix"
        full = {"module": "system", "name": "System", "target": "test-system-frontend", "playwright": True}

        def system(base, head, event="pull_request"):
            output.write_text("")
            MODULE.select_frontend_matrix(self.repository, {
                "ADDP_CI_EVENT": event, "ADDP_CI_HEAD": head, "ADDP_CI_PR_BASE": base,
                "ADDP_CI_BEFORE": base, "ADDP_CI_SCHEDULE_BASE": base, "GITHUB_OUTPUT": str(output)})
            entries = json.loads(output.read_text().splitlines()[0].removeprefix("matrix="))["include"]
            return next(entry for entry in entries if entry["module"] == "system")

        base = commit()
        for spec in ("module-log-sources.e2e.js", "module-log-pipeline.e2e.js", "module-runtime-logs.e2e.js"):
            path = directory / spec
            path.write_text("initial")
            added = commit()
            self.assertEqual(system(base, added), full)
            path.write_text("edited")
            base = commit()
            for event in ("pull_request", "push", "schedule"):
                self.assertEqual(system(added, base, event), {
                    **full, "name": f"System [{spec}]", "spec": spec,
                    "target": f"test-system-frontend SYSTEM_FRONTEND_BROWSER_ARGS={spec}"})
        self.assertEqual(system("", base, "schedule"), full)
        self.assertEqual(system(added, base, "workflow_dispatch"), full)
        fixture = directory / "module-query.fixture.js"
        fixture.write_text("import './module-runtime-logs.e2e.js'")
        referenced = commit()
        self.assertEqual(system(added, referenced), full)
        path.write_text("changed again")
        self.assertEqual(system(referenced, commit()), full)
        fixture.unlink()
        before = commit()
        path.unlink()
        self.assertEqual(system(before, commit()), full)
        path.symlink_to("module-log-sources.e2e.js")
        self.assertEqual(system(before, commit()), full)
        path.rename(directory / "module-logs;exit.e2e.js")
        self.assertEqual(system(before, commit()), full)

    def test_service_batch_requires_identical_inputs_and_full_source_run(self) -> None:
        def git(*args):
            return subprocess.check_output(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                                            *args], cwd=self.repository, text=True).strip()

        def commit(*parents):
            git("add", ".")
            return git("commit-tree", git("write-tree"), "-m", "batch", *[v for p in parents for v in ("-p", p)])

        (self.repository / ".node-version").write_text("24\n")
        frontend = self.repository / "service/frontend"
        frontend.mkdir(parents=True)
        (frontend / "package-lock.json").write_text("{}")
        base = commit()
        (frontend / "source.js").write_text("new")
        source = commit(base)
        first = commit(base, source)
        (self.repository / "docs").mkdir()
        (self.repository / "docs/input.md").write_text("docs")
        tested = "a" * 40
        repo = {"full_name": "example/test"}
        event = self.repository / ".git/event"
        selector = MODULE.runpy.run_path(str(SCRIPT.with_name("select-module-gate.py")))
        entry = dict(module="service", name="Service", target="test-service-frontend")
        record = dict(schema_version=1, event="pull_request", run_id="42", run_attempt="1", workflow="Platform CI",
                      job="frontend-deterministic", gate="Service frontend", selected=True, job_status="success",
                      workflow_sha=tested, gate_outcome="success")
        logs = "\n".join("2026-12-22T12:00:00Z " + line for line in (
            "[command]/usr/bin/git log -1 --format=%H", tested, "node: v24.1.1", "##[group]Run npm ci",
            "##[group]Run make test-service-frontend", "ℹ tests 127", "ℹ pass 127", "ℹ fail 0", "ℹ cancelled 0",
            "ℹ skipped 0", "ℹ todo 0", "> vite build", "ADDP_CI_GATE_RESULT " + json.dumps(record)))
        run = dict(id=42, run_attempt=1, head_sha=source, event="pull_request", head_repository=repo,
                   path=selector["PLATFORM_WORKFLOW"], status="completed", conclusion="success",
                   pull_requests=[dict(base=dict(ref="main", sha=base), head=dict(sha=source))])
        job = dict(id=99, name="Service frontend (test, build)", run_id=42, run_attempt=1, head_sha=source,
                   status="completed", conclusion="success", runner_id=1, labels=["ubuntu-24.04"],
                   steps=[dict(name=name, conclusion="success") for name in (
                       "Check out repository", "Prepare Service frontend environment", "Run Service frontend gate",
                       "Summarize Service frontend gate")])
        checkout = dict(tree=dict(sha=git("rev-parse", source + "^{tree}")), parents=[dict(sha=base), dict(sha=source)])

        def reuse(log=logs):
            head = commit(first, commit(base))
            sha = commit(base, head)
            pr = dict(head=dict(repo=repo, sha=head), base=dict(repo=repo, ref="main", sha=base))
            event.write_text(json.dumps(dict(action="opened", number=7, pull_request=pr)))
            env = dict(ADDP_CI_EVENT="pull_request", GITHUB_EVENT_NAME="pull_request", GITHUB_RUN_ATTEMPT="1",
                       GITHUB_REPOSITORY=repo["full_name"], GITHUB_REF="refs/pull/7/merge", GITHUB_SHA=sha,
                       ADDP_CI_HEAD=sha, ADDP_CI_GH_TOKEN="fixture", GITHUB_EVENT_PATH=str(event))
            def api(endpoint, environment):
                if "/workflows/" in endpoint:
                    self.assertIn("head_sha=" + source, endpoint)
                    return json.dumps(dict(workflow_runs=[run]))
                if "/attempts/" in endpoint:
                    return json.dumps(dict(jobs=[job], total_count=1))
                if endpoint.endswith("/logs"):
                    return log
                self.assertTrue(endpoint.endswith("/git/commits/" + tested))
                return json.dumps(checkout)

            with patch.dict(selector["verified_pr_jobs"].__globals__, actions_api=api):
                return MODULE.reused_frontends(self.repository, env, [entry], selector)

        self.assertEqual(reuse(), {"service": "https://github.com/example/test/actions/runs/42/job/99"})
        for log in ("", logs.replace("pass 127", "pass 126"), logs.replace("skipped 0", "skipped 1"),
                    logs.replace("vite build", "echo build")):
            self.assertFalse(reuse(log))
        with patch.dict(run, conclusion="cancelled"):
            self.assertFalse(reuse())
        with patch.dict(checkout, parents=list(reversed(checkout["parents"]))):
            self.assertFalse(reuse())
        with patch.dict(checkout, tree=dict(sha="b" * 40)):
            self.assertFalse(reuse())
        original = self.workflow.read_text()
        self.workflow.write_text(original.replace("make ${{ matrix.target }}", "make other"))
        self.assertFalse(reuse())
        self.workflow.write_text(original)
        for path in ("console/frontend/navigation.js", "common-frontend/lib.js", "unknown", "Makefile",
                     "service/frontend/package-lock.json"):
            target = self.repository / path
            before = target.read_text() if target.exists() else None
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_text("changed")
            self.assertFalse(reuse(), path)
            if before is None:
                target.unlink()
            else:
                target.write_text(before)

    def test_main_matrix_reuses_only_proven_deterministic_frontends(self) -> None:
        def git(*args):
            return subprocess.check_output(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com",
                                            *args], cwd=self.repository, text=True).strip()

        (self.repository / ".node-version").write_text("24\n")
        for name in ("asset", "graph", "meta"):
            frontend = self.repository / name / "frontend"
            frontend.mkdir(parents=True)
            scripts = {"build": "vite build"}
            if name == "meta":
                scripts["test:e2e"] = "playwright test"
            (frontend / "package.json").write_text(json.dumps({"scripts": scripts}))
            (frontend / "package-lock.json").write_text("{}")
        git("add", ".")
        git("commit", "-qm", "base")
        base = git("rev-parse", "HEAD")
        git("commit", "--allow-empty", "-qm", "branch")
        branch = git("rev-parse", "HEAD")
        tree = git("rev-parse", "HEAD^{tree}")
        merge = git("commit-tree", tree, "-p", base, "-p", branch, "-m", "merge")
        output, summary = self.repository / "output", self.repository / "summary"
        env = {"ADDP_CI_EVENT": "push", "GITHUB_REF": "refs/heads/main", "GITHUB_REPOSITORY": "addp/test",
               "ADDP_CI_BEFORE": base, "ADDP_CI_HEAD": merge, "GITHUB_OUTPUT": str(output),
               "GITHUB_STEP_SUMMARY": str(summary)}
        run = {"id": 100, "run_attempt": 1, "head_sha": branch, "event": "pull_request",
               "head_repository": {"full_name": "addp/test"}}
        jobs = [{"id": i, "name": f"{name} frontend (test, build)", "status": "completed", "conclusion": "success",
                 "runner_id": 1, "labels": ["ubuntu-24.04"], "steps": [
                     {"name": f"Prepare {name} frontend environment", "conclusion": "success"},
                     {"name": f"Run {name} frontend gate", "conclusion": "success"}]}
                for i, name in enumerate(("Graph", "Asset", "Meta", "Sample"), 1)]
        jobs[1]["steps"][1]["conclusion"] = "skipped"
        tested = "a" * 40
        record = {"schema_version": 1, "event": "pull_request", "run_id": "100", "run_attempt": "1",
                  "job": "frontend-deterministic", "gate": "Graph frontend", "selected": True,
                  "job_status": "success", "workflow_sha": tested, "gate_outcome": "success"}
        logs = "\n".join(f"2026-12-11T01:00:00Z {line}" for line in (
            "[command]/usr/bin/git log -1 --format=%H", tested, "node: v24.22.3", "##[group]Run npm ci",
            "##[group]Run make test-graph-frontend", f"ADDP_CI_GATE_RESULT {json.dumps(record)}"))
        selector = MODULE.runpy.run_path(str(SCRIPT.with_name("select-module-gate.py")))
        selector["FrontendMatrixInputs"] = lambda *args: None
        selector["select_module"] = lambda *args, **kwargs: (True, "shared input")

        def select(log=logs, **changes):
            output.write_text("")
            summary.write_text("")
            def api(endpoint, environment):
                if "/workflows/platform-ci.yml/runs?" in endpoint:
                    return json.dumps({"workflow_runs": [run]})
                if "/runs/100/attempts/1/jobs?" in endpoint:
                    return json.dumps({"total_count": len(jobs), "jobs": jobs})
                if endpoint.endswith("/jobs/1/logs"):
                    return log
                if endpoint.endswith("/jobs/2/logs"):
                    raise subprocess.TimeoutExpired("gh", 8)
                if endpoint.endswith(f"/git/commits/{tested}"):
                    return json.dumps({"tree": {"sha": tree}, "parents": [{"sha": base}, {"sha": branch}]})
                self.fail(endpoint)

            with patch.object(MODULE.runpy, "run_path", return_value=selector), \
                    patch.dict(selector["same_tree_pr_jobs"].__globals__, actions_api=api):
                MODULE.select_frontend_matrix(self.repository, env | changes)
            return [e["module"] for e in json.loads(output.read_text().splitlines()[0].removeprefix("matrix="))["include"]]

        self.assertEqual(["asset", "meta", "sample"], select())
        self.assertIn("https://github.com/addp/test/actions/runs/100/job/1", summary.read_text())
        all_modules = ["asset", "graph", "meta", "sample"]
        for old, new in (("v24.", "v23."), ("npm ci", "npm install"), ("test-graph-", "test-meta-"),
                         ('"gate_outcome": "success"', '"gate_outcome": "failure"')):
            with self.subTest(old=old):
                self.assertEqual(all_modules, select(logs.replace(old, new)))
        for event in ("pull_request", "schedule", "workflow_dispatch"):
            self.assertEqual(all_modules, select(ADDP_CI_EVENT=event))
        self.assertEqual(all_modules, select(GITHUB_REF="refs/heads/other"))
        jobs[1]["steps"][1]["conclusion"] = "success"
        self.assertEqual(["asset", "meta", "sample"], select())
        jobs[0]["runner_id"] = 0
        self.assertEqual(all_modules, select())

    def test_browser_reuse_requires_install_exact_command_complete_suite_and_build(self):
        (self.repository / ".node-version").write_text("24\n")
        env = {"ADDP_CI_EVENT": "push"}
        for module, args in (("agent", ""), ("console", ""), ("quality", ""), ("inference", ""), ("manager", ""),
                             ("monitor", ""), ("system", ""), ("model", ""), ("ontology", ""), ("portal", ""),
                             ("security", ""), ("standard", ""), ("transfer", ""), ("workbench", ""),
                             ("develop", " --config=playwright.config.mjs"),
                             ("orchestrator", " --grep-invert 'responsive orchestration dialog snapshots'")):
            lock = self.repository / module / "frontend/package-lock.json"
            lock.parent.mkdir(parents=True, exist_ok=True)
            lock.write_text("{}")
            name = module.capitalize()
            entry = {"name": name, "module": module, "target": f"test-{module}-frontend", "playwright": True}
            title = f"{name} frontend (test, build)"
            logs = "\n".join(f"2026-12-13T11:44:56Z {line}" for line in (
                "node: v24.22.3", "##[group]Run npm ci", "##[group]Run npx playwright install --with-deps chromium",
                f"##[group]Run make test-{module}-frontend", "> node ../../scripts/test/frontend-browser-gate.mjs" + args,
                "Running 45 tests using 1 worker", "  45 passed (2.0m)", "> vite build"))

            def reuse(text, **record):
                def jobs(repo, environment, workflow, gates):
                    self.assertEqual(set(gates), {title})
                    self.assertEqual(gates[title][2], {f"Install Chromium for {name} Playwright tests",
                                                      f"Prepare {name} frontend environment", f"Run {name} frontend gate"})
                    yield {"name": title}, {"gate_outcome": "success", **record}, text, "pr-source"
                return MODULE.reused_frontends(self.repository, env, [entry], {"same_tree_pr_jobs": jobs})

            with self.subTest(module=module):
                self.assertEqual(reuse(logs), {module: "pr-source"})
                self.assertEqual(reuse(logs, failure_stage="test"), {})
                for marker in ("45 passed", "Running 45", "install --with-deps chromium", "vite build", "npm ci"):
                    self.assertEqual(reuse(logs.replace(marker, "44 passed")), {})
                self.assertEqual(reuse(logs.replace(".mjs", ".mjs --grep subset")), {})
                self.assertEqual(reuse(logs + "\n" + logs), {})
                if module == "system":
                    spec = "module-runtime-logs.e2e.js"
                    scoped = logs.replace(".mjs", ".mjs " + spec)
                    self.assertEqual(reuse(scoped), {})
                    name = f"System [{spec}]"
                    title = f"{name} frontend (test, build)"
                    entry.update(name=name, spec=spec, target=f"test-system-frontend SYSTEM_FRONTEND_BROWSER_ARGS={spec}")
                    scoped = scoped.replace("test-system-frontend", entry["target"])
                    self.assertEqual(reuse(scoped), {"system": "pr-source"})
                    self.assertEqual(reuse(logs), {})
                    self.assertEqual(reuse(scoped.replace(".mjs " + spec, ".mjs module-log-sources.e2e.js")), {})
                    self.assertEqual(reuse(scoped.replace("logs.e2e", "logsXe2e", 1)), {})
                lock.unlink()
                self.assertEqual(reuse(logs), {})

    def test_matrix_selection_preserves_shared_inputs_and_blocks_invalid_history(self) -> None:
        def git(*args):
            return subprocess.check_output(
                ["git", "-c", "user.name=Test", "-c", "user.email=test@example.com", *args],
                cwd=self.repository, text=True,
            ).strip()

        shared_scripts = self.repository / "scripts/test"
        shared_scripts.mkdir(parents=True)
        for name in ("changed-gate.py", "module-gate.py"):
            (shared_scripts / name).write_bytes((SCRIPT.parents[1] / "test" / name).read_bytes())
        for module in ("other", "model", "quality"):
            frontend = self.repository / module / "frontend"
            frontend.mkdir(parents=True)
            (frontend / "package.json").write_text('{"scripts":{"build":"vite build"}}\n')
        ontology = self.repository / "ontology/frontend"
        ontology.mkdir(parents=True)
        (ontology / "package.json").write_bytes((SCRIPT.parents[2] / "ontology/frontend/package.json").read_bytes())
        git("add", ".")
        git("commit", "-qm", "frontend matrix fixture")
        base = git("rev-parse", "HEAD")
        report = self.repository / "docs/plan/notes.md"
        report.parent.mkdir(parents=True)
        report.write_text("# Notes\n")
        git("add", ".")
        git("commit", "-qm", "docs only")
        output = self.repository / "output"
        summary = self.repository / "summary"
        environment = {"ADDP_CI_EVENT": "pull_request", "ADDP_CI_HEAD": "HEAD", "ADDP_CI_PR_BASE": base,
                       "GITHUB_OUTPUT": str(output), "GITHUB_STEP_SUMMARY": str(summary)}
        with patch.object(subprocess, "run", wraps=subprocess.run) as calls:
            MODULE.select_frontend_matrix(self.repository, environment)
        commands = [call.args[0] for call in calls.call_args_list]
        # The raw paths and module filter share one Git diff for all five entries.
        self.assertEqual(1, sum(cmd[:2] == ["git", "diff"] for cmd in commands))
        self.assertEqual(1, sum(cmd[:2] == ["git", "ls-files"] and "go.mod" in cmd for cmd in commands))
        self.assertEqual('matrix={"include":[]}\nselected=false\n', output.read_text())
        self.assertIn("Skipped by path selection: model, ontology, other, quality, sample", summary.read_text())

        cdc_paths = (
            ".github/workflows/online-t4-gates.yml",
            "transfer/backend/internal/capture/source_lease.go",
            "scripts/test/online-hosted-continuous-gate.sh",
        )
        transfer = self.repository / "transfer/frontend"
        transfer.mkdir(parents=True)
        (transfer / "package.json").write_text('{"scripts":{"build":"vite build"}}\n')
        git("add", "transfer")
        git("commit", "-qm", "register Transfer frontend")
        before_cdc = git("rev-parse", "HEAD")
        for name in cdc_paths:
            path = self.repository / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("fixture\n")
        git("add", *cdc_paths)
        git("commit", "-qm", "CDC Hosted and internal capture")
        output.write_text("")
        MODULE.select_frontend_matrix(self.repository, environment | {"ADDP_CI_PR_BASE": before_cdc})
        self.assertEqual('matrix={"include":[]}\nselected=false\n', output.read_text())

        before_frontend = git("rev-parse", "HEAD")
        for module in ("model", "quality"):
            (self.repository / module / "frontend/view.mjs").write_text("export default true\n")
        git("add", "model", "quality")
        git("commit", "-qm", "Model and Quality frontends")
        output.write_text("")
        MODULE.select_frontend_matrix(self.repository, environment | {"ADDP_CI_PR_BASE": before_frontend})
        matrix, selected = output.read_text().splitlines()
        self.assertEqual("selected=true", selected)
        self.assertEqual(["model", "quality"], [entry["module"] for entry in json.loads(matrix.removeprefix("matrix="))["include"]])
        selector = MODULE.runpy.run_path(str(SCRIPT.with_name("select-module-gate.py")))
        newer = "https://github.com/example/test/actions/runs/321"
        selector["superseding_run"] = lambda repo, env, workflow: newer if workflow == "platform-ci.yml" else ""
        output.write_text("")
        with patch.object(MODULE.runpy, "run_path", return_value=selector):
            MODULE.select_frontend_matrix(self.repository, environment | {"ADDP_CI_PR_BASE": before_frontend})
        self.assertEqual('matrix={"include":[]}\nselected=false\n', output.read_text())
        self.assertIn("superseded before expansion by " + newer, summary.read_text())
        base = git("rev-parse", "HEAD")
        environment["ADDP_CI_PR_BASE"] = base

        dependency = self.repository / "common-frontend/basic/src/shared.mjs"
        dependency.parent.mkdir(parents=True)
        dependency.write_text("export const value = true\n")
        git("add", "common-frontend")
        git("commit", "-qm", "shared frontend change")
        output.write_text("")
        MODULE.select_frontend_matrix(self.repository, environment)
        matrix, selected = output.read_text().splitlines()
        self.assertEqual("selected=true", selected)
        self.assertEqual(["sample"], [entry["module"] for entry in json.loads(matrix.removeprefix("matrix="))["include"]])

        output.write_text("")
        MODULE.select_frontend_matrix(self.repository, environment | {"ADDP_CI_EVENT": "schedule"})
        matrix, selected = output.read_text().splitlines()
        self.assertEqual("selected=true", selected)
        self.assertEqual(["model", "ontology", "other", "quality", "sample", "transfer"], [entry["module"] for entry in json.loads(matrix.removeprefix("matrix="))["include"]])

        output.write_text("")
        with self.assertRaises(subprocess.CalledProcessError):
            MODULE.select_frontend_matrix(self.repository, environment | {"ADDP_CI_PR_BASE": "missing-base"})
        self.assertEqual("", output.read_text())

        before_ontology = git("rev-parse", "HEAD")
        source = ontology / "definition.mjs"
        source.write_text("export const definition = {}\n")
        git("add", "ontology")
        git("commit", "-qm", "Ontology frontend change")
        MODULE.select_frontend_matrix(self.repository, environment | {"ADDP_CI_PR_BASE": before_ontology})
        matrix, selected = output.read_text().splitlines()
        self.assertEqual("selected=true", selected)
        self.assertEqual({"include": [{
            "module": "ontology",
            "name": "Ontology",
            "target": "test-ontology-frontend",
            "playwright": True,
        }]}, json.loads(matrix.removeprefix("matrix=")))

        # Earlier modules discard the Makefile. The actual target must retain it.
        makefile = self.repository / "Makefile"
        recipe = "test-quality-frontend:\n\t@bash scripts/test/quality-gate.sh\n"
        makefile.write_text(makefile.read_text() + recipe)
        git("add", "Makefile")
        git("commit", "-qm", "register standalone target")
        before_recipe = git("rev-parse", "HEAD")
        makefile.write_text(makefile.read_text().replace("quality-gate.sh", "other-gate.sh"))
        git("add", "Makefile")
        git("commit", "-qm", "change one frontend recipe")
        output.write_text("")
        MODULE.select_frontend_matrix(self.repository, environment | {"ADDP_CI_PR_BASE": before_recipe})
        matrix = json.loads(output.read_text().splitlines()[0].removeprefix("matrix="))
        self.assertEqual(["quality"], [entry["module"] for entry in matrix["include"]])

    def test_matrix_uses_frontend_controls_and_preserves_mixed_changes(self) -> None:
        def commit(message):
            subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
            subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-qm", message],
                           cwd=self.repository, check=True)
            return subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=self.repository, text=True).strip()

        scripts = self.repository / "scripts/test"
        scripts.mkdir(parents=True)
        selector = scripts / "changed-gate.py"
        original = (SCRIPT.parents[1] / "test/changed-gate.py").read_text()
        selector.write_text(original)
        (scripts / "module-gate.py").write_bytes((SCRIPT.parents[1] / "test/module-gate.py").read_bytes())
        workflow = self.workflow.read_text()
        base = commit("frontend and shared selector")
        self.workflow.write_text(workflow + "  unrelated-runtime:\n    runs-on: ubuntu-24.04\n")
        selector.write_text(original.replace('"math-workflow": (),', '"math-workflow": ("example.txt",),'))
        sibling_head = commit("adjust unrelated Runtime selection")
        output = self.repository / "output"

        def selected(head, event):
            output.write_text("")
            MODULE.select_frontend_matrix(self.repository, {
                "ADDP_CI_EVENT": event, "ADDP_CI_HEAD": head, "ADDP_CI_PR_BASE": base,
                "ADDP_CI_BEFORE": base, "ADDP_CI_SCHEDULE_BASE": base, "GITHUB_OUTPUT": str(output),
            })
            return [entry["module"] for entry in json.loads(output.read_text().splitlines()[0].removeprefix("matrix="))["include"]]

        for event in ("pull_request", "push", "schedule"):
            self.assertEqual([], selected(sibling_head, event))
        (self.repository / "sample/frontend/main.js").write_text("export const changed = true;\n")
        self.assertEqual(["sample"], selected(commit("mixed frontend input"), "pull_request"))
        (self.repository / "sample/frontend/main.js").unlink()
        self.workflow.write_text(workflow.replace("timeout_minutes || 20", "timeout_minutes || 30"))
        self.assertEqual(["sample"], selected(commit("frontend job timeout"), "pull_request"))
        self.workflow.write_text(workflow)
        selector.write_text(original.replace('frontend_reads_backend_catalog = frontend and any(',
                                            'frontend_reads_backend_catalog = any('))
        self.assertEqual(["sample"], selected(commit("change frontend selection"), "pull_request"))

    def test_rejects_missing_workflow_target(self) -> None:
        self.workflow.write_text("jobs: {}\n", encoding="utf-8")
        errors = MODULE.validate_registration(self.repository)
        self.assertIn("sample: GitHub Actions target test-sample-frontend is missing", errors)
        self.assertIn("sample: shared module change selector is missing", errors)

    def test_rejects_missing_root_test_dependency(self) -> None:
        makefile = self.repository / "Makefile"
        makefile.write_text(
            makefile.read_text(encoding="utf-8").replace(
                "test: test-sample-frontend", "test:"
            ),
            encoding="utf-8",
        )
        self.assertIn(
            "sample: root test target dependency test-sample-frontend is missing",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_gate_without_standard_environment_setup(self) -> None:
        self.workflow.write_text(
            self.workflow.read_text(encoding="utf-8").replace(
                "        uses: ./.github/actions/prepare-frontend-gate\n", ""
            ),
            encoding="utf-8",
        )
        self.assertIn(
            "sample: standard frontend gate setup is missing from test-sample-frontend job",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_missing_or_bypassed_matrix_selection(self) -> None:
        original = self.workflow.read_text()
        for before, after in (
            ("        run: python3 scripts/ci/check-frontend-ci-registration.py --select-matrix", "        run: true"),
            ("if: needs.frontend-ci-registration.outputs.frontend_selected == 'true'", "if: always()"),
            ("          fetch-depth: 0", "          fetch-depth: 1"),
            ("id: frontends", "id: frontends\n        continue-on-error: true"),
            ("github.event.before", "github.sha"),
            ("github.event_name", "'push'"),
            ("needs: frontend-ci-registration", "needs: other"),
            ("run: make ${{ matrix.target }}", "run: true"),
            ("name: Run frontend gate", "name: Run frontend gate\n        if: false"),
        ):
            with self.subTest(after=after):
                self.workflow.write_text(original.replace(before, after))
                self.assertIn("frontend-deterministic: select and report the matrix before runner allocation via Frontend CI registration",
                              MODULE.validate_registration(self.repository))

    def test_requires_agent_frontend_directly_in_root_aggregate(self) -> None:
        frontend = self.repository / "agent/frontend"
        frontend.mkdir(parents=True)
        (frontend / "package.json").write_text(
            '{"scripts":{"build":"vite build","test":"vitest run"}}\n',
            encoding="utf-8",
        )
        makefile = self.repository / "Makefile"
        makefile.write_text(
            makefile.read_text(encoding="utf-8").replace(
                "test: test-sample-frontend",
                "test: test-sample-frontend test-agent-eval",
            )
            + "\ntest-agent-eval:\n\t@echo agent\n"
            + "\ntest-agent-frontend:\n\t@cd agent/frontend && npm test\n",
            encoding="utf-8",
        )
        subprocess.run(["git", "add", "."], cwd=self.repository, check=True)
        self.assertIn(
            "agent: root test target dependency test-agent-frontend is missing",
            MODULE.validate_registration(self.repository),
        )


class FrontendJobBudgetTest(unittest.TestCase):
    def test_only_automatic_pr_frontends_supersede_the_same_job(self) -> None:
        repository = SCRIPT.parents[2]
        workflow = (repository / ".github/workflows/platform-ci.yml").read_text()
        self.assertIn(
            "concurrency:\n"
            "  group: ${{ github.event_name == 'pull_request' && format('platform-ci-pr-{0}', github.event.pull_request.number) || (github.event_name == 'push' && github.ref == 'refs/heads/main' && 'platform-ci-main') || format('platform-ci-run-{0}', github.run_id) }}\n"
            "  cancel-in-progress: ${{ github.event_name == 'pull_request' || (github.event_name == 'push' && github.ref == 'refs/heads/main') }}\n",
            workflow,
        )
        groups = {
            "frontend-ci-registration": "platform-frontend-registration",
            "frontend-deterministic": "platform-frontend-module-${{ matrix.module }}",
        }
        automatic = "github.event_name == 'pull_request' && github.run_attempt == 1"
        for job in MODULE.workflow_jobs(repository):
            name = job.split(":", 1)[0].strip()
            if name in groups:
                self.assertIn("    concurrency:\n      group: " + groups.pop(name)
                              + "-${{ " + automatic + " && github.ref || github.run_id }}\n"
                              + "      cancel-in-progress: ${{ " + automatic + " }}\n", job)
            else:
                self.assertNotIn("platform-frontend-", job.split("    steps:", 1)[0])
        self.assertFalse(groups)


    def test_preserves_per_frontend_budgets(self) -> None:
        entries = MODULE.frontend_matrix_entries(SCRIPT.parents[2])
        self.assertEqual({"monitor": 40, "console": 30, "model": 25, "quality": 25}, {
            entry["module"]: entry["timeout_minutes"] for entry in entries if "timeout_minutes" in entry
        })
        job = next(job for job in MODULE.workflow_jobs(SCRIPT.parents[2]) if job.startswith("  frontend-deterministic:"))
        self.assertEqual([], MODULE.validate_frontend_job_budgets([job]))
        for replacement in ("30", "${{ matrix.timeout_minutes || 30 }}"):
            self.assertTrue(MODULE.validate_frontend_job_budgets([job.replace("${{ matrix.timeout_minutes || 20 }}", replacement)]))
        self.assertEqual([], MODULE.validate_frontend_job_budgets(["  unrelated:\n    timeout-minutes: 60\n"]))


class PlaywrightUbuntuTest(unittest.TestCase):
    def test_scoped_sources_for_both_installers(self) -> None:
        root = SCRIPT.parents[2]
        wrapper = Path(".github/actions/prepare-frontend-gate/playwright-ubuntu.sh")
        for workflow, module, install in (
            ("platform-ci", "develop", "npx playwright install --with-deps chromium"),
            ("release-and-t2-gates", "workbench", "npm exec --offline -- playwright install --with-deps chromium"),
        ):
            yaml = (root / f".github/workflows/{workflow}.yml").read_text()
            step, = (s for s in yaml.split("      - name: ") if f"        run: {install}\n" in s)
            directory = re.search(r"working-directory: (.+)", step)[1].replace("${{ matrix.module }}", module)
            self.assertEqual(directory, f"{module}/frontend")
            shell = re.search(r"shell: (.+)", step)[1]
            self.assertEqual(shell, f"bash --noprofile --norc ../../{wrapper} {{0}}")
            with tempfile.TemporaryDirectory() as tmp:
                work = Path(tmp) / directory
                work.mkdir(parents=True)
                apt = Path(tmp) / "apt"
                config = apt / "apt.conf.d"
                config.mkdir(parents=True)
                source = apt / "sources.list.d/ubuntu.sources"
                source.parent.mkdir()
                other = source.with_name("microsoft-prod.list")
                other.write_text("deb https://packages.microsoft.com/ubuntu/24.04/prod noble main\n")
                script = Path(tmp) / wrapper
                script.parent.mkdir(parents=True)
                script.write_text((root / wrapper).read_text().replace("/etc/apt/", f"{apt}/"))
                sudo = Path(tmp) / "sudo"
                sudo.write_text('#!/bin/sh\ncase "$1" in mktemp|tee|rm) exec "$@";; *) exit 99;; esac\n')
                sudo.chmod(0o755)
                step_file = work / "step.sh"
                step_file.write_text(install + "\n")
                command = Path(tmp) / install.split()[0]
                command.write_text('#!/bin/sh\ncat "$APT"/apt.conf.d/* > observed\nexit "$RESULT"\n')
                command.chmod(0o755)
                env = dict(os.environ, PATH=tmp + os.pathsep + os.environ["PATH"], APT=str(apt),
                           GITHUB_ACTIONS="true", RUNNER_OS="Linux")
                args = shell.format("step.sh").split()
                self.assertNotEqual(0, subprocess.run(args, cwd=work, env=env).returncode)
                self.assertFalse((work / "observed").exists())
                source.write_text("Signed-By: /usr/share/keyrings/ubuntu-archive-keyring.gpg\n")
                for status in (0, 42):
                    result = subprocess.run(args, cwd=work, env=dict(env, RESULT=str(status)))
                    self.assertEqual(status, result.returncode)
                    observed = work / "observed"
                    self.assertEqual(observed.read_text().splitlines(), [
                        f'Dir::Etc::sourcelist "{source}";', 'Dir::Etc::sourceparts "-";',
                        'APT::Get::List-Cleanup "false";', 'APT::Update::Error-Mode "any";',
                    ])
                    observed.unlink()
                    self.assertEqual([], list(config.iterdir()))
                    self.assertEqual("Signed-By: /usr/share/keyrings/ubuntu-archive-keyring.gpg\n", source.read_text())
                    self.assertIn("packages.microsoft.com", other.read_text())


class BrowserArchiveTest(unittest.TestCase):
    def job(self) -> str:
        return next(job for job in MODULE.workflow_jobs(SCRIPT.parents[2])
                    if job.startswith("  frontend-deterministic:"))

    def script(self) -> str:
        step = next(step for step in re.split(r"(?m)^      - ", self.job())
                    if step.startswith("name: Configure Console, Develop and Manager Ubuntu archive\n"))
        return textwrap.dedent(step.split("        run: |\n", 1)[1])

    def test_preserves_full_installation_and_console_develop_manager_scope(self) -> None:
        self.assertEqual([], MODULE.validate_browser_archive([self.job()]))
        for before, after in (
            ("name: Configure Console, Develop and Manager Ubuntu archive", "name: Unregistered archive choice"),
            (" || matrix.module == 'develop'", ""),
            (" || matrix.module == 'manager'", ""),
            ("matrix.module == 'console' || ", ""),
            ("matrix.module == 'console' || matrix.module == 'develop' || matrix.module == 'manager'", "matrix.playwright == true"),
            ("https://archive.ubuntu.com/ubuntu/", "http://azure.archive.ubuntu.com/ubuntu/"),
            ("test -f /etc/apt/apt-mirrors.txt", "true"),
            ("grep -Fxq 'URIs: mirror+file:/etc/apt/apt-mirrors.txt'", "echo"),
            ("playwright install --with-deps chromium", "playwright install chromium"),
        ):
            with self.subTest(after=after):
                self.assertTrue(MODULE.validate_browser_archive([self.job().replace(before, after)]))
        self.assertEqual([], MODULE.validate_browser_archive(["  unrelated:\n"]))

    def run_preparation(self, directory: Path, *, mirror=True, expected_source=True, diagnostics_ok=True):
        apt = directory / "apt"
        (apt / "sources.list.d").mkdir(parents=True)
        original = ("http://azure.archive.ubuntu.com/ubuntu/\tpriority:1\n"
                    "https://archive.ubuntu.com/ubuntu/\tpriority:2\n"
                    "https://security.ubuntu.com/ubuntu/\tpriority:3\n")
        if mirror:
            (apt / "apt-mirrors.txt").write_text(original)
        uri = f"mirror+file:{apt}/apt-mirrors.txt" if expected_source else "https://example.invalid/ubuntu/"
        source = (f"Types: deb\nURIs: {uri}\nSuites: noble noble-updates noble-backports noble-security\n"
                  "Components: main universe restricted multiverse\nSigned-By: /usr/share/keyrings/ubuntu-archive-keyring.gpg\n")
        (apt / "sources.list.d/ubuntu.sources").write_text(source)
        other = apt / "sources.list.d/other.list"
        other.write_text("deb [signed-by=/other.gpg] https://example.invalid/other noble main\n")
        binaries = directory / "bin"
        binaries.mkdir()
        for name, body in {"sudo": 'exec "$@"', "apt-config": "exit 0" if diagnostics_ok else "exit 9"}.items():
            command = binaries / name
            command.write_text("#!/bin/sh\n" + body + "\n")
            command.chmod(0o755)
        result = subprocess.run(["bash", "-c", self.script().replace("/etc/apt/", str(apt) + "/")],
                                env={**os.environ, "PATH": str(binaries) + os.pathsep + os.environ["PATH"]},
                                text=True, capture_output=True)
        self.assertEqual(source, (apt / "sources.list.d/ubuntu.sources").read_text())
        self.assertEqual("deb [signed-by=/other.gpg] https://example.invalid/other noble main\n", other.read_text())
        return result, apt / "apt-mirrors.txt", original

    def test_changes_only_mirror_list_preserving_suites_components_and_signature(self) -> None:
        with tempfile.TemporaryDirectory() as directory:
            result, mirror, _ = self.run_preparation(Path(directory))
            self.assertEqual(0, result.returncode, result.stderr)
            self.assertEqual("https://archive.ubuntu.com/ubuntu/\n", mirror.read_text())

    def test_rejects_missing_or_unexpected_runner_sources_before_mutation(self) -> None:
        for arguments in ({"mirror": False}, {"expected_source": False}, {"diagnostics_ok": False}):
            with self.subTest(arguments=arguments), tempfile.TemporaryDirectory() as directory:
                result, mirror, original = self.run_preparation(Path(directory), **arguments)
                self.assertNotEqual(0, result.returncode)
                self.assertEqual(original if arguments.get("mirror", True) else None,
                                 mirror.read_text() if mirror.exists() else None)


class IndependentFrontendJobsTest(unittest.TestCase):
    def jobs(self) -> list[str]:
        return [job for job in MODULE.workflow_jobs(SCRIPT.parents[2])
                if job.startswith(("  frontend-ci-registration:\n", "  platform-build-scope:\n", "  platform-consistency:\n"))]

    def test_real_workflow_registers_independent_frontend_registration(self) -> None:
        self.assertEqual([], MODULE.validate_independent_frontend_jobs(self.jobs()))
        registration = next(job for job in self.jobs() if job.startswith("  frontend-ci-registration:"))
        step = next(step for step in registration.split("      - name: ") if "id: frontends" in step)
        self.assertIn("actions: read", registration)
        self.assertIn("ADDP_CI_GH_TOKEN: ${{ ((github.event_name == 'push' && github.ref == 'refs/heads/main') || (github.event_name == 'pull_request' && github.run_attempt == 1)) && github.token || '' }}", step)

    def test_rejects_missing_or_duplicate_jobs(self) -> None:
        jobs = self.jobs()
        self.assertTrue(MODULE.validate_independent_frontend_jobs([]))
        self.assertTrue(MODULE.validate_independent_frontend_jobs(jobs + jobs))

    def test_registration_requires_the_upstream_decision(self) -> None:
        for field in ("frontend_scope: ", "steps.selection.outputs.frontend_scope",
                      "needs: platform-build-scope", "outputs.frontend_scope != 'backend-only'",
                      "outputs.image_control != 'true'", "--owner-go-runners"):
            with self.subTest(field=field):
                jobs = [job.replace(field, "missing") for job in self.jobs()]
                self.assertTrue(MODULE.validate_independent_frontend_jobs(jobs))

    def test_image_only_registration_cannot_be_lost_or_masked(self) -> None:
        jobs = self.jobs()
        for old, new in (
            ("image_control: ${{ steps.image_control.outputs.only }}", "image_control: true"),
            ("id: image-registration", "id: missing"),
            ("if: steps.image_control.outputs.only == 'true'", "if: always()"),
            ("run: make test-frontend-ci-registration", "run: make test-frontend-ci-registration || true"),
        ):
            with self.subTest(old=old):
                changed = [job.replace(old, new) if job.startswith("  platform-") else job for job in jobs]
                self.assertNotEqual(jobs, changed)
                self.assertTrue(MODULE.validate_independent_frontend_jobs(changed))

    def test_image_registration_uses_same_range_and_requires_success(self) -> None:
        scope, platform = (next(job for job in self.jobs() if job.startswith(f"  {name}:"))
                           for name in ("platform-build-scope", "platform-consistency"))

        def step(job, name):
            match, = (item for item in job.split("\n      - ") if item.startswith(f"name: {name}\n"))
            return match.strip()

        selector = step(scope, "Select image-only CI scope")
        # Scope inherits the resolved base via GITHUB_ENV. The downstream job
        # must receive that same value through the scope job's output.
        self.assertIn("main_base: ${{ steps.main_base.outputs.base }}", scope)
        forwarded = "          ADDP_CI_MAIN_BASE: ${{ needs.platform-build-scope.outputs.main_base }}"
        downstream = step(platform, "Select image-only CI scope").splitlines()
        self.assertNotIn("ADDP_CI_MAIN_BASE:", selector)
        self.assertEqual(downstream.count(forwarded), 1)
        downstream.remove(forwarded)
        self.assertEqual(selector.splitlines(), downstream)
        self.assertIn("run: python3 scripts/ci/select-image-services.py --image-control-scope", selector)
        require = step(platform, "Require the selected platform checks")
        self.assertIn("IMAGE_ONLY: ${{ steps.image_control.outputs.only }}", require)
        self.assertIn("IMAGE_REGISTRATION: ${{ steps.image-registration.outcome }}", require)
        command = require.split("        run: |\n", 1)[1]
        for only, outcome, success in (("true", "success", True), ("true", "failure", False),
                                       ("true", "skipped", False), ("true", "", False),
                                       ("false", "skipped", True)):
            with self.subTest(only=only, outcome=outcome):
                result = subprocess.run(["bash", "-e", "-c", command], capture_output=True,
                                        env={**os.environ, "CHECKS": "full", "FULL": "success",
                                             "IMAGE_ONLY": only, "IMAGE_REGISTRATION": outcome})
                self.assertEqual(result.returncode == 0, success, result.stdout)

    def test_rejects_platform_dependencies_and_skips(self) -> None:
        for field in ['needs: platform-consistency', "if: false", 'services: {}',
                      'strategy: {}', 'continue-on-error: true']:
            with self.subTest(field=field):
                jobs = [job.replace('    steps:', f'    {field}\n    steps:') for job in self.jobs()]
                self.assertTrue(MODULE.validate_independent_frontend_jobs(jobs))

    def test_rejects_omitted_conditional_or_masked_standard_commands(self) -> None:
        target = 'test-frontend-ci-registration'
        for replacement in ['run: true', f"if: false\n        run: make {target}",
                            f'run: make {target} || true', 'run: make test-platform']:
            with self.subTest(target=target, replacement=replacement):
                jobs = [job.replace(f'run: make {target}', replacement)
                        if job.startswith("  frontend-ci-registration:") else job for job in self.jobs()]
                self.assertTrue(MODULE.validate_independent_frontend_jobs(jobs))

    def test_rejects_missing_or_conditional_summary(self) -> None:
        for before, after in [('if: always()', 'if: success()'),
                              ('uses: ./.github/actions/ci-gate-summary', 'run: true'),
                              ('status: ${{ job.status }}', 'status: success'),
                              ('status: ${{ job.status }}', 'selected: false\n          status: ${{ job.status }}')]:
            with self.subTest(after=after):
                self.assertTrue(MODULE.validate_independent_frontend_jobs(
                    [job.replace(before, after) for job in self.jobs()]))

    def test_rejects_runner_or_budget_drift(self) -> None:
        for before, after in [('runs-on: ubuntu-24.04', 'runs-on: macos-latest'),
                              ('timeout-minutes: 10', 'timeout-minutes: 20')]:
            with self.subTest(after=after):
                self.assertTrue(MODULE.validate_independent_frontend_jobs(
                    [job.replace(before, after) for job in self.jobs()]))

    def test_common_frontend_contracts_run_once_in_full_or_frontend_scope(self) -> None:
        repository = SCRIPT.parents[2]
        makefile = (repository / 'Makefile').read_text()
        recipe = re.search(r'(?m)^test-platform-checks:[^\n]*\n((?:\t[^\n]*\n)+)', makefile)
        self.assertIsNotNone(recipe)
        self.assertEqual(1, recipe[1].splitlines().count('\t@$(MAKE) test-common-frontend'))
        jobs = [job for job in MODULE.workflow_jobs(repository) if 'make test-common-frontend' in job]
        self.assertEqual(1, len(jobs))
        job = jobs[0]
        self.assertTrue(job.startswith('  platform-consistency:'))
        self.assertEqual(1, job.count('make test-common-frontend'))
        steps = [step for step in job.split('\n      - ')
                 if "        if: steps.changed-whitespace.outputs.platform_checks == 'frontend'" in step.splitlines()]
        self.assertEqual(2, len(steps))
        self.assertIn('uses: actions/setup-node@', steps[0])
        self.assertIn('node-version-file: .node-version', steps[0])
        self.assertIn('id: frontend-gate', steps[1])
        self.assertIn('          make test-common-frontend', steps[1].splitlines())
        self.assertIn('steps.changed-whitespace.outputs.manager_labels', steps[1])
        self.assertIn('scripts.test.manager-img-online_test.ManagerIMGTests.test_browser_locators_match_actual_chinese_and_english_labels', steps[1])
        self.assertNotIn('continue-on-error:', ''.join(steps))
        self.assertIn('FRONTEND: ${{ steps.frontend-gate.outcome }}', job)
        self.assertIn('frontend) result=$FRONTEND ;;', job)


if __name__ == "__main__":
    unittest.main()
