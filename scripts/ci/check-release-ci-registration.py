#!/usr/bin/env python3
"""Check the single ADDP T5 dispatch and reporting contract."""

from __future__ import annotations

import argparse
import ast
import re
from pathlib import Path
from typing import NamedTuple


class RegistrationError(RuntimeError):
    pass


class RegisteredSuite(NamedTuple):
    target: str
    workflow_job: str | None


def make_recipe(makefile: str, target: str) -> str | None:
    match = re.search(
        rf"(?ms)^{re.escape(target)}:[^\n]*\n(?P<recipe>(?:\t[^\n]*\n)+)",
        makefile,
    )
    return match.group("recipe") if match else None


def make_declaration(makefile: str, target: str) -> str | None:
    match = re.search(rf"(?m)^{re.escape(target)}:[^\n]*$", makefile)
    return match.group(0) if match else None


def registered_suites(dispatcher: Path) -> dict[str, RegisteredSuite]:
    tree = ast.parse(dispatcher.read_text(encoding="utf-8"), filename=str(dispatcher))
    suite_node: ast.Dict | None = None
    for node in tree.body:
        if isinstance(node, ast.AnnAssign) and isinstance(node.target, ast.Name):
            if node.target.id == "SUITES" and isinstance(node.value, ast.Dict):
                suite_node = node.value
                break
        if isinstance(node, ast.Assign) and any(
            isinstance(target, ast.Name) and target.id == "SUITES"
            for target in node.targets
        ):
            if isinstance(node.value, ast.Dict):
                suite_node = node.value
                break
    if suite_node is None:
        raise RegistrationError("scripts/test/release-gate.py SUITES registry is missing")

    suites: dict[str, RegisteredSuite] = {}
    for key, value in zip(suite_node.keys, suite_node.values, strict=True):
        if not isinstance(key, ast.Constant) or not isinstance(key.value, str):
            raise RegistrationError("release suite names must be string literals")
        if not isinstance(value, ast.Call):
            raise RegistrationError(f"release suite {key.value}: Suite declaration is invalid")
        target = next(
            (
                keyword.value.value
                for keyword in value.keywords
                if keyword.arg == "target"
                and isinstance(keyword.value, ast.Constant)
                and isinstance(keyword.value.value, str)
            ),
            None,
        )
        if target is None:
            raise RegistrationError(f"release suite {key.value}: owner target is missing")
        workflow_job = next(
            (
                keyword.value.value
                for keyword in value.keywords
                if keyword.arg == "workflow_job"
                and isinstance(keyword.value, ast.Constant)
                and isinstance(keyword.value.value, str)
            ),
            None,
        )
        suites[key.value] = RegisteredSuite(
            target=target,
            workflow_job=workflow_job,
        )
    return suites


def workflow_job(workflow: str, job_name: str) -> str:
    match = re.search(
        rf"(?ms)^  {re.escape(job_name)}:\s*\n(?P<job>.*?)(?=^  [A-Za-z0-9_-]+:\s*$|\Z)",
        workflow,
    )
    return match.group("job") if match else ""


