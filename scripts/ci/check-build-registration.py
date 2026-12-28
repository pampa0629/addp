#!/usr/bin/env python3
"""校验正式服务、Worker、前端和 Compose 镜像均登记到唯一构建入口。"""

from __future__ import annotations

import argparse
import glob
import json
import re
import shlex
import subprocess
import sys
from pathlib import Path


class RegistrationError(RuntimeError):
    pass


RETIRED_MAKE_TARGETS = {
    "backup",
    "build-backend",
    "build-workers",
    "build-backend-multiarch",
    "build-workers-multiarch",
    "build-backend-all-multiarch",
    "build-backend-all-local",
    "build-frontend",
    "build-debug",
    "build-release",
    "build-backends",
    "prod-build-images",
    "docker-build",
    "docker-build-all",
    "clean",
    "clean-all",
    "clean-dist",
    "check-frontend",
    "dev-all",
    "dev-gateway",
    "dev-geopython-workflow",
    "dev-health",
    "dev-manager",
    "dev-meta",
    "dev-orchestrator",
    "dev-system",
    "dev-transfer",
    "db-migrate",
    "db-shell",
    "docs",
    "down",
    "fix-frontend",
    "fmt",
    "health",
    "init-minio-mvt",
    "init",
    "install-deps",
    "lint",
    "logs",
    "logs-gateway",
    "logs-manager",
    "logs-meta",
    "logs-orchestrator",
    "logs-system",
    "logs-transfer",
    "minio-setup",
    "prod-down",
    "prod-down-addp",
    "prod-down-infra",
    "prod-logs",
    "prod-logs-addp",
    "prod-logs-develop",
    "prod-logs-infra",
    "prod-logs-orchestrator",
    "prod-restart-addp",
    "prod-restart-infra",
    "prod-status",
    "prod-up",
    "prod-up-addp",
    "prod-up-infra",
    "ps",
    "restart",
    "restart-full",
    "registry-restart",
    "registry-stop",
    "redis-cli",
    "restore",
    "status",
    "test-system",
    "up",
    "up-full",
    "up-infra",
    "update-deps",
}

AUXILIARY_DOCKERFILES = {
    "business/gaussdb/Dockerfile": "Business GaussDB local official-media image and native release certification",
    "business/trino/Dockerfile": "Business Trino coordinator image built by the native dual-architecture admission gate",
    "engines/model3d-workflow/docker/converter/Dockerfile": "model3d converter build",
    "engines/model3d-workflow/docker/runtime/Dockerfile": "model3d runtime build",
    "engines/supermap-workflow/Dockerfile.base": "SuperMap SDK base image build",
    "scripts/infra/Dockerfile.redis-metrics": "deployment-owned fixed Redis INFO metrics source",
    "scripts/infra/Dockerfile.meilisearch-metrics": "deployment-owned Infra Meilisearch task metrics source",
    "scripts/infra/Dockerfile.deployment-metrics": "deployment-owned fixed product metrics source",
    "scripts/infra/Dockerfile.cdc-metrics": "deployment-owned fixed Redpanda and Kafka Connect metrics source",
    "scripts/infra/Dockerfile.minio-metrics": "deployment-owned fixed MinIO v3 metrics source",
}


def compiled_binary_name(service: str) -> str:
    if service.endswith("-backend"):
        return service.removesuffix("-backend")
    return service


def image_build_definition(service: str, directory: str) -> tuple[str, str | None, str | None]:
    """返回构建定义、预编译二进制名和 Docker build context。"""
    if service == "infra-connect":
        return "transfer/connect/Dockerfile", None, "transfer/connect"
    if service in {"infra-minio", "infra-postgres", "runtime-log"}:
        name = {"infra-minio": "minio", "infra-postgres": "postgres", "runtime-log": "runtime-log"}[service]
        context = "." if service == "runtime-log" else "scripts/infra"
        return f"scripts/infra/Dockerfile.{name}", None, context
    if service == "model3d-workflow-engine":
        return f"{directory}/scripts/build-linux-images.sh", None, None
    if service in {"supermap-workflow-engine", "mapserver"}:
        return f"{directory}/Dockerfile", None, directory
    if service in {"transfer-bounded-worker", "meta-worker", "quality-worker", "security-worker"}:
        return f"{directory}/Dockerfile.prebuilt.worker", service, "."
    if service == "transfer-continuous-worker":
        return f"{directory}/Dockerfile.prebuilt.continuous-worker", service, "."
    if service in {"agent-backend", "copilot-backend"}:
        return f"{directory}/Dockerfile", None, "."
    if service.endswith("-backend") or service == "gateway":
        return f"{directory}/Dockerfile.prebuilt", compiled_binary_name(service), "."
    if service == "nginx":
        return "nginx/Dockerfile", None, "nginx"
    if service.endswith("-frontend") or service == "console" or service.endswith("-engine") or service == "raster-mosaic-runtime":
        return f"{directory}/Dockerfile", None, "."
    raise RegistrationError(f"{service}: no static image build definition rule")


def dockerfile_copies_binary(text: str, binary: str, *, chmod: str | None = None) -> bool:
    expected = rf"dist/\$\{{BUILD_TYPE\}}-\$\{{GOOS\}}-\$\{{BUILD_ARCH\}}/{re.escape(binary)}"
    mode = rf"--chmod={re.escape(chmod)}\s+" if chmod else ""
    return re.search(rf"(?m)^\s*COPY\s+{mode}{expected}(?:\s|$)", text) is not None


def dockerignore_pattern_regex(pattern: str) -> re.Pattern[str]:
    anchored = pattern.startswith("/")
    pattern = pattern.removeprefix("/").removesuffix("/")
    contains_slash = "/" in pattern
    result = ""
    index = 0
    while index < len(pattern):
        character = pattern[index]
        if character == "*":
            if index + 1 < len(pattern) and pattern[index + 1] == "*":
                index += 1
                if index + 1 < len(pattern) and pattern[index + 1] == "/":
                    index += 1
                    result += "(?:.*/)?"
                else:
                    result += ".*"
            else:
                result += "[^/]*"
        elif character == "?":
            result += "[^/]"
        else:
            result += re.escape(character)
        index += 1
    prefix = "^" if anchored or contains_slash else r"(?:^|.*/)"
    return re.compile(prefix + result + r"(?:/.*)?$")


def dockerignore_excludes(ignore_file: Path, relative_path: str) -> bool:
    if not ignore_file.is_file():
        return False
    excluded = False
    normalized = relative_path.strip("/")
    for raw_line in ignore_file.read_text(encoding="utf-8").splitlines():
        line = raw_line.strip()
        if not line or line.startswith("#"):
            continue
        negated = line.startswith("!")
        pattern = line[1:] if negated else line
        if not pattern or pattern == ".":
            continue
        if dockerignore_pattern_regex(pattern).match(normalized):
            excluded = not negated
    return excluded


