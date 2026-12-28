import importlib.util
import os
import subprocess
import tempfile
import textwrap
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
        workflow = (SCRIPT.parents[2] / ".github/workflows/release-and-t2-gates.yml").read_text(encoding="utf-8")
        selection = MODULE.workflow_job(workflow, "selection")
        policy = next(line for line in selection.splitlines() if line.startswith("    if: "))
        guard = selection[selection.index("      - name: Select release workflow audit"):]

        self._write(
            ".github/workflows/release-and-t2-gates.yml",
            "jobs:\n"
            "  selection:\n"
            f"{policy}\n"
            "    steps:\n"
            "      - name: Select CLI product gate\n"
            "        run: bash scripts/ci/select-gate-by-paths.sh scripts/test/release-gate.py system/backend/go.mod system/backend/go.sum\n"
            + guard
            + "".join(f"  {job}:\n{MODULE.workflow_job(workflow, job)}"
                      for job in ("cli-product-macos-verification", "system-iam-postgres-verification", "release-cli")),
        )

    def tearDown(self) -> None:
        self.temporary.cleanup()

    def _write(self, relative_path: str, content: str) -> None:
        path = self.repository / relative_path
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content, encoding="utf-8")

    def test_required_jobs_only_start_for_successful_selected_gate(self) -> None:
        workflow = self.repository / ".github/workflows/release-and-t2-gates.yml"
        original = workflow.read_text(encoding="utf-8")
        self.assertEqual([], MODULE.validate_registration(self.repository))
        for job, owner in (("cli-product-macos", "cli"), ("system-iam-postgres", "system")):
            verification = MODULE.workflow_job(original, job + "-verification")
            expected = (
                "(github.event_name != 'workflow_dispatch' || "
                "(inputs.release_suite != 'gaussdb-official-media' && "
                "inputs.release_suite != 'starrocks-admission' && "
                "inputs.release_suite != 'ftp-admission' && "
                "inputs.release_suite != 'trino-admission')) "
                "&& (startsWith(github.ref, 'refs/tags/v') || "
                f"(needs.selection.result == 'success' && needs.selection.outputs.{owner} == 'true'))"
            )
            condition = verification.split("    if: >-\n", 1)[1].split("\n    runs-on:", 1)[0]
            self.assertEqual(expected, " ".join(condition.split()))
            self.assertNotIn("always()", condition)
            self.assertNotIn("needs.selection.result != 'success'", condition)
            self.assertIn("needs.selection.result == 'success'", condition)
            self.assertIn(f"needs.selection.outputs.{owner} == 'true'", condition)

            for old, unsafe in (
                ("needs.selection.result == 'success'", "needs.selection.result != 'success'"),
                (f"needs.selection.outputs.{owner} == 'true'", f"needs.selection.outputs.{owner} != 'true'"),
                ("startsWith(github.ref, 'refs/tags/v') || ", ""),
            ):
                with self.subTest(job=job, unsafe=unsafe):
                    workflow.write_text(original.replace(verification, verification.replace(old, unsafe)), encoding="utf-8")
                    errors = MODULE.validate_registration(self.repository)
                    self.assertTrue(any(f"required check {job} must use" in error for error in errors), errors)
                    workflow.write_text(original, encoding="utf-8")

    def test_required_jobs_reject_masked_or_missing_evidence(self) -> None:
        workflow = self.repository / ".github/workflows/release-and-t2-gates.yml"
        original = workflow.read_text(encoding="utf-8")
        for old, unsafe, message in (
            ("ADDP_CI_JOB_STATUS: ${{ job.status }}", "ADDP_CI_JOB_STATUS: ${{ cancelled() }}", "missing verification evidence"),
            ("steps.archive-wheel.outcome", "steps.archive-wheel.conclusion", "missing verification evidence"),
            ("        id: verify-native-database", "        if: false\n        id: verify-native-database", "must actually execute verify-native-database"),
            ("        id: verify-wheel", "        continue-on-error: true\n        id: verify-wheel", "missing verification evidence"),
            ("name: Require successful selection\n        if: always()", "name: Require successful selection\n        if: success()", "missing verification evidence"),
            ("ADDP_CI_IAM_SELECTED: ${{ steps.system.outputs.run }}", "ADDP_CI_IAM_SELECTED: false", "must reject missing or invalid required gate outputs"),
            ("      - system-iam-postgres-verification\n", "", "CLI tag publication must wait"),
        ):
            with self.subTest(old=old):
                self.assertIn(old, original)
                workflow.write_text(original.replace(old, unsafe, 1), encoding="utf-8")
                self.assertTrue(any(message in error for error in MODULE.validate_registration(self.repository)), message)

    def test_required_jobs_run_the_shared_reporter_with_actual_outcomes(self) -> None:
        workflow = (self.repository / ".github/workflows/release-and-t2-gates.yml").read_text(encoding="utf-8")
        for job in ("cli-product-macos-verification", "system-iam-postgres-verification"):
            verification = MODULE.workflow_job(workflow, job)
            step = verification.split("      - name: Require verification evidence\n", 1)[1].split("      - ", 1)[0]
            command = textwrap.dedent(step.split("        run: |\n", 1)[1])
            for selection, selected, outcome, passed in (
                ("success", "true", "success", True),
                ("success", "true", "skipped", False),
                ("success", "true", "cancelled", False),
                ("success", "", "success", False),
                ("failure", "true", "success", False),
            ):
                with self.subTest(job=job, selection=selection, selected=selected, outcome=outcome):
                    result = subprocess.run(
                        ["bash", "-e", "-c", command], cwd=SCRIPT.parents[2],
                        env={**os.environ, "ADDP_CI_SELECTION_RESULT": selection,
                             "ADDP_CI_SELECTED": selected, "ADDP_CI_VERIFICATION_RESULT": outcome},
                        capture_output=True, text=True, check=False,
                    )
                    self.assertEqual(passed, result.returncode == 0, result.stdout + result.stderr)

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
            (".github/workflows/release-and-t2-gates.yml", "run: make test-workflow-security", "run: true", "Release selection must call"),
            (".github/workflows/release-and-t2-gates.yml", "steps.audit.outputs.run != 'false'", "false", "Release selection must call"),
            (".github/workflows/release-and-t2-gates.yml", "id: audit\n", "id: audit\n          ADDP_CI_FORCE: ${{ steps.system.outputs.run }}\n", "Release audit must be selected"),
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
                "          details-file: ${{ runner.temp }}/addp-cli-release-gate/release-summary.md\n", ""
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
                "        uses: actions/upload-artifact@",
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
