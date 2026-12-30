#!/usr/bin/env python3
"""Verify that every tracked ADDP frontend is registered in the CI contract."""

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


class RegistrationError(RuntimeError):
    pass


FRONTEND_GATE_ACTION = "uses: ./.github/actions/prepare-frontend-gate"
MATRIX_SELECTOR = "python3 scripts/ci/check-frontend-ci-registration.py --select-matrix"
FRONTEND_MATRIX_TIMEOUTS = {"console": 30, "model": 25, "monitor": 40, "quality": 25}


def git_files(repository: Path, pattern: str) -> list[str]:
    result = subprocess.run(
        ["git", "ls-files", pattern],
        cwd=repository,
        check=True,
        capture_output=True,
        text=True,
    )
    return [line for line in result.stdout.splitlines() if line]


def worktree_files(repository: Path, pattern: str) -> list[str]:
    result = subprocess.run(["git", "ls-files", "-co", "--exclude-standard", "--", pattern], cwd=repository, check=True, capture_output=True, text=True)
    return sorted({line for line in result.stdout.splitlines() if line and (repository / line).is_file()})


def discover_frontends(repository: Path) -> list[str]:
    modules: list[str] = []
    for relative_path in git_files(repository, "*/frontend/package.json"):
        package_path = repository / relative_path
        package = json.loads(package_path.read_text(encoding="utf-8"))
        scripts = package.get("scripts")
        if not isinstance(scripts, dict) or not scripts.get("build"):
            raise RegistrationError(f"{relative_path} must declare scripts.build")
        module = relative_path.split("/", 1)[0]
        if not re.fullmatch(r"[a-z][a-z0-9-]*", module):
            raise RegistrationError(f"{relative_path} has an invalid frontend module name")
        modules.append(module)
    if not modules:
        raise RegistrationError("no tracked */frontend/package.json files found")
    return sorted(modules)


def frontend_matrix_entries(repository: Path) -> list[dict]:
    entries = []
    for module in discover_frontends(repository):
        package = json.loads((repository / module / "frontend/package.json").read_text(encoding="utf-8"))
        entry = {"module": module, "name": module.capitalize(), "target": f"test-{module}-frontend"}
        if any(name.startswith("test:e2e") for name in package["scripts"]):
            entry["playwright"] = True
        if module in FRONTEND_MATRIX_TIMEOUTS:
            entry["timeout_minutes"] = FRONTEND_MATRIX_TIMEOUTS[module]
        entries.append(entry)
    return entries


def system_browser_entry(repository: Path, inputs, selector: dict, entry: dict) -> dict:
    """Only a modified, unreferenced log spec can use the single-file gate."""
    if not re.fullmatch(r"[0-9a-f]{40}", inputs.base or "") or len(inputs.original) != 1:
        return entry
    path = inputs.original[0]
    # These constants enter a Make command. Never interpolate an arbitrary Git path.
    specs = ("module-runtime-logs.e2e.js", "module-log-pipeline.e2e.js", "module-log-sources.e2e.js")
    spec = next((name for name in specs if path == f"system/frontend/e2e/{name}"), "")
    if not spec or inputs.base != selector["merge_base"](repository, inputs.base, inputs.head):
        return entry
    for revision in (inputs.base, inputs.head):
        mode = subprocess.check_output(["git", "ls-tree", revision, "--", path], cwd=repository)
        if not mode.startswith(b"100644 blob "):
            return entry
    if selector["console_frontend_inputs"](repository, inputs.base, inputs.head, [path]):
        return entry
    # Only full jobs have the plain module name recognized by schedule_push_coverage.
    print(f"System Playwright file: {spec}", flush=True)
    return {**entry, "name": f"System [{spec}]", "spec": spec,
            "target": f"{entry['target']} SYSTEM_FRONTEND_BROWSER_ARGS={spec}"}


