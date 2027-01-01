#!/usr/bin/env python3
"""Select the baseline and change-affected product images for CI verification."""

from __future__ import annotations

import argparse
import copy
import hashlib
import json
import os
import re
import runpy
import shlex
import subprocess
import sys
from pathlib import Path


PLATFORM_WORKFLOW = ".github/workflows/platform-ci.yml"
RELEASE_WORKFLOW = ".github/workflows/release-and-t2-gates.yml"
IMAGE_CONTROL_OUTPUT = "steps.image_control.outputs.only"
IMAGE_CONTROL_STEP = {
    "name": "Select image-only CI scope",
    "id": "image_control",
    "env": {
        "ADDP_CI_BEFORE": "${{ github.event.before }}",
        "ADDP_CI_EVENT": "${{ github.event_name }}",
        "ADDP_CI_HEAD": "${{ github.sha }}",
        "ADDP_CI_PR_BASE": "${{ github.event.pull_request.base.sha }}",
    },
    "run": "python3 scripts/ci/select-image-services.py --image-control-scope",
}
IMAGE_CONTROL_FILES = {
    PLATFORM_WORKFLOW, RELEASE_WORKFLOW, "docs/spec/testing/CI与交付规范.md",
    "scripts/ci/select-image-services.py", "scripts/ci/select-image-services_test.py",
    "scripts/ci/check-frontend-ci-registration.py", "scripts/ci/check-build-registration.py",
}
# The selector computes the plan but is not an input to any product image.
# Its own changes still run the image selection and build registration tests.
FULL_BUILD_INPUTS = {
    ".dockerignore",
    PLATFORM_WORKFLOW,
    "Makefile",
    "scripts/build/build-images.sh",
    "scripts/build/compile.sh",
}
IMAGE_MAKE_ENTRY_POINTS = {
    b"build": b"@bash scripts/build/compile.sh $(BUILD_ARGS)",
    b"build-images": b"@bash scripts/build/build-images.sh $(IMAGE_BUILD_ARGS)",
    b"select-image-services": b'@python3 scripts/ci/select-image-services.py --repository "$(CURDIR)"',
    b"check-node-runtime": b"@bash scripts/utils/node-runtime.sh",
}
MAIN_EVENTS = {"push", "schedule", "workflow_dispatch"}
PRODUCT_IMAGE_STEP = "Verify selected product images"
PRODUCT_IMAGE_PLAN_STEP = "Product image plan "
HOSTED_RUNNER_EXCLUSIONS = {
    "supermap-workflow-engine",
}
INFRA_IMAGE_INPUTS = {
    "infra-minio": (
        "scripts/infra/Dockerfile.minio",
        "scripts/infra/Dockerfile.minio.dockerignore",
        "scripts/infra/minio-observation/",
    ),
    "infra-postgres": (
        "scripts/infra/Dockerfile.postgres",
        "scripts/infra/Dockerfile.postgres.dockerignore",
        "scripts/infra/.dockerignore",
    ),
    "runtime-log": (
        "scripts/infra/Dockerfile.runtime-log",
        "scripts/infra/Dockerfile.runtime-log.dockerignore",
    ),
}
# A format plugin is linked through the builtin registry by a small, explicit
# set of product images. Keep this mapping narrow so a private plugin change
# does not fan out to every Common consumer. Unknown Common paths retain the
# broad fallback below.
FORMAT_PLUGIN_IMAGE_CONSUMERS = {
    # These binaries import common/format/builtin directly. Keep the worker
    # images because Meta and Transfer ship the same registry in their workers.
    "__builtin__": {
        "manager-backend", "meta-backend", "meta-worker", "system-backend",
        "transfer-backend", "transfer-bounded-worker", "transfer-continuous-worker",
    },
}
BUILTIN_FORMAT_PLUGINS = {
    "access", "avro", "copc", "csv", "dae", "doc", "docx", "dwg", "dxf", "e57", "envi", "ept",
    "excel", "fbx", "feather", "filegdb", "geojson", "glb", "gltf", "gml", "grd", "grib", "iceberg",
    "ifc", "image", "img", "jpeg2000", "json", "kml", "kmz", "ksplat", "las", "laz", "max", "media",
    "mongodbextendedjson", "netcdf", "obj", "orc", "osgb", "osgbscene", "parquet", "pcd", "pdf", "pgeo",
    "ply", "pmtiles", "pptx", "rastermosaic", "rtf", "s3m", "sgm", "shapefile", "skp", "smwu", "splat",
    "sqlite", "stl", "text", "threeds", "tiles3d", "topojson", "udb", "unknown", "wps", "xml", "xyz", "zip",
}
TRINO_IMAGE_CONSUMERS = {"system-backend", "develop-backend"}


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


def test_only_path(repository: Path, path: str) -> bool:
    if re.fullmatch(r"(?:[^/]+/frontend/(?:tests|e2e)|common-frontend/[^/]+/tests|common-python/tests)/.+", path):
        return True
    if path == "system/backend/internal/auditarchive/testdata/start-audit-source.sh":
        return True
    if not path.endswith("_test.go"):
        return False
    if path.startswith(("common/", "gateway/", "engines/duckdb/")):
        return True
    # Go services ship binaries, but Manager also copies the plugin directory verbatim.
    module, _, relative = path.partition("/")
    return (
        relative.startswith("backend/")
        and not path.startswith("manager/backend/plugins/")
        and (repository / module / "backend/go.mod").is_file()
    )


def geopython_tests_outside_image(repository: Path, paths: set[str]) -> set[str]:
    """Only literal, repository-relative COPY sources prove a test is excluded."""
    tests = {path for path in paths if re.fullmatch(r"engines/geopython-workflow/test_[a-z0-9_]+\.py", path)}
    dockerfile = repository / "engines/geopython-workflow/Dockerfile"
    if not tests or not dockerfile.is_file():
        return set()
    parse = runpy.run_path(str(Path(__file__).with_name("check-build-registration.py")))["dockerfile_instructions"]
    sources = set()
    for op, body in parse(dockerfile.read_text()):
        if op in {"ADD", "ONBUILD"} or (op == "RUN" and "--mount" in body):
            return set()
        if op == "COPY":
            fields = body.split()
            if len(fields) < 2 or not all(re.fullmatch(r"[\w./-]+", part) for part in fields):
                return set()
            for src in map(Path, fields[:-1]):
                if src.is_absolute() or ".." in src.parts:
                    return set()
                sources.add(src)
    if not sources:
        return set()
    return {test for test in tests if sources.isdisjoint((Path(test), *Path(test).parents))}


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

    changed_paths = {path for path in changed_paths if not test_only_path(repository, path)}
    changed_paths -= geopython_tests_outside_image(repository, changed_paths)
    if changed_paths & {"docker-compose.runtimes.yml", "scripts/test/jupyter-isolation.py",
                        "scripts/test/jupyter-isolation.sh", "scripts/test/docker-compose.jupyter-isolation.yml",
                        "scripts/dev/docker-compose.jupyter.yml"}:
        selected.add("jupyter-engine")

    if any(path.startswith("common/") and path.endswith(".md") for path in changed_paths):
        selector = runpy.run_path(str(Path(__file__).parents[1] / "test/changed-gate.py"))
        changed_paths = changed_paths - selector["COMMON_GUIDES"]

    for changed_path in changed_paths:
        if changed_path.endswith("/module-declaration.json"):
            module = changed_path.split("/")[0]
            selected.update({module if module == "gateway" else module + "-backend"} & hosted)
        for name, directory in registrations:
            if name in HOSTED_RUNNER_EXCLUSIONS:
                continue
            if name in INFRA_IMAGE_INPUTS:
                if any(changed_path == path or (path.endswith("/") and changed_path.startswith(path))
                       for path in INFRA_IMAGE_INPUTS[name]):
                    selected.add(name)
            elif changed_path == directory or changed_path.startswith(directory + "/"):
                selected.add(name)

    format_plugins = {
        parts[3]
        for path in changed_paths
        if (parts := path.split("/", 4))[:3] == ["common", "format", "plugins"]
        and len(parts) > 3
    }
    format_only = bool(format_plugins) and all(
        len(path.split("/", 4)) >= 4
        and path.split("/", 4)[:3] == ["common", "format", "plugins"]
        and path.split("/", 4)[3] in BUILTIN_FORMAT_PLUGINS
        for path in changed_paths
    )
    if format_only:
        selected.update(
            name for name in FORMAT_PLUGIN_IMAGE_CONSUMERS["__builtin__"]
            if name in hosted
        )
    elif all(path.startswith(("business/trino/", "common/engine/plugins/trino/", "develop/backend/internal/trino/",
                             "develop/backend/internal/service/trino", "develop/backend/internal/service/federated_query",
                             "common/client/system_develop_query_read.go", "system/backend/internal/engineaccess/trino_admission_test.go"))
             for path in changed_paths) and changed_paths:
        selected.update(name for name in TRINO_IMAGE_CONSUMERS if name in hosted)
    elif {"go.work", "go.work.sum"}.intersection(changed_paths) or any(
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
    product_without_image_refs = re.sub(
        r"\bneeds\.platform-build-scope\.outputs\.(images|image_plan)\b", "", json.dumps(product),
    )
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
                outputs.get("image_plan"),
            )
    return None


