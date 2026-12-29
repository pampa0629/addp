#!/usr/bin/env python3
"""Verify registration of hosted, hosted-only, and owner-managed T2 gates."""

from __future__ import annotations

import argparse
import importlib.util
import re
import shlex
import subprocess
import sys
from pathlib import Path


class RegistrationError(RuntimeError):
    pass


def load_module_gate():
    path = Path(__file__).parents[1] / "test" / "module-gate.py"
    spec = importlib.util.spec_from_file_location("addp_t2_module_gate", path)
    if spec is None or spec.loader is None:
        raise RegistrationError(f"cannot load module gate metadata owner: {path}")
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module
    spec.loader.exec_module(module)
    return module


MODULE_GATE = load_module_gate()
HOSTED_ONLY_PATTERN = re.compile(
    r"(?m)^#\s*ADDP_T2_HOSTED_ONLY=(?P<runtime>[a-zA-Z0-9_-]+)\s*$"
)
OWNER_MANAGED_PATTERN = re.compile(
    r"(?m)^#\s*ADDP_T2_OWNER_MANAGED=(?P<runtime>[a-zA-Z0-9_-]+)\s*$"
)
OWNED_SERVICES_PATTERN = re.compile(
    r"(?m)^#\s*ADDP_T2_OWNED_SERVICES=(?P<services>[a-zA-Z0-9_,-]+)\s*$"
)
COMPOSE_FILE_PATTERN = re.compile(
    r"(?m)^#\s*ADDP_T2_COMPOSE_FILE=(?P<path>[^\s]+)\s*$"
)
BUILD_INPUT_FILES_PATTERN = re.compile(
    r"(?m)^#\s*ADDP_T2_BUILD_INPUT_FILES=(?P<inputs>[^\n]+)$"
)
LIFECYCLE_SCRIPT_PATTERN = re.compile(
    r"(?m)^#\s*ADDP_T2_LIFECYCLE_SCRIPT=(?P<path>[^\s]+)\s*$"
)


def gate_requires_explicit_disposable_database(content: str) -> bool:
    return "*disposable*" in content and "*test*" not in content


def discover_hosted_service_gates(
    repository: Path,
) -> list[tuple[str, str, str, tuple[str, ...]]]:
    gates: list[tuple[str, str, str, tuple[str, ...]]] = []
    for script in MODULE_GATE.hosted_t2_scripts(repository):
        content = (repository / script).read_text(encoding="utf-8")
        match = MODULE_GATE.T2_SERVICES_PATTERN.search(content)
        assert match is not None
        name = Path(script).name.removesuffix("-gate.sh")
        owner = name.split("-", 1)[0]
        services = tuple(match.group("services").split(","))
        gates.append((script, f"test-{name}", owner, services))
    if not gates:
        raise RegistrationError(
            "no scripts/test/*-gate.sh files declare ADDP_T2_SERVICES"
        )
    return sorted(gates)


def discover_hosted_only_gates(
    repository: Path,
) -> list[tuple[str, str, str, str]]:
    gates: list[tuple[str, str, str, str]] = []
    for path in sorted((repository / "scripts/test").glob("*-gate.sh")):
        content = path.read_text(encoding="utf-8")
        match = HOSTED_ONLY_PATTERN.search(content)
        if match is None:
            continue
        script = path.relative_to(repository).as_posix()
        name = path.name.removesuffix("-gate.sh")
        owner = name.split("-", 1)[0]
        gates.append((script, f"test-{name}", owner, match.group("runtime")))
    return gates


def discover_owner_managed_gates(
    repository: Path,
) -> list[tuple[str, str, str, str]]:
    gates: list[tuple[str, str, str, str]] = []
    for path in sorted((repository / "scripts/test").glob("*-gate.sh")):
        content = path.read_text(encoding="utf-8")
        match = OWNER_MANAGED_PATTERN.search(content)
        if match is None:
            continue
        script = path.relative_to(repository).as_posix()
        name = path.name.removesuffix("-gate.sh")
        owner = name.split("-", 1)[0]
        gates.append((script, f"test-{name}", owner, match.group("runtime")))
    return gates


