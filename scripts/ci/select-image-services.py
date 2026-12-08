#!/usr/bin/env python3
"""Select the baseline and change-affected product images for CI verification."""

from __future__ import annotations

import argparse
import json
import os
import re
import runpy
import shlex
import subprocess
import sys
from pathlib import Path


PLATFORM_WORKFLOW = ".github/workflows/platform-ci.yml"
FULL_BUILD_INPUTS = {
    ".dockerignore",
    PLATFORM_WORKFLOW,
    "Makefile",
    "scripts/build/build-images.sh",
    "scripts/build/compile.sh",
    "scripts/ci/select-image-services.py",
}
MAIN_EVENTS = {"push", "schedule", "workflow_dispatch"}
PRODUCT_IMAGE_STEP = "Verify selected product images"
HOSTED_RUNNER_EXCLUSIONS = {
    "supermap-workflow-engine",
}


def registered_services(repository: Path) -> list[tuple[str, str]]:
    script = (repository / "scripts/build/build-images.sh").read_text(encoding="utf-8")
    match = re.search(r"(?ms)^\s*local services=\(\n(?P<body>.*?)^\s*\)\s*$", script)
    if not match:
        raise RuntimeError("build-images.sh services registration is missing")
    entries = shlex.split(match.group("body"), comments=True)
    registrations = []
    for entry in entries:
        name, separator, directory = entry.partition(":")
        if not separator or not name or not directory:
            raise RuntimeError(f"invalid image service registration: {entry}")
        registrations.append((name, directory))
    return registrations


def select_services(
    repository: Path,
    registrations: list[tuple[str, str]],
    changed_paths: set[str],
) -> list[str]:
    available = {name for name, _ in registrations}
    selected: set[str] = set()
    hosted = available - HOSTED_RUNNER_EXCLUSIONS
    if FULL_BUILD_INPUTS.intersection(changed_paths):
        return [name for name, _ in registrations if name in hosted]

    if changed_paths & {"docker-compose.runtimes.yml", "scripts/test/jupyter-isolation.py",
                        "scripts/test/jupyter-isolation.sh", "scripts/test/docker-compose.jupyter-isolation.yml",
                        "scripts/dev/docker-compose.jupyter.yml"}:
        selected.add("jupyter-engine")

    for changed_path in changed_paths:
        if changed_path.endswith("/module-declaration.json"):
            module = changed_path.split("/")[0]
            selected.update({module if module == "gateway" else module + "-backend"} & hosted)
        for name, directory in registrations:
            if name in HOSTED_RUNNER_EXCLUSIONS:
                continue
            if changed_path == directory or changed_path.startswith(directory + "/"):
                selected.add(name)

    if {"go.work", "go.work.sum"}.intersection(changed_paths) or any(
        (path == "common" or path.startswith("common/"))
        and not path.startswith("common/authorization/cmd/manifest/")
        for path in changed_paths
    ):
        selected.update(
            name
            for name in hosted
            if name == "gateway"
            or name == "runtime-log"
            or name == "duckdb-engine"
            or name.endswith("-backend")
            or name.endswith("-worker")
        )

    if {".node-version", "scripts/utils/node-runtime.sh"}.intersection(changed_paths) or any(
        path == "common-frontend" or path.startswith("common-frontend/")
        for path in changed_paths
    ):
        selected.update(
            name
            for name in hosted
            if name == "console" or name.endswith("-frontend")
        )

    if any(
        path == "common-python" or path.startswith("common-python/")
        for path in changed_paths
    ):
        for name, directory in registrations:
            if name in HOSTED_RUNNER_EXCLUSIONS:
                continue
            dockerfiles = (repository / directory).glob("**/Dockerfile*")
            if any("common-python" in path.read_text(encoding="utf-8") for path in dockerfiles):
                selected.add(name)

    return [name for name, _ in registrations if name in selected]


def workflow_data(endpoint: str) -> dict:
    return json.loads(subprocess.check_output(["gh", "api", endpoint], text=True, timeout=20))


def image_workflow_inputs(workflow: dict | None) -> tuple | None:
    if not workflow:
        return None
    jobs = workflow["jobs"]
    product = jobs.get("product-build", {})
    scope = jobs.get("platform-build-scope", {})
    outputs = scope.get("outputs", {})
    if (product.get("needs") != "platform-build-scope" or "needs" in scope
            or outputs.get("images") != "${{ steps.images.outputs.services }}"):
        return None
    # A new dependency on another scope output needs a fresh full verification.
    product_without_image_refs = json.dumps(product).replace("needs.platform-build-scope.outputs.images", "")
    if re.search(r"\bneeds(?:\.|\[)", product_without_image_refs):
        return None
    steps = scope.get("steps", [])
    for index, step in enumerate(steps, start=1):
        if step.get("id") == "images":
            return (
                {key: value for key, value in workflow.items() if key != "jobs"},
                product,
                {key: value for key, value in scope.items() if key not in ("steps", "outputs")},
                steps[:index],
            )
    return None