def successful_image_plan(steps: list[dict]) -> str:
    markers = [step for step in steps if step["name"].startswith(PRODUCT_IMAGE_PLAN_STEP)]
    if len(markers) != 1 or markers[0]["conclusion"] != "success":
        return ""
    return markers[0]["name"].removeprefix(PRODUCT_IMAGE_PLAN_STEP)


def main_image_activity(
    repository: Path, head: str, repository_name: str, current_run: str,
) -> tuple[str | None, list[tuple[str, dict]]]:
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
    active = []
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
            for job in jobs:
                if job["name"] != "Product binary build":
                    continue
                steps = job.get("steps") or []
                plan = successful_image_plan(steps)
                complete_plan = re.fullmatch(r"complete [0-9a-f]{64}", plan)
                if (job["conclusion"] == "success"
                        and (PRODUCT_IMAGE_PLAN_STEP not in workflow or complete_plan)
                        and any(step["name"] == PRODUCT_IMAGE_STEP and step["conclusion"] == "success"
                                for step in steps)):
                    return sha, active
                if (job.get("status") == "in_progress" and job["conclusion"] is None
                        and (complete_plan or re.fullmatch(r"partial [0-9a-f]{64}", plan))
                        and not any(step["conclusion"] in {"failure", "cancelled"} for step in steps)):
                    active.append((sha, job))
    return None, active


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
    return changed_image_paths(repository, base, head)


def image_control_workflow(workflow: dict | None, path: str) -> dict | None:
    if not workflow:
        return None
    normalized = copy.deepcopy(workflow)
    jobs = normalized["jobs"]
    routing_jobs = ("selection",) if path == RELEASE_WORKFLOW else (
        "frontend-ci-registration", "platform-build-scope", "platform-consistency",
    )
    for job_name in routing_jobs:
        for step in jobs.get(job_name, {}).get("steps", [])[:]:
            if step == IMAGE_CONTROL_STEP:
                jobs[job_name]["steps"].remove(step)
                continue
            env = step.get("env", {})
            for key, actual, scoped in (
                ("ADDP_CI_EVENT", "github.event_name", "'push'"),
                ("ADDP_CI_BEFORE", "github.event.before", "github.sha"),
            ):
                if env.get(key) == "${{ " + f"{IMAGE_CONTROL_OUTPUT} == 'true' && {scoped} || {actual}" + " }}":
                    env[key] = "${{ " + actual + " }}"
            if job_name == "platform-consistency":
                full = "steps.changed-whitespace.outputs.platform_checks == 'full'"
                if step.get("if") == f"{full} && {IMAGE_CONTROL_OUTPUT} != 'true'":
                    step["if"] = full
                original = "steps.platform-gate.outcome"
                scoped = f"{IMAGE_CONTROL_OUTPUT} == 'true' && steps.platform-preflight.outcome || {original}"
                if env.get("FULL") == "${{ " + scoped + " }}":
                    env["FULL"] = "${{ " + original + " }}"
                summary = step.get("with", {})
                result = summary.get("gate-outcome", "")
                if result.endswith(" || " + scoped + " }}"):
                    summary["gate-outcome"] = result.removesuffix(" || " + scoped + " }}") + " || " + original + " }}"
    if path == PLATFORM_WORKFLOW:
        jobs.pop("product-build", None)
        scope = jobs.get("platform-build-scope", {})
        scope["steps"] = [step for step in scope.get("steps", []) if step.get("id") != "images"]
        for key in ("images", "image_plan"):
            scope.get("outputs", {}).pop(key, None)
        if scope.get("outputs", {}).get("image_control") == "${{ steps.image_control.outputs.only }}":
            scope["outputs"].pop("image_control")
        go = jobs.get("go-tests", {})
        full = "needs.platform-build-scope.outputs.scope == 'full'"
        if go.get("if") == full + " && needs.platform-build-scope.outputs.image_control != 'true'":
            go["if"] = full
    if re.search(r"\b(?:product-build|steps\.images\.|platform-build-scope\.outputs\.(?:images|image_plan)\b)",
                 json.dumps(jobs)):
        return None
    return normalized


def image_control_only(repository: Path, head: str) -> bool:
    event = os.environ.get("ADDP_CI_EVENT")
    if event == "pull_request":
        from_selector = Path(__file__).parents[1] / "test/changed-gate.py"
        base = subprocess.check_output(
            [sys.executable, str(from_selector), "--repository", str(repository), "--ci-pr-base"],
            env=os.environ | {"ADDP_CI_HEAD": head},
            text=True,
        ).strip()
    elif event == "push" and os.environ.get("GITHUB_REF") == "refs/heads/main":
        base = os.environ.get("ADDP_CI_MAIN_BASE") or os.environ.get("ADDP_CI_BEFORE", "")
        if not base or base == "0" * 40 or subprocess.run(
            ["git", "merge-base", "--is-ancestor", base, head], cwd=repository, capture_output=True,
        ).returncode:
            return False
    else:
        return False
    result = subprocess.check_output(
        ["git", "diff", "--name-only", "--no-renames", "-z", f"{base}...{head}", "--"],
        cwd=repository, text=True,
    )
    paths = set(result.split("\0")) - {""}
    if (not paths <= IMAGE_CONTROL_FILES
            or not paths.intersection({PLATFORM_WORKFLOW, "scripts/ci/select-image-services.py",
                                       "scripts/ci/select-image-services_test.py"})):
        return False
    scope_selector = runpy.run_path(str(Path(__file__).with_name("select-module-gate.py")))
    for path in paths & {PLATFORM_WORKFLOW, RELEASE_WORKFLOW}:
        snapshots = scope_selector["workflow_snapshots"](repository, base, head, path)
        before, after = (image_control_workflow(workflow, path) for workflow in snapshots)
        if before is None or before != after:
            return False
    return True


