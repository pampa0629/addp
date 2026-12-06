import importlib.util
import tempfile
import unittest
from pathlib import Path


SCRIPT = Path(__file__).with_name("check-release-ci-registration.py")
SPEC = importlib.util.spec_from_file_location("release_ci_registration", SCRIPT)
MODULE = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(MODULE)


class ReleaseCIRegistrationTest(unittest.TestCase):
    def setUp(self) -> None:
        self.temporary = tempfile.TemporaryDirectory(prefix="addp-release-ci-")
        self.repository = Path(self.temporary.name)
        self._write(
            "scripts/test/release-gate.py",
            "SUITES = {\n"
            "    'common-python-cli': Suite(target='test-common-python-cli-release', workflow_job='cli-product-macos-verification'),\n"
            "    'agent-evaluation': Suite(target='test-agent-eval-release'),\n"
            "}\n",
        )
        self._write(
            "Makefile",
            ".PHONY: test-release\n"
            "test-release:\n"
            '\t@python3 scripts/test/release-gate.py --suite "$(RELEASE_SUITE)"\n\n'
            "test-common-python-cli-release:\n\t@true\n\n"
            "test-agent-eval-release:\n\t@true\n\n"
            "test-release-runner:\n"
            "\t@python3 -m unittest scripts/test/release-gate_test.py scripts/test/workflow-security-gate_test.py scripts/ci/check-release-ci-registration_test.py\n"
            "\t@python3 scripts/ci/check-release-ci-registration.py --repository .\n\n"
            "test-platform-checks:\n"
            "\t@$(MAKE) test-release-runner\n"
            "\t@$(MAKE) test-workflow-security\n\n"
            "test-workflow-security:\n"
            '\t@python3 scripts/test/workflow-security-gate.py --repository "$(CURDIR)"\n',
        )
        self._write(
            "scripts/test/common-python-cli-release-gate.sh",
            '"$VENV_PYTHON" -m pip install "$WHEEL[dev,inference-langchain]"\n',
        )
        selection_when = "github.event_name != 'workflow_dispatch'"
        reporters = ""
        for job, owner, name in (
            ("cli-product-macos", "cli", "CLI product gate (macOS Keychain)"),
            ("system-iam-postgres", "system", "System IAM gate (PostgreSQL 15)"),
        ):
            reporters += (
                f"  {job}:\n    name: {name}\n    needs:\n      - selection\n      - {job}-verification\n"
                f"    if: >-\n      always() && ({selection_when})\n"
                f"      && !(needs.selection.result == 'success' && needs.selection.outputs.{owner} == 'false' "
                f"&& needs.{job}-verification.result == 'skipped')\n"
                "    steps:\n      - run: bash scripts/ci/report-selected-gate.sh\n"
            )
        self._write(
            ".github/workflows/release-and-t2-gates.yml",
            "jobs:\n"
            "  selection:\n"
            f"    if: {selection_when}\n"
            "    steps:\n"
            "      - name: Select CLI product gate\n"
            "        run: bash scripts/ci/select-gate-by-paths.sh scripts/test/release-gate.py system/backend/go.mod system/backend/go.sum\n"
            "  cli-product-macos-verification:\n"
            "    steps:\n"
            "      - run: make test-release RELEASE_SUITE=common-python-cli\n"
            "        env:\n"
            "          ADDP_RELEASE_ARTIFACT_DIR: /tmp/release\n"
            "      - uses: actions/upload-artifact@0123456789abcdef\n"
            "        with:\n"
            "          path: /tmp/release\n"
            "      - uses: ./.github/actions/ci-gate-summary\n"
            "        with:\n"
            "          details-file: /tmp/release/release-summary.md\n"
            "  system-iam-postgres-verification:\n"
            "    steps:\n"
            "      - name: Audit release workflow\n"
            "        run: make test-workflow-security\n"
            "      - uses: ./.github/actions/prepare-frontend-gate\n"
            "        with:\n"
            "          frontend-directory: workbench/frontend\n"
            "      - working-directory: portal/frontend\n"
            "        run: npm ci\n"
            "      - working-directory: workbench/frontend\n"
            "        run: npm exec --offline -- playwright install --with-deps chromium\n"
            "      - run: make test-system-iam-postgres\n" + reporters,
        )

    def tearDown(self) -> None:
        self.temporary.cleanup()

    def _write(self, relative_path: str, content: str) -> None:
        path = self.repository / relative_path
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content, encoding="utf-8")

    def test_required_reports_only_skip_for_known_unselected_verification(self) -> None:
        workflow = self.repository / ".github/workflows/release-and-t2-gates.yml"
        original = workflow.read_text(encoding="utf-8")
        self.assertEqual([], MODULE.validate_registration(self.repository))
        for job, owner in (("cli-product-macos", "cli"), ("system-iam-postgres", "system")):
            reporter = MODULE.workflow_job(original, job)
            for original_text, unsafe in (
                ("always() &&", "success() &&"),
                ("needs.selection.result == 'success' && ", ""),
                (f"needs.selection.outputs.{owner} == 'false'", f"needs.selection.outputs.{owner} != 'true'"),
                (f" && needs.{job}-verification.result == 'skipped'", ""),
            ):
                with self.subTest(job=job, unsafe=unsafe):
                    workflow.write_text(original.replace(reporter, reporter.replace(original_text, unsafe)), encoding="utf-8")
                    errors = MODULE.validate_registration(self.repository)
                    self.assertTrue(any(f"required check {job} must bypass" in error for error in errors), errors)

    def test_cli_gate_covers_system_fosite_dependency_files(self) -> None:
        workflow = self.repository / ".github/workflows/release-and-t2-gates.yml"
        original = workflow.read_text(encoding="utf-8")
        for dependency in ("system/backend/go.mod", "system/backend/go.sum"):
            with self.subTest(dependency=dependency):
                # Mentioning the path in another gate must not hide the CLI gap.
                workflow.write_text(
                    original.replace(" " + dependency, "")
                    .replace("  cli-product-macos-verification:",
                             f"      - name: Other gate\n        run: echo {dependency}\n  cli-product-macos-verification:"),
                    encoding="utf-8",
                )
                self.assertIn(
                    f"CLI T5 path selection must include {dependency}",
                    MODULE.validate_registration(self.repository),
                )
        workflow.write_text(original, encoding="utf-8")

    def test_accepts_complete_registration(self) -> None:
        self.assertEqual([], MODULE.validate_registration(self.repository))

    def test_requires_browser_setup_and_full_system_gate(self) -> None:
        relative = ".github/workflows/release-and-t2-gates.yml"
        original = (self.repository / relative).read_text(encoding="utf-8")
        for step in ("frontend-directory: workbench/frontend", "working-directory: portal/frontend",
                     "playwright install --with-deps chromium", "run: make test-system-iam-postgres"):
            with self.subTest(step=step):
                self._write(relative, original.replace(step, "# removed"))
                self.assertIn(
                    "System IAM job must prepare both locked frontends and Chromium before the complete PostgreSQL gate",
                    MODULE.validate_registration(self.repository),
                )

    def test_cli_wheel_tests_require_declared_inference_test_dependencies(self) -> None:
        gate = self.repository / "scripts/test/common-python-cli-release-gate.sh"
        original = gate.read_text()
        for changed in (
            original.replace("dev,inference-langchain", "dev"),
            original.replace('$WHEEL[dev,inference-langchain]', './common-python[dev,inference-langchain]'),
            "",
        ):
            with self.subTest(gate=changed):
                gate.write_text(changed)
                self.assertIn("CLI wheel tests must install dev and inference-langchain extras from the verified wheel", MODULE.validate_registration(self.repository))

    def test_rejects_manual_suite_in_any_workflow(self) -> None:
        for command in (
            "make test-release RELEASE_SUITE=agent-evaluation",
            "make test-release RELEASE_SUITE='agent-evaluation'",
            "make test-agent-eval-release",
        ):
            with self.subTest(command=command):
                self._write(
                    ".github/workflows/other.yaml",
                    f"jobs:\n  manual:\n    steps:\n      - run: |\n          {command}\n",
                )
                self.assertTrue(any(
                    "manual suite must not run in GitHub Actions" in error
                    for error in MODULE.validate_registration(self.repository)
                ))

    def test_rejects_missing_or_duplicate_audit_entry(self) -> None:
        cases = (
            ("Makefile", "\t@$(MAKE) test-workflow-security\n", "", "test-platform must run test-workflow-security"),
            ("Makefile", "workflow-security-gate.py", "other.py", "must call the shared audit script"),
            ("Makefile", "scripts/test/workflow-security-gate_test.py", "", "must run scripts/test/workflow-security-gate_test.py"),
            (".github/workflows/release-and-t2-gates.yml", "run: make test-workflow-security", "run: true", "System IAM job must call"),
            (".github/workflows/release-and-t2-gates.yml", "run: make test-workflow-security", "uses: zizmorcore/zizmor-action@sha", "must not duplicate"),
        )
        for relative, old, new, expected in cases:
            with self.subTest(expected=expected):
                path = self.repository / relative
                original = path.read_text(encoding="utf-8")
                try:
                    path.write_text(original.replace(old, new), encoding="utf-8")
                    self.assertTrue(any(expected in error for error in MODULE.validate_registration(self.repository)))
                finally:
                    path.write_text(original, encoding="utf-8")

    def test_rejects_missing_owner_target(self) -> None:
        makefile = self.repository / "Makefile"
        makefile.write_text(
            makefile.read_text(encoding="utf-8").replace(
                "test-agent-eval-release:\n\t@true\n\n", ""
            ),
            encoding="utf-8",
        )
        self.assertIn(
            "release suite agent-evaluation: Makefile owner target test-agent-eval-release is missing",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_owner_target_exposed_as_public_help_entry(self) -> None:
        makefile = self.repository / "Makefile"
        makefile.write_text(
            makefile.read_text(encoding="utf-8").replace(
                "test-agent-eval-release:\n",
                "test-agent-eval-release: ## direct public entry\n",
            ),
            encoding="utf-8",
        )
        self.assertIn(
            "release suite agent-evaluation: Makefile owner target "
            "test-agent-eval-release must remain internal to test-release",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_direct_cli_owner_invocation(self) -> None:
        workflow = self.repository / ".github/workflows/release-and-t2-gates.yml"
        workflow.write_text(
            workflow.read_text(encoding="utf-8").replace(
                "make test-release RELEASE_SUITE=common-python-cli",
                "make test-common-python-cli-release",
            ),
            encoding="utf-8",
        )
        errors = MODULE.validate_registration(self.repository)
        self.assertIn(
            "release suite common-python-cli: workflow must call the shared test-release entry",
            errors,
        )
        self.assertIn(
            "release suite common-python-cli: workflow must not bypass the shared test-release entry",
            errors,
        )

    def test_rejects_missing_shared_summary(self) -> None:
        workflow = self.repository / ".github/workflows/release-and-t2-gates.yml"
        workflow.write_text(
            workflow.read_text(encoding="utf-8").replace(
                "          details-file: /tmp/release/release-summary.md\n", ""
            ),
            encoding="utf-8",
        )
        self.assertIn(
            "release suite common-python-cli: workflow must attach the shared release summary",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_missing_evidence_upload(self) -> None:
        workflow = self.repository / ".github/workflows/release-and-t2-gates.yml"
        workflow.write_text(
            workflow.read_text(encoding="utf-8").replace(
                "      - uses: actions/upload-artifact@0123456789abcdef\n"
                "        with:\n"
                "          path: /tmp/release\n",
                "",
            ),
            encoding="utf-8",
        )
        self.assertIn(
            "release suite common-python-cli: workflow must archive release evidence",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_missing_declared_workflow_job(self) -> None:
        dispatcher = self.repository / "scripts/test/release-gate.py"
        dispatcher.write_text(
            dispatcher.read_text(encoding="utf-8").replace(
                "workflow_job='cli-product-macos-verification'",
                "workflow_job='missing-verification'",
            ),
            encoding="utf-8",
        )
        self.assertIn(
            "release suite common-python-cli: workflow job missing-verification is missing",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_unregistered_dispatcher_tests(self) -> None:
        makefile = self.repository / "Makefile"
        makefile.write_text(
            makefile.read_text(encoding="utf-8").replace(
                "scripts/test/release-gate_test.py ", ""
            ),
            encoding="utf-8",
        )
        self.assertIn(
            "Makefile test-release-runner must run scripts/test/release-gate_test.py",
            MODULE.validate_registration(self.repository),
        )

    def test_rejects_platform_gate_without_release_runner(self) -> None:
        makefile = self.repository / "Makefile"
        makefile.write_text(
            makefile.read_text(encoding="utf-8").replace(
                "\t@$(MAKE) test-release-runner\n", "\t@true\n"
            ),
            encoding="utf-8",
        )
        self.assertIn(
            "Makefile test-platform must run test-release-runner",
            MODULE.validate_registration(self.repository),
        )


if __name__ == "__main__":
    unittest.main()