def dockerfile_context_errors(
    repository: Path,
    service: str,
    dockerfile: str,
    context: str,
    available_files: set[str],
) -> list[str]:
    errors: list[str] = []
    repository_root = repository.resolve()
    context_root = (repository / context).resolve()
    ignore_reference = dockerfile + ".dockerignore"
    if not (repository / ignore_reference).is_file():
        ignore_reference = f"{context}/.dockerignore"
    ignore_file = repository / ignore_reference
    text = (repository / dockerfile).read_text(encoding="utf-8")
    for line_number, line in enumerate(text.splitlines(), start=1):
        stripped = line.strip()
        if not stripped.upper().startswith("COPY ") or "--from=" in stripped:
            continue
        try:
            tokens = shlex.split(stripped)
        except ValueError as error:
            errors.append(f"{service}: {dockerfile}:{line_number} invalid COPY: {error}")
            continue
        arguments = [token for token in tokens[1:] if not token.startswith("--")]
        for source in arguments[:-1]:
            if "$" in source:
                continue
            source_path = (context_root / source.removesuffix("/")).resolve()
            try:
                source_path.relative_to(context_root)
            except ValueError:
                errors.append(
                    f"{service}: {dockerfile}:{line_number} COPY source escapes build context {context}: {source}"
                )
                continue
            matches = glob.glob(str(source_path)) if glob.has_magic(source) else [str(source_path)]
            existing_matches = [Path(match) for match in matches if Path(match).exists()]
            if not existing_matches:
                errors.append(
                    f"{service}: {dockerfile}:{line_number} COPY source is missing from build context {context}: {source}"
                )
                continue
            available_matches = []
            for match in existing_matches:
                relative_match = match.resolve().relative_to(repository_root).as_posix()
                if match.is_file() and relative_match in available_files:
                    available_matches.append(match)
                elif match.is_dir() and (
                    relative_match == "."
                    or any(
                        available == relative_match
                        or available.startswith(relative_match + "/")
                        for available in available_files
                    )
                ):
                    available_matches.append(match)
            if not available_matches:
                errors.append(
                    f"{service}: {dockerfile}:{line_number} COPY source is unavailable in the worktree: {source}"
                )
                continue
            visible_matches = [
                match
                for match in available_matches
                if not dockerignore_excludes(
                    ignore_file, match.relative_to(context_root).as_posix()
                )
            ]
            if not visible_matches:
                errors.append(
                    f"{service}: {dockerfile}:{line_number} COPY source is excluded by "
                    f"{ignore_reference}: {source}"
                )
    return errors


def git_files(repository: Path, *patterns: str) -> list[str]:
    result = subprocess.run(
        ["git", "ls-files", *patterns],
        cwd=repository,
        check=True,
        capture_output=True,
        text=True,
    )
    return sorted(line for line in result.stdout.splitlines() if line)


def repository_files(repository: Path, *patterns: str) -> list[str]:
    """Return tracked and untracked worktree files for pre-commit validation."""
    result = subprocess.run(
        ["git", "ls-files", "-z", "-co", "--exclude-standard", "--", *patterns],
        cwd=repository,
        check=True,
        capture_output=True,
        text=True,
    )
    return sorted(
        path
        for path in result.stdout.split("\0")
        if path and (repository / path).is_file()
    )


def shell_array(text: str, declaration: str) -> dict[str, str]:
    match = re.search(
        rf"(?ms)^\s*(?:local\s+)?{re.escape(declaration)}=\(\s*(?P<body>.*?)^\s*\)",
        text,
    )
    if not match:
        raise RegistrationError(f"shell array {declaration} is missing")
    entries = re.findall(r'^\s*"([^":]+):([^"\n]+)"\s*$', match.group("body"), re.MULTILINE)
    return dict(entries)


def quoted_shell_array(text: str, declaration: str) -> list[str]:
    match = re.search(
        rf"(?ms)^\s*(?:local\s+)?{re.escape(declaration)}=\(\s*(?P<body>.*?)^\s*\)",
        text,
    )
    if not match:
        raise RegistrationError(f"shell array {declaration} is missing")
    return re.findall(r'^\s*"([^"\n]+)"\s*$', match.group("body"), re.MULTILINE)


def expand_build_arguments(text: str, arguments: dict[str, str]) -> str:
    return re.sub(r"\$\{([A-Za-z_][A-Za-z0-9_]*)\}",
                  lambda match: arguments.get(match.group(1), match.group(0)), text)


def dockerfile_instructions(text: str) -> list[tuple[str, str]]:
    logical = re.sub(r"\\\s*\n\s*", " ", text)
    return [(match.group(1).upper(), match.group(2)) for line in logical.splitlines()
            if (match := re.match(r"^\s*([A-Za-z]+)\s+(.+)$", line))]


def base_image_seed_entries(text: str, arguments: dict[str, str] | None = None) -> list[tuple[str, str]]:
    entries: list[tuple[str, str]] = []
    for entry in quoted_shell_array(text, "base_images"):
        entry = expand_build_arguments(entry, arguments or {})
        source, separator, target = entry.partition("=")
        entries.append((source, target if separator else source))
    return entries


def seeded_base_images(text: str) -> set[str]:
    return {target for _, target in base_image_seed_entries(text)}


def uses_latest_tag(image: str) -> bool:
    name_and_tag = image.partition("@")[0]
    return name_and_tag.rpartition(":")[2] == "latest"


def local_registry_base_images(text: str, build_arguments: dict[str, str] | None = None) -> set[str]:
    """返回 Dockerfile 从本地 Registry 引用的基础镜像，排除内部构建阶段。"""
    arguments = dict(build_arguments or {})
    stages: set[str] = set()
    images: set[str] = set()
    for line in text.splitlines():
        stripped = line.strip()
        argument = re.match(r"(?i)^ARG\s+([A-Za-z_][A-Za-z0-9_]*)(?:=(\S+))?", stripped)
        if argument and argument.group(2) is not None:
            arguments.setdefault(argument.group(1), argument.group(2))
            continue
        instruction = re.match(
            r"(?i)^FROM(?:\s+--\S+)*\s+(\S+)(?:\s+AS\s+(\S+))?", stripped
        )
        if not instruction:
            continue
        image = expand_build_arguments(instruction.group(1), arguments)
        if image not in stages and image.startswith("localhost:5001/"):
            images.add(image.removeprefix("localhost:5001/"))
        if instruction.group(2):
            stages.add(instruction.group(2))
    return images