def discover_owned_service_gates(
    repository: Path,
) -> list[tuple[str, str, str, tuple[str, ...], str]]:
    gates: list[tuple[str, str, str, tuple[str, ...], str]] = []
    for path in sorted((repository / "scripts/test").glob("*-gate.sh")):
        content = path.read_text(encoding="utf-8")
        services_match = OWNED_SERVICES_PATTERN.search(content)
        if services_match is None:
            continue
        compose_match = COMPOSE_FILE_PATTERN.search(content)
        if compose_match is None:
            raise RegistrationError(f"{path}: ADDP_T2_COMPOSE_FILE is missing")
        script = path.relative_to(repository).as_posix()
        name = path.name.removesuffix("-gate.sh")
        owner = name.split("-", 1)[0]
        services = tuple(services_match.group("services").split(","))
        gates.append((script, f"test-{name}", owner, services, compose_match.group("path")))
    return gates


def workflow_service_block(job: str, service: str) -> str | None:
    services_match = re.search(
        r"(?ms)^    services:\s*\n(?P<body>.*?)(?=^    [a-zA-Z0-9_-]+:\s*$|\Z)",
        job,
    )
    if services_match is None:
        return None
    service_match = re.search(
        rf"(?ms)^      {re.escape(service)}:\s*\n(?P<body>.*?)(?=^      [a-zA-Z0-9_-]+:\s*$|\Z)",
        services_match.group("body"),
    )
    return service_match.group("body") if service_match else None


def workflow_job_environment_block(job: str) -> str | None:
    match = re.search(
        r"(?ms)^    env:\s*\n(?P<body>.*?)(?=^    [a-zA-Z0-9_-]+:\s*$|\Z)",
        job,
    )
    return match.group("body") if match else None


def workflow_step_environment_block(step: str) -> str | None:
    match = re.search(
        r"(?ms)^        env:\s*\n(?P<body>.*?)(?=^        [a-zA-Z0-9_-]+:\s*$|\Z)",
        step,
    )
    return match.group("body") if match else None


def environment_scope_provides(scope: str | None, name: str) -> bool:
    return scope is not None and re.search(
        rf"(?m)^\s*{re.escape(name)}:\s*\S.*$", scope
    ) is not None


def service_image_is_pinned(service_block: str) -> bool:
    return re.search(
        r"(?m)^\s*image:\s*\S+:[^@\s]+@sha256:[0-9a-f]{64}\s*$",
        service_block,
    ) is not None


def compose_service_block(compose: str, service: str) -> str | None:
    match = re.search(
        rf"(?ms)^  {re.escape(service)}:\s*\n(?P<body>.*?)(?=^  [a-zA-Z0-9_-]+:\s*$|\Z)",
        compose,
    )
    return match.group("body") if match else None


def service_has_required_nofile_limit(service_block: str) -> bool:
    soft = re.search(r"(?m)^\s*soft:\s*(\d+)\s*$", service_block)
    hard = re.search(r"(?m)^\s*hard:\s*(\d+)\s*$", service_block)
    return (
        "nofile:" in service_block
        and soft is not None
        and hard is not None
        and int(soft.group(1)) >= 1_000_000
        and int(hard.group(1)) >= 1_000_000
    )