def makefile_changes_outside_image_build(repository: Path, base: str, head: str) -> bool:
    # Retain mode changes, additions and deletions as full image inputs.
    if subprocess.check_output(
        ["git", "diff", "--summary", "--no-renames", f"{base}...{head}", "--", "Makefile"],
        cwd=repository,
    ):
        return False
    ancestor = subprocess.check_output(["git", "merge-base", base, head], cwd=repository).strip().decode()
    before, after = (
        subprocess.check_output(["git", "show", f"{revision}:Makefile"], cwd=repository)
        for revision in (ancestor, head)
    )
    for target, command in IMAGE_MAKE_ENTRY_POINTS.items():
        # GNU Make can attach prerequisites in a second declaration of the same target.
        declarations = re.findall(
            rb"(?m)^ *(?:[^ \t#:\n]+[ \t]+)*" + target
            + rb"(?:[ \t]+[^ \t#:\n]+)*[ \t]*:[^\n]*\n(?:\t[^\n]*\n)*",
            before,
        )
        if len(declarations) != 1 or not re.fullmatch(
            target + rb":[ \t]*(?:#[^\n]*)?(?<!\\)\n\t" + re.escape(command) + rb"\n",
            declarations[0],
        ):
            return False

    selector = runpy.run_path(str(Path(__file__).parents[1] / "test/changed-gate.py"))
    if selector["standalone_release_added"](before, after):
        return True

    def direct_container_targets(original: str) -> bool:
        # Neither registry startup nor the kernel check may enter the test aggregate.
        return all(
            len(re.findall(rf"(?m)^[^:\n\t]*\b{target}\s*:", original)) == 1
            and re.search(rf"(?m)^{target}:[ \t]*(?:#[^\n\\]*)?\n{recipe}\n(?!\t)", original)
            for target, recipe in (
                ("registry-start", r'(?:\t@echo "\$\(GREEN\)[^"$`\\\n]*\$\(NC\)"\n)?\t@\./scripts/registry/start\.sh'),
                ("test-jupyter-container", r"\t@bash scripts/test/jupyter-isolation\.sh"),
            )
        )

    # A new backend unittest recipe is independent only if removing it and
    # its two literal registrations restores every byte of the old Makefile.
    for block in re.finditer(
        rb"(?m)(?<=\n\n)^test-([a-z][a-z0-9-]*):(?: ## [^\r\n$\\]*)?\n"
        rb"\t@cd \1/backend && venv/bin/python -m unittest discover -s tests -v\n\n", after,
    ):
        target = b"test-" + block[1]
        if target in before or after.count(target) != 3:
            continue
        rest = after[:block.start()] + after[block.end():]
        for prefix in (rb"\.PHONY:", rb"test:"):
            rest = re.sub(rb"(?m)(?<!\\\n)^(" + prefix + rb"(?: [a-z0-9-]+)*) " + target + rb"(?= |$)",
                          rb"\1", rest, count=1)
        if rest == before and direct_container_targets(before.decode()):
            return True

    wrapper = b"scripts/utils/node-runtime.sh --frontend"
    if after.count(wrapper) > before.count(wrapper):
        scope = runpy.run_path(str(Path(__file__).with_name("select-module-gate.py")))
        original = scope["frontend_make_base"](repository, base, head)
        if original is not None and direct_container_targets(original):
            return True
    changes = selector["scoped_make_changes"](repository, base, head)
    return bool(changes) and not selector["make_targets_read_changes"](
        repository, (*[target.decode() for target in IMAGE_MAKE_ENTRY_POINTS],
                     "registry-start", "test-jupyter-container"), changes,
    )


def added_frontend_image(repository: Path, base: str, head: str, paths: set[str]) -> bool:
    """The new Dockerfile already selects its image. Prove no other build input changed in the script."""
    script = "scripts/build/build-images.sh"
    candidates = [path for path in paths if re.fullmatch(r"[a-z][a-z0-9-]*/frontend/Dockerfile", path)]
    if len(candidates) != 1:
        return False
    dockerfile = candidates[0]
    module = dockerfile.split("/")[0]
    name, directory = f"{module}-frontend", f"{module}/frontend"
    bases = subprocess.check_output(
        ["git", "merge-base", "--all", base, head], cwd=repository, text=True,
    ).splitlines()
    if len(bases) != 1:
        return False
    delta = subprocess.check_output(
        ["git", "diff", "--raw", "--no-renames", "-z", bases[0], head, "--", script, dockerfile],
        cwd=repository, text=True,
    ).split("\0")
    if len(delta) != 5:
        return False
    modes = {path: row.split()[:2] for row, path in zip(delta[::2], delta[1::2])}
    if modes != {script: [":100755", "100755"], dockerfile: [":000000", "100644"]}:
        return False
    before, after = (subprocess.check_output(["git", "show", f"{rev}:{script}"], cwd=repository)
                     for rev in (bases[0], head))
    line = f'        "{name}:{directory}"\n'.encode()
    arrays = re.findall(rb'(?m)^    local services=\(\n((?:        "[a-z0-9-]+:[a-z0-9/-]+"\n)+)    \)$', after)
    # Historical plans can be evaluated with a newer checkout. Require
    # the same unique registration in the actual plan as in the delta.
    return (len(arrays) == 1 and line in arrays[0] and after.count(line) == 1
            and name.encode() not in before and directory.encode() not in before
            and after.replace(line, b"", 1) == before
            and [d for n, d in registered_services(repository) if n == name] == [directory])


def changed_image_paths(repository: Path, base: str, head: str) -> set[str]:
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
    if "Makefile" in paths and makefile_changes_outside_image_build(repository, base, head):
        paths.remove("Makefile")
    if "scripts/build/build-images.sh" in paths and added_frontend_image(repository, base, head, paths):
        paths.remove("scripts/build/build-images.sh")
    return paths


def image_plan(services: list[str], complete: bool) -> str:
    fingerprint = hashlib.sha256(",".join(services).encode()).hexdigest()
    return f"{'complete' if complete else 'partial'} {fingerprint}"


def defer_active_images(
    repository: Path, registrations: list[tuple[str, str]], base: str | None, head: str,
    services: list[str], active: list[tuple[str, dict]],
) -> list[str]:
    remaining = set(services)
    partial = []
    for active_sha, job in active:
        plan = successful_image_plan(job["steps"])
        if plan.startswith("partial "):
            partial.append((active_sha, job, plan))
            continue
        planned = (
            select_services(repository, registrations, changed_image_paths(repository, base, active_sha))
            if base else [name for name, _ in registrations if name not in HOSTED_RUNNER_EXCLUSIONS]
        )
        if plan != image_plan(planned, complete=True):
            continue
        changed = select_services(repository, registrations, changed_image_paths(repository, active_sha, head))
        deferred = remaining.intersection(planned).difference(changed)
        if deferred:
            print(f"Product images deferred to running job {job['id']}: {','.join(sorted(deferred))}", file=sys.stderr)
            remaining.difference_update(deferred)
        if not remaining:
            return []

    # A partial digest proves only an exact ordered list, never a subset or a new coverage base.
    pending = [name for name in services if name in remaining]
    marker = image_plan(pending, complete=False)
    for active_sha, job, plan in partial:
        if plan != marker:
            continue
        changed = select_services(repository, registrations, changed_image_paths(repository, active_sha, head))
        if remaining.isdisjoint(changed):
            print(f"Product images deferred to running partial job {job['id']}: {','.join(pending)}", file=sys.stderr)
            return []
    return pending


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser()
    parser.add_argument("--repository", type=Path, default=Path.cwd())
    parser.add_argument("--changed-path", action="append", default=[])
    parser.add_argument("--image-control-scope", action="store_true")
    return parser.parse_args()