def batch_service_source(repository: Path, environment: dict[str, str], selector: dict):
    """Find one original head in a first-parent batch with identical Service UI inputs."""
    identity = selector["automatic_pr"](repository, environment)
    if not identity:
        return None
    _, base, head = identity

    def git(*args):
        return subprocess.check_output(["git", *args], cwd=repository, text=True, stderr=subprocess.DEVNULL).rstrip("\n")

    if git("rev-parse", head + "^{tree}") != git("rev-parse", environment["ADDP_CI_HEAD"] + "^{tree}"):
        return None
    merges = git("rev-list", "--parents", "--first-parent", "--max-count=6", f"{base}..{head}").splitlines()
    chain = [line.split() for line in merges]
    if not 2 <= len(chain) <= 5 or any(len(c) != 3 for c in chain) or chain[-1][1] != base:
        return None
    # The Service navigation suite also reads Console configuration and translations.
    # Allow only known unrelated paths. Unknown files, renames and lock changes rerun.
    ancestors = set(git("rev-list", "--first-parent", "--max-count=32", base).splitlines())
    sources = [original for merged, first, original in chain
               if git("diff", "--name-only", first, merged, "--", "service/frontend")]
    if len(sources) != 1:
        return None
    original = sources[0]
    changes = git("diff", "--no-renames", "--name-only", "-z", original, head).split("\0")
    if any(path and path != ".github/workflows/platform-ci.yml" and not path.startswith((
            "docs/", "common/dataitem/", "system/backend/", "develop/frontend/",
            "engines/geopython-workflow/", "monolith/", "scripts/ci/", "scripts/prod/", "scripts/test/",
    )) for path in changes):
        return None
    snapshots = selector["workflow_snapshots"](repository, original, head, ".github/workflows/platform-ci.yml")
    if not all(snapshots):
        return None
    for workflow in snapshots:
        jobs = workflow.pop("jobs")
        workflow["matrix"] = jobs["frontend-deterministic"]
    if snapshots[0] != snapshots[1]:
        return None
    # Require a base on main's own first-parent chain, already merged into
    # the source head. A conflicted or different synthetic tree cannot qualify.
    # An original may include a sibling PR also merged by main. Only its
    # unique mainline base can be the tested PR checkout's first parent.
    bases = ancestors.intersection(git("merge-base", "--all", base, original).splitlines())
    if len(bases) == 1:
        source_base = bases.pop()
        if git("diff", "--name-only", source_base, original, "--", "service/frontend"):
            return [source_base, original], git("rev-parse", original + "^{tree}")
    return None