def expected_compile_entries(repository: Path) -> dict[str, str]:
    expected: dict[str, str] = {}
    for path in repository_files(repository, "*/backend/cmd/server/main.go"):
        module = path.split("/", 1)[0]
        expected[f"{module}-backend"] = f"{module}/backend"
    if (repository / "gateway/cmd/gateway/main.go").is_file():
        expected["gateway"] = "gateway"
    for path in repository_files(repository, "*/backend/cmd/*worker/main.go"):
        parts = Path(path).parts
        module, command = parts[0], parts[3]
        if command == "worker":
            name = f"{module}-bounded-worker" if module == "transfer" else f"{module}-worker"
        else:
            name = f"{module}-{command}"
        expected[name] = f"{module}/backend"
    for path in repository_files(repository, "common/cmd/*/main.go"):
        expected[Path(path).parts[2]] = "common"
    return expected


def compose_images(text: str) -> set[str]:
    return set(re.findall(r"^\s*image:\s*.*?/addp-([a-z0-9-]+):", text, re.MULTILINE))


def make_recipe(makefile: str, target: str) -> str | None:
    match = re.search(
        rf"(?ms)^{re.escape(target)}\s*:[^\n]*\n(?P<recipe>(?:\t[^\n]*\n?)*)",
        makefile,
    )
    return match.group("recipe") if match else None


def makefile_script_references(makefile: str) -> set[str]:
    """返回根 Makefile 引用的仓库内 scripts/ 路径。"""
    references: set[str] = set()
    for line in makefile.splitlines():
        if not line.startswith("\t"):
            continue
        lexer = shlex.shlex(
            line.removeprefix("\t"),
            posix=False,
            punctuation_chars=";&|()",
        )
        lexer.whitespace_split = True
        lexer.commenters = ""
        try:
            tokens = list(lexer)
        except ValueError:
            continue
        for token in tokens:
            if len(token) >= 2 and token[0] == token[-1] and token[0] in {'"', "'"}:
                token = token[1:-1]
            token = token.lstrip("@+-")
            if token.startswith("./scripts/"):
                token = token.removeprefix("./")
            if re.fullmatch(r"scripts/[A-Za-z0-9_./-]+", token):
                references.add(token)
    return references


def checks_merge_parents(steps: list[str]) -> bool:
    if not steps or "uses: actions/checkout@" not in steps[0]:
        return False
    return [line for line in steps[0].splitlines() if "fetch-depth:" in line] == [
        "          fetch-depth: ${{ github.event_name == 'pull_request' && startsWith(github.ref, 'refs/pull/') && endsWith(github.ref, '/merge') && 2 || 0 }}",
    ]


def without_metadata_steps(job: str) -> str:
    """Exclude explicitly marked observability steps from structural checks."""
    blocks = re.split(r"(?m)(?=^      - )", job)
    return "".join(block for block in blocks if "ADDP_CI_META_ONLY: true" not in block)


