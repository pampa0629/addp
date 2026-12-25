#!/usr/bin/env python3
"""Verify deterministic Python module gates are registered in Make and CI."""

from __future__ import annotations

import argparse
import re
import subprocess
import sys
from pathlib import Path


class RegistrationError(RuntimeError):
    pass


PYTHON_GATE_ACTION = "uses: ./.github/actions/prepare-python-gate"
MODULE_GATE_SELECTOR = "python3 scripts/ci/select-module-gate.py"


def git_files(repository: Path, *patterns: str) -> list[str]:
    result = subprocess.run(
        ["git", "ls-files", "--", *patterns],
        cwd=repository,
        check=True,
        capture_output=True,
        text=True,
    )
    return [line for line in result.stdout.splitlines() if line]


def discover_python_modules(repository: Path) -> list[tuple[str, str]]:
    discovered = {}
    for path in git_files(repository, "*/pyproject.toml", "*/backend/requirements.txt"):
        owner = path.split("/", 1)[0]
        discovered[owner] = (owner, path)
    # A named Make target opts an owner runtime into the deterministic gate contract.
    makefile = (repository / "Makefile").read_text(encoding="utf-8")
    for path in git_files(repository, "*/*/requirements.txt"):
        runtime = Path(path).parent.name
        if make_dependencies(makefile, f"test-{runtime}") is not None:
            discovered[runtime] = (runtime, path)
    if not discovered:
        raise RegistrationError("no tracked Python module manifests found")
    return [discovered[owner] for owner in sorted(discovered)]


def make_dependencies(makefile: str, target: str) -> list[str] | None:
    logical = re.sub(r"\\\n\s*", " ", makefile)
    match = re.search(rf"(?m)^{re.escape(target)}\s*:(?P<dependencies>[^\n]*)", logical)
    return match.group("dependencies").split() if match else None


def workflow_jobs(repository: Path) -> list[str]:
    jobs = []
    for path in sorted((repository / ".github/workflows").glob("*.y*ml")):
        content = path.read_text(encoding="utf-8")
        matches = list(re.finditer(r"(?m)^  [a-zA-Z0-9_-]+:\s*$", content))
        jobs.extend(
            content[
                match.start() : (
                    matches[index + 1].start() if index + 1 < len(matches) else len(content)
                )
            ]
            for index, match in enumerate(matches)
        )
    return jobs


def workflow_steps(job: str) -> list[tuple[int, str]]:
    matches = list(re.finditer(r"(?m)^      - ", job))
    return [
        (match.start(), job[match.start():matches[index + 1].start() if index + 1 < len(matches) else len(job)])
        for index, match in enumerate(matches)
    ]


def step_setting(step: str, name: str) -> str:
    match = re.search(rf"(?m)^\s+{re.escape(name)}:\s*(.*?)\s*$", step)
    return match.group(1).strip("\"'") if match else ""