def reused_frontends(repository: Path, environment: dict[str, str], selected: list[dict], selector: dict) -> dict[str, str]:
    if environment.get("ADDP_CI_EVENT") == "schedule" and environment.get("ADDP_CI_SCHEDULE_BASE"):
        return {entry["module"]: source for entry in selected
                if (source := environment.get("ADDP_CI_PUSH_" + entry["module"].replace("-", "_")
                                             + ("_browser" if entry.get("playwright") else "")))}
    batch = environment.get("ADDP_CI_EVENT") == "pull_request"
    if not selected or (not batch and environment.get("ADDP_CI_EVENT") != "push"):
        return {}
    if batch:
        selected = [e for e in selected if e == {"module": "service", "name": "Service", "target": "test-service-frontend"}]
        if not selected:
            return {}
        try:
            source = batch_service_source(repository, environment, selector)
        except (OSError, ValueError, KeyError, TypeError, AttributeError, subprocess.SubprocessError) as error:
            print(f"Batch input comparison unavailable ({type(error).__name__}), running frontend.")
            return {}
        if not source:
            return {}
    browser_args = {
        "agent": "", "console": "", "inference": "", "knowledge": "", "manager": "", "monitor": "", "quality": "", "system": "",
        "model": "", "ontology": "", "portal": "", "security": "", "standard": "", "transfer": "", "workbench": "",
        "develop": " --config=playwright.config.mjs",
        "orchestrator": " --grep-invert 'responsive orchestration dialog snapshots'",
    }
    candidates = {f"{e['name']} frontend (test, build)": e for e in selected
                  if ((e["module"] in {"asset", "catalog", "graph", "meta", "service"} and not e.get("playwright"))
                      or (e["module"] in browser_args and e.get("playwright")))
                  and (repository / e["module"] / "frontend/package-lock.json").is_file()}
    gates = {title: ("frontend-deterministic", f"{e['name']} frontend",
                     {f"Prepare {e['name']} frontend environment", f"Run {e['name']} frontend gate"})
             for title, e in candidates.items()}
    for title, entry in candidates.items():
        if entry.get("playwright"):
            gates[title][2].add(f"Install Chromium for {entry['name']} Playwright tests")
    if not candidates or not (repository / ".node-version").is_file():
        return {}
    node = (repository / ".node-version").read_text().strip()
    reused = {}
    if batch:
        gates["Service frontend (test, build)"][2].update({"Check out repository", "Summarize Service frontend gate"})
        evidence = selector["verified_pr_jobs"](environment, "platform-ci.yml", gates, *source, batch=True)
    else:
        evidence = selector["same_tree_pr_jobs"](repository, environment, "platform-ci.yml", gates)
    for job, record, logs, url in evidence:
        if batch:
            total = re.findall(r"(?m)^\S+Z ℹ tests ([1-9]\d*)\r?$", logs)
            if (record.get("workflow") != "Platform CI" or len(total) != 1
                    or total != re.findall(r"(?m)^\S+Z ℹ pass (\d+)\r?$", logs)
                    or any(re.findall(rf"(?m)^\S+Z ℹ {key} (\d+)\r?$", logs) != ["0"]
                           for key in ("fail", "cancelled", "skipped", "todo"))
                    or not re.search(r"(?m)^\S+Z > vite build\r?$", logs)):
                continue
        entry = candidates[job["name"]]
        if entry.get("playwright"):
            # Each approved browser gate runs one Playwright suite before build.
            # Neither a skipped browser step nor a partial pass covers this gate.
            started = re.findall(r"(?m)^\S+Z Running ([1-9]\d*) tests? using ", logs)
            passed = re.findall(r"(?m)^\S+Z +([1-9]\d*) passed \(", logs)
            commands = re.findall(r"(?m)^\S+Z > node \.\./\.\./scripts/test/frontend-browser-gate\.mjs([^\r\n]*)", logs)
            expected = " " + entry["spec"] if "spec" in entry else browser_args[entry["module"]]
            if (record.get("failure_stage") is not None or commands != [expected] or len(started) != 1 or started != passed
                    or not re.search(r"(?m)^\S+Z ##\[group\]Run npx playwright install --with-deps chromium\r?$", logs)
                    or not re.search(r"(?m)^\S+Z > vite build\r?$", logs)):
                continue
        if (record.get("gate_outcome") == "success"
                and re.findall(r"(?m)^\S+Z node: v(\d+)\.\d+\.\d+\r?$", logs) == [node]
                and re.search(r"(?m)^\S+Z ##\[group\]Run npm ci\r?$", logs)
                and re.search(rf"(?m)^\S+Z ##\[group\]Run make {re.escape(entry['target'])}\r?$", logs)):
            reused[entry["module"]] = url
    return reused