def dockerfile_build_is_pinned(repository: Path, context: Path, dockerfile: Path,
                              declared_inputs: frozenset[str], build_args: dict[str, str] | None = None) -> bool:
    """Inspect local build inputs without executing Docker or shell commands."""
    root, context, dockerfile = repository.resolve(), context.resolve(), dockerfile.resolve()
    if not context.is_relative_to(root) or not context.is_dir() or not dockerfile.is_relative_to(context) or not dockerfile.is_file():
        raise RegistrationError("owned build must use an existing repository context and Dockerfile")
    if not MODULE_GATE.gate_input_covers(declared_inputs, dockerfile.relative_to(root).as_posix()):
        raise RegistrationError("owned build Dockerfile must be declared in ADDP_T2_INPUT_FILES")
    stages: set[str] = set()
    arguments = build_args or {}
    bound_arguments: dict[str, str] = {}
    external_base_count = 0
    text = re.sub(r"\\\n\s*", " ", dockerfile.read_text(encoding="utf-8"))
    for line in text.splitlines():
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        instruction, _, body = line.partition(" ")
        instruction = instruction.upper()
        if instruction == "ARG":
            match = re.fullmatch(r"([A-Z][A-Z0-9_]*)(?:=[^\s]+)?", body)
            if match is None or match[1] not in arguments or match[1] in bound_arguments:
                return False
            bound_arguments[match[1]] = arguments[match[1]]
            continue
        # Compose must supply every ARG as a literal; defaults never establish
        # a pin. FROM and git revision checks below still enforce their pins.
        body = re.sub(r"\$\{([A-Z][A-Z0-9_]*)\}|\$([A-Z][A-Z0-9_]*)",
                      lambda m: bound_arguments.get(m[1] or m[2], m[0]), body)
        if instruction == "FROM":
            match = re.fullmatch(r"(\S+)(?:\s+AS\s+(\w+))?", body, re.IGNORECASE)
            if match is None:
                return False
            image, stage = match.groups()
            if image.lower() not in stages and image != "scratch":
                if not service_image_is_pinned(f"image: {image}"):
                    return False
                external_base_count += 1
            if stage:
                stages.add(stage.lower())
        elif instruction == "RUN" and re.search(r"\bgit\s+(?:-\S+(?:\s+\S+)?\s+)*(?:fetch|pull|checkout)\b", body):
            return False
        elif instruction == "RUN" and "git clone" in body:
            if re.search(r"[;|]", body):
                return False
            clones = list(re.finditer(r"git clone\s+(?:--(?:depth|branch)\s+[\w./:-]+\s+)*https://[\w./-]+\s+([\w./-]+)\s*&&", body))
            if len(clones) != body.count("git clone"):
                return False
            for clone in clones:
                destination = re.escape(clone.group(1))
                check = re.search(rf'test\s+"\$\(git -C {destination} rev-parse HEAD\)"\s*=\s*(?:[0-9a-f]{{40}}|[0-9a-f]{{64}})\s*&&', body[clone.end():])
                if check is None:
                    return False
        elif instruction in {"COPY", "ADD"}:
            try:
                parts = shlex.split(body)
            except ValueError:
                return False
            if parts and parts[0].startswith("--from="):
                if parts[0].split("=", 1)[1].lower() not in stages:
                    return False
                continue
            if len(parts) < 2 or any(part.startswith("--") for part in parts):
                return False
            for source in parts[:-1]:
                source_path = (context / source).resolve()
                if not source_path.is_relative_to(context):
                    return False
                matches = list(context.glob(source)) if not Path(source).is_absolute() else []
                if not matches:
                    return False
                for match in matches:
                    files = list(match.rglob("*")) if match.is_dir() else [match]
                    for file in files:
                        resolved = file.resolve()
                        if not resolved.is_relative_to(context):
                            return False
                        if resolved.is_file() and not MODULE_GATE.gate_input_covers(declared_inputs, resolved.relative_to(root).as_posix()):
                            raise RegistrationError("owned build COPY/ADD inputs must be declared in ADDP_T2_INPUT_FILES")
    return external_base_count > 0 and set(bound_arguments) == set(arguments)