def validate_registration(repository: Path) -> list[str]:
    errors: list[str] = []
    dispatcher = repository / "scripts/test/release-gate.py"
    if not dispatcher.is_file():
        return ["scripts/test/release-gate.py is missing"]
    try:
        suites = registered_suites(dispatcher)
    except (RegistrationError, SyntaxError) as error:
        return [str(error)]
    if not suites:
        errors.append("release suite registry must not be empty")

    if "common-python-cli" in suites:
        cli_gate = repository / "scripts/test/common-python-cli-release-gate.sh"
        cli_source = cli_gate.read_text(encoding="utf-8") if cli_gate.is_file() else ""
        if not re.search(
            r'(?m)^"\$VENV_PYTHON" -m pip install[^\n]*"\$WHEEL\[dev,inference-langchain\]"',
            cli_source,
        ):
            errors.append("CLI wheel tests must install dev and inference-langchain extras from the verified wheel")

    makefile_path = repository / "Makefile"
    makefile = makefile_path.read_text(encoding="utf-8") if makefile_path.is_file() else ""
    aggregate_recipe = make_recipe(makefile, "test-release")
    if aggregate_recipe is None:
        errors.append("Makefile target test-release is missing")
    elif (
        "scripts/test/release-gate.py" not in aggregate_recipe
        or '--suite "$(RELEASE_SUITE)"' not in aggregate_recipe
    ):
        errors.append("Makefile test-release must dispatch RELEASE_SUITE through release-gate.py")

    for suite, registration in sorted(suites.items()):
        target = registration.target
        if make_recipe(makefile, target) is None:
            errors.append(f"release suite {suite}: Makefile owner target {target} is missing")
        elif "##" in (make_declaration(makefile, target) or ""):
            errors.append(
                f"release suite {suite}: Makefile owner target {target} "
                "must remain internal to test-release"
            )

    platform_recipe = make_recipe(makefile, "test-platform-checks") or ""
    runner_recipe = make_recipe(makefile, "test-release-runner")
    if runner_recipe is None:
        errors.append("Makefile target test-release-runner is missing")
        runner_recipe = ""
    for required in (
        "scripts/test/release-gate_test.py",
        "scripts/test/workflow-security-gate_test.py",
        "scripts/ci/check-release-ci-registration_test.py",
        "scripts/ci/check-release-ci-registration.py",
    ):
        if required not in runner_recipe:
            errors.append(f"Makefile test-release-runner must run {required}")
    if "test-release-runner" not in platform_recipe:
        errors.append("Makefile test-platform must run test-release-runner")
    if not re.search(r"(?m)^\t@?\$\(MAKE\)\s+test-workflow-security\s*$", platform_recipe):
        errors.append("Makefile test-platform must run test-workflow-security")
    audit_recipe = make_recipe(makefile, "test-workflow-security") or ""
    if not re.fullmatch(
        r'\t@?python3 scripts/test/workflow-security-gate\.py --repository "\$\(CURDIR\)"\n',
        audit_recipe,
    ):
        errors.append("Makefile test-workflow-security must call the shared audit script")

    workflow_path = repository / ".github/workflows/release-and-t2-gates.yml"
    workflow = workflow_path.read_text(encoding="utf-8") if workflow_path.is_file() else ""
    iam_job = workflow_job(workflow, "system-iam-postgres-verification")
    selection_job = workflow_job(workflow, "selection")
    audit = selection_job.partition("      - name: Select release workflow audit\n")[2].split(
        "      - name: Validate required gate selections", 1
    )[0]
    if (not all(fragment in audit for fragment in (
        "id: audit\n",
        """run: bash scripts/ci/select-gate-by-paths.sh "Release audit" '.github/workflows/release-and-t2-gates.yml' 'scripts/test/workflow-security-gate.py'""",
        "      - name: Audit release workflow\n        if: steps.audit.outputs.run != 'false'\n        run: make test-workflow-security\n",
    )) or "continue-on-error:" in audit or audit.count("        if:") != 1):
        errors.append("Release selection must call the shared workflow security gate")
    if "ADDP_CI_FORCE:" in audit:
        errors.append("Release audit must be selected by its own registered inputs")
    iam_browser_steps = (
        r"uses: \./\.github/actions/prepare-frontend-gate\n\s+with:\n\s+frontend-directory: workbench/frontend",
        r"working-directory: portal/frontend\n\s+run: npm ci\s*$",
        r"working-directory: workbench/frontend\n\s+run: npm exec --offline -- playwright install --with-deps chromium\s*$",
        r"run: make test-system-iam-postgres\s*$",
    )
    positions = [re.search(step, iam_job, re.MULTILINE) for step in iam_browser_steps]
    if not all(positions) or [match.start() for match in positions] != sorted(match.start() for match in positions):
        errors.append("System IAM job must prepare both locked frontends and Chromium before the complete PostgreSQL gate")
    if "zizmorcore/zizmor-action@" in workflow:
        errors.append("workflow must not duplicate the shared zizmor audit")
    for suite, registration in sorted(suites.items()):
        if registration.workflow_job is None:
            for path in sorted((repository / ".github/workflows").glob("*")):
                if path.suffix not in (".yml", ".yaml"):
                    continue
                content = path.read_text(encoding="utf-8")
                if re.search(
                    rf"\bRELEASE_SUITE\s*[:=]\s*['\"]?{re.escape(suite)}(?![\w-])"
                    rf"|(?<![\w-]){re.escape(registration.target)}(?![\w-])",
                    content,
                ):
                    errors.append(
                        f"release suite {suite}: manual suite must not run in GitHub Actions "
                        f"({path.relative_to(repository)})"
                    )
            continue
        job = workflow_job(workflow, registration.workflow_job)
        if not job:
            errors.append(
                f"release suite {suite}: workflow job {registration.workflow_job} is missing"
            )
            continue
        shared_command = f"make test-release RELEASE_SUITE={suite}"
        if shared_command not in job:
            errors.append(
                f"release suite {suite}: workflow must call the shared test-release entry"
            )
        if re.search(rf"\bmake\s+{re.escape(registration.target)}\b", job):
            errors.append(
                f"release suite {suite}: workflow must not bypass the shared test-release entry"
            )
        if "ADDP_RELEASE_ARTIFACT_DIR:" not in job:
            errors.append(
                f"release suite {suite}: workflow must configure the shared release artifact directory"
            )
        if "release-summary.md" not in job or "details-file:" not in job:
            errors.append(
                f"release suite {suite}: workflow must attach the shared release summary"
            )
        if "actions/upload-artifact@" not in job:
            errors.append(
                f"release suite {suite}: workflow must archive release evidence"
            )

    selection_when = re.search(r"(?m)^    if: (.+)$", selection_job)
    selection_dispatch_guard = re.search(
        r"(\(github\.event_name != 'workflow_dispatch' \|\| .+\))",
        selection_when[1] if selection_when else "",
    )
    selection_guard = selection_job.partition("      - name: Validate required gate selections\n")[2]
    # Scope the validation to this step. Later selection steps may legitimately
    # use `if:` or `continue-on-error`, and must not weaken the required-output
    # guard above.
    selection_validation = selection_guard.split("\n      - name: ", 1)[0]
    if not all(fragment in selection_validation for fragment in (
        "ADDP_CI_CLI_SELECTED: ${{ steps.cli.outputs.run }}",
        "ADDP_CI_IAM_SELECTED: ${{ steps.system.outputs.run }}",
        'for selected in "$ADDP_CI_CLI_SELECTED" "$ADDP_CI_IAM_SELECTED"; do',
        'if [[ "$selected" != true && "$selected" != false ]]; then',
        "exit 1",
    )) or re.search(r"(?m)^        (?:if|continue-on-error):", selection_validation):
        errors.append("selection must reject missing or invalid required gate outputs")
    for job_id, gate_name, owner, evidence in (
        ("cli-product-macos", "CLI product gate (macOS Keychain)", "cli", (
            ("verify-wheel", "run: make test-release RELEASE_SUITE=common-python-cli"),
            ("archive-wheel", "uses: actions/upload-artifact@"),
        )),
        ("system-iam-postgres", "System IAM gate (PostgreSQL 15)", "system", (
            ("verify-iam", "run: make test-system-iam-postgres"),
            ("verify-native-database", "run: make test-dev-platform-database"),
        )),
    ):
        verification = f"{job_id}-verification"
        job = workflow_job(workflow, verification)
        header, _, steps = job.partition("    steps:\n")
        condition = re.search(r"(?m)^    if: >-\n((?:^ {6}[^\n]+\n)+)", header)
        expected = (
            f"always() && {selection_dispatch_guard[1] if selection_dispatch_guard else ''} "
            "&& (cancelled() || startsWith(github.ref, 'refs/tags/v') || "
            f"needs.selection.result != 'success' || needs.selection.outputs.{owner} != 'false')"
        )
        if (
            f"    name: {gate_name}\n" not in header
            or workflow.count(f"    name: {gate_name}\n") != 1
            or workflow_job(workflow, job_id)
            or "    needs: selection\n" not in header
            or not selection_when or not condition or " ".join(condition[1].split()) != expected
        ):
            errors.append(f"required check {job_id} must use the actual verification job and bypass only known non-selection")

        parts = re.split(r"(?m)^      - ", steps)[1:]
        first = parts[0] if parts else ""
        report = next((step for step in parts if step.startswith("name: Require verification evidence\n")), "")
        selected = "ADDP_CI_SELECTED: ${{ needs.selection.outputs." + owner + " }}"
        selection = "ADDP_CI_SELECTION_RESULT: ${{ needs.selection.result }}"
        outcomes = " && ".join(f"steps.{step_id}.outcome == 'success'" for step_id, _ in evidence)
        result = "ADDP_CI_VERIFICATION_RESULT: ${{ job.status == 'cancelled' && 'cancelled' || (" + outcomes + ") && 'success' || 'failure' }}"
        if (
            not first.startswith("name: Require successful selection\n        if: always()\n")
            or not all(fragment in first for fragment in (
                selected, selection, "ADDP_CI_JOB_STATUS: ${{ job.status }}",
                'if [[ "$ADDP_CI_JOB_STATUS" != success || "$ADDP_CI_SELECTION_RESULT" != success || "$ADDP_CI_SELECTED" != true ]]; then',
                "exit 1",
            ))
            or not report.startswith("name: Require verification evidence\n        if: always()\n")
            or not all(fragment in report for fragment in (
                selected, selection, result, "bash scripts/ci/report-selected-gate.sh",
                '"$ADDP_CI_SELECTED" "$ADDP_CI_SELECTION_RESULT" "$ADDP_CI_VERIFICATION_RESULT"',
            ))
            or re.search(r"(?m)^ +continue-on-error:", job)
        ):
            errors.append(f"required check {job_id} must fail on invalid selection or missing verification evidence in its own job")
        for step_id, command in evidence:
            test_step = next((step for step in parts if f"        id: {step_id}\n" in step), "")
            if command not in test_step or re.search(r"(?m)^        if:", test_step):
                errors.append(f"required check {job_id} must actually execute {step_id}")

    release = workflow_job(workflow, "release-cli")
    if (
        "    if: startsWith(github.ref, 'refs/tags/v')\n" not in release
        or not re.search(
            r"(?m)^    needs:\n      - selection\n      - cli-product-macos-verification\n"
            r"      - cli-release-eligibility\n      - system-iam-postgres-verification\n",
            release,
        )
    ):
        errors.append("CLI tag publication must wait for eligibility and both actual verification jobs")

    cli_selection = re.search(
        r"(?ms)^      - name: Select CLI product gate\n(?P<step>.*?)(?=^      - |\Z)",
        selection_job,
    )
    cli_selection_source = cli_selection.group("step") if cli_selection else ""
    if "scripts/test/release-gate.py" not in cli_selection_source:
        errors.append("CLI T5 path selection must include the shared release dispatcher")
    # An immutable Fosite dependency upgrade must retain the paired CLI T5 gate.
    for dependency in ("system/backend/go.mod", "system/backend/go.sum"):
        if dependency not in cli_selection_source:
            errors.append(f"CLI T5 path selection must include {dependency}")
    return errors


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser()
    parser.add_argument("--repository", type=Path, required=True)
    return parser.parse_args()


def main() -> int:
    args = parse_args()
    errors = validate_registration(args.repository.resolve())
    if errors:
        for error in errors:
            print(f"release CI registration error: {error}")
        return 1
    print("Release CI registration is complete.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