def select_frontend_matrix(repository: Path, environment: dict[str, str]) -> None:
    output = environment.get("GITHUB_OUTPUT")
    if not output:
        raise RegistrationError("GITHUB_OUTPUT is required for frontend matrix selection")
    selector = runpy.run_path(str(Path(__file__).with_name("select-module-gate.py")))
    try:
        matrix_inputs = selector["FrontendMatrixInputs"](repository, environment)
    except selector["SelectionError"] as error:
        raise RegistrationError(str(error)) from error
    selected, skipped = [], []
    for entry in frontend_matrix_entries(repository):
        module = entry["module"]
        try:
            run, reason = selector["select_module"](
                repository, module, environment, frontend=True, matrix=matrix_inputs,
                playwright=entry.get("playwright", False),
            )
        except selector["SelectionError"] as error:
            raise RegistrationError(str(error)) from error
        print(f"{module} frontend {'selected' if run else 'skipped'}: {reason}.", flush=True)
        if run:
            if module == "system" and entry.get("playwright"):
                entry = system_browser_entry(repository, matrix_inputs, selector, entry)
            selected.append(entry)
        else:
            skipped.append(module)
    if selected and (newer := selector["superseding_run"](repository, environment, "platform-ci.yml")):
        print(f"Frontend matrix superseded before expansion by {newer}")
        if summary := environment.get("GITHUB_STEP_SUMMARY"):
            with Path(summary).open("a") as stream:
                print(f"- Frontend matrix superseded before expansion by {newer}", file=stream)
        selected = []
    reused = reused_frontends(repository, environment, selected, selector)
    source_kind = {"schedule": "main push", "pull_request": "batch source PR"}.get(
        environment.get("ADDP_CI_EVENT"), "same-tree PR")
    for module, url in reused.items():
        print(f"{module} frontend reused successful {source_kind} job {url}", flush=True)
    selected = [entry for entry in selected if entry["module"] not in reused]
    if summary := environment.get("GITHUB_STEP_SUMMARY"):
        with Path(summary).open("a", encoding="utf-8") as handle:
            handle.write("## Frontend matrix selection\n\n")
            handle.write(f"- Selected: {', '.join(entry['module'] for entry in selected) or 'none'}\n")
            handle.write(f"- Skipped by path selection: {', '.join(skipped) or 'none'}\n")
            for module, url in reused.items():
                handle.write(f"- Reused {source_kind} job: [{module}]({url})\n")
    matrix = json.dumps({"include": selected}, separators=(",", ":"))
    with Path(output).open("a", encoding="utf-8") as handle:
        handle.write(f"matrix={matrix}\nselected={'true' if selected else 'false'}\n")


def workflow_jobs(repository: Path) -> list[str]:
    jobs: list[str] = []
    workflow_paths = sorted((repository / ".github/workflows").glob("*.yml"))
    workflow_paths.extend(sorted((repository / ".github/workflows").glob("*.yaml")))
    if not workflow_paths:
        raise RegistrationError("no GitHub Actions workflows found")
    for path in workflow_paths:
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


ISOLATION_IMPORT = "../../common-frontend/basic/src/utils/viteTestIsolation.mjs"


BROWSER_LAUNCHER = "node ../../scripts/test/frontend-browser-gate.mjs"
BROWSER_IMPORT = "../../common-frontend/basic/src/utils/browserTestIsolation.mjs"


def browser_fixtures(repository: Path, module: str) -> list[dict]:
    package = json.loads((repository / module / "frontend/package.json").read_text())
    declaration = package.get("addpBrowserTest")
    fixtures = declaration.get("fixtures", []) if isinstance(declaration, dict) else []
    return fixtures if isinstance(fixtures, list) else []