def validated_main_image_base(repository: Path, head: str, repository_name: str, current_run: str) -> str | None:
    root = f"repos/{repository_name}/actions"
    runs = workflow_data(f"{root}/workflows/platform-ci.yml/runs?branch=main&per_page=100")["workflow_runs"]
    # Prefer the newest validated commit in main history, independent of queue and finish order.
    by_sha = {}
    for run in runs:
        if run["event"] in MAIN_EVENTS and str(run["id"]) != current_run:
            by_sha.setdefault(run["head_sha"], []).append(run)
    history = subprocess.check_output(
        ["git", "rev-list", "--first-parent", head], cwd=repository, text=True,
    ).splitlines()
    for sha in history:
        if sha not in by_sha:
            continue
        workflow = subprocess.check_output(
            ["git", "show", f"{sha}:.github/workflows/platform-ci.yml"], cwd=repository, text=True,
        )
        if f"- name: {PRODUCT_IMAGE_STEP}\n" not in workflow:
            continue
        for run in by_sha[sha]:
            jobs = workflow_data(f"{root}/runs/{run['id']}/attempts/{run['run_attempt']}/jobs?per_page=100")["jobs"]
            if any(
                job["name"] == "Product binary build" and job["conclusion"] == "success"
                and any(step["name"] == PRODUCT_IMAGE_STEP and step["conclusion"] == "success"
                        for step in (job.get("steps") or []))
                for job in jobs
            ):
                return sha
    return None


def changed_paths_from_git(repository: Path, image_base: str | None = None) -> set[str]:
    event = os.environ.get("ADDP_CI_EVENT", "")
    head = os.environ.get("ADDP_CI_HEAD", "HEAD")
    if event == "pull_request":
        selector = Path(__file__).parents[1] / "test/changed-gate.py"
        base = subprocess.check_output(
            [sys.executable, str(selector), "--repository", str(repository), "--ci-pr-base"],
            env=os.environ | {"ADDP_CI_HEAD": head}, text=True,
        ).strip()
    elif image_base:
        base = image_base
    elif event in MAIN_EVENTS and os.environ.get("ADDP_CI_BEFORE", "") not in {
        "",
        "0" * 40,
    }:
        base = os.environ["ADDP_CI_BEFORE"]
    else:
        parent = subprocess.run(
            ["git", "rev-parse", "--verify", f"{head}^"],
            cwd=repository,
            capture_output=True,
            text=True,
        )
        if parent.returncode != 0:
            return set()
        base = parent.stdout.strip()
    if not base:
        raise RuntimeError(f"base revision is required for {event or 'this'} event")
    result = subprocess.run(
        ["git", "diff", "--name-only", "--no-renames", "-z", f"{base}...{head}", "--"],
        cwd=repository,
        check=True,
        capture_output=True,
        text=True,
    )
    paths = set(result.stdout.split("\0")) - {""}
    if PLATFORM_WORKFLOW in paths:
        scope_selector = runpy.run_path(str(Path(__file__).with_name("select-module-gate.py")))
        snapshots = scope_selector["workflow_snapshots"](repository, base, head, PLATFORM_WORKFLOW)
        before, after = map(image_workflow_inputs, snapshots)
        if before is not None and before == after:
            paths.remove(PLATFORM_WORKFLOW)
    return paths


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser()
    parser.add_argument("--repository", type=Path, default=Path.cwd())
    parser.add_argument("--changed-path", action="append", default=[])
    return parser.parse_args()


def main() -> int:
    args = parse_args()
    repository = args.repository.resolve()
    event = os.environ.get("ADDP_CI_EVENT")
    repository_name = os.environ.get("GITHUB_REPOSITORY")
    registrations = registered_services(repository)
    image_base = None
    if not args.changed_path and event in MAIN_EVENTS and repository_name:
        head = os.environ["ADDP_CI_HEAD"]
        image_base = validated_main_image_base(repository, head, repository_name, os.environ["GITHUB_RUN_ID"])
        print(f"Product image coverage base: {image_base or 'initial validation'}", file=sys.stderr)
        if image_base is None:
            print(",".join(name for name, _ in registrations if name not in HOSTED_RUNNER_EXCLUSIONS))
            return 0
    changed_paths = set(args.changed_path) or changed_paths_from_git(repository, image_base)
    services = select_services(repository, registrations, changed_paths)
    print(",".join(services))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