def platform_pr_coverage(repository: Path, environment: dict[str, str], services: list[str],
                         image_base: str | None, *, deferred: bool, active: list[tuple[str, dict]]) -> dict[str, str]:
    """Verify the current merge first. Only images can use the preceding PR plans."""
    if (environment.get("ADDP_CI_EVENT") not in ("push", "schedule") or environment.get("GITHUB_REF") != "refs/heads/main"
            or not environment.get("GH_TOKEN") or not environment.get("GITHUB_ENV")
            or environment.get("ADDP_CI_REPORT_IMAGE_PLAN") != "true"):
        return {}
    head = environment["ADDP_CI_HEAD"]
    scheduled = environment["ADDP_CI_EVENT"] == "schedule"
    coverage = {}
    try:
        if scheduled:
            # Only pair a running partial push with its own merge PR. No lookback
            # through earlier merges, unrelated jobs or already deferred plans.
            candidates = [job for sha, job in active if sha == head
                          and successful_image_plan(job["steps"]).startswith("partial ")]
            if (not services or not image_base or deferred or len(candidates) != 1
                    or environment.get("GITHUB_EVENT_NAME") != "schedule"
                    or environment.get("GITHUB_JOB") != "platform-build-scope"
                    or environment.get("GITHUB_SHA") != head or not re.fullmatch("[0-9a-f]{40}", head)):
                return {}
            parents = subprocess.check_output(
                ["git", "show", "-s", "--format=%P", head], cwd=repository, text=True,
            ).split()
            if len(parents) != 2:
                return {}
            before = parents[0]
        else:
            event = json.loads(Path(environment["GITHUB_EVENT_PATH"]).read_text())
            if (event["ref"] != environment["GITHUB_REF"] or event["after"] != head
                    or event["forced"] is not False or not re.fullmatch("[a-f0-9]{40}", event["before"])):
                return {}
            before = event["before"]
        selector = runpy.run_path(str(Path(__file__).with_name("select-module-gate.py")))
        workflow = selector["workflow_snapshots"](repository, head, head, PLATFORM_WORKFLOW)[0]
        if not workflow:
            return {}
        image_selector = "scripts/ci/select-image-services.py"
        module_selector = "scripts/ci/select-module-gate.py"

        site_script = "monolith/deployment.py"

        def strip_release_evidence(tree):
            """Project the shared PR reader onto Platform without hiding any product check."""
            import ast

            private = {"normal_main_push", "database_pr_gates", "monitor_pr_gates", "verified_monitor_job",
                       "provider_pr_gates", "verified_search_cases", "verified_provider_cases", "provider_pr_evidence"}
            seen = set()
            for node in list(tree.body):
                if not isinstance(node, ast.FunctionDef):
                    continue
                if node.name in private:
                    if (node.name in seen or node.decorator_list or node.args.defaults or any(node.args.kw_defaults)
                            or any(isinstance(ref, ast.Call) for ref in ast.walk(node.args))):
                        return False
                    seen.add(node.name)
                    tree.body.remove(node)
                elif node.name == "record_release_pr_coverage":
                    node.body = []
                elif node.name == "main":
                    provider = ast.parse(
                        "if selected and (proof := provider_pr_evidence(args, environment)):\n"
                        "    selected, reason = False, proof"
                    ).body[0]
                    for block in node.body:
                        if isinstance(block, ast.Try):
                            block.body = [stmt for stmt in block.body if ast.dump(stmt) != ast.dump(provider)]
                elif node.name == "same_tree_pr_jobs":
                    # Product builds have no Monitor matrix or Release database jobs.
                    # Match only these exact exclusions. Compare the rest of the reader,
                    # including all copied-job, identity, tree and step checks.
                    matrix = ast.parse(
                        "monitor = {name for name, (gate, _, _) in gates.items() "
                        "if gate in {'monitor-metrics', 'monitor-metrics-cases'}}\n"
                        "if monitor - {job['name'] for job in jobs}:\n"
                        "    jobs = [job for job in jobs if job['name'] not in monitor]"
                    ).body
                    copied = {ast.dump(ast.parse(f"if {condition}: return None").body[0]) for condition in (
                        "job['name'] in monitor",
                        "job['name'] in monitor or gates[job['name']][0] in "
                        "{'common-postgres', 'catalog-postgres', 'develop-postgres', 'common-elasticsearch'}",
                    )}
                    for block in ast.walk(node):
                        if isinstance(block, ast.For):
                            for i, stmt in enumerate(block.body):
                                if (ast.dump(stmt) == ast.dump(matrix[0]) and i + 1 < len(block.body)
                                        and ast.dump(block.body[i + 1]) == ast.dump(matrix[1])):
                                    del block.body[i:i + 2]
                                    break
                        elif isinstance(block, ast.FunctionDef) and block.name == "execution":
                            block.body = [stmt for stmt in block.body if ast.dump(stmt) not in copied]
                        elif (isinstance(block, ast.If) and isinstance(block.test, ast.Compare)
                              and ast.unparse(block.test.left) == "job_id" and len(block.test.ops) == 1
                              and isinstance(block.test.ops[0], ast.In)
                              and isinstance(group := block.test.comparators[0], ast.Set)):
                            release = {"monitor-metrics", "monitor-metrics-cases", "common-postgres",
                                       "catalog-postgres", "develop-postgres", "common-elasticsearch"}
                            group.elts = [item for item in group.elts
                                          if not (isinstance(item, ast.Constant) and item.value in release)]
                    if any(isinstance(ref, ast.Name) and ref.id == "monitor" for ref in ast.walk(node)):
                        return False
            return not any(isinstance(ref, ast.Name) and ref.id in private for ref in ast.walk(tree))

        def project_schedule_input(tree, reader):
            """Exclude only the complete schedule-only wiring from the push comparison."""
            import ast

            # The reader receives the active list after defer_active_images. The
            # schedule-only result is consumed at the end of the image_delta arm.
            # Keep the surrounding branch, every push output and both plan hashes.
            mains = [n for n in tree.body if isinstance(n, ast.FunctionDef) and n.name == "main"]
            if len(mains) != 1 or not reader.args.kwonlyargs or reader.args.kw_defaults[-1] is not None:
                return
            param = reader.args.kwonlyargs[-1]
            if ast.unparse(param) != "active: list[tuple[str, dict]]":
                return
            calls = [n for n in ast.walk(mains[0]) if isinstance(n, ast.Call)
                     and isinstance(n.func, ast.Name) and n.func.id == reader.name]
            if len(calls) != 1 or not calls[0].keywords or ast.unparse(calls[0].keywords[-1]) != "active=active":
                return
            arms = [n for n in ast.walk(mains[0]) if isinstance(n, ast.If) and not n.orelse
                    and ast.unparse(n.test) == "(source := coverage.pop('image_delta', None))"]
            if len(arms) != 1:
                return
            schedule = ast.parse("""
if job := coverage.pop("deferred_job", None):
    print(f"Product images deferred to running partial job {job}: {','.join(remaining)}", file=sys.stderr)
    remaining = []
""").body[0]
            if ast.dump(arms[0].body[-1]) != ast.dump(schedule):
                return
            reader.args.kwonlyargs.pop()
            reader.args.kw_defaults.pop()
            calls[0].keywords.pop()
            arms[0].body.pop()

        parsed_sources = {}

        def isolated_bodies(before, head, paths, script, allowed):
            # Compare everything except the named bodies. In particular keep
            # dispatch, image planning, workflow parsing and PR job verification.
            import ast

            companions = (
                {"scripts/ci/check-build-registration_test.py", "docs/guide/addp部署和开发步骤.md"}
                if script == site_script else {script.removesuffix(".py") + "_test.py", "docs/spec/testing/CI与交付规范.md"}
            )
            if not paths <= {script} | companions:
                return False
            signatures = []
            for revision in (before, head):
                ref = f"{revision}:{script}"
                if ref not in parsed_sources:
                    source = subprocess.check_output(["git", "show", ref], cwd=repository, text=True)
                    try:
                        parsed_sources[ref] = ast.parse(source)
                    except SyntaxError:
                        return False
                tree = copy.deepcopy(parsed_sources[ref])
                for name in allowed:
                    functions = [node for node in tree.body if isinstance(node, ast.FunctionDef) and node.name == name]
                    if len(functions) != 1 or functions[0].decorator_list:
                        return False
                    if name == "platform_pr_coverage":
                        project_schedule_input(tree, functions[0])
                    functions[0].body = []
                if script == module_selector and not strip_release_evidence(tree):
                    return False
                signatures.append(ast.dump(tree))
            return signatures[0] == signatures[1]

        def image_neutral_merge(before, head, paths, *, full_plan=False):
            # Require the *raw* diff too: image selection can hide Makefile and workflow edits.
            if not paths:
                return False
            frontend = "scripts/ci/check-frontend-ci-registration.py"
            registration = {frontend, "scripts/ci/check-frontend-ci-registration_test.py"}
            if image_selector in paths:
                # A selection rule can change which services are due. It cannot
                # justify joining partial lists computed under different rules.
                allowed = ("makefile_changes_outside_image_build",) if full_plan else ("platform_pr_coverage",)
                if not isolated_bodies(before, head, paths, image_selector, allowed):
                    return False
                modes = (":100644 100644 ",)
            elif module_selector in paths:
                # Neither Release MySQL selection nor its impact comparison
                # runs when checking the preceding product build.
                if not isolated_bodies(before, head, paths, module_selector, ("select_mysql_cases", "scoped_selector_tree")):
                    return False
                modes = (":100644 100644 ",)
            elif site_script in paths:
                # Site installation compares templates after the product is built.
                if not isolated_bodies(before, head, paths, site_script, ("runtime_transition",)):
                    return False
                modes = (":100644 100644 ",)
            elif paths & registration:
                if not paths <= registration | {"docs/spec/testing/CI与交付规范.md"}:
                    return False
                if frontend in paths and not selector["scoped_selector_unchanged"](
                    repository, before, head, frontend, consumer="frontend",
                ):
                    return False
                modes = (":100644 100644 ", ":100755 100755 ")
            else:
                roots = selector["load_changed_gate"](Path(__file__).resolve().parents[2]).NARRATIVE_DOCUMENTATION
                if not all(p.startswith(roots) and p.endswith(".md") for p in paths):
                    return False
                modes = (":100644 100644 ", ":000000 100644 ")
            parents = subprocess.check_output(
                ["git", "show", "-s", "--format=%P", head], cwd=repository, text=True,
            ).split()
            if len(parents) != 2 or parents[0] != before:
                return False
            delta = subprocess.check_output(
                ["git", "diff", "--raw", "--no-renames", "-z", before, head, "--"],
                cwd=repository, text=True,
            ).split("\0")[:-1]
            return (len(delta) == 2 * len(paths) and set(delta[1::2]) == paths
                    and all(row.startswith(modes) for row in delta[::2]))

        def independent_delta(paths):
            shared = FULL_BUILD_INPUTS | {
                ".node-version", "common/go.mod", "scripts/utils/node-runtime.sh", "scripts/ci/select-image-services.py",
            }
            return paths.isdisjoint(shared) and not any(path.startswith(".github/actions/") for path in paths)

        current = []
        neutral = False
        require_all = False
        if services and image_base and image_base != before:
            paths = changed_image_paths(repository, before, head)
            independent = independent_delta(paths)
            if independent or image_selector in paths:
                registrations = registered_services(repository)
                delta = select_services(repository, registrations, paths)
                neutral = not delta and image_neutral_merge(before, head, paths)
                if not delta and not neutral and image_selector in paths and not (scheduled or deferred):
                    require_all = image_neutral_merge(before, head, paths, full_plan=True)
                if independent:
                    current = delta
        # A running job is not evidence. After deferral only the current
        # merge can cover the remainder, and only as its exact complete plan.
        if deferred and services != current:
            services = current = []
        # The conditional Jupyter step belongs to the actual plan. Check it
        # against that plan below, including when it ran only on the prior PR.
        gates = platform_pr_gates(workflow, current or services)
        evidence = dict(environment, ADDP_CI_BEFORE=before, ADDP_CI_GH_TOKEN=environment["GH_TOKEN"])
        if scheduled:
            if not current or not set(current) < set(services):
                return {}
            pending = [service for service in services if service not in current]
            running = candidates[0]
            if (successful_image_plan(running["steps"]) != image_plan(pending, complete=False)
                    or running["head_sha"] != head or running["labels"] != ["ubuntu-24.04"]
                    or running["runner_id"] <= 0 or not environment.get("GITHUB_RUN_ID")
                    or not environment.get("GITHUB_REPOSITORY")
                    or not selector["release_schedule_base"](repository, environment, "platform-ci.yml")):
                return {}
            repo = environment["GITHUB_REPOSITORY"]
            runs = workflow_data(f"repos/{repo}/actions/workflows/platform-ci.yml/runs"
                                 f"?branch=main&event=push&head_sha={head}&per_page=1")["workflow_runs"]
            if len(runs) != 1:
                return {}
            push = runs[0]
            if (push["event"] != "push" or push["head_branch"] != "main" or push["head_sha"] != head
                    or push["head_repository"]["full_name"] != repo or push["path"] != PLATFORM_WORKFLOW
                    or push["status"] != "in_progress" or push["id"] != running["run_id"]
                    or push["run_attempt"] != running["run_attempt"]):
                return {}
            evidence["ADDP_CI_EVENT"] = push["event"]
            gates = {title: spec for title, spec in gates.items() if spec[0] == "product-build"}

        def verified(inputs, targets):
            for job, record, logs, url in selector["same_tree_pr_jobs"](repository, inputs, "platform-ci.yml", targets):
                if record["job"] in {"connect-cdc-authorization", "platform-consistency"} and record.get("gate_outcome") != "success":
                    continue
                if (record.get("workflow") == workflow["name"] and record.get("failure_stage") is None
                        and record.get("gate_outcome") in (None, "success")):
                    yield record["job"], job["steps"], logs, url

        product = None
        for name, steps, logs, url in verified(evidence, gates):
            if name == "product-build":
                product = steps, logs, url
            if scheduled:
                continue
            if name == "platform-consistency" and (
                    re.findall(r"(?m)^\S+Z   BASE_REF: ([^\r\n]*)\r?$", logs) != [before]
                    or re.findall(r"(?m)^\S+Z   ADDP_PLATFORM_REVIEW_BASE: ([^\r\n]*)\r?$", logs) != [before]):
                continue
            for key in verified_platform_outputs(repository, name, steps, logs, services):
                if key.startswith("online:"):
                    coverage["platform_plan"] = key
                    coverage["platform_consistency"] = url
                else:
                    coverage[key] = url
        if deferred or "images" in coverage:
            return coverage
        if scheduled and not product:
            return {}

        # Two lookups at most: two complete plans, or one complete plan
        # behind a verified evidence-only edit and a neutral merge.
        # Recompute the delta at each boundary so a newer change to an overlapping
        # service always needs its own evidence, even when the older plan lists it.
        urls = []
        workflow_inputs = image_workflow_inputs(workflow)
        for lookup in range(2):
            if product is None:
                if not (neutral or require_all):
                    return coverage
                neutral = False
            else:
                steps, logs, url = product
                if not current or not verified_platform_outputs(repository, "product-build", steps, logs, current):
                    return coverage
                urls.insert(0, url)
            parents = subprocess.check_output(
                ["git", "show", "-s", "--format=%P", before], cwd=repository, text=True,
            ).split()
            if len(parents) != 2 or subprocess.run(
                ["git", "merge-base", "--is-ancestor", image_base, parents[0]], cwd=repository,
            ).returncode:
                return coverage
            if require_all:
                # Never infer the old plan by running the new selector over an
                # old diff. Verify the entire registered list, in build order.
                previous = [name for name, _ in registrations if name not in HOSTED_RUNNER_EXCLUSIONS]
                requested = set(services)
                if services != [name for name in previous if name in requested]:
                    return coverage
            else:
                previous = select_services(repository, registrations, changed_image_paths(repository, image_base, before))
                if not previous or (not urls and previous != services):
                    return coverage
            if urls and set(services) != set(previous) | set(current):
                return coverage
            previous_workflow = selector["workflow_snapshots"](repository, before, before, PLATFORM_WORKFLOW)[0]
            if not workflow_inputs or image_workflow_inputs(previous_workflow) != workflow_inputs:
                return coverage
            # A complete current PR plan stands on its own, even when the
            # cumulative baseline predates the previous PR. Keep the rest due.
            if not lookup and urls and set(current) < set(services):
                if scheduled:
                    # Never export the pending build as successful PR evidence.
                    return {"image_delta": url, "image_services": ",".join(current),
                            "deferred_job": str(int(running["id"]))}
                coverage["image_delta"] = url
                coverage["image_services"] = ",".join(current)
            current = []
            if not urls and not require_all:
                paths = changed_image_paths(repository, parents[0], before)
                current = select_services(repository, registrations, paths) if independent_delta(paths) else []
            targets = {title: spec for title, spec in platform_pr_gates(previous_workflow, current or previous).items()
                       if spec[0] == "product-build"}
            prior = dict(evidence, ADDP_CI_HEAD=before, ADDP_CI_BEFORE=parents[0])
            product = None
            for name, steps, logs, previous_url in verified(prior, targets):
                if verified_platform_outputs(repository, name, steps, logs, previous) == ["images"]:
                    coverage.pop("image_delta", None)
                    coverage.pop("image_services", None)
                    coverage["images"] = " + ".join([previous_url, *urls])
                    return coverage
                product = steps, logs, previous_url
            if urls or require_all:
                return coverage
            if not current:
                # Only spend the second lookup on an isolated evidence edit.
                # Never bridge a failed/partial plan or an unknown intermediate diff.
                if (lookup or product is not None or image_selector not in paths
                        or select_services(repository, registrations, paths)
                        or not image_neutral_merge(parents[0], before, paths)):
                    return coverage
                neutral = True
            before = parents[0]
        return coverage
    except (KeyError, TypeError, ValueError, OSError, subprocess.SubprocessError) as error:
        print(f"Platform PR evidence unavailable ({type(error).__name__}), running selected jobs.", file=sys.stderr)
        return coverage