def validate_topology_capacity(repository: Path) -> list[str]:
    """Keep the manual matrix separate from ordinary Python/Online gates."""
    required = {
        'Makefile': ('test-vector-topology-capacity:', 'test-vector-topology-capacity-runner:',
                     'test_topology_capacity.py', '@$(MAKE) test-vector-topology-capacity-runner'),
        '.github/workflows/vector-topology-capacity.yml': ('  workflow_dispatch:',
                     'run: make test-vector-topology-capacity\n', 'run: make test-vector-topology-capacity-runner',
                     'runs-on: ubuntu-24.04', 'if: always()', 'actions/upload-artifact@',
                     'default: all', '          - compose-grid-512-normalize-chains', 'TOPOLOGY_CAPACITY_CASE: ${{ inputs.case }}',
                     'default: matrix', '          - observation', '          - comparison', '          - chains', '          - normalize\n', '          - normalize-chains', '          - endpoint-snapping',
                     'timeout-minutes: 90', 'fetch-depth: 0', 'TOPOLOGY_CAPACITY_PROFILE: ${{ inputs.profile }}'),
        'scripts/test/vector-topology-capacity.py': ('def endpoint_matrix():', 'def run_endpoint_worker(', 'def verify_endpoint_output(',
                     "ENDPOINT_SCHEMA = 'addp.vector-topology-capacity/v6'", "'loaded_endpoint_matches_source'", 'source_frames_sha256',
                     'CPUS = 4', 'MEMORY = 2 << 30', 'SECONDS = 180',
                     "SCHEMA = 'addp.vector-topology-capacity/v3'",
                     "'--memory-swap'", "'--network', 'none'", "'sh', 'container_entrypoint.sh'",
                     'frame_digest(frame) == before', 'verify_output(case, target)',
                     "enumerate(('ABC', 'BCA', 'CAB'), 1)", 'def observation_summary(groups):', 'def comparison_summary(groups, sources, proof):',
                     "def loaded_implementation_identity(module, operator='self'):", 'def comparison_image_proof(base, old):',
                     'def comparison_sources(repository):', 'BATCHED_COMMIT =', 'LEGACY_COMMIT =',
                     'old_image_attempted = True', 'report[\'comparison_image_proof\'] = comparison_image_proof(base, old)',
                     "if profile == 'chains':", 'def chain_matrix():', 'def verify_chain_output(case, path, port):',
                     "'loaded_merge_matches_source'", "report.get('chain_implementation')",
                     "['road','grade']", "('result','members')",
                     "NORMALIZE_SCHEMA = 'addp.vector-topology-capacity/v4'", "if profile == 'normalize':",
                     "COMPOSITION_SCHEMA = 'addp.vector-topology-capacity/v5'", 'def composition_matrix():',
                     'def run_composition_worker(', 'def verify_composition_output(case, path, port):',
                     "def measurement_plan(profile, case_key='all'):", 'COMPOSITION_SINGLE_CASE =',
                     'single case selection is restricted', "'case_selection': case_key",
                     'ogr.Feature.IsFieldSetAndNotNull', 'encoder = json.JSONEncoder(sort_keys=True).encode',
                     "report.get('composition_implementation')", 'def validate_composition_worker(',
                     'def normalize_matrix():', 'def normalize_counts(case):', 'def normalize_expected(case, port):',
                     'def verify_normalize_output(case, path, port):', 'def run_dual_worker(',
                     "'loaded_normalize_matches_source'", "report.get('normalization_implementation')"),
        'engines/geopython-workflow/test_topology_capacity.py': ('test_endpoint_capacity_native_full_double_source_double_output_unwrapped',
                     'test_endpoint_capacity_native_rejects_real_saved_corruption',
                     'test_topology_capacity_native_oracle_rejects_real_saved_corruption',
                     'test_topology_capacity_native_observer_modes_preserve_exact_result',
                     'test_topology_capacity_native_comparison_variants_keep_exact_oracle',
                     'test_chain_capacity_native_dual_outputs_and_unwrapped_production',
                     'test_chain_capacity_native_rejects_real_dual_output_corruption',
                     'test_normalize_capacity_native_dual_output_exact_oracle_unwrapped',
                     'test_normalize_capacity_native_rejects_real_dual_output_corruption',
                     'test_composition_capacity_native_three_outputs_exact_oracle_unwrapped',
                     'test_composition_capacity_native_rejects_real_three_output_corruption',
                     'test_composition_capacity_native_indexed_reader_matches_frozen_scalar_full_digest',
                     'test_composition_capacity_native_reader_keeps_null_int64_boolean_unicode_and_signed_zero',),
    }
    errors = []
    for name, fragments in required.items():
        path = repository / name
        if not path.is_file() or any(fragment not in path.read_text() for fragment in fragments):
            errors.append(f'{name}: manual line topology capacity registration is incomplete')
    workflow = repository / '.github/workflows/vector-topology-capacity.yml'
    if workflow.is_file() and re.search(r'(?m)^  (?:push|pull_request|schedule):', workflow.read_text()):
        errors.append('line topology capacity must be manual only')
    if workflow.is_file():
        steps = workflow_steps(workflow.read_text())
        node_steps = [offset for offset, step in steps
                      if step_setting(step, 'uses').startswith('actions/setup-node@')
                      and step_setting(step, 'node-version-file') == '.node-version'
                      and not step_setting(step, 'if')]
        gates = [offset for offset, step in steps
                 if step_setting(step, 'run') in ('make test-vector-topology-capacity', 'make test-vector-topology-capacity-runner')]
        if len(node_steps) != 1 or any(node_steps[0] >= gate for gate in gates):
            errors.append('line topology capacity requires unconditional Node setup from .node-version before its gates')
    make = (repository / 'Makefile').read_text() if (repository / 'Makefile').is_file() else ''
    if 'test-vector-topology-capacity' in (make_dependencies(make, 'test') or []):
        errors.append('large line capacity must not run in the ordinary test gate')
    return errors