def validate_registration(repository: Path) -> list[str]:
    compile_script = (repository / "scripts/build/compile.sh").read_text(encoding="utf-8")
    image_script = (repository / "scripts/build/build-images.sh").read_text(encoding="utf-8")
    compose = "\n".join(
        (repository / path).read_text(encoding="utf-8")
        for path in ("docker-compose.yml", "docker-compose.runtimes.yml")
    )
    makefile = (repository / "Makefile").read_text(encoding="utf-8")
    platform_workflow_path = repository / ".github/workflows/platform-ci.yml"
    release_workflow_path = repository / ".github/workflows/release-and-t2-gates.yml"
    compiled = shell_array(compile_script, "SERVICES")
    images = shell_array(image_script, "services")
    node_version = (repository / ".node-version").read_text().strip()
    if not re.fullmatch(r"[1-9][0-9]*", node_version):
        raise RegistrationError(".node-version must contain a Node major version")
    build_arguments = {"NODE_VERSION": node_version}
    seed_entries = base_image_seed_entries(image_script, build_arguments)
    seeded_images = {target for _, target in seed_entries}
    expected_compiled = expected_compile_entries(repository)
    available_files = set(repository_files(repository))
    errors: list[str] = []
    registered_dockerfiles: set[str] = set()

    if not platform_workflow_path.is_file():
        errors.append(".github/workflows/platform-ci.yml is missing")
    else:
        platform_workflow = platform_workflow_path.read_text(encoding="utf-8")
        consistency_match = re.search(
            r"(?ms)^  platform-consistency:\s*\n(?P<job>.*?)(?=^  [A-Za-z0-9_-]+:\s*$|\Z)",
            platform_workflow,
        )
        consistency_job = consistency_match.group("job") if consistency_match else ""
        consistency_steps = re.split(r"(?m)^      - ", consistency_job)[1:]
        if not checks_merge_parents(consistency_steps):
            errors.append("Platform consistency must fetch both PR merge parents and full history for other events")
        if (len(consistency_steps) < 5 or "        id: image_control" not in consistency_steps[3].splitlines()
                or "        run: python3 scripts/ci/select-image-services.py --image-control-scope"
                not in consistency_steps[3].splitlines()):
            errors.append("Platform consistency must select image scope before preflight")
        consistency_steps = [step for step in consistency_steps if "        id: image_control" not in step.splitlines()]
        preflight_scope = ("        if: steps.changed-whitespace.outputs.scope == 'full'"
                           " && steps.changed-whitespace.outputs.platform_checks != 'build-registration'")
        full_platform_scope = "        if: steps.changed-whitespace.outputs.platform_checks == 'full'"
        full_platform_scopes = {full_platform_scope, full_platform_scope + " && steps.image_control.outputs.only != 'true'"}
        knowledge_preparation_scope = ("        if: steps.changed-whitespace.outputs.platform_checks == 'knowledge-backend' && "
                                      "steps.image_control.outputs.only != 'true' && "
                                      "contains(steps.changed-whitespace.outputs.platform_prepare_targets, 'knowledge')")
        knowledge_gate_scope = ("        if: steps.changed-whitespace.outputs.platform_checks == 'knowledge-backend' && "
                                "steps.image_control.outputs.only != 'true'")
        def full_platform_condition(step: str) -> bool:
            conditions = re.findall(r"(?m)^        if:.*$", step)
            return len(conditions) == 1 and conditions[0].startswith(full_platform_scope)
        def allowed_preparation_condition(step: str) -> bool:
            return (full_platform_condition(step) or knowledge_preparation_scope in step.splitlines()
                    or knowledge_gate_scope in step.splitlines())
        # Full PR checks also need the pinned Redis identity fixture.
        checkouts = [step for step in consistency_steps if "uses: actions/checkout@" in step]
        history_scope = ("        if: github.event_name == 'pull_request' && "
                         "steps.changed-whitespace.outputs.platform_checks == 'full' && steps.image_control.outputs.only != 'true'")
        if (len(checkouts) != 2 or len(consistency_steps) < 6 or consistency_steps[5] != checkouts[1]
                or consistency_steps[4].strip().splitlines()[1:] != [
                    "        id: platform-sources", history_scope,
                    "        env:",
                    "          PLATFORM_ONLINE_TARGETS: ${{ steps.changed-whitespace.outputs.online_targets }}",
                    "        run: python3 scripts/test/prepare-platform-sources.py",
                ]
                or checkouts[1].strip().splitlines()[1:] != [
                    "        if: steps.platform-sources.outcome == 'success' && steps.platform-sources.outputs.objects == ''",
                    "        " + next(line.strip() for line in checkouts[0].splitlines() if "uses: actions/checkout@" in line),
                    "        with:",
                    "          fetch-depth: 0",
                    "          persist-credentials: false",
                ]):
            errors.append("Platform CI must prepare historical sources after preflight with full checkout fallback")
        external_format_scope = "        if: steps.changed-whitespace.outputs.platform_checks == 'external-format'"
        documentation_scope = "        if: steps.changed-whitespace.outputs.scope == 'documentation'"
        if (
            len(consistency_steps) < 2
            or "uses: actions/checkout@" not in consistency_steps[0]
            or "id: changed-whitespace" not in consistency_steps[1]
            or "        run: python3 scripts/test/changed-gate.py --platform-ci" not in consistency_steps[1].splitlines()
            or re.search(r"(?m)^        (?:if|continue-on-error):", consistency_steps[1])
        ):
            errors.append("Platform CI must check whitespace immediately after checkout")
        if (
            len(consistency_steps) < 3
            or not re.search(r"(?m)^(?: {8})?id: documentation-gate$", consistency_steps[2])
            or re.findall(r"(?m)^        if:.*$", consistency_steps[2]) != [documentation_scope]
            or "          BASE_REF: ${{ steps.changed-whitespace.outputs.base }}" not in consistency_steps[2].splitlines()
            or "        run: make test-changed" not in consistency_steps[2].splitlines()
            or re.search(r"(?m)^        continue-on-error:", consistency_steps[2])
        ):
            errors.append("Platform CI must run the shared documentation checks on the selected base")
        preflight_steps = [
            step for step in consistency_steps
            if "id: platform-preflight" in step or "make test-platform-preflight" in step
        ]
        expected_preflight = [
            "id: platform-preflight",
            preflight_scope,
            '        env:',
            '          BASE_REF: ${{ steps.changed-whitespace.outputs.base }}',
            '          PLATFORM_CHECKS: ${{ steps.changed-whitespace.outputs.platform_checks }}',
            '          SELECTOR_SUITE: ${{ steps.changed-whitespace.outputs.selector_suite }}',
            "          IMAGE_ONLY: ${{ steps.image_control.outputs.only }}",
            '        run: |',
            '          if [[ "$PLATFORM_CHECKS" == full && "$IMAGE_ONLY" == true && "$SELECTOR_SUITE" == image-evidence ]]; then',
            '            python3 scripts/ci/check-python-ci-registration.py --repository .',
            '            bash -n scripts/build/build-images.sh',
            '            python3 scripts/ci/check-build-registration.py --repository .',
            '            python3 scripts/ci/select-image-services_test.py',
            '            python3 -m unittest \\',
            '              scripts.ci.select-module-gate_test.SelectModuleGateTest.test_release_preserves_image_registration_but_not_platform_coverage \\',
            '              scripts.ci.select-module-gate_test.SelectModuleGateTest.test_platform_python_ignores_image_evidence_only \\',
            '              scripts.test.changed-gate_test.ChangedGateTest.test_ci_selectors_compare_the_synthetic_merge_to_its_first_parent',
            '            exit 0',
            '          fi',
            '          case "$PLATFORM_CHECKS" in',
            '            test-files) python3 scripts/test/platform_test_scope.py ;;',
            '            knowledge-backend)',
            '              make test-platform-preflight',
            '              ;;',
            '            system|transfer|orchestrator|gateway|common-pool|frontend|raster-curvature|raster-histogram|online-contracts|external-format|preflight|selector)',
            '              python3 scripts/ci/check-python-ci-registration.py --repository .',
            '              bash -n scripts/build/build-images.sh',
            '              python3 scripts/ci/check-build-registration.py --repository .',
            '              if [[ "$PLATFORM_CHECKS" == selector ]]; then',
            '                case "$SELECTOR_SUITE" in',
            '                  module-test) python3 scripts/ci/select-module-gate_test.py ;;',
            '                  change-test|online) python3 scripts/test/changed-gate_test.py ;;',
            '                  *)',
            '                    python3 scripts/ci/select-image-services_test.py',
            '                    python3 scripts/ci/select-module-gate_test.py',
            '                    python3 scripts/test/changed-gate_test.py',
            '                    ;;',
            '                esac',
            '              fi',
            '              ;;',
            '            *) make test-platform-preflight ;;',
            '          esac',
        ]
        if (
            len(preflight_steps) != 1
            or len(consistency_steps) < 4
            or preflight_steps[0] != consistency_steps[3]
            or re.sub(r"^name: [^\n]+\n        ", "", preflight_steps[0]).strip().splitlines() != expected_preflight
        ):
            errors.append("Platform CI must run platform preflight once, immediately after whitespace checks")
        knowledge_gate_steps = [step for step in consistency_steps if "id: knowledge-backend-gate" in step]
        # Minimal workflow fixtures used by this checker may omit the Knowledge
        # selector entirely. Only require the dedicated gate when the workflow
        # actually advertises the knowledge-backend branch.
        has_knowledge_scope = (
            any("            knowledge-backend)" in step for step in preflight_steps)
            and any(knowledge_preparation_scope in step.splitlines() for step in consistency_steps)
        )
        if has_knowledge_scope and (
            len(knowledge_gate_steps) != 1
            or knowledge_gate_scope not in knowledge_gate_steps[0].splitlines()
            or "        run: bash scripts/swagger/check-route-coverage.sh knowledge" not in knowledge_gate_steps[0].splitlines()
            or consistency_steps.index(knowledge_gate_steps[0]) <= consistency_steps.index(preflight_steps[0])
        ):
            errors.append("Knowledge backend scope must run Swagger route coverage after its Python environment preparation")
        checks_steps = [step for step in consistency_steps if re.search(
            r"(?m)^(?: {8})?run: make test-platform-checks[ \t]*$", step
        )]
        if (
            len(checks_steps) != 1
            or consistency_steps.index(checks_steps[0]) <= 5
            or "          GIT_ALTERNATE_OBJECT_DIRECTORIES: ${{ steps.platform-sources.outputs.objects }}" not in checks_steps[0].splitlines()
            or "          PLATFORM_ONLINE_TARGETS: ${{ steps.changed-whitespace.outputs.online_targets }}" not in checks_steps[0].splitlines()
            or "          PLATFORM_PREFLIGHT: ${{ steps.platform-preflight.outcome }}" not in checks_steps[0].splitlines()
            or "          PLATFORM_FORMAT_DOCS: ${{ steps.changed-whitespace.outputs.format_docs }}" not in checks_steps[0].splitlines()
            or not full_platform_condition(checks_steps[0])
            or re.search(r"(?m)^        continue-on-error:", checks_steps[0])
            or re.search(r"(?m)^\s*(?:-\s*)?run: make test-platform[ \t]*$", consistency_job)
        ):
            errors.append("Platform CI must run the remaining checks once after a successful preflight")
        elif any(not allowed_preparation_condition(step)
                 for step in consistency_steps[6:consistency_steps.index(checks_steps[0])]):
            errors.append("Platform CI must restrict toolchain preparation to the full scope")
        install = re.search(r"(?m)^\s*sudo apt-get install[^\n]*\bripgrep\b[^\n]*$", consistency_job)
        format_steps = [step for step in consistency_steps if external_format_scope in step.splitlines()]
        if (len(format_steps) != 2
            or "uses: actions/setup-go@" not in format_steps[0]
            or "        id: external-format-gate" not in format_steps[1].splitlines()
            or "        run: make test-format-documentation" not in format_steps[1].splitlines()
            or any(re.search(r"(?m)^        continue-on-error:", step) for step in format_steps)
            or consistency_steps.index(format_steps[0]) <= 3):
            errors.append("Platform CI must prepare Go and run the external format documentation check in its own scope")

        check = re.search(r"(?m)^\s*(?:-\s*)?run:\s*make test-platform-checks\s*$", consistency_job)
        if not install or not check or install.end() > check.start():
            errors.append("Platform CI must install ripgrep before make test-platform-checks")
        product_match = re.search(
            r"(?ms)^  product-build:\s*\n(?P<job>.*?)(?=^  [A-Za-z0-9_-]+:\s*$|\Z)",
            platform_workflow,
        )
        product_job = product_match.group("job") if product_match else ""
        if not product_job:
            errors.append("Platform CI product-build job is missing")
        elif not re.search(
            r"(?m)^\s*(?:-\s*)?run:\s*make\s+build\s+BUILD_ARGS=--force\s*$",
            product_job,
        ):
            errors.append("Platform CI must run make build BUILD_ARGS=--force")
        if "fetch-depth: 0" not in product_job:
            errors.append("Platform CI product build must check out full Git history")
        if 'make registry-start' not in product_job:
            errors.append("Platform CI product build must start the standard local registry")
        if not re.search(
            r'(?m)^\s*(?:-\s*)?run:\s*make\s+build-images\s+'
            r'IMAGE_BUILD_ARGS="--verify\s+--services\s+\$IMAGE_SERVICES"\s*$',
            product_job,
        ):
            errors.append("Platform CI must verify selected images through make build-images")
        if (
            "ADDP_CI_SUMMARY_FILE" not in product_job
            or "details-file:" not in product_job
        ):
            errors.append("Platform CI product build must publish image diagnostics")

        go_match = re.search(
            r"(?ms)^  go-tests:\s*\n(?P<job>.*?)(?=^  [A-Za-z0-9_-]+:\s*$|\Z)",
            platform_workflow,
        )
        go_job = go_match.group("job") if go_match else ""
        if not go_job:
            errors.append("Platform CI go-tests job is missing")
        elif "ADDP_CI_SUMMARY_FILE" not in go_job or "details-file:" not in go_job:
            errors.append("Platform CI Go workspace gate must publish module diagnostics")

        scope_match = re.search(
            r"(?ms)^  platform-build-scope:\s*\n(?P<job>.*?)(?=^  [A-Za-z0-9_-]+:\s*$|\Z)",
            platform_workflow,
        )
        scope_job = scope_match.group("job") if scope_match else ""
        controls = re.findall(r"(?m)^    (?:if|needs|continue-on-error):.*$", consistency_job)
        reuse_guard = "    if: always() && !cancelled() && (needs.platform-build-scope.result != 'success' || (needs.platform-build-scope.outputs.documentation_checked != 'true' && (github.event_name != 'push' || github.ref != 'refs/heads/main' || needs.platform-build-scope.outputs.platform_covered != 'true')))"
        docs = "      documentation_checked: ${{ steps.scope.outcome == 'success' && steps.scope.outputs.scope == 'documentation' && steps.scope.outputs.platform_checks == 'documentation' && steps.scope.outputs.base != '' && steps.scope.outputs.documentation_checked == 'true' }}"
        evidence = "      platform_covered: ${{ steps.scope.outputs.platform_checks == 'full' && steps.images.outputs.platform_plan == format('online:{0}', steps.scope.outputs.online_targets) && steps.scope.outputs.format_docs == '' && steps.image_control.outputs.only == 'false' && steps.images.outputs.platform_covered == 'true' }}"
        if (controls != ["    needs: platform-build-scope", reuse_guard]
                or [line for line in scope_job.splitlines() if line.startswith("      documentation_checked:")] != [docs]
                or [line for line in scope_job.splitlines() if line.startswith("      platform_covered:")] != [evidence]):
            errors.append("Platform consistency may only skip verified documentation or covered main pushes")
        if not checks_merge_parents(re.split(r"(?m)^      - ", scope_job)[1:]):
            errors.append("Platform selection must fetch both PR merge parents and full history for other events")
        scope_expected = (
            "      scope: ${{ steps.scope.outputs.scope }}",
            "      images: ${{ steps.images.outputs.services }}",
            "      go_workspace: ${{ steps.go_workspace.outputs.go }}",
            "      cdc_jvm: ${{ steps.go_workspace.outputs.cdc }}",
            "        id: go_workspace",
            "        run: python3 scripts/test/changed-gate.py --go-workspace",
            '              "go_workspace": ("go", "cdc"),',
            "        id: images",
            "          services=$(make --no-print-directory select-image-services)",
            '          echo "services=$services" >> "$GITHUB_OUTPUT"',
            "        id: scope",
            "          ADDP_CI_BEFORE: ${{ github.event.before }}",
            "          ADDP_CI_EVENT: ${{ github.event_name }}",
            "          ADDP_CI_HEAD: ${{ github.sha }}",
            "          ADDP_CI_PR_BASE: ${{ github.event.pull_request.base.sha }}",
            "        run: python3 scripts/test/changed-gate.py --platform-ci",
            "          ADDP_CI_SCOPE: ${{ steps.scope.outputs.scope }}",
            '          case "$ADDP_CI_SCOPE" in',
            "            full|documentation) ;;",
            "            *) echo \"::error::Platform scope selection did not return full or documentation.\"; exit 1 ;;",
        )
        structural_scope_job = without_metadata_steps(scope_job)
        scope_conditions = re.findall(r"(?m)^ +(?:if|needs|continue-on-error):.*$", structural_scope_job)
        admission_guard = "    if: github.event_name != 'pull_request' || github.event.label.name == 'ci-deep-ready'"
        allowed_scope_conditions = (
            [],
            ["        if: github.event_name == 'schedule'"],
            [admission_guard],
            [admission_guard, "        if: github.event_name == 'schedule'"],
        )
        if (any(line not in scope_job.splitlines() for line in scope_expected)
            or scope_conditions not in allowed_scope_conditions):
            errors.append("Platform CI must run and validate the shared scope before build runners are allocated")
        for output, command in (("go_workspace", "test-go"), ("cdc_jvm", "test-transfer-cdc-source-guard")):
            steps = re.split(r"(?m)^      - ", go_job)
            matched = [step for step in steps if f"        run: make {command}" in step.splitlines()]
            if len(matched) != 1 or f"        if: needs.platform-build-scope.outputs.{output} == 'true'" not in matched[0].splitlines():
                errors.append(f"Platform CI {command} must run according to its own selection")
        for label, job, condition in (
            ("Go workspace", go_job, "needs.platform-build-scope.outputs.go_workspace == 'true' || needs.platform-build-scope.outputs.cdc_jvm == 'true'"),
            ("product build", product_job, "needs.platform-build-scope.outputs.images != ''"),
        ):
            header = job.partition("    steps:\n")[0]
            if (
                "    needs: platform-build-scope" not in header.splitlines()
                or re.findall(r"(?m)^    if:.*$", header) != [f"    if: {condition}"]
                or re.search(r"(?m)^ +continue-on-error:", job)
            ):
                errors.append(f"Platform CI {label} must depend on successful input selection before running")
        if (
            "      - name: Verify selected product images" not in product_job.splitlines()
            or "          IMAGE_SERVICES: ${{ needs.platform-build-scope.outputs.images }}" not in product_job.splitlines()
        ):
            errors.append("Platform CI must verify the exact image selection and report it as a completed step")

    if not release_workflow_path.is_file():
        errors.append(".github/workflows/release-and-t2-gates.yml is missing")
    else:
        release_workflow = release_workflow_path.read_text(encoding="utf-8")
        selection = re.search(
            r"(?ms)^  selection:\s*\n(?P<job>.*?)(?=^  [A-Za-z0-9_-]+:\s*$|\Z)",
            release_workflow,
        )
        if not selection or not checks_merge_parents(re.split(r"(?m)^      - ", selection["job"])[1:]):
            errors.append("Release selection must fetch both PR merge parents and full history for other events")
        eligibility_match = re.search(
            r"(?ms)^  cli-release-eligibility:\s*\n(?P<job>.*?)(?=^  [A-Za-z0-9_-]+:\s*$|\Z)",
            release_workflow,
        )
        eligibility_job = eligibility_match.group("job") if eligibility_match else ""
        if not eligibility_job:
            errors.append("CLI release eligibility job is missing")
        else:
            if "fetch-depth: 0" not in eligibility_job:
                errors.append("CLI release eligibility must check out full Git history")
            if "actions: read" not in eligibility_job:
                errors.append("CLI release eligibility must read Platform CI results")
            if "scripts/ci/check-release-eligibility.py" not in eligibility_job:
                errors.append("CLI release eligibility must invoke its standard checker")
        release_match = re.search(
            r"(?ms)^  release-cli:\s*\n(?P<job>.*?)(?=^  [A-Za-z0-9_-]+:\s*$|\Z)",
            release_workflow,
        )
        release_job = release_match.group("job") if release_match else ""
        if not release_job:
            errors.append("CLI GitHub Release job is missing")
        else:
            if "cli-release-eligibility" not in release_job:
                errors.append("CLI GitHub Release must require release eligibility")
            if "actions/attest@" not in release_job:
                errors.append("CLI GitHub Release must attest the verified wheel")
            if "gh release create" not in release_job:
                errors.append("CLI GitHub Release must publish through the single release path")

    version_prepare_recipe = make_recipe(makefile, "prepare-cli-release")
    if version_prepare_recipe is None:
        errors.append("Makefile target prepare-cli-release is missing")
    elif "scripts/ci/update-cli-version.py" not in version_prepare_recipe:
        errors.append("Makefile prepare-cli-release must invoke the standard version updater")
    if "scripts/ci/update-cli-version_test.py" not in makefile:
        errors.append("Makefile test-platform must run the CLI version updater tests")

    lifecycle_recipe = make_recipe(makefile, "test-dev-lifecycle") or ""
    if "bash scripts/test/dev-lifecycle-and-build.sh" not in lifecycle_recipe:
        errors.append("Makefile test-dev-lifecycle must run the dev lifecycle tests")
    if not re.search(r"(?m)^test-platform: check-node-runtime[ \t]*(?:#.*)?$", makefile):
        errors.append("Makefile test-platform must validate the local Node runtime before both stages")
    if (make_recipe(makefile, "test-platform") or "").splitlines() != [
        "\t@$(MAKE) test-platform-preflight",
        "\t@$(MAKE) test-platform-checks",
    ]:
        errors.append("Makefile test-platform must run both platform stages once in order")
    if (make_recipe(makefile, "test-platform-preflight") or "").splitlines() != [
        "\t@$(MAKE) test-python-ci-registration",
        "\t@$(MAKE) test-main-publication",
        "\t@$(MAKE) test-build-registration",
        "\t@python3 scripts/ci/select-module-gate_test.py",
        "\t@python3 scripts/test/changed-gate_test.py",
    ]:
        errors.append("Makefile platform preflight must run the Python registration, publication, build and change-selection checks")
    platform_recipe = make_recipe(makefile, "test-platform-checks") or ""
    if "\t@$(MAKE) test-vector-topology-capacity-runner test-dev-lifecycle $${PLATFORM_ONLINE_TARGETS:-test-online-runner} -j1 $(if $(filter success,$(PLATFORM_PREFLIGHT)),-o test-gate-selection-unit)" not in platform_recipe.splitlines():
        errors.append("Makefile test-platform must run dev lifecycle and Online checks together")
    online_target = re.search(r"(?m)^test-online-runner:([^#\n]*)", makefile)
    online_dependencies = online_target[1].split() if online_target else []
    for owner in ("test-online-core-runner", "test-raster-online-runner"):
        if owner not in online_dependencies:
            errors.append(f"Makefile test-online-runner must include {owner}")
    core_target = re.search(r"(?m)^test-online-core-runner:([^#\n]*)", makefile)
    online_dependencies = core_target[1].split() if core_target else []
    for owner in ("test-redis-core-online-runner", "test-notebook-storage-online-runner",
                  "test-online-registration-unit"):
        if owner not in online_dependencies:
            errors.append(f"Makefile test-online-runner must include {owner}")

    format_docs_recipe = make_recipe(makefile, "test-format-documentation") or ""
    if "cd common && GOWORK=off go test ./format/builtin -run '^TestFormatDocumentation$$' -count=1" not in format_docs_recipe:
        errors.append("Makefile test-format-documentation must run the builtin registry/documentation contract")
    if '\t@[ "$${PLATFORM_FORMAT_DOCS:-}" = unaffected ] || $(MAKE) test-format-documentation' not in platform_recipe.splitlines():
        errors.append("Makefile test-platform must run test-format-documentation")
    format_docs_test = repository / "common/format/builtin/documentation_test.go"
    if not format_docs_test.is_file() or not re.search(
        r"(?m)^func TestFormatDocumentation\(t \*testing\.T\)", format_docs_test.read_text(encoding="utf-8")
    ):
        errors.append("Common builtin must define TestFormatDocumentation for the T0 gate")

    ownership_tests = "scripts/test/schema-ownership-gates_test.py"
    if not (repository / ownership_tests).is_file():
        errors.append(f"{ownership_tests} is missing")
    for target, test_class, script in (
        ("test-execution-fixtures", "ExecutionFixtureGateTest", "check-execution-test-fixtures.sh"),
        ("test-projection-store-ownership", "ProjectionStoreGateTest", "check-protection-projection-store-ownership.sh"),
    ):
        recipe = make_recipe(makefile, target) or ""
        if f"python3 {ownership_tests} {test_class}" not in recipe or f"bash scripts/test/{script}" not in recipe:
            errors.append(f"Makefile {target} must run its regression tests and repository check")
        if f"$(MAKE) {target}" not in platform_recipe:
            errors.append(f"Makefile test-platform must run {target}")

    release_check_recipe = make_recipe(makefile, "check-cli-release")
    if release_check_recipe is None:
        errors.append("Makefile target check-cli-release is missing")
    elif (
        "scripts/ci/check-release-eligibility.py" not in release_check_recipe
        or "--pre-tag" not in release_check_recipe
    ):
        errors.append("Makefile check-cli-release must invoke the standard pre-tag checker")

    for source, target in seed_entries:
        if uses_latest_tag(source):
            errors.append(
                f"seed_base_images source uses floating latest tag: {source}"
            )
        if uses_latest_tag(target):
            errors.append(
                f"seed_base_images target uses floating latest tag: {target}"
            )

    # This composition is an explicit build target only, never a release service.
    if (repository / "monolith").is_dir():
        if not (repository / "monolith/cmd/server/main.go").is_file() or not (repository / "monolith/go.mod").is_file():
            errors.append("monolith: missing Go composition entry point")
        if not re.search(r'if \[ "\$SELECTED_SERVICES" = monolith \]; then\s+SERVICES=\("monolith:monolith"\)', compile_script):
            errors.append("monolith: explicit compiler target is missing")
        package = make_recipe(makefile, "package-monolith") or ""
        dockerfile = repository / "monolith/Dockerfile.prebuilt"
        registered_dockerfiles.add("monolith/Dockerfile.prebuilt")
        if ("-f monolith/Dockerfile.prebuilt" not in package or "docker image save" not in package
                or "--no-interpolate" not in package or "docker push" in package):
            errors.append("monolith: missing isolated offline packaging target")
        if not dockerfile.is_file() or 'ENTRYPOINT ["/app/monolith"]' not in dockerfile.read_text():
            errors.append("monolith: missing dedicated runtime image")
        site = make_recipe(makefile, "package-monolith-site") or ""
        if ("python3 monolith/deployment.py package" not in site
                or not re.search(r"(?m)^package-monolith-site:\s+package-monolith\b", makefile)
                or not (repository / "monolith/deployment.py").is_file()
                or not (repository / "monolith/site.conf").is_file()):
            errors.append("monolith: missing explicit site installer package")
        release = make_recipe(makefile, "package-monolith-release") or ""
        wrapper = repository / "monolith/addp"
        if ("python3 monolith/deployment.py release" not in release
                or not re.search(r"(?m)^package-monolith-release:\s+package-monolith-site\b", makefile)
                or not wrapper.is_file() or not (wrapper.stat().st_mode & 0o111)):
            errors.append("monolith: missing formal standalone release package")
        if "monolith" in compiled or "monolith" in images:
            errors.append("monolith: prototype must stay out of the default release")

    for name, directory in sorted(expected_compiled.items()):
        if name not in compiled:
            errors.append(f"{name}: scripts/build/compile.sh registration is missing")
        elif compiled[name] != directory:
            errors.append(f"{name}: compile directory must be {directory}, got {compiled[name]}")
    for name in sorted(set(compiled) - set(expected_compiled)):
        errors.append(f"{name}: compile registration has no formal server/worker entry point")

    required_images = compose_images(compose)
    for name in sorted(required_images - set(images)):
        errors.append(f"{name}: scripts/build/build-images.sh registration is missing")
    for name, directory in sorted(images.items()):
        if not (repository / directory).is_dir():
            errors.append(f"{name}: image build directory does not exist: {directory}")
            continue
        try:
            definition, binary, context = image_build_definition(name, directory)
        except RegistrationError as error:
            errors.append(str(error))
            continue
        definition_path = repository / definition
        if not definition_path.is_file():
            errors.append(f"{name}: image build definition does not exist: {definition}")
            continue
        if definition_path.name.startswith("Dockerfile"):
            registered_dockerfiles.add(definition)
        if binary is not None and not dockerfile_copies_binary(
            definition_path.read_text(encoding="utf-8"), binary
        ):
            errors.append(
                f"{name}: {definition} does not COPY compiled binary {binary} "
                "from dist/${BUILD_TYPE}-${GOOS}-${BUILD_ARCH}"
            )
        if "runtime-log" in expected_compiled and (binary is not None or name in {"agent-backend", "copilot-backend"}):
            if not dockerfile_copies_binary(definition_path.read_text(), "runtime-log", chmod="0755"):
                errors.append(f"{name}: {definition} must COPY shared runtime-log utility with --chmod=0755")
        if context is not None:
            errors.extend(
                dockerfile_context_errors(
                    repository, name, definition, context, available_files
                )
            )
            for base_image in sorted(
                local_registry_base_images(definition_path.read_text(encoding="utf-8"), build_arguments)
            ):
                if uses_latest_tag(base_image):
                    errors.append(
                        f"{name}: base image localhost:5001/{base_image} uses "
                        "floating latest tag"
                    )
                if base_image not in seeded_images:
                    errors.append(
                        f"{name}: base image localhost:5001/{base_image} is not "
                        "registered in seed_base_images"
                    )
        if name == "console" or name.endswith("-frontend"):
            dockerfile_text = definition_path.read_text(encoding="utf-8")
            if not re.search(r"(?m)^ARG NODE_VERSION\s*$", dockerfile_text) or not re.search(
                r"(?m)^FROM localhost:5001/node:\$\{NODE_VERSION\}-alpine AS builder\s*$",
                dockerfile_text,
            ) or re.search(r"(?m)^ARG NODE_VERSION=", dockerfile_text):
                errors.append(f"{name}: frontend Node image must receive the root NODE_VERSION without a default")
            instructions = dockerfile_instructions(dockerfile_text)
            if any(instruction == "COPY" and
                   directory in [token.rstrip("/") for token in shlex.split(body)[:-1]]
                   for instruction, body in instructions):
                errors.append(f"{name}: frontend image must COPY source inputs without host node_modules")
            commands = [body for instruction, body in instructions if instruction == "RUN"]
            install_index = next((index for index, (instruction, body) in enumerate(instructions)
                                  if instruction == "RUN" and re.search(r"\bnpm\s+ci\b", body)), len(instructions))
            if not any(instruction == "COPY" and f"{directory}/package-lock.json" in body
                       for instruction, body in instructions[:install_index]):
                errors.append(f"{name}: frontend image must COPY package-lock.json before npm ci")
            if not any(re.search(r"\bnpm\s+ci\b", command) for command in commands) or any(
                re.search(r"\bnpm\s+(?:install|i)\b|--no-package-lock", command) for command in commands
            ):
                errors.append(f"{name}: frontend image must install exclusively through npm ci")
            lock = repository / directory / "package-lock.json"
            if not lock.is_file():
                errors.append(f"{name}: frontend package-lock.json is missing")
            else:
                packages = json.loads(lock.read_text()).get("packages", {})
                for arch in ("arm64", "x64"):
                    if f"node_modules/@rollup/rollup-linux-{arch}-musl" not in packages:
                        errors.append(f"{name}: lockfile must include the Rollup linux-{arch}-musl package")

    for path in repository_files(repository, "*/frontend/package.json"):
        module = path.split("/", 1)[0]
        image = "console" if module == "console" else f"{module}-frontend"
        if image not in images:
            errors.append(f"{path}: image registration {image} is missing")

    available_dockerfiles = {
        path for path in repository_files(repository, "*Dockerfile*")
        if not path.endswith(".dockerignore")
    }
    for path in sorted(available_dockerfiles):
        dockerfile_path = repository / path
        if not dockerfile_path.is_file():
            continue
        dockerfile_text = dockerfile_path.read_text(encoding="utf-8")
        if re.search(r"@rollup/rollup-linux-(?:arm64|x64)-musl", dockerfile_text):
            errors.append(
                f"{path}: Rollup native package architecture must be selected dynamically"
            )
    for path in sorted(
        available_dockerfiles - registered_dockerfiles - set(AUXILIARY_DOCKERFILES)
    ):
        errors.append(f"{path}: Dockerfile is not registered or classified as auxiliary")
    for path, purpose in sorted(AUXILIARY_DOCKERFILES.items()):
        if not (repository / path).is_file():
            errors.append(f"{path}: auxiliary Dockerfile is missing ({purpose})")
        elif path not in available_files:
            errors.append(f"{path}: auxiliary Dockerfile is unavailable in the worktree ({purpose})")

    for name in sorted(expected_compiled):
        if name not in images and expected_compiled[name] != "common":
            errors.append(f"{name}: compiled service/worker image registration is missing")

    build_recipe = make_recipe(makefile, "build")
    if build_recipe is None or "scripts/build/compile.sh" not in build_recipe:
        errors.append("Makefile target build must invoke scripts/build/compile.sh")
    images_recipe = make_recipe(makefile, "build-images")
    if images_recipe is None or "scripts/build/build-images.sh" not in images_recipe:
        errors.append("Makefile target build-images must invoke scripts/build/build-images.sh")
    selection_recipe = make_recipe(makefile, "select-image-services")
    if selection_recipe is None or "scripts/ci/select-image-services.py" not in selection_recipe:
        errors.append(
            "Makefile target select-image-services must invoke scripts/ci/select-image-services.py"
        )
    go_test_recipe = make_recipe(makefile, "test-go")
    if go_test_recipe is None or "GOWORK=off go mod tidy -diff" not in go_test_recipe:
        errors.append("Makefile target test-go must reject untidy Go module files")
    if go_test_recipe is None or "ADDP_CI_SUMMARY_FILE" not in go_test_recipe:
        errors.append("Makefile target test-go must report the failing Go module to CI")
    if "ADDP_CI_SUMMARY_FILE" not in image_script:
        errors.append("build-images.sh must report selected and failed images to CI")
    logical_makefile = re.sub(r"\\\n\s*", " ", makefile)
    root_test = re.search(r"(?m)^test\s*:([^\n]*)", logical_makefile)
    root_dependencies = root_test.group(1).split() if root_test else []
    platform_workflow = platform_workflow_path.read_text(encoding="utf-8")
    for manifest in repository_files(repository, "*/CMakeLists.txt", "*/*/CMakeLists.txt"):
        target = "test-" + Path(manifest).parent.name
        if make_recipe(makefile, target) is None:
            errors.append(f"{manifest}: Makefile target {target} is missing")
        if target not in root_dependencies:
            errors.append(f"{manifest}: root test dependency {target} is missing")
        if not re.search(rf"(?m)^\s*run: make {re.escape(target)}\s*$", platform_workflow):
            errors.append(f"{manifest}: Platform CI target {target} is missing")
    for target in sorted(RETIRED_MAKE_TARGETS):
        if make_recipe(makefile, target) is not None:
            errors.append(f"Makefile retired target still exists: {target}")
    available_scripts = set(repository_files(repository, "scripts/**"))
    for path in sorted(makefile_script_references(makefile) - available_scripts):
        errors.append(f"Makefile references missing script: {path}")
    for path in repository_files(repository, "*Makefile"):
        if path != "Makefile":
            errors.append(f"{path}: module Makefile duplicates the root build entry point")
    return errors


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser()
    parser.add_argument("--repository", type=Path, default=Path.cwd())
    return parser.parse_args()


def main() -> int:
    repository = parse_args().repository.resolve()
    try:
        errors = validate_registration(repository)
        compile_count = len(expected_compile_entries(repository))
        image_count = len(shell_array(
            (repository / "scripts/build/build-images.sh").read_text(encoding="utf-8"),
            "services",
        ))
    except (OSError, ValueError, RegistrationError, subprocess.CalledProcessError) as error:
        print(f"Build registration check failed: {error}", file=sys.stderr)
        return 1
    if errors:
        for error in errors:
            print(f"Build registration check failed: {error}", file=sys.stderr)
        return 1
    print(
        "Build registration check passed: "
        f"{compile_count} Go services/workers and {image_count} images are registered."
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