# GeoPython has separate evidence checks for its conditional suites.
# Jupyter deterministic tests do not emit a selected gate result.
RUNTIME_SUITES = {
    "ai-workflow-tests": "ai-workflow", "math-workflow-tests": "math-workflow",
    "model3d-workflow-tests": "model3d-workflow", "spark-workflow-tests": "spark-workflow",
    "supermap-workflow-core-tests": "supermap-workflow", "raster-mosaic-runtime-tests": "raster-mosaic-runtime",
    "document-workflow-tests": "document-workflow", "pointcloud-workflow-tests": "pointcloud-workflow",
}
PYTHON_GATES = {
    "common-python-tests": ("common_python", "test-common-python", "3.11"),
    "agent-offline-evaluation": ("agent", "test-agent-eval", "3.12"),
    "copilot-tests": ("copilot", "test-copilot", "3.11"),
}
GO_STEPS = {
    "go": ("Run all tracked Go module tests", "test-go"),
    "cdc": ("Verify the CDC source lease with the JVM receiver", "test-transfer-cdc-source-guard"),
}


def platform_pr_gates(workflow: dict, services: list[str]) -> dict[str, tuple[str, str, set[str]]]:
    gates = {}
    names = [*RUNTIME_SUITES, "platform-consistency", "geopython-workflow-tests", *PYTHON_GATES, "go-tests", "system-go-ci-runner", "develop-go-ci-runner",
             "transfer-go-ci-runner", "connect-cdc-authorization", "production-owner-registration"]
    if services and image_workflow_inputs(workflow):
        names.append("product-build")
    for name in names:
        job = workflow["jobs"].get(name, {})
        steps = job.get("steps", [])
        if (job.get("runs-on") != "ubuntu-24.04" or job.get("needs") != "platform-build-scope"
                or "strategy" in job or job.get("continue-on-error")
                or not steps or any(not s.get("name") or s.get("continue-on-error") for s in steps)):
            continue
        required = {step["name"] for step in steps}
        if len(required) != len(steps):
            continue
        if name == "platform-consistency":
            full = "steps.changed-whitespace.outputs.platform_checks == 'full' && steps.image_control.outputs.only != 'true'"
            required = {step["name"] for step in steps if step.get("if") == full}
            # Swagger preparation is selected per consumer.  Only these
            # unconditional steps are required evidence for the platform
            # consistency gate.  Target-specific preparation steps are
            # validated by the selected platform scope and may be skipped.
            expected = {
                "Set up Go", "Set up Node.js", "Validate Node runtime and rejection boundaries",
                "Install platform check dependencies", "Run platform consistency gate",
            }
            if required != expected:
                continue
            required.update({"Check out repository", "Check whitespace and select platform checks",
                             "Select image-only CI scope", "Run platform consistency preflight",
                             "Fetch historical sources for platform checks", "Require the selected platform checks",
                             "Summarize platform consistency gate"})
        elif name == "geopython-workflow-tests":
            # Only the scope selector may read the event. The PR and push
            # receive different base fields but must compare the same parents.
            if len(steps) != 12:
                continue
            checkout, scope, install, prepare, bindings, curvature, histogram, fixture, catalogue, native, full, summary = steps
            guard = ("steps.geo-scope.outputs.platform_checks != 'raster-curvature' && "
                     "steps.geo-scope.outputs.platform_checks != 'raster-histogram' && "
                     "steps.geo-scope.outputs.online_suite != 'raster-fixture' && "
                     "steps.geo-scope.outputs.geopython_suite != 'operator-metadata'")
            expected_scope = {
                "id": "geo-scope", "name": "Select GeoPython regression scope",
                "if": "github.event_name == 'pull_request' || github.event_name == 'push'",
                "env": {**IMAGE_CONTROL_STEP["env"],
                        "ADDP_CI_MAIN_BASE": "${{ needs.platform-build-scope.outputs.main_base }}"},
                "run": "python3 scripts/test/changed-gate.py --platform-ci",
            }
            if (scope != expected_scope or "github." in json.dumps(dict(job, steps=steps[:1] + steps[2:]))
                    or any("env" in step for step in (native, full))
                    or any("if" in step for step in (checkout, install, prepare, bindings))
                    or prepare.get("uses") != "./.github/actions/prepare-python-gate"
                    or curvature.get("if") != "steps.geo-scope.outputs.platform_checks == 'raster-curvature'"
                    or histogram.get("if") != "steps.geo-scope.outputs.platform_checks == 'raster-histogram'"
                    or fixture.get("if") != "steps.geo-scope.outputs.online_suite == 'raster-fixture'"
                    or catalogue.get("if") != "steps.geo-scope.outputs.geopython_suite == 'operator-metadata'"
                    or catalogue.get("run") != "make test-geopython-workflow GEOPYTHON_WORKFLOW_TEST_ARGS='-k test_operator_metadata --tb=short'"
                    or native.get("if") != guard or full.get("if") != guard
                    or native.get("run") != "make test-geopython-workflow GEOPYTHON_WORKFLOW_TEST_ARGS='-k netcdf --tb=short'"
                    or full.get("run") != "make test-geopython-workflow"
                    or summary.get("uses") != "./.github/actions/ci-gate-summary"):
                continue
            required.difference_update({curvature["name"], histogram["name"], fixture["name"], catalogue["name"]})
        elif "github.event" in json.dumps(job):
            continue
        if name in PYTHON_GATES:
            _, target, _ = PYTHON_GATES[name]
            if len(steps) != 4 or any("if" in step for step in steps[:-1]):
                continue
            checkout, prepare, test, summary = steps
            if (not checkout.get("uses", "").startswith("actions/checkout@")
                    or prepare.get("uses") != "./.github/actions/prepare-python-gate"
                    or test.get("run") != "make " + target
                    or summary.get("uses") != "./.github/actions/ci-gate-summary"):
                continue
            if name == "copilot-tests":
                image = job.get("services", {}).get("postgres", {}).get("image", "")
                if (not re.fullmatch(r"postgres:15@sha256:[a-f0-9]{64}", image)
                        or not test.get("env", {}).get("COPILOT_POSTGRES_TEST_DSN")):
                    continue
                required.update({"Initialize containers", "Stop containers"})
        if name == "production-owner-registration":
            if len(steps) != 4 or "env" in job or any("if" in s or "env" in s for s in steps[:-1]):
                continue
            checkout, setup, test, summary = steps
            if (not checkout.get("uses", "").startswith("actions/checkout@")
                    or not setup.get("uses", "").startswith("actions/setup-go@")
                    or setup.get("with", {}).get("go-version-file") != "common/go.mod"
                    or test.get("run") != "make test-production-owner-registration"
                    or summary.get("uses") != "./.github/actions/ci-gate-summary"):
                continue
        if name.endswith("-go-ci-runner") or name == "connect-cdc-authorization":
            owner = name.removesuffix("-go-ci-runner")
            setup = "Set up JVM" if name == "connect-cdc-authorization" else "Set up Node.js"
            gate = ("Verify the released Connect image and PostgreSQL capture cutoff"
                    if name == "connect-cdc-authorization" else f"Run {owner.title()} Go T1")
            if (required != {"Check out repository", "Set up Go", setup, gate, "Summarize " + job["name"]}
                    or any("if" in step for step in steps if step["name"] == gate)):
                continue
        if name == "go-tests":
            required.difference_update(step for step, _ in GO_STEPS.values())
        if name == "product-build":
            required = {s for s in required if not s.startswith(PRODUCT_IMAGE_PLAN_STEP)}
            if "jupyter-engine" not in services:
                required.discard("Verify Jupyter container isolation with real kernels")
        gates[job["name"]] = (name, job["name"], required)
    return gates