def validate_registration(repository: Path) -> list[str]:
    makefile = (repository / "Makefile").read_text(encoding="utf-8")
    jobs = workflow_jobs(repository)
    root_dependencies = make_dependencies(makefile, "test") or []
    errors = validate_topology_capacity(repository) if (repository / 'engines/geopython-workflow/requirements.txt').is_file() else []
    fastapi_environments = []
    for owner, manifest in discover_python_modules(repository):
        eval_target = f"test-{owner}-eval"
        target = eval_target if make_dependencies(makefile, eval_target) is not None else f"test-{owner}"
        if make_dependencies(makefile, target) is None:
            errors.append(f"{manifest}: Makefile target {target} is missing")
        if target not in root_dependencies:
            errors.append(f"{manifest}: root test dependency {target} is missing")
        target_job = next(
            (
                job
                for job in jobs
                if re.search(rf"(?m)^\s*(?:-\s*)?run:\s*make\s+{re.escape(target)}\s*$", job)
            ),
            None,
        )
        if target_job is None:
            errors.append(f"{manifest}: GitHub Actions target {target} is missing")
            continue
        if PYTHON_GATE_ACTION not in target_job:
            errors.append(f"{manifest}: Python gate setup action is missing from {target} job")
        if (repository / Path(manifest).parent / "openapi.json").is_file():
            owner_setup = next((step for _, step in workflow_steps(target_job) if PYTHON_GATE_ACTION in step), "")
            fastapi_environments.append((manifest, owner_setup))
        selector_owner = manifest.split("/", 1)[0]
        if "    needs: platform-build-scope\n" in target_job:
            output = owner.replace("-", "_")
            binding = f"    if: needs.platform-build-scope.outputs.{output} == 'true'\n"
            source = next((job for job in jobs if job.startswith("  platform-build-scope:\n")), "")
            selectors = (
                (output, "run", f"python3 scripts/ci/select-module-gate.py --module {selector_owner}"),
                ("runtimes", output, "python3 scripts/test/changed-gate.py --runtime-jobs"),
            )
            steps = {step_setting(step, "id"): step for _, step in workflow_steps(source)}
            if binding not in target_job or not any(
                f"      {output}: ${{{{ steps.{step_id}.outputs.{field} }}}}" in source.splitlines()
                and step_setting(steps.get(step_id, ""), "run") == command
                and not re.search(r"(?m)^        (?:if|continue-on-error):", steps[step_id])
                for step_id, field, command in selectors
            ):
                errors.append(f"{manifest}: Python selection must wire its own output before allocating a runner")
            continue
        if not re.search(
            rf"{re.escape(MODULE_GATE_SELECTOR)}\s+--module\s+['\"]?{re.escape(selector_owner)}['\"]?",
            target_job,
        ):
            errors.append(f"{manifest}: shared module change selector is missing")

    if fastapi_environments:
        coverage = re.search(r"(?m)^test-swagger:[^\n]*\n(?P<recipe>(?:\t[^\n]*\n)*)", makefile)
        authorization = re.search(r"(?m)^test-authorization:[^\n]*\n(?P<recipe>(?:\t[^\n]*\n)*)", makefile)
        if (
            not coverage or not authorization
            or "python3 scripts/test/swagger-route-coverage_test.py" not in coverage.group("recipe")
            or not any(
                line.startswith("\t@bash scripts/swagger/check-route-coverage.sh ")
                and (line.rstrip().endswith(" all") or "ADDP_SWAGGER_TARGETS" in line)
                for line in coverage.group("recipe").splitlines()
            )
            or "$(MAKE) test-swagger" not in authorization.group("recipe")
            or not (repository / "scripts/test/swagger-route-coverage_test.py").is_file()
        ):
            errors.append("FastAPI Swagger checks must retain their regression and coverage entry in test-authorization")
        platform_check = re.compile(r"(?m)^\s*(?:-\s*)?run:\s*make test-platform-checks\s*$")
        platform_jobs = [job for job in jobs if platform_check.search(job)]
        for manifest, owner_setup in fastapi_environments:
            for job in platform_jobs or [""]:
                steps = workflow_steps(job)
                gate = next(((start, step) for start, step in steps if platform_check.search(step)), None)
                if not any(
                    gate and start < gate[0]
                    and PYTHON_GATE_ACTION in step
                    and (
                        step_setting(step, "if") == step_setting(gate[1], "if")
                        or (
                            step_setting(gate[1], "if") in step_setting(step, "if")
                            and (
                                f"contains(steps.changed-whitespace.outputs.swagger_targets, '{Path(manifest).parts[0]}')"
                                in step_setting(step, "if")
                                or f"contains(steps.changed-whitespace.outputs.platform_prepare_targets, '{Path(manifest).parts[0]}')"
                                in step_setting(step, "if")
                            )
                        )
                    )
                    and not re.search(r"(?m)^\s+continue-on-error:", step)
                    and step_setting(step, "venv-path") == str(Path(manifest).parent / "venv")
                    and step_setting(step, "requirements-file") == manifest
                    and step_setting(step, "python-version") == step_setting(owner_setup, "python-version")
                    for start, step in steps
                ):
                    errors.append(f"{Path(manifest).parent}/openapi.json: platform Swagger checks require the owner Python environment in the same scope before make test-platform-checks")
    return errors


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser()
    parser.add_argument("--repository", type=Path, default=Path.cwd())
    return parser.parse_args()


def main() -> int:
    repository = parse_args().repository.resolve()
    try:
        errors = validate_registration(repository)
        count = len(discover_python_modules(repository))
    except (RegistrationError, subprocess.CalledProcessError) as error:
        print(f"Python CI registration check failed: {error}", file=sys.stderr)
        return 1
    if errors:
        for error in errors:
            print(f"Python CI registration check failed: {error}", file=sys.stderr)
        return 1
    print(f"Python CI registration check passed: {count} modules are registered.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