def validate_browser_isolation(repository: Path) -> list[str]:
    """Check the single shared browser path and every declared Vite owner."""
    repository = repository.resolve()
    errors = []
    config_paths = worktree_files(repository, "*/frontend/playwright.config.*")
    for module in discover_frontends(repository):
        package = json.loads((repository / module / "frontend/package.json").read_text())
        scripts = {name: command for name, command in package.get("scripts", {}).items() if name.startswith("test:e2e")}
        if not scripts:
            continue
        if any(not command.startswith(BROWSER_LAUNCHER) or any(token in {"&&", ";", "|", "||", "&"} for token in shlex.split(command)) for command in scripts.values()):
            errors.append(f"{module}: browser scripts must use the shared frontend-browser-gate launcher")
        configs = [path for path in config_paths if path.startswith(f"{module}/frontend/")]
        if not configs:
            errors.append(f"{module}: deterministic Playwright config is missing")
        for path in configs:
            source = (repository / path).read_text()
            if not re.search(rf"import\s*{{\s*withBrowserTestIsolation\s*}}\s*from\s*['\"]{re.escape(BROWSER_IMPORT)}['\"]", source) or not re.search(rf"export default defineConfig\(withBrowserTestIsolation\(['\"]{re.escape(module)}['\"],\s*{{", source):
                errors.append(f"{path}: must use shared withBrowserTestIsolation")
            if re.search(r"\b(?:webServer|baseURL|outputDir|projects)\s*:", source):
                errors.append(f"{path}: browser isolation overrides are forbidden")
        fixtures = browser_fixtures(repository, module)
        if not isinstance(fixtures, list) or not fixtures:
            errors.append(f"{module}: browser fixtures must be declared")
            continue
        owners = set()
        for fixture in fixtures:
            if not isinstance(fixture, dict):
                errors.append(f"{module}: invalid browser fixture")
                continue
            owner = fixture.get("module", "")
            ready = fixture.get("readyPath", "")
            base = fixture.get("base", "/")
            if not isinstance(owner, str) or not re.fullmatch(r"[a-z][a-z0-9-]*", owner) or owner in owners or set(fixture) - {"module", "base", "readyPath"} or not isinstance(ready, str) or not ready.startswith("/") or ready.startswith("//") or not isinstance(base, str) or not re.fullmatch(r"/[a-z0-9/-]*", base):
                errors.append(f"{module}: invalid or duplicate browser fixture")
                continue
            owners.add(owner)
            frontend = repository / owner / "frontend"
            try:
                owner_package = json.loads((frontend / "package.json").read_text())
                if not re.match(r"^vite(?:\s|$)", owner_package.get("scripts", {}).get("dev", "")):
                    raise ValueError("fixture dev script must directly launch Vite")
                vite = (frontend / "vite.config.js").read_text()
                if not re.search(rf"import\s*{{\s*withFrontendTestIsolation\s*}}\s*from\s*['\"]{re.escape(ISOLATION_IMPORT)}['\"]", vite) or not re.search(rf"export default defineConfig\((?:withModuleFrontend\(['\"]{re.escape(owner)}['\"],\s*)?withFrontendTestIsolation\(['\"]{re.escape(owner)}['\"],\s*{{", vite):
                    raise ValueError("Vite config must use the shared withFrontendTestIsolation owner")
                if re.search(r"\bhmr\s*:\s*(?:process\.env\.ADDP_E2E|!?isE2E|!?IS_E2E|!?testing)\b", vite):
                    raise ValueError("module-owned Vite test HMR branches are forbidden")
                if re.search(r"\bcacheDir\s*:", vite):
                    raise ValueError("module-owned Vite cache isolation is forbidden")
            except (ValueError, OSError, json.JSONDecodeError) as error:
                errors.append(f"{module}: fixture {owner}: {error}")
        if module not in owners:
            errors.append(f"{module}: browser fixtures must include their owner")
        for path in (repository / module / "frontend/e2e").rglob("*"):
            if not path.is_file() or "online" in path.parts or path.suffix not in {".js", ".mjs"}:
                continue
            source = path.read_text()
            if re.search(r"(?:127\.0\.0\.1|localhost):41\d{2}\b", source) or re.search(r"\.route\(\s*['\"]https?://(?:127\.0\.0\.1|localhost):\d+", source):
                errors.append(f"{path.relative_to(repository)}: fixed browser fixture origins are forbidden")
    for path in (repository / 'scripts/test').glob('*online.py'):
        if re.search(r'"npm",\s*"run",\s*"test:e2e"', path.read_text()):
            errors.append(f"{path.relative_to(repository)}: Online must use explicit Playwright, not the deterministic browser launcher")
    return errors


def validate_frontend_job_budgets(jobs: list[str]) -> list[str]:
    for job in jobs:
        if job.startswith("  frontend-deterministic:") and not re.search(
            r"(?m)^    timeout-minutes: \$\{\{ matrix\.timeout_minutes \|\| 20 \}\}$", job,
        ):
            return ["frontend-deterministic: job budget must use matrix.timeout_minutes with a 20 minute default"]
    return []