def verified_platform_outputs(repository: Path, name: str, steps: list[dict], logs: str,
                              services: list[str]) -> list[str]:
    commands = re.findall(r"(?m)^\S+Z ##\[group\]Run make ([^\r\n]+)\r?$", logs)
    if name in PYTHON_GATES:
        key, target, version = PYTHON_GATES[name]
        versions = re.findall(r"(?m)^\S+Z Successfully set up CPython \((\d+\.\d+)\.\d+\)\r?$", logs)
        if commands != [target] or versions != [version]:
            return []
        if name == "agent-offline-evaluation":
            reports = re.findall(r'(?m)^\S+Z (\{"schema":"addp\.agent-evaluation-gate/v2",[^\r\n]*\})\r?$', logs)
            if len(reports) != 1:
                return []
            try:
                report = json.loads(reports[0])
            except ValueError:
                return []
            checks = report.get("checks")
            source = report.get("source")
            revisions = re.findall(r"(?m)^\S+Z \[command\][^\r\n]*\bgit log -1 --format=%H\r?\n\S+Z ([a-f0-9]{40})\r?$", logs)
            if (report.get("mode") != "offline" or report.get("status") != "passed" or report.get("failures") != []
                    or not isinstance(source, dict) or source.get("worktree_dirty") is not False
                    or revisions != [source.get("revision")] or not isinstance(checks, list)
                    or any(not isinstance(c, dict) or c.get("status") != "passed" for c in checks)
                    or [c.get("name") for c in checks] != [
                        "scenario_contracts", "agent_evaluation_and_persistence", "common_python",
                    ]):
                return []
        else:
            # Common Python allows one optional GeoPandas skip. Copilot needs the live database.
            results = re.findall(r"(?m)^\S+Z ([1-9]\d* passed(?:, 1 skipped)?(?:, \d+ (?:warnings?|subtests passed))*)"
                                 r" in [\d.]+s\r?$", logs)
            if len(results) != 1:
                return []
            if name == "copilot-tests" and (
                "skipped" in results[0] or not re.search(r"(?m)^\S+Z postgres service is healthy\.\r?$", logs)
                or not re.search(r"(?m)^\S+Z +COPILOT_POSTGRES_TEST_DSN: [^\r\n]*127\.0\.0\.1:5432/addp_copilot_disposable\?", logs)
            ):
                return []
        return ["python_" + key]

    if name == "geopython-workflow-tests":
        # Never promote a filtered suite or the final summary alone to full coverage.
        if (commands != ["test-geopython-workflow GEOPYTHON_WORKFLOW_TEST_ARGS='-k netcdf --tb=short'",
                         "test-geopython-workflow"]
                or re.search(r"(?m)^\S+Z +(?:PYTEST_ADDOPTS|GEOPYTHON_WORKFLOW_TEST_ARGS):", logs)
                or re.findall(r"(?m)^\S+Z Platform consistency scope: (\S+)\.\r?$", logs) != ["full"]
                or re.findall(r"(?m)^\S+Z Successfully set up CPython \((\d+\.\d+)\.\d+\)\r?$", logs) != ["3.12"]):
            return []
        setup, native, full = re.split(r"(?m)^\S+Z ##\[group\]Run make [^\r\n]+\r?$", logs)
        versions = re.findall(r"(?m)^\S+Z GeoPython CI 原生 GDAL: (\d+\.\d+\.\d+) \(", setup)
        if len(versions) != 1:
            return []
        try:
            reports = [json.loads(line) for line in re.findall(
                r'(?m)^\S+Z (\{"result": [^\r\n]*"order": [^\r\n]*\})\r?$', setup)]
        except ValueError:
            return []
        if ([r.get("order") for r in reports] != ["gdal-first", "arrow-first"]
                or any(r.get("result") != "passed" or r.get("gdal") != versions[0] for r in reports)
                or not isinstance(reports[0].get("pyarrow"), str) or not reports[0]["pyarrow"]
                or reports[0]["pyarrow"] != reports[1].get("pyarrow")):
            return []
        for section in (native, full):
            results = re.findall(r"(?m)^\S+Z [1-9]\d* passed(?:, \d+ warnings?)? in \d+(?:\.\d+)?s"
                                 r"(?: \(\d+:\d\d:\d\d\))?\r?$", section)
            if len(results) != 1:
                return []
        return ["geopython_workflow"]

    if name in RUNTIME_SUITES:
        runtime = RUNTIME_SUITES[name]
        expected = ["test-" + runtime]
        if runtime in {"document-workflow", "pointcloud-workflow"}:
            expected.append("test-" + runtime.removesuffix("-workflow") + "-native")
        return [runtime.replace("-", "_")] if commands == expected else []

    owner = name.removesuffix("-go-ci-runner") if name.endswith("-go-ci-runner") else ""
    go_mod = (repository / (f"{owner}/backend/go.mod" if owner else "common/go.mod")).read_text()
    versions = re.findall(r"(?m)^go (\d+\.\d+\.\d+)$", go_mod)
    if owner and re.search(r"(?m)^toolchain\b", go_mod):
        versions = re.findall(r"(?m)^toolchain go(\d+\.\d+\.\d+)$", go_mod)
    if len(versions) != 1 or re.findall(r"(?m)^\S+Z go version go(\S+) linux/amd64\r?$", logs) != versions:
        return []
    if name == "platform-consistency":
        # The history preparation and the actual gate must agree. Export
        # a nonempty, typed value even for the unrestricted (empty) plan.
        plans = re.findall(r"(?m)^\S+Z   PLATFORM_ONLINE_TARGETS: ([^\r\n]*)\r?$", logs)
        if len(plans) != 2 or plans[0] != plans[1]:
            return []
        plan = plans[0]
        if plan and (not re.fullmatch(r"test-[a-z0-9-]+(?: test-[a-z0-9-]+)*", plan)
                     or len(plan.split()) != len(set(plan.split()))):
            return []
        fields = {"ADDP_PLATFORM_PREPARED": ["true"],
                  "PLATFORM_CHECKS": ["full"], "CHECKS": ["full"], "IMAGE_ONLY": ["false", "false"],
                  "PLATFORM_FORMAT_DOCS": [""]}
        node = (repository / ".node-version").read_text().strip()
        if (commands == ["check-node-runtime test-node-runtime test-dev-environment", "test-platform-checks"]
                and re.findall(r"(?m)^\S+Z node: v(\d+)\.\d+\.\d+\r?$", logs) == [node] * 3
                and all(re.findall(rf"(?m)^\S+Z   {key}: ([^\r\n]*)\r?$", logs) == values
                        for key, values in fields.items())):
            return ["online:" + plan]
        return []
    if owner:
        node = (repository / ".node-version").read_text().strip()
        if (commands == [f"test-module MODULE={owner} GO_ONLY=1"]
                and re.findall(r"(?m)^\S+Z node: v(\d+)\.\d+\.\d+\r?$", logs) == [node]
                and re.findall(r"(?m)^\S+Z ==> ([^\r\n]+) \(cwd=[^\r\n]+\)\r?$", logs)
                == [f"{owner} Go T1 ({owner}/backend): go test ./..."]
                and re.search(rf"(?m)^\S+Z ok\s+github\.com/addp/{owner}/", logs)):
            return [f"{owner}_go"]
        return []
    if name == "production-owner-registration":
        packages = re.findall(r"(?m)^\S+Z ok[ \t]+github\.com/addp/(\S+)[ \t]+[0-9.]+s\r?$", logs)
        if commands == ["test-production-owner-registration"] and sorted(packages) == [
            "common/authorization", "common/authorization/cmd/manifest", "common/client", "common/production",
            "meta/cmd/worker", "meta/internal/service", "system/internal/api",
        ]:
            return ["production_owner"]
        return []
    if name == "connect-cdc-authorization":
        if (commands == ["test-transfer-connect-management"]
                and re.search(r"(?m)^\S+Z   Distribution: temurin\r?\n\S+Z   Version: 17\.", logs)
                and re.search(r"(?m)^\S+Z --- PASS: TestCDCSourceLeaseStopsPostgresReplication \(", logs)
                and re.search(r"(?m)^\S+Z PUT /connectors/[^/ ]+/resume -> 403\r?$", logs)
                and set(re.findall(r"(?m)^\S+Z +--- PASS: TestIntegrationPostgresCDCResumeSourceOffset/(\w+) \(", logs))
                == {"original_offset", "missing_offset"}
                and re.findall(r"(?m)^\S+Z Kafka event at offset ([^\r\n]+)", logs)
                == ["0: op=r order=1", "1: op=c order=2"]
                and re.search(r"(?m)^\S+Z Transfer refused resume with lost source offset; "
                              r"original PostgreSQL slot remains inactive\r?$", logs)):
            return ["connect"]
        return []
    if name == "go-tests":
        passed = {step["name"] for step in steps if step["conclusion"] == "success"}
        keys = [key for key, (step, _) in GO_STEPS.items() if step in passed]
        return keys if commands == [GO_STEPS[key][1] for key in keys] else []

    if name != "product-build" or not services or successful_image_plan(steps) != image_plan(services, True):
        return []
    expected = ["check-node-runtime", "build BUILD_ARGS=--force", "registry-start",
                'build-images IMAGE_BUILD_ARGS="--verify --services $IMAGE_SERVICES"']
    node = (repository / ".node-version").read_text().strip()
    if re.findall(r"(?m)^\S+Z node: v(\d+)\.\d+\.\d+\r?$", logs) != [node]:
        return []
    if "jupyter-engine" in services:
        if not any(step["name"] == "Verify Jupyter container isolation with real kernels"
                   and step["conclusion"] == "success" for step in steps):
            return []
        expected.append("test-jupyter-container")
    actual = re.findall(r"(?m)^\S+Z +IMAGE_SERVICES: ([^\r\n]+)\r?$", logs)
    return ["images"] if commands == expected and actual == [",".join(services)] else []