def compose_service_is_pinned(repository: Path, path: Path, service: str,
                             declared_inputs: frozenset[str], source_builds: set[Path],
                             seen: frozenset = frozenset()) -> bool:
    """Resolve a fixed image or a local source-pinned build through Compose extends.

    Do not execute Compose, expand environment variables, or accept external paths.
    A child definition replaces the parent; unpinned overrides must fail.
    """
    path = path.resolve()
    identity = (path, service)
    if not path.is_relative_to(repository.resolve()) or not path.is_file():
        raise RegistrationError("Compose extends must reference an existing repository file")
    if identity in seen or len(seen) >= 16:
        raise RegistrationError("Compose extends cycle or excessive depth")
    block = compose_service_block(path.read_text(encoding="utf-8"), service)
    if block is None:
        raise RegistrationError(f"Compose extends service {service} is missing")
    if re.search(r"(?m)^    build:", block):
        source_builds.add(path)
        # Extends merges build mappings; partial overrides could inherit args.
        if re.search(r"(?m)^    extends:", block):
            return False
        build = re.search(r"(?ms)^    build:\s*\n((?:^      [^\n]*\n?)+)", block)
        if build is None:
            return False
        fields, arguments = {}, {}
        in_arguments = False
        for line in build.group(1).splitlines():
            if line == "      args:":
                if in_arguments:
                    return False
                in_arguments = True
                continue
            argument = re.fullmatch(r"        ([A-Z][A-Z0-9_]*): ([A-Za-z0-9./:@_-]+)", line)
            if in_arguments and argument:
                if argument[1] in arguments:
                    return False
                arguments[argument[1]] = argument[2]
                continue
            field = re.fullmatch(r"      (context|dockerfile): ([\w./-]+)", line)
            if field is None or field[1] in fields or in_arguments:
                return False
            fields[field[1]] = field[2]
        if set(fields) != {"context", "dockerfile"} or in_arguments and not arguments:
            return False
        context = path.parent / fields["context"]
        source_builds.add((context / fields["dockerfile"]).resolve())
        return dockerfile_build_is_pinned(repository, context, context / fields["dockerfile"], declared_inputs, arguments)
    image_override = re.search(r"(?m)^    image:", block) is not None
    extension = re.search(r"(?m)^    extends:\s*\n((?:^      [^\n]*\n?)+)", block)
    if not extension:
        return service_image_is_pinned(block) if image_override else False
    fields = dict(re.findall(r"(?m)^      (file|service): ([a-zA-Z0-9_./-]+)\s*$", extension.group(1)))
    if set(fields) != {"file", "service"} or Path(fields["file"]).is_absolute():
        raise RegistrationError("Compose extends requires explicit local file and service")
    parent_builds: set[Path] = set()
    parent_pinned = compose_service_is_pinned(repository, path.parent / fields["file"],
                                             fields["service"], declared_inputs, parent_builds, seen | {identity})
    source_builds.update(parent_builds)
    if image_override and not parent_builds:
        return service_image_is_pinned(block)
    return parent_pinned


def make_recipe(makefile: str, target: str) -> str | None:
    match = re.search(
        rf"(?ms)^{re.escape(target)}\s*:[^\n]*\n(?P<recipe>(?:\t[^\n]*\n?)*)",
        makefile,
    )
    return match.group("recipe") if match else None


def yaml_blocks(content: str, pattern: str) -> list[str]:
    matches = list(re.finditer(pattern, content))
    return [
        content[
            match.start() : (
                matches[index + 1].start() if index + 1 < len(matches) else len(content)
            )
        ]
        for index, match in enumerate(matches)
    ]


def validate_path_selected_scheduling(repository: Path) -> list[str]:
    errors: list[str] = []
    selectors = ("select-module-gate.py", "select-gate-by-paths.sh", "select-image-services")
    for path in sorted((repository / ".github/workflows").glob("*")):
        if path.suffix not in {".yml", ".yaml"}:
            continue
        workflow = path.read_text(encoding="utf-8")
        if not any(selector in workflow for selector in selectors):
            continue
        # Exempt only the two reviewed job-level PR groups. Keep the workflow
        # header, other jobs and any additional concurrency keys under audit.
        if path.name == "platform-ci.yml":
            automatic = "github.event_name == 'pull_request' && github.run_attempt == 1"
            for job, group in (("frontend-ci-registration", "registration"),
                               ("frontend-deterministic", "module-${{ matrix.module }}")):
                block = next((item for item in yaml_blocks(workflow, r"(?m)^  [a-zA-Z0-9_-]+:\s*$")
                              if item.startswith(f"  {job}:\n")), "")
                allowed = ("    concurrency:\n      group: platform-frontend-" + group
                           + "-${{ " + automatic + " && github.ref || github.run_id }}\n"
                           + "      cancel-in-progress: ${{ " + automatic + " }}\n")
                if allowed in block.partition("    steps:\n")[0]:
                    workflow = workflow.replace(block, block.replace(allowed, "", 1), 1)
        if path.name == "release-and-t2-gates.yml":
            block = next((item for item in yaml_blocks(workflow, r"(?m)^  [a-zA-Z0-9_-]+:\s*$")
                          if item.startswith("  common-oceanbase-cluster:\n")), "")
            allowed = """    concurrency:
      group: ${{ github.event_name == 'pull_request' && format('release-t2-oceanbase-pr-{0}', github.event.pull_request.number) || (github.event_name == 'push' && github.ref == 'refs/heads/main' && 'release-t2-oceanbase-main') || (github.event_name == 'schedule' && 'release-t2-oceanbase-schedule') || format('release-t2-oceanbase-run-{0}', github.run_id) }}
      cancel-in-progress: ${{ github.event_name == 'pull_request' || (github.event_name == 'push' && github.ref == 'refs/heads/main') || github.event_name == 'schedule' }}
"""
            if allowed in block.partition("    steps:\n")[0]:
                workflow = workflow.replace(block, block.replace(allowed, "", 1), 1)
        # The two top-level selectors use a reviewed replacement policy. It
        # cancels a superseded first-attempt pull_request run for the same PR
        # and an older push to the same main branch. Tag, schedule and manual
        # runs keep a run-id group. Any other workflow/job concurrency remains
        # rejected because it can replace hosted evidence outside that boundary.
        reviewed = {
            "platform-ci.yml": """concurrency:
  group: ${{ github.event_name == 'pull_request' && format('platform-ci-pr-{0}', github.event.pull_request.number) || (github.event_name == 'push' && github.ref == 'refs/heads/main' && 'platform-ci-main') || format('platform-ci-run-{0}', github.run_id) }}
  cancel-in-progress: ${{ github.event_name == 'pull_request' || (github.event_name == 'push' && github.ref == 'refs/heads/main') }}
""",
            "release-and-t2-gates.yml": """concurrency:
  group: ${{ github.event_name == 'pull_request' && format('release-t2-pr-{0}', github.event.pull_request.number) || (github.event_name == 'push' && github.ref == 'refs/heads/main' && 'release-t2-main') || format('release-t2-run-{0}', github.run_id) }}
  cancel-in-progress: ${{ github.event_name == 'pull_request' || (github.event_name == 'push' && github.ref == 'refs/heads/main') }}
""",
        }
        if path.name in reviewed:
            workflow = workflow.replace(reviewed[path.name], "", 1)
        if re.search(r"(?m)^\s*concurrency\s*:", workflow):
            errors.append(
                f"{path.relative_to(repository)}: path-selected hosted gates must not "
                "use unreviewed workflow/job concurrency; preserve running and queued gate evidence"
            )
    return errors