def validate_frontend_matrix_routing(jobs: list[str]) -> list[str]:
    matrix = next((job for job in jobs if job.startswith("  frontend-deterministic:\n")), "")
    if not matrix:
        return []
    registrar = next((job for job in jobs if job.startswith("  frontend-ci-registration:\n")), "")
    routing = (
        "    needs: frontend-ci-registration",
        "    if: needs.frontend-ci-registration.outputs.frontend_selected == 'true'",
        "      matrix: ${{ fromJSON(needs.frontend-ci-registration.outputs.frontend_matrix) }}",
        "        run: make ${{ matrix.target }}",
    )
    exports = (
        "      frontend_matrix: ${{ steps.frontends.outputs.matrix }}",
        "      frontend_selected: ${{ steps.frontends.outputs.selected }}",
        "          fetch-depth: 0",
    )
    steps = re.split(r"(?m)^      - ", registrar)
    selection = [step for step in steps if "        id: frontends" in step.splitlines()]
    gate_steps = [step for step in re.split(r"(?m)^      - ", matrix)
                  if "        run: make ${{ matrix.target }}" in step.splitlines()]
    selector_environment = (
        ("BEFORE", "github.event.before"),
        ("EVENT", "github.event_name"),
        ("HEAD", "github.sha"),
        ("PR_BASE", "github.event.pull_request.base.sha"),
    )
    if (any(line not in matrix.splitlines() for line in routing)
        or any(line not in registrar.splitlines() for line in exports)
        or len(selection) != 1
        or f"        run: {MATRIX_SELECTOR}" not in selection[0].splitlines()
        or not all(
            f"          ADDP_CI_{key}: ${{{{ {expression} }}}}" in selection[0].splitlines()
            for key, expression in selector_environment
        )
        or re.search(r"(?m)^        (?:if|continue-on-error):", selection[0])
        or len(gate_steps) != 1 or re.search(r"(?m)^        if:", gate_steps[0])
        or "continue-on-error:" in matrix):
        return ["frontend-deterministic: select and report the matrix before runner allocation via Frontend CI registration"]
    return []


def validate_browser_archive(jobs: list[str]) -> list[str]:
    """Only the three long browser gates use the Canonical archive."""
    errors = []
    for job in jobs:
        if not job.startswith("  frontend-deterministic:"):
            continue
        steps = re.split(r"(?m)^      - ", job)
        configured = [step for step in steps if step.startswith("name: Configure Console, Develop and Manager Ubuntu archive\n")]
        if len(configured) != 1:
            errors.append("console/develop/manager: exactly one scoped Ubuntu archive preparation step is required")
            continue
        step = configured[0]
        if "        if: matrix.module == 'console' || matrix.module == 'develop' || matrix.module == 'manager'" not in step.splitlines():
            errors.append("Ubuntu archive preparation must select only Console, Develop and Manager")
        required = (
            "set -euo pipefail",
            "test -f /etc/apt/apt-mirrors.txt",
            "grep -Fxq 'URIs: mirror+file:/etc/apt/apt-mirrors.txt' /etc/apt/sources.list.d/ubuntu.sources",
            "printf '%s\\n' 'https://archive.ubuntu.com/ubuntu/' | sudo tee /etc/apt/apt-mirrors.txt",
        )
        if any(command not in step for command in required):
            errors.append("console/develop/manager: verify the runner mirror contract and use the Canonical HTTPS archive")
        installs = [item for item in steps if re.search(r"(?m)^        run: npx playwright install --with-deps chromium$", item)]
        if len(installs) != 1 or steps.index(step) >= steps.index(installs[0]):
            errors.append("console/develop/manager: archive preparation must precede the unchanged full Chromium dependency installation")
    return errors