def main() -> int:
    args = parse_args()
    repository = args.repository.resolve()
    event = os.environ.get("ADDP_CI_EVENT")
    if args.image_control_scope:
        only = image_control_only(repository, os.environ["ADDP_CI_HEAD"])
        with Path(os.environ["GITHUB_OUTPUT"]).open("a", encoding="utf-8") as output:
            print(f"only={str(only).lower()}", file=output)
        print(f"Image-only CI scope: {str(only).lower()}")
        return 0
    repository_name = os.environ.get("GITHUB_REPOSITORY")
    registrations = registered_services(repository)
    if not args.changed_path and event in MAIN_EVENTS and repository_name:
        head = os.environ["ADDP_CI_HEAD"]
        image_base, active = main_image_activity(repository, head, repository_name, os.environ["GITHUB_RUN_ID"])
        print(f"Product image coverage base: {image_base or 'initial validation'}", file=sys.stderr)
        services = (
            select_services(repository, registrations, changed_image_paths(repository, image_base, head))
            if image_base else [name for name, _ in registrations if name not in HOSTED_RUNNER_EXCLUSIONS]
        )
        if services and active and os.environ.get("GITHUB_REF") == "refs/heads/main":
            remaining = defer_active_images(repository, registrations, image_base, head, services, active)
        else:
            remaining = services
        # This step runs before Go, Python and Runtime selection. Only publish verified
        # job URLs. A skipped build never advances the cumulative main baseline.
        coverage = platform_pr_coverage(
            repository, os.environ, remaining if image_base else [], image_base,
            deferred=remaining != services, active=active,
        )
        if source := coverage.pop("platform_consistency", None):
            with Path(os.environ["GITHUB_OUTPUT"]).open("a") as output:
                print("platform_plan=" + coverage.pop("platform_plan"), file=output)
                print("platform_covered=true", file=output)
            print(f"Platform consistency PR evidence: {source}", file=sys.stderr)
            if summary := os.environ.get("GITHUB_STEP_SUMMARY"):
                with Path(summary).open("a") as stream:
                    print(f"- Platform consistency PR evidence: {source}", file=stream)
        source = coverage.pop("images", None)
        if source:
            scope = "Product images" if remaining == services else "Remaining product images"
            remaining = []
        elif source := coverage.pop("image_delta", None):
            verified = coverage.pop("image_services")
            covered = set(verified.split(","))
            remaining = [name for name in remaining if name not in covered]
            scope = f"Product images ({verified})"
            if job := coverage.pop("deferred_job", None):
                print(f"Product images deferred to running partial job {job}: {','.join(remaining)}", file=sys.stderr)
                remaining = []
        if source:
            print(f"{scope}: reused successful same-tree PR job {source}", file=sys.stderr)
            if summary := os.environ.get("GITHUB_STEP_SUMMARY"):
                with Path(summary).open("a") as stream:
                    print(f"- {scope}: reused successful same-tree PR job {source}", file=stream)
        if coverage:
            with Path(os.environ["GITHUB_ENV"]).open("a") as output:
                for key, url in coverage.items():
                    print(f"ADDP_CI_PR_{key}={url}", file=output)
    else:
        services = select_services(repository, registrations, set(args.changed_path) or changed_paths_from_git(repository))
        remaining = services
    if os.environ.get("ADDP_CI_REPORT_IMAGE_PLAN") == "true":
        with Path(os.environ["GITHUB_OUTPUT"]).open("a", encoding="utf-8") as output:
            print(f"plan={image_plan(remaining, complete=remaining == services)}", file=output)
    print(",".join(remaining))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