def validate_registration(repository: Path) -> list[str]:
    makefile = (repository / "Makefile").read_text(encoding="utf-8")
    workflow_path = repository / ".github/workflows/release-and-t2-gates.yml"
    if not workflow_path.is_file():
        raise RegistrationError(".github/workflows/release-and-t2-gates.yml is missing")
    workflow = workflow_path.read_text(encoding="utf-8")
    jobs = yaml_blocks(workflow, r"(?m)^  [a-zA-Z0-9_-]+:\s*$")
    steps = yaml_blocks(workflow, r"(?m)^      - name:\s*.+$")
    errors = validate_path_selected_scheduling(repository)
    integration_recipe = make_recipe(makefile, "test-integration")
    hosted_integration_recipe = make_recipe(makefile, "test-integration-hosted")
    owner_managed_recipe = make_recipe(makefile, "test-integration-owner-managed")

    if integration_recipe is None:
        errors.append("Makefile target test-integration is missing")

    for script, target, owner, services in discover_hosted_service_gates(repository):
        recipe = make_recipe(makefile, target)
        if recipe is None:
            errors.append(f"{script}: Makefile target {target} is missing")
        elif script not in recipe:
            errors.append(f"{script}: Makefile target {target} does not invoke its owner script")
        if integration_recipe is not None and not re.search(
            rf"(?m)^\t@?\$\(MAKE\)\s+{re.escape(target)}\s*$",
            integration_recipe,
        ):
            errors.append(
                f"{script}: root test-integration does not invoke {target} sequentially"
            )
        target_job = next(
            (
                job
                for job in jobs
                if re.search(
                    rf"(?m)^\s*(?:-\s*)?run:\s*make\s+{re.escape(target)}\s*$",
                    job,
                )
            ),
            None,
        )
        if target_job is None:
            errors.append(f"{script}: GitHub Actions target {target} is missing")
        else:
            script_content = (repository / script).read_text(encoding="utf-8")
            target_step = next(
                (
                    step
                    for step in steps
                    if re.search(
                        rf"(?m)^\s*(?:-\s*)?run:\s*make\s+{re.escape(target)}\s*$",
                        step,
                    )
                ),
                None,
            )
            job_environment = workflow_job_environment_block(target_job)
            step_environment = (
                workflow_step_environment_block(target_step) if target_step else None
            )
            for alternatives in MODULE_GATE.required_t2_environment(script_content):
                if target_step is None or not any(
                    environment_scope_provides(step_environment, name)
                    or environment_scope_provides(job_environment, name)
                    for name in alternatives
                ):
                    requirement = " or ".join(alternatives)
                    errors.append(
                        f"{script}: GitHub Actions target {target} does not provide "
                        f"{requirement}"
                    )
            for service in services:
                service_block = workflow_service_block(target_job, service)
                if service_block is None:
                    errors.append(
                        f"{script}: declared {service} service is missing in {target} job"
                    )
                elif not service_image_is_pinned(service_block):
                    errors.append(
                        f"{script}: {service} service image must pin an explicit tag and digest "
                        f"in {target} job"
                    )
            if "postgres" in services and gate_requires_explicit_disposable_database(
                script_content
            ):
                database_match = re.search(
                    r"(?m)^\s*POSTGRES_DB:\s*([A-Za-z0-9_-]+)\s*$", target_job
                )
                if database_match is None:
                    errors.append(
                        f"{script}: hosted PostgreSQL database is not declared"
                    )
                else:
                    database = database_match.group(1)
                    if "disposable" not in database:
                        errors.append(
                            f"{script}: hosted PostgreSQL database {database} is not "
                            "explicitly disposable"
                        )
                    else:
                        health_database = re.search(
                            rf"pg_isready[^\n]*\s-d\s+{re.escape(database)}(?:\s|[\"'])",
                            target_job,
                        )
                        dsn_database = re.search(
                            rf"postgres(?:ql)?://[^\s]+/{re.escape(database)}\?",
                            target_job,
                        )
                        if health_database is None or dsn_database is None:
                            errors.append(
                                f"{script}: hosted PostgreSQL database {database} is not "
                                "used consistently by its health check and gate DSN"
                            )

        selection_step = next(
            (
                step
                for step in steps
                if re.search(rf"(?m)^\s*id:\s*{re.escape(owner)}\s*$", step)
            ),
            None,
        )
        if selection_step is None:
            errors.append(f"{script}: selection step id {owner} is missing")
            errors.append(f"{script}: shared module change selector is missing")
            continue
        selector = (
            r'bash\s+scripts/ci/select-gate-by-paths\.sh\s+"Service PostgreSQL"'
            if owner == "service"
            else rf"python3\s+scripts/ci/select-module-gate\.py\s+--module\s+['\"]?{re.escape(owner)}['\"]?"
        )
        if not re.search(selector, selection_step):
            errors.append(f"{script}: shared module change selector is missing")

    for script, target, owner, services, compose_path in discover_owned_service_gates(repository):
        script_content = (repository / script).read_text(encoding="utf-8")
        inputs_match = re.search(r"(?m)^# ADDP_T2_INPUT_FILES=([^\n]+)$", script_content)
        declared_inputs = frozenset(inputs_match.group(1).split()) if inputs_match else frozenset()
        build_inputs_match = BUILD_INPUT_FILES_PATTERN.search(script_content)
        build_inputs = frozenset(build_inputs_match.group("inputs").split()) if build_inputs_match else frozenset()
        declared_build_inputs = declared_inputs | build_inputs
        source_builds: set[Path] = set()
        recipe = make_recipe(makefile, target)
        if recipe is None:
            errors.append(f"{script}: Makefile target {target} is missing")
        elif script not in recipe:
            errors.append(f"{script}: Makefile target {target} does not invoke its owner script")
        if integration_recipe is not None and not re.search(
            rf"(?m)^\t@?\$\(MAKE\)\s+{re.escape(target)}\s*$",
            integration_recipe,
        ):
            errors.append(f"{script}: root test-integration does not invoke {target} sequentially")
        target_job = next(
            (
                job
                for job in jobs
                if re.search(
                    rf"(?m)^\s*(?:-\s*)?run:\s*make\s+{re.escape(target)}\s*$",
                    job,
                )
            ),
            None,
        )
        if target_job is None:
            errors.append(f"{script}: GitHub Actions target {target} is missing")
        compose_file = repository / compose_path
        if not compose_file.is_file():
            errors.append(f"{script}: owned-service Compose file {compose_path} is missing")
        else:
            compose = compose_file.read_text(encoding="utf-8")
            for service in services:
                service_block = compose_service_block(compose, service)
                try:
                    pinned = compose_service_is_pinned(repository, compose_file, service, declared_build_inputs, source_builds) if service_block else False
                except RegistrationError as error:
                    errors.append(f"{script}: {error}")
                    continue
                if service_block is None:
                    errors.append(f"{script}: declared {service} is missing from {compose_path}")
                elif not pinned:
                    errors.append(
                        f"{script}: {service} image must pin an explicit tag and digest in {compose_path}"
                    )
                elif service == "tidb-tikv" and not service_has_required_nofile_limit(
                    service_block
                ):
                    errors.append(
                        f"{script}: tidb-tikv must set nofile soft/hard limits to at least 1000000 in {compose_path}"
                    )
        script_content = (repository / script).read_text(encoding="utf-8")
        lifecycle = LIFECYCLE_SCRIPT_PATTERN.search(script_content)
        if lifecycle:
            helper_path = lifecycle.group("path")
            helper = repository / helper_path
            normalized = not Path(helper_path).is_absolute() and all(
                part not in {"", ".", ".."} for part in helper_path.split("/")
            ) and helper_path.startswith("scripts/test/") and helper_path.endswith(".sh")
            invocation = f'bash "$ROOT_DIR/{helper_path}"'
            if not normalized or not helper.is_file() or not MODULE_GATE.gate_input_covers(declared_inputs, helper_path) or invocation not in script_content:
                errors.append(f"{script}: shared lifecycle must be a declared repository script invoked by its owner gate")
            else:
                script_content = helper.read_text(encoding="utf-8")
                if compose_path not in script_content:
                    errors.append(f"{script}: shared lifecycle must use its declared Compose file")
        if "docker compose" not in script_content or "down --volumes --remove-orphans" not in script_content or "disposable" not in script_content:
            errors.append(f"{script}: owned-service gate must own disposable Compose startup and cleanup")
        if source_builds and not re.search(r"(?m)^[ \t]*(?:docker )?compose build\s", script_content):
            errors.append(f"{script}: owned source build must run compose build explicitly")
        selection_step = next(
            (
                step
                for step in steps
                if re.search(rf"(?m)^\s*id:\s*{re.escape(owner)}\s*$", step)
            ),
            None,
        )
        if selection_step is None or not re.search(
            rf"python3\s+scripts/ci/select-module-gate\.py\s+--module\s+['\"]?{re.escape(owner)}['\"]?",
            selection_step or "",
        ):
            errors.append(f"{script}: shared module change selector is missing")

    for script, target, owner, runtime in discover_hosted_only_gates(repository):
        recipe = make_recipe(makefile, target)
        if recipe is None:
            errors.append(f"{script}: Makefile target {target} is missing")
        elif script not in recipe:
            errors.append(f"{script}: Makefile target {target} does not invoke its owner script")
        if hosted_integration_recipe is None:
            errors.append("Makefile target test-integration-hosted is missing")
        elif not re.search(
            rf"(?m)^\t@?\$\(MAKE\)\s+{re.escape(target)}\s*$",
            hosted_integration_recipe,
        ):
            errors.append(
                f"{script}: root test-integration-hosted does not invoke {target} sequentially"
            )
        if integration_recipe is not None and re.search(
            rf"(?m)^\t@?\$\(MAKE\)\s+{re.escape(target)}\s*$",
            integration_recipe,
        ):
            errors.append(
                f"{script}: hosted-only target {target} must not run in local test-integration"
            )
        target_job = next(
            (
                job
                for job in jobs
                if re.search(
                    rf"(?m)^\s*(?:-\s*)?run:\s*make\s+{re.escape(target)}\s*$",
                    job,
                )
            ),
            None,
        )
        if target_job is None:
            errors.append(f"{script}: GitHub Actions target {target} is missing")
        script_content = (repository / script).read_text(encoding="utf-8")
        native = re.search(r"(?m)^# ADDP_T2_NATIVE_LIFECYCLE=(\S+)\s*$", script_content)
        if native is not None:
            lifecycle = Path(native[1])
            inputs = re.search(r"(?m)^# ADDP_T2_INPUT_FILES=([^\n]+)$", script_content)
            if (lifecycle.is_absolute() or ".." in lifecycle.parts
                    or not (repository / lifecycle).is_file()
                    or inputs is None or lifecycle.as_posix() not in inputs[1].split()):
                errors.append(f"{script}: native lifecycle must be an existing declared input")
            if not all(token in script_content for token in ("GITHUB_ACTIONS", "RUNNER_OS", "disposable")):
                errors.append(f"{script}: native lifecycle requires exclusive Hosted guards and disposable ownership")
        elif "disposable" not in script_content or "docker run" not in script_content or "docker rm" not in script_content:
            errors.append(
                f"{script}: hosted-only {runtime} gate must own a disposable Docker lifecycle"
            )
        selection_step = next(
            (
                step
                for step in steps
                if re.search(rf"(?m)^\s*id:\s*{re.escape(owner)}\s*$", step)
            ),
            None,
        )
        if selection_step is None or not re.search(
            rf"python3\s+scripts/ci/select-module-gate\.py\s+--module\s+['\"]?{re.escape(owner)}['\"]?",
            selection_step or "",
        ):
            errors.append(f"{script}: shared module change selector is missing")

    for script, target, owner, runtime in discover_owner_managed_gates(repository):
        recipe = make_recipe(makefile, target)
        if recipe is None:
            errors.append(f"{script}: Makefile target {target} is missing")
        elif script not in recipe:
            errors.append(f"{script}: Makefile target {target} does not invoke its owner script")
        if owner_managed_recipe is None:
            errors.append("Makefile target test-integration-owner-managed is missing")
        elif not re.search(
            rf"(?m)^\t@?\$\(MAKE\)\s+{re.escape(target)}\s*$",
            owner_managed_recipe,
        ):
            errors.append(
                f"{script}: root test-integration-owner-managed does not invoke {target} sequentially"
            )
        for aggregate, aggregate_recipe in (
            ("test-integration", integration_recipe),
            ("test-integration-hosted", hosted_integration_recipe),
        ):
            if aggregate_recipe is not None and re.search(
                rf"(?m)^\t@?\$\(MAKE\)\s+{re.escape(target)}\s*$",
                aggregate_recipe,
            ):
                errors.append(
                    f"{script}: owner-managed target {target} must not run in {aggregate}"
                )
        for path in sorted((repository / ".github/workflows").glob("*")):
            if path.suffix not in (".yml", ".yaml"):
                continue
            content = path.read_text(encoding="utf-8")
            for manual_target in (target, "test-integration-owner-managed"):
                if re.search(rf"(?<![\w-]){re.escape(manual_target)}(?![\w-])", content):
                    errors.append(
                        f"{script}: manual target {manual_target} must not run in "
                        f"GitHub Actions ({path.relative_to(repository)})"
                    )
            if script in content:
                errors.append(f"{script}: manual owner script must not run in GitHub Actions")
        script_content = (repository / script).read_text(encoding="utf-8")
        required_script_fragments = (
            "disposable",
            "docker create",
            "docker rm",
            "LICENSE_SHA256",
            "MEDIA_SHA256",
        )
        if any(fragment not in script_content for fragment in required_script_fragments):
            errors.append(
                f"{script}: owner-managed {runtime} gate must own licensed disposable Docker lifecycle and SHA evidence"
            )
    return errors


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser()
    parser.add_argument("--repository", type=Path, default=Path.cwd())
    return parser.parse_args()


def main() -> int:
    repository = parse_args().repository.resolve()
    try:
        errors = validate_registration(repository)
        hosted_service_count = len(discover_hosted_service_gates(repository))
        owned_service_count = len(discover_owned_service_gates(repository))
        hosted_only_count = len(discover_hosted_only_gates(repository))
        owner_managed_count = len(discover_owner_managed_gates(repository))
    except (RegistrationError, subprocess.CalledProcessError) as error:
        print(f"T2 CI registration check failed: {error}", file=sys.stderr)
        return 1
    if errors:
        for error in errors:
            print(f"T2 CI registration check failed: {error}", file=sys.stderr)
        return 1
    print(
        "T2 CI registration check passed: "
        f"{hosted_service_count} hosted-service gates and "
        f"{owned_service_count} gate-owned Compose service gates and "
        f"{hosted_only_count} hosted-only gates and "
        f"{owner_managed_count} owner-managed gates are registered."
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