def validate_registration(repository: Path, *, jobs: list[str] | None = None) -> list[str]:
    repository = repository.resolve()
    manifest_checker = repository / "scripts/dev/module-manifest.py"
    if manifest_checker.is_file():
        try:
            subprocess.run(
                [sys.executable, str(manifest_checker), "--repository", str(repository), "--check"],
                cwd=repository, check=True, capture_output=True, text=True,
            )
        except subprocess.CalledProcessError as error:
            detail = (error.stderr or error.stdout or "manifest validation failed").strip()
            return [f"shared frontend module manifest is invalid: {detail}"]
    makefile = (repository / "Makefile").read_text(encoding="utf-8")
    logical_makefile = re.sub(r"\\\n\s*", " ", makefile)
    if jobs is None:
        jobs = workflow_jobs(repository)
    errors: list[str] = []
    modules = discover_frontends(repository)
    target_job = next((job for job in jobs if job.startswith("  frontend-deterministic:\n")), None)
    for module in modules:
        target = f"test-{module}-frontend"
        if not re.search(rf"(?m)^{re.escape(target)}\s*:", makefile):
            errors.append(f"{module}: Makefile target {target} is missing")
        if target_job is None:
            errors.append(f"{module}: GitHub Actions target {target} is missing")
            errors.append(f"{module}: shared module change selector is missing")
            continue
        if FRONTEND_GATE_ACTION not in target_job:
            errors.append(f"{module}: standard frontend gate setup is missing from {target} job")
        package = json.loads((repository / module / "frontend/package.json").read_text(encoding="utf-8"))
        browser_scripts = [
            name for name, command in package.get("scripts", {}).items()
            if name.startswith("test:e2e")
        ]
        if browser_scripts:
            recipe = re.search(rf"(?m)^{re.escape(target)}:[^\n]*\n(?P<body>(?:[\t ][^\n]*\n|\n)*)", makefile)
            if not recipe or not any(
                re.search(rf"npm run {re.escape(name)}(?:\s|$)", recipe.group("body"))
                for name in browser_scripts
            ):
                errors.append(f"{module}: root frontend gate must run a declared Playwright suite")
            if not re.search(r"playwright install (?:--with-deps )?chromium", target_job):
                errors.append(f"{module}: frontend CI job must install Chromium")
            if not re.search(r"(?m)^        if: matrix\.playwright == true$", target_job):
                errors.append(f"{module}: frontend CI matrix must enable Playwright installation")
            steps = re.split(r"(?m)^      - ", target_job)
            # A registered owner does not install the other frontends started by
            # its real iframe fixtures. Verify their locked CI dependencies too.
            for fixture in browser_fixtures(repository, module):
                if not isinstance(fixture, dict):
                    continue
                owner = fixture.get("module", "")
                if owner == module or not isinstance(owner, str) or not re.fullmatch(r"[a-z][a-z0-9-]*", owner):
                    continue
                relative = f"{owner}/frontend"
                matching = [step for step in steps if re.search(
                    rf"(?m)^\s*working-directory:\s*{re.escape(relative)}\s*$", step
                ) and re.search(r"(?m)^\s*run:\s*npm ci\s*$", step)]
                matching = [step for step in matching if re.search(
                    rf"matrix\.module\s*==\s*['\"]{re.escape(module)}['\"]", step
                )]
                if not matching:
                    errors.append(f"{module}: browser fixture {relative} lacks locked CI dependency installation")
            artifact_steps = [step for step in steps if "actions/upload-artifact@" in step
                              and "playwright-results-*/" in step]
            if not artifact_steps:
                errors.append(f"{module}: frontend Playwright matrix must upload browser failure evidence")
            for artifact_step in artifact_steps:
                if not re.search(
                    r"(?m)^\s*if:\s*failure\(\)\s*&&\s*matrix\.playwright\s*==\s*true\s*$",
                    artifact_step,
                ):
                    errors.append(f"{module}: browser failure evidence must cover the Playwright matrix")
                if "runner.temp" in artifact_step:
                    gate_steps = [step for step in steps if re.search(
                        rf"(?m)^\s*run:\s*make\s+(?:{re.escape(target)}|\$\{{\{{\s*matrix\.target\s*\}}\}})\s*$",
                        step,
                    )]
                    if not gate_steps or any(not re.search(
                        r"(?m)^\s*TMPDIR:\s*\$\{\{\s*runner.temp\s*\}\}\s*$", step
                    ) for step in gate_steps):
                        errors.append(f"{module}: browser gate TMPDIR must match the artifact runner.temp directory")
        test_target = re.search(r"(?m)^test\s*:(?P<dependencies>[^\n]*)", logical_makefile)
        if (
            test_target is None
            or target not in test_target.group("dependencies").split()
        ):
            errors.append(
                f"{module}: root test target dependency {target} is missing"
            )
    errors.extend(validate_frontend_job_budgets(jobs))
    errors.extend(validate_frontend_matrix_routing(jobs))
    if {"console", "manager"}.intersection(modules):
        errors.extend(validate_browser_archive(jobs))
    errors.extend(validate_browser_isolation(repository))
    return errors


def validate_independent_frontend_jobs(jobs: list[str]) -> list[str]:
    """Check the independent frontend registration job."""
    target = "test-frontend-ci-registration"
    matching = [job for job in jobs if job.startswith("  frontend-ci-registration:\n")]
    if len(matching) != 1:
        return [f"{target}: exactly one independent Linux CI job is required"]
    errors = []
    job = matching[0]
    scope = next((item for item in jobs if item.startswith("  platform-build-scope:\n")), "")
    conditions = re.findall(r"(?m)^    (?:needs|if|services|strategy):.*$", job)
    if (conditions != ["    needs: platform-build-scope",
                       "    if: needs.platform-build-scope.outputs.frontend_scope != 'backend-only'"
                       " && needs.platform-build-scope.outputs.image_control != 'true'"]
            or "continue-on-error:" in job
            or "      frontend_scope: ${{ steps.selection.outputs.frontend_scope }}" not in scope.splitlines()
            or not re.search(r"(?ms)^        id: selection\n(?:(?!^      - ).)*?^          python3 scripts/ci/select-module-gate.py --owner-go-runners$", scope)):
        errors.append(f"{target}: only the platform selection may skip independent registration")
    consistency = next((item for item in jobs if item.startswith("  platform-consistency:\n")), "")
    image_steps = [step for step in re.split(r"(?m)^      - ", consistency)[1:]
                   if "        id: image-registration" in step.splitlines()]
    if ("      image_control: ${{ steps.image_control.outputs.only }}" not in scope.splitlines()
            or len(image_steps) != 1 or image_steps[0].rstrip().splitlines()[1:] != [
                "        id: image-registration",
                "        if: steps.image_control.outputs.only == 'true'",
                f"        run: make {target}",
            ]):
        errors.append(f"{target}: Platform consistency must run registration for image-only changes")
    if not re.search(r"(?m)^    runs-on: ubuntu-24\.04$", job) or not re.search(
        r"(?m)^    timeout-minutes: 10$", job
    ):
        errors.append(f"{target}: independent CI job must use Ubuntu 24.04 with a 10 minute budget")
    steps = re.split(r"(?m)^      - ", job)[1:]
    gates = [step for step in steps if re.search(rf"(?m)^        run: make {target}$", step)]
    if len(gates) != 1 or re.search(r"(?m)^        if:", gates[0]):
        errors.append(f"{target}: independent CI job must unconditionally run its standard Make entry")
    summaries = [step for step in steps if "uses: ./.github/actions/ci-gate-summary" in step]
    if len(summaries) != 1 or not re.search(r"(?m)^        if: always\(\)$", summaries[0]) or (
        "status: ${{ job.status }}" not in summaries[0] or "selected:" in summaries[0]
    ):
        errors.append(f"{target}: independent CI job must always report its actual status as selected")
    return errors


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser()
    parser.add_argument("--repository", type=Path, default=Path.cwd())
    parser.add_argument("--select-matrix", action="store_true")
    return parser.parse_args()


def main() -> int:
    args = parse_args()
    repository = args.repository.resolve()
    try:
        if args.select_matrix:
            select_frontend_matrix(repository, dict(os.environ))
            return 0
        jobs = workflow_jobs(repository)
        errors = validate_registration(repository, jobs=jobs)
        errors.extend(validate_independent_frontend_jobs(jobs))
    except (RegistrationError, json.JSONDecodeError, subprocess.CalledProcessError) as error:
        print(f"Frontend CI registration check failed: {error}", file=sys.stderr)
        return 1
    if errors:
        for error in errors:
            print(f"Frontend CI registration check failed: {error}", file=sys.stderr)
        return 1
    count = len(discover_frontends(repository))
    print(f"Frontend CI registration check passed: {count} tracked frontends are registered; frontend registration job verified.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
