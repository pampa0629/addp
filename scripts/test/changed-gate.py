#!/usr/bin/env python3
"""Run registered T0-T3 gates affected by repository changes."""

from __future__ import annotations

import argparse
import importlib.util
import json
import os
import re
import runpy
import subprocess
import sys
from fnmatch import fnmatchcase
from functools import lru_cache
from pathlib import Path
from urllib.parse import unquote, urlsplit


def load_module_gate():
    path = Path(__file__).with_name("module-gate.py")
    spec = importlib.util.spec_from_file_location("addp_module_gate", path)
    module = importlib.util.module_from_spec(spec)
    assert spec.loader is not None
    sys.modules[spec.name] = module
    spec.loader.exec_module(module)
    return module


MODULE_GATE = load_module_gate()

GLOBAL_GATE_CONTROL_PATHS = (
    ".github/actions/",
    ".github/workflows/",
    "scripts/ci/",
)
GLOBAL_GATE_CONTROL_FILES = {
    "Makefile",
    "scripts/test/changed-gate.py",
    "scripts/test/changed-gate_test.py",
    "scripts/test/module-gate.py",
    "scripts/test/module-gate_test.py",
}
# These tests run under test-build-registration in platform preflight.
BUILD_REGISTRATION_TESTS = frozenset({
    "scripts/ci/check-build-registration_test.py",
    "scripts/ci/select-image-services_test.py",
})
SCOPED_CI_CONTROL_FILES = {
    *BUILD_REGISTRATION_TESTS,
    "scripts/ci/check-quality-online-ci-registration_test.py",
    # Shell callers match their own input patterns against the original paths.
    "scripts/ci/select-gate-by-paths.sh",
    ".github/workflows/infra-minio-cache.yml",
    "scripts/ci/minio-build-cache_test.py",
    "scripts/ci/check-engine-startup-isolation.py",
    "scripts/ci/check-engine-startup-isolation_test.py",
}
REGISTRATION_ONLY_FILES = {
    "scripts/ci/check-online-ci-registration.py",
    "scripts/ci/check-online-ci-registration_test.py",
    "common/authorization/cmd/manifest/production_owners.go",
    "common/authorization/cmd/manifest/production_owners_test.go",
}
NARRATIVE_DOCUMENTATION = ("docs/plan/", "docs/spec/testing/scenarios/", "docs/spec/testing/evidence/")
COMMON_GUIDES = frozenset({"common/CLAUDE.md", "common/README.md"})
MODULE_README_GATES = {"business/README.md": "test-business-readme"}
DEPLOYMENT_GUIDE = "docs/guide/addp部署和开发步骤.md"
DOCUMENTATION_GATES = {
    **MODULE_README_GATES,
    DEPLOYMENT_GUIDE: "test-dev-environment",
}
ORCHESTRATOR_TEMPLATE_GUIDE = "orchestrator/docs/参数化模板说明.md"
# Only reviewed module guides, never arbitrary Markdown or nested fixtures.
MODULE_GUIDES = {
    "agent", "asset", "business", "catalog", "common-frontend", "common-python", "console",
    "copilot", "develop", "engines", "gateway", "graph", "inference", "manager", "meta",
    "model", "monitor", "nginx", "ontology", "orchestrator", "portal", "quality", "scripts",
    "security", "service", "standard", "transfer", "workbench",
}
MODULE_GUIDE_PATHS = frozenset(f"{name}/CLAUDE.md" for name in MODULE_GUIDES)
GEOPYTHON_CATALOGUE = "engines/geopython-workflow/operators/README.md"
# These files have no implicit module consumers. Keep them in the original
# diff for declared T2 inputs, Go fixtures and Execution's command graph.
REVIEWED_MODULE_DOCS = frozenset({
    *MODULE_GUIDE_PATHS,
    GEOPYTHON_CATALOGUE,
    "model/docs/model概念与数据约束规范.md",
    "scripts/docs/Online数据保护.md",
    "service/docs/testing/查询与要素协议.md",
    "manager/docs/数据预览与资源树实现规范.md",
    "scripts/infra/docs/指标中心与来源.md",
    "system/docs/IAM数据模型与迁移规范.md",
})
MODULE_DOCUMENTATION = frozenset({
    *COMMON_GUIDES,
    *MODULE_README_GATES,
    "system/CLAUDE.md",
    "common-frontend/docs/components/资源定位与树组件.md",
})
SUPERMAP_TABLE_SESSION = "common/engine/plugins/supermap_workflow/"
SUPERMAP_TABLE_INPUTS = frozenset(SUPERMAP_TABLE_SESSION + filename for filename in (
    "table_session.go", "table_session_test.go",
))
BOOKS_ROOT = "docs/books/"
DATA_GOVERNANCE_BOOK_ROOT = BOOKS_ROOT + "数据治理100问/"
MARKDOWN_LINK = re.compile(r"\[[^\]\n]*\]\((?:<([^>\n]+)>|([^\s()]+))(?:[ \t]+\"[^\"\n]*\")?\)")
MARKDOWN_REFERENCE = re.compile(r"^ {0,3}\[[^\]\n]+\]:[ \t]*(?:<([^>\n]+)>|(\S+))")
MARKDOWN_HEADING = re.compile(r"^ {0,3}#{1,6}[ \t]+(.+?)[ \t]*#*[ \t]*$")
EXPLICIT_ANCHOR = re.compile(r'''<(?:a|span)\b[^>]*\b(?:id|name)=["']([^"']+)["']''')
ACTION_EVIDENCE_PATH = re.compile(r"/pampa0629/addp/actions/runs/[1-9][0-9]*(?:/(?:job|artifacts|attempts)/[1-9][0-9]*)?/?")


def git_paths(repository: Path, arguments: list[str]) -> list[str]:
    result = subprocess.run(
        ["git", *arguments],
        cwd=repository,
        check=True,
        capture_output=True,
        text=True,
    )
    return [path for path in result.stdout.split("\0") if path]


def changed_files(repository: Path, base_ref: str | None) -> list[str]:
    reference = base_ref or "HEAD"
    files = set(git_paths(repository, ["diff", "--name-only", "--no-renames", "-z", reference, "--"]))
    files.update(git_paths(repository, ["ls-files", "--others", "--exclude-standard", "-z"]))
    return sorted(files)


def _diff_paths(repository: Path, base_ref: str, head_ref: str) -> tuple[str, ...]:
    paths = git_paths(repository, ["diff", "--name-only", "--no-renames", "-z", f"{base_ref}...{head_ref}", "--"])
    return tuple(sorted(set(paths)))


_commit_diff = lru_cache(maxsize=16)(_diff_paths)


def changed_files_between(repository: Path, base_ref: str, head_ref: str) -> list[str]:
    # Consumers filter in place. Never share a mutable result or cache moving refs.
    if all(re.fullmatch(r"[0-9a-f]{40}", ref) for ref in (base_ref, head_ref)):
        return list(_commit_diff(repository.resolve(), base_ref, head_ref))
    return list(_diff_paths(repository, base_ref, head_ref))


def standalone_release_added(before: bytes, after: bytes) -> bool:
    """An extra packaging target consumes the site archive, never the reverse."""
    target = b"package-monolith-release"
    block = re.search(
        rb"(?m)(?<=^\t@python3 monolith/deployment\.py package\n\n)"
        rb"^\.PHONY: package-monolith-release\n"
        rb"package-monolith-release: package-monolith-site(?: ## [^\r\n$\\]*)?\n"
        rb"\t@python3 monolith/deployment\.py release\n\n(?=\.PHONY: package-monolith\n)",
        after,
    )
    return bool(block and target not in before and after.count(target) == 2
                and after[:block.start()] + after[block.end():] == before)


def standalone_package_only(repository: Path, files: list[str], base: str, head: str | None = None) -> bool:
    allowed = BUILD_REGISTRATION_TESTS | {
        "Makefile", "scripts/ci/check-build-registration.py", DEPLOYMENT_GUIDE,
        "monolith/addp", "monolith/deployment.py",
    }
    if "Makefile" not in files or not set(files) <= allowed:
        return False
    # CI compares the merge base with the tested commit. test-changed also
    # sees unstaged edits, including mode changes, in the current checkout.
    if head:
        base = subprocess.check_output(["git", "merge-base", base, head], cwd=repository, text=True).strip()
    if subprocess.check_output(
        ["git", "diff", "--summary", "--no-renames", base, *([head] if head else []), "--", "Makefile"],
        cwd=repository,
    ):
        return False
    before = subprocess.check_output(["git", "show", f"{base}:Makefile"], cwd=repository)
    after = (subprocess.check_output(["git", "show", f"{head}:Makefile"], cwd=repository)
             if head else (repository / "Makefile").read_bytes())
    return standalone_release_added(before, after)


OCEANBASE_CLUSTER = "test-platform-oceanbase-cluster-runner"
OCEANBASE_VM = "test-platform-oceanbase-local-vm-runner"
OCEANBASE_SCRIPTS = frozenset("scripts/test/platform-oceanbase-" + suffix for suffix in (
    "cluster.sh", "cluster_test.py", "local-vm.sh", "local-vm-package.sh", "local-vm_test.py",
))
OCEANBASE_CLUSTER_GATE_FILES = frozenset({
    ".github/workflows/release-and-t2-gates.yml",
    "Makefile",
    "docs/spec/testing/CI作业选择与专项预算.md",
    "meta/backend/internal/service/catalog_feed_concurrency_test.go",
    "scripts/ci/check-t2-ci-registration_test.py",
    "scripts/ci/select-module-gate_test.py",
    "scripts/test/common-oceanbase-cluster-gate.sh",
    "scripts/test/platform-oceanbase-cluster.sh",
    "scripts/test/platform-oceanbase-cluster_test.py",
})
OCEANBASE_CLUSTER_GATE_REQUIRED = frozenset({
    "Makefile",
    "meta/backend/internal/service/catalog_feed_concurrency_test.go",
    "scripts/test/common-oceanbase-cluster-gate.sh",
})

OCEANBASE_RUNNER_SCOPE_FILES = frozenset({
    ".github/workflows/release-and-t2-gates.yml",
    "scripts/ci/check-t2-ci-registration_test.py",
})
OCEANBASE_RUNNER_SCOPE_MARKERS = (
    "$GITHUB_WORKSPACE",
    "sudo -n chown",
    "sudo -n rm -rf",
    "git init",
    "git remote add",
    "git fetch",
    "git checkout",
    "safe.directory",
)
OCEANBASE_RUNNER_SCOPE_FORBIDDEN = (
    "ADDP_TEST_CATALOG_FEED_SIZES",
    "common-oceanbase-cluster",
    "platform-oceanbase-cluster",
    "runs-on:",
    "timeout-minutes:",
    "environment:",
    "make test-",
)


def oceanbase_cluster_gate_only(repository: Path, files: list[str], base: str,
                                head: str | None = None) -> bool:
    """Keep a dedicated three-node gate registration out of unrelated platform jobs."""
    changed = set(files)
    if (not head or not changed <= OCEANBASE_CLUSTER_GATE_FILES
            or not OCEANBASE_CLUSTER_GATE_REQUIRED <= changed):
        return False
    runner_files = [path for path in files if path in OCEANBASE_SCRIPTS | {"Makefile"}]
    if not oceanbase_runner_only(repository, runner_files, base, head):
        return False
    workflow_diff = subprocess.check_output(
        ["git", "diff", "--unified=0", "--no-renames", f"{base}...{head}", "--",
         ".github/workflows/release-and-t2-gates.yml"],
        cwd=repository, text=True,
    )
    if any(line.startswith("-") and not line.startswith("---")
           for line in workflow_diff.splitlines()):
        return False
    workflow_additions = (
        "+      oceanbase_cluster: ${{ steps.oceanbase_cluster.outputs.run }}",
        "+      - name: Select OceanBase three-node Common and Meta inputs",
        "+  common-oceanbase-cluster:",
        "+    name: Common and Meta OceanBase three-node concurrency (dedicated runner)",
        "+        run: make test-common-oceanbase-cluster",
    )
    runs_on_fragments = (
        "+    runs-on: [linux, oceanbase-3node]",
        "+    runs-on: [self-hosted, linux, oceanbase-3node]",
    )
    if (not all(fragment in workflow_diff for fragment in workflow_additions)
            or not any(fragment in workflow_diff for fragment in runs_on_fragments)):
        return False
    try:
        meta_test = subprocess.check_output(
            ["git", "show", f"{head}:meta/backend/internal/service/catalog_feed_concurrency_test.go"],
            cwd=repository, text=True,
        )
        cluster_script = subprocess.check_output(
            ["git", "show", f"{head}:scripts/test/platform-oceanbase-cluster.sh"],
            cwd=repository, text=True,
        )
    except subprocess.CalledProcessError:
        return False
    return ("TestCatalogFeedConcurrentAppend" in meta_test
            and "-test.run '^TestCatalogFeedConcurrentAppend$'" in cluster_script)


def oceanbase_runner_added(before: str, after: str) -> bool:
    """Undo only a new isolated runner and its optional Platform invocation."""
    phony = f".PHONY: test-platform-oceanbase-cluster {OCEANBASE_CLUSTER}"
    caller = f"\t@$(MAKE) {OCEANBASE_CLUSTER}"
    block = re.search(
        rf"(?m)(?<=^\t@python3 -m unittest scripts/test/platform-oceanbase-cluster_test\.py\n\n)"
        rf"^{OCEANBASE_VM}:(?: ## [^\n$\\]*)?\n"
        r"\t@bash -n scripts/test/platform-oceanbase-local-vm\.sh(?:\n\t@bash -n)? "
        r"scripts/test/platform-oceanbase-local-vm-package\.sh\n"
        r"\t@python3 -m unittest scripts/test/platform-oceanbase-local-vm_test\.py\n\n", after,
    )
    if block and OCEANBASE_VM not in before and before.count(OCEANBASE_CLUSTER) == 3 \
            and after.count(phony + " " + OCEANBASE_VM + "\n") == 1:
        platform = re.search(r"(?m)^test-platform-checks:\n(?:\t[^\n]*\n)+", before)
        if not platform or not any(line == caller or line.startswith(caller + " ")
                                   for line in platform[0].splitlines()):
            return False
        restored = after[:block.start()] + after[block.end():]
        for line in (phony, caller):
            restored = restored.replace(f"\n{line} {OCEANBASE_VM}\n", f"\n{line}\n", 1)
        return restored == before

    # The Common/Meta three-node gate reuses the existing dedicated runner
    # target. Its Makefile change is independent of product image recipes and
    # must not force a complete image plan.
    common_target = "test-common-oceanbase-cluster"
    common_script = "scripts/test/common-oceanbase-cluster-gate.sh"
    common_block = re.search(
        rf"(?m)^{common_target}:(?: ## [^\n$\\]*)?\n"
        rf"\t@bash {re.escape(common_script)}\n\n", after,
    )
    added_runner_checks = (
        f"\t@bash -n {common_script}\n"
        f"\t@set +e; ADDP_OCEANBASE_3NODE_RUNNER=0 bash {common_script} "
        ">/dev/null 2>&1; test $$? -eq 2\n"
    )
    if (not common_block or re.search(rf"(?m)^{common_target}:", before)
            or after.count(added_runner_checks) != 1):
        return False
    platform = re.search(r"(?m)^test-platform-checks:\n(?:\t[^\n]*\n)+", before)
    if not platform or not any(line == caller or line.startswith(caller + " ")
                               for line in platform[0].splitlines()):
        return False
    restored = after[:common_block.start()] + after[common_block.end():]
    restored = restored.replace(added_runner_checks, "", 1)
    restored = restored.replace("test-common-oceanbase test-common-oceanbase-cluster test-common-opengauss",
                                "test-common-oceanbase test-common-opengauss", 1)
    return restored == before


def oceanbase_runner_only(repository: Path, files: list[str], base: str, head: str | None = None) -> bool:
    if not (OCEANBASE_SCRIPTS.intersection(files)
            and set(files) <= OCEANBASE_SCRIPTS | {"Makefile", "docs/spec/testing/CI与交付规范.md"}):
        return False
    if "Makefile" not in files:
        return True
    if head:
        return scoped_make_changes(repository, base, head) == {OCEANBASE_VM, "test-platform-checks"}
    if subprocess.check_output(["git", "diff", "--summary", base, "--", "Makefile"], cwd=repository):
        return False
    before = subprocess.check_output(["git", "show", f"{base}:Makefile"], cwd=repository).decode()
    return oceanbase_runner_added(before, (repository / "Makefile").read_text())


def oceanbase_runner_maintenance_only(repository: Path, files: list[str], base: str,
                                      head: str) -> bool:
    """Identify a checkout/ownership-only change for the dedicated runner.

    This scope keeps the real three-node gate while allowing its performance
    sizes to be reduced. Any gate command, runner label, timeout, or OceanBase
    test input change remains on the full three-size path.
    """
    changed = set(files)
    if not changed or not changed <= OCEANBASE_RUNNER_SCOPE_FILES \
            or ".github/workflows/release-and-t2-gates.yml" not in changed:
        return False
    workflow_diff = subprocess.check_output(
        ["git", "diff", "--unified=0", "--no-renames", f"{base}...{head}", "--",
         ".github/workflows/release-and-t2-gates.yml"],
        cwd=repository, text=True,
    )
    changed_lines = [
        line[1:] for line in workflow_diff.splitlines()
        if line.startswith(("+", "-")) and not line.startswith(("+++", "---"))
    ]
    if not changed_lines or any(
        any(marker in line for marker in OCEANBASE_RUNNER_SCOPE_FORBIDDEN)
        for line in changed_lines
    ):
        return False
    workflow = (repository / ".github/workflows/release-and-t2-gates.yml").read_text(encoding="utf-8")
    try:
        block = workflow.split("  common-oceanbase-cluster:\n", 1)[1].split("  common-tidb:\n", 1)[0]
    except IndexError:
        return False
    if ("          cd /\n          sudo -n rm -rf -- \"$GITHUB_WORKSPACE\"" not in block
            or '          rm -rf "$GITHUB_WORKSPACE"' in block):
        return False
    if "scripts/ci/check-t2-ci-registration_test.py" in changed:
        test_diff = subprocess.check_output(
            ["git", "diff", "--unified=0", "--no-renames", f"{base}...{head}", "--",
             "scripts/ci/check-t2-ci-registration_test.py"],
            cwd=repository, text=True,
        )
        if "test_oceanbase_dedicated_runner" not in test_diff:
            return False
    return any(
        any(marker in line for marker in OCEANBASE_RUNNER_SCOPE_MARKERS)
        for line in changed_lines
    )


def module_paths_between(repository: Path, base: str, head: str, inputs: tuple[str, ...] = (),
                         *, original: list[str] | None = None) -> list[str]:
    files = original.copy() if original is not None else changed_files_between(repository, base, head)
    if standalone_package_only(repository, files, base, head):
        # Platform checks the full diff. Only remove shared triggers from
        # unrelated gates, retaining any explicitly declared consumers.
        controls = {"Makefile", "scripts/ci/check-build-registration.py"}
        return [path for path in files if path not in controls or MODULE_GATE.gate_input_covers(inputs, path)]
    if "Makefile" in files and not MODULE_GATE.gate_input_covers(inputs, "Makefile"):
        # Only Platform calls these leaf targets. Keep its original diff and
        # every other path, including business inputs in a mixed change.
        changes = scoped_make_changes(repository, base, head)
        if (changes == {OCEANBASE_VM, "test-platform-checks"}
                or changes and changes <= {"test-k3s-release", "test-k3s-pilot", "test-compose-release"}):
            files.remove("Makefile")
    return files


def runtime_paths_between(repository: Path, base_ref: str, head_ref: str) -> list[str]:
    return [path for path in module_paths_between(repository, base_ref, head_ref) if path not in COMMON_GUIDES]


def backend_gate_exclusions(declared_inputs: tuple[str, ...] = ()) -> frozenset[str]:
    direct_supermap_inputs = tuple(path for path in declared_inputs if path.startswith(SUPERMAP_TABLE_SESSION))
    return MODULE_DOCUMENTATION | REGISTRATION_ONLY_FILES | {
        path for path in SUPERMAP_TABLE_INPUTS
        if not MODULE_GATE.gate_input_covers(direct_supermap_inputs, path)
    }


def pull_request_base(repository: Path, head: str, environment: dict[str, str]) -> str:
    ref = environment.get("GITHUB_REF", "")
    if re.fullmatch(r"refs/pull/[1-9][0-9]*/merge", ref):
        # The event payload can refer to an older base than the merge tree being tested.
        parents = subprocess.check_output(
            ["git", "rev-list", "--parents", "-n", "1", head, "--"], cwd=repository, text=True,
        ).split()
        if len(parents) != 3:
            raise MODULE_GATE.ModuleGateError(f"expected two parents for PR merge commit {head}")
        return parents[1]
    base = environment.get("ADDP_CI_PR_BASE", "")
    if not base:
        raise MODULE_GATE.ModuleGateError("ADDP_CI_PR_BASE is required for pull requests")
    return base


PLATFORM_TEST_RECIPES = re.compile(
    r"(?m)(?<!\\\n)^(test-(?:platform-preflight|platform-checks|python-ci-registration|"
    r"k3s-release|k3s-pilot|compose-release)):"
    r"[ \t]*(?:#[^\n]*)?(?<!\\)\n((?:\t[^\n]*\n)+)"
)
PLATFORM_TEST_COMMAND = re.compile(
    r"\t@(?:\$\(MAKE\)(?: test-[a-z0-9-]+)+(?: -j1)?"
    r"|\$\(MAKE\) test-dev-lifecycle \$\$\{PLATFORM_ONLINE_TARGETS:-test-online-runner\} -j1"
    r'|\[ "\$\$\{PLATFORM_FORMAT_DOCS:-\}" = unaffected \] \|\| \$\(MAKE\) test-format-documentation'
    r"|python3 scripts/(?:ci|test)/[a-z0-9-]+_test\.py"
    r'|python3 scripts/ci/check-python-ci-registration\.py --repository "\$\(CURDIR\)")'
)
TEST_RECIPE = re.compile(
    r"(?m)(?<!\\\n)^(test-[a-z0-9-]+):[ \t]*(?:#[^\n]*)?\n"
    r"\t@bash scripts/test/[a-z0-9-]+-gate\.sh(?: \$\(([A-Z][A-Z0-9_]*_TEST_ARGS)\))?\n"
)


@lru_cache(maxsize=32)
def scoped_make_changes(repository: Path, base: str, head: str) -> frozenset[str]:
    """Identify edits confined to standalone test entry points."""
    ancestor = subprocess.check_output(
        ["git", "merge-base", base, head], cwd=repository, text=True,
    ).strip()
    mode_changes = subprocess.check_output(
        ["git", "diff", "--summary", ancestor, head, "--", "Makefile"], cwd=repository,
    )
    if mode_changes:
        return frozenset()
    before, after = (
        subprocess.check_output(["git", "show", f"{rev}:Makefile"], cwd=repository).decode()
        for rev in (ancestor, head)
    )
    swagger_before = "\t@bash scripts/swagger/check-route-coverage.sh all\n"
    swagger_after = "\t@bash scripts/swagger/check-route-coverage.sh $${ADDP_SWAGGER_TARGETS:-all}\n"
    if (before.count(swagger_before) == 1 and after.count(swagger_after) == 1
            and before.replace(swagger_before, swagger_after, 1) == after):
        return frozenset({"test-swagger"})
    if oceanbase_runner_added(before, after):
        return frozenset({OCEANBASE_VM, "test-platform-checks"})
    # A new frontend is registered in its own block and in the top-level
    # suite. Never classify edits to an existing recipe or a shared setting.
    frontend = re.compile(
        r"(?m)(?<=\n\n)^\.PHONY: test-([a-z][a-z0-9-]*)-frontend\n"
        r"test-\1-frontend: check-node-runtime(?: ## [^\n$\\]*)?\n"
        r"\t@cd \1/frontend && npm test\n"
        r"(?:\t@cd \1/frontend && npm run test:e2e\n)?"
        r"\t@cd \1/frontend && npm run build\n\n(?=\.PHONY: test-[a-z0-9-]+-frontend\n)"
    )
    for block in frontend.finditer(after):
        target = f"test-{block[1]}-frontend"
        if target in before or after.count(target) != 3:
            continue
        rest = after[:block.start()] + after[block.end():]
        rest = re.sub(
            r"(?m)(?<!\\\n)^(test: check-node-runtime(?: (?:\\\n\t)?test-[a-z0-9-]+)+) "
            + re.escape(target) + r"(?= ## [^\n$\\]*$|$)", r"\1", rest, count=1,
        )
        # A prerequisite or recursive invocation of the aggregate would
        # propagate this addition to another entry point.
        if rest == before and not re.search(
            r"(?m)^(?!\.PHONY:)(?:[^\t#\n][^#\n]*:|[^\n]*(?:\bmake|\$\(MAKE\)|\$\{MAKE\}))"
            r"[^#\n]*(?<![\w-])test(?=[ \t;]|$)", before.replace("\\\n", " "),
        ):
            return frozenset({"test", target})
    # Only fold the shared capacity prerequisites when the old calls can
    # be reconstructed exactly. A change to the helpers or build still fans out.
    capacity = "test-vector-topology-capacity-runner"
    shared = "test-online-dispatcher-unit test-online-engine-registration-unit test-online-go-fixture-unit"
    online = "test-dev-lifecycle $${PLATFORM_ONLINE_TARGETS:-test-online-runner}"
    reuse = " $(if $(filter success,$(PLATFORM_PREFLIGHT)),-o test-gate-selection-unit)"
    current = f"\t@$(MAKE) {capacity} {online} -j1{reuse}\n"
    if (after.count(current) == 1 and after.count(f"\n{capacity}: {shared} ##") == 1
            and any(m[1] == "test-platform-checks" and current in m[2]
                    and "\t@$(MAKE) test-t2-ci-registration\n" in m[2] for m in PLATFORM_TEST_RECIPES.finditer(after))
            and all(after.count(f"\n{name}:") == 1 for name in (capacity, *shared.split()))):
        original = after.replace(current, f"\t@$(MAKE) {online} -j1\n").replace(f"{capacity}: {shared} ##", f"{capacity}: ##")
        original = original.replace("\t@$(MAKE) test-t2-ci-registration\n",
                                    f"\t@$(MAKE) {capacity}\n\t@$(MAKE) test-t2-ci-registration\n", 1)
        case = " scripts.ci.check-online-ci-registration_test.OnlineCIRegistrationTest.test_capacity_"
        original = original.replace(case, " scripts/test/online-engine-registration_test.py"
                                          " scripts/test/online-gate_test.py" + case, 1)
        check = "\t@python3 scripts/ci/check-python-ci-registration.py"
        original = original.replace(check, "\t@cd system/backend && GOWORK=off go test ./cmd/online-test-fixture\n" + check, 1)
        if original == before:
            return frozenset({"test-platform-checks", capacity})

    # A platform-only reorder may cross the unchanged prepared-environment
    # shell block. Keep that block and all other Makefile bytes significant.
    def platform_order(source: str) -> tuple[str, list[str]] | None:
        matches = [m for m in PLATFORM_TEST_RECIPES.finditer(source) if m[1] == "test-platform-checks"]
        if len(matches) != 1 or len(re.findall(r"(?m)^(?!\t)[^:\n]*\btest-platform-checks\s*:", source)) != 1:
            return None
        recipe = matches[0]
        calls = re.compile(r"(?m)(?<!\\\n)^\t@\$\(MAKE\) test-[a-z0-9-]+\n")
        body = recipe[2]
        return (source[:recipe.start(2)] + calls.sub("", body) + source[recipe.end(2):],
                sorted(calls.findall(body)))

    order = platform_order(before)
    if order and before != after and order == platform_order(after):
        return frozenset({"test-platform-checks"})

    # Online fixture sharing changes literal test edges and relocates existing
    # commands. Keep every other byte, including global settings, observable.
    def online_plan(source: str) -> tuple[str, dict[str, str]]:
        blocks = {}
        header = re.compile(
            r"(?m)(?<!\\\n)^(test-[a-z0-9-]+):(?: test-[a-z0-9-]+)*(?: ## [^\\\n]*)?\n"
            r"(?:\t[^\n]*\n)*")

        def strip(match):
            name = match[1]
            if name in blocks:
                return match[0]
            blocks[name] = match[0]
            return ""

        rest = header.sub(strip, source)
        return rest, blocks

    # Extract a literal unittest list from the Online aggregate. No other
    # rule, variable, prerequisite or shell command may change.
    shared = "test-online-shared-unit"
    if shared not in before and after.count(shared) == 3:
        old_rest, old = online_plan(before)
        new_rest, new = online_plan(after)
        core = "test-online-core-runner"
        declaration = f".PHONY: {shared}\n"
        if (new_rest.replace("\n" + declaration, "", 1) == old_rest and declaration in new_rest
                and set(new) == set(old) | {shared} and core in old
                and all(new[k] == old[k] for k in old if k != core)
                and new[core].splitlines()[0] == old[core].splitlines()[0] + " " + shared
                and new[shared].splitlines()[0] == shared + ":"):
            def modules(block: str) -> set[str] | None:
                lines = block.splitlines()[1:]
                if not all(re.fullmatch(r"\t@python3 -m unittest(?: scripts/test/[a-z0-9-]+_test\.py)+", line)
                           for line in lines):
                    return None
                return {item for line in lines for item in line.split()[3:]}

            before_tests, kept, moved = modules(old[core]), modules(new[core]), modules(new[shared])
            # The protected deployment and Execution prerequisites already
            # run the public-origin pair, metrics and preflight.
            duplicates = {f"scripts/test/{name}_test.py" for name in (
                "compose-public-origin-online", "online-hosted-public-origin-gate",
                "online-hosted-metric-gate", "online-preflight",
            )}
            if (before_tests and kept and moved and not kept & moved
                    and (kept | moved) == before_tests - duplicates):
                return frozenset({core, shared})

    units = {"test-online-core-runner", "test-online-go-fixture-unit",
             "test-online-engine-registration-unit", "test-raster-source-permissions-unit"}
    if all(f"\n{name}:" in after and f"\n{name}:" not in before for name in units):
        old_rest, old = online_plan(before)
        new_rest, new = online_plan(after)
        if new.keys() - old.keys() != units or not old.keys() <= new.keys():
            return frozenset()
        for declaration in (
            ".PHONY: test-raster-source-permissions-unit\n\n",
            ".PHONY: test-online-core-runner test-online-go-fixture-unit test-online-engine-registration-unit\n\n",
        ):
            new_rest = new_rest.replace(declaration, "", 1)
        new_rest = re.sub(r"(?m)^(\.NOTPARALLEL: [a-z0-9 -]+ test-online-runner) test-online-core-runner ",
                          r"\1 ", new_rest, count=1)
        new_rest = new_rest.replace(
            "# Execution and both Online aggregates run the parent", "# Full Execution runs the parent", 1,
        )
        helper = "override raster_source_subtest = $(if $(filter test-execution-online-ci-runner"
        new_rest = new_rest.replace("\n" + helper + " test-online-core-runner test-online-runner,",
                                    "\n" + helper + ",", 1)
        affected = {name for name in new if old.get(name) != new[name]}

        # Compare distinct invocations, allowing the engine module to move
        # out of a suite and verbose logging for an identical Go package.
        def commands(blocks: dict[str, str]) -> set[str]:
            result = set()
            for name in affected:
                for line in blocks.get(name, "").splitlines()[1:]:
                    if line.startswith("\t@python3 -m unittest "):
                        engine = " scripts/test/online-engine-registration_test.py"
                        if engine in line:
                            result.add(engine)
                            line = line.replace(engine, "")
                    if line == "\t@cd system/backend && GOWORK=off go test -v ./cmd/online-test-fixture":
                        line = line.replace("go test -v ", "go test ")
                    result.add(line)
            return result

        if (old_rest == new_rest and commands(old) == commands(new)
                and all(name.startswith(("test-online-", "test-raster-"))
                        or name.endswith("-online-runner") or name in {
                            "test-manager-sgm-local-runner", "test-execution-events-pagination-runner",
                        } for name in affected)):
            return frozenset(affected)

    readme_targets = set()
    for path, target in MODULE_README_GATES.items():
        # Moving the same literal README assertion to its own prerequisite
        # changes the two test targets, without changing shared Make settings.
        escaped = re.escape(target)
        extracted = re.search(
            rf"(?m)(?<!\\\n)^\.PHONY: {escaped}\n{escaped}:[ \t]*(?:#[^\n]*)?\n"
            rf"(?P<command>\t@grep -Fq '[^'\n$]*' {re.escape(path)}\n)\n",
            after,
        )
        if not extracted or target in before or after.count(target) != 3:
            continue
        consumer = re.search(rf"(?m)(?<!\\\n)^(test-[a-z0-9-]+): {escaped}(?=[ \t]*(?:#|$))", after)
        if consumer is None:
            continue
        owner = consumer[1]
        original = re.search(rf"(?m)^{re.escape(owner)}:[^\n]*\n(?:\t[^\n]*\n)+", before)
        command = extracted["command"]
        if not original or command not in original[0] or before.count(command) != 1:
            continue
        before = before.replace(command, "", 1)
        after = after.replace(extracted[0], "", 1).replace(consumer[0], f"{owner}:", 1)
        readme_targets.update((target, owner))

    # Undo a pure extraction of shared unittest files into a new prerequisite.
    # Both callers must have run the same files, with every other byte unchanged.
    shared = re.search(
        r"(?m)(?<!\\\n)^\.PHONY: (test-raster-[a-z0-9-]+-unit)\n\1:\n"
        r"\t@python3 -m unittest (scripts/test/[a-z0-9-]+_test\.py(?: scripts/test/[a-z0-9-]+_test\.py)*)\n\n",
        after,
    )
    if shared and not readme_targets and shared[1] not in before and after.count(shared[1]) == 4:
        target, modules = shared.groups()
        original = after.replace(shared[0], "", 1)
        owners = re.findall(r"(?m)(?<!\\\n)^(test-[a-z0-9-]+-online-runner):[ a-z0-9-]* "
                            + re.escape(target) + r"(?= ##|$)", original)
        if len(set(owners)) == 2 and all(before.count("\n" + owner + ":") == 1 for owner in owners):
            original = original.replace(" " + target, "")
            for owner in owners:
                recipe = re.compile(r"(?m)^" + re.escape(owner) + r":[^\n]*\n(?:\t[^\n]*\n)+")
                old, new = recipe.search(before), recipe.search(original)
                if not old or not new or old[0].count(" " + modules) != 1:
                    break
                if not re.search(r"(?m)^\t@python3 -m unittest [a-z0-9_./ -]+ " + re.escape(modules)
                                 + r"(?= |$)", old[0]):
                    break
                if old[0].replace(" " + modules, "") != new[0]:
                    break
                original = original.replace(new[0], old[0], 1)
            else:
                if original == before:
                    return frozenset([target, *owners])

    release_prefixes = {
        "test-k3s-release": "\t@python3 scripts/prod/k3s-release.py --help >/dev/null",
        "test-k3s-pilot": "\t@python3 scripts/build/package-k3s-pilot.py --help >/dev/null",
        "test-compose-release": "\t@bash -n scripts/prod/deploy.sh scripts/prod/start.sh scripts/infra/up.sh scripts/build/package.sh",
    }

    def normalize(source: str) -> tuple[str, dict[str, tuple[str, str]]]:
        recipes = {}
        spans = []
        # A dedicated permission helper may replace the final Go invocation
        # in raster tests. Never discard a shared definition or another caller.
        go = "cd system/backend && GOWORK=off go test ./cmd/online-test-fixture -run "
        helper = ("override raster_source_subtest = $(if $(filter test-execution-online-ci-runner "
                  "test-online-core-runner test-online-runner,"
                  "$(MAKECMDGOALS)),," + go + "'$(1)' -count=1)\n\n")
        definition = re.search(r"(?m)(?<!\\\n)^(?:# [^\\\n]*\n)*" + re.escape(helper), source)
        raster = re.compile(
            r"(?m)(?<!\\\n)^(test-raster-[a-z0-9-]+-preparation):\n"
            r"(?:\t@(?:bash -n|python3 -m unittest) [a-zA-Z0-9_./ -]+\n)+"
            r"(\t@(?:" + re.escape(go) + r"'RasterHostedSourcePreparation/raster-[a-z0-9-]+' -count=1"
            r"|\$\(call raster_source_subtest,RasterHostedSourcePreparation/raster-[a-z0-9-]+\))\n)(?!\t)"
        )
        calls = 0
        for match in raster.finditer(source):
            target, command = match.groups()
            if source.count("\n" + target + ":") != 1:
                continue
            if "raster_source_subtest" in command:
                if not definition:
                    continue
                calls += 1
            recipes[target] = (command, "")
            # A different permission case is not a change of invocation style.
            case = re.search(r"RasterHostedSourcePreparation/raster-[a-z0-9-]+", command)
            spans.append((*match.span(2), case[0] + "\n"))
        if definition and calls and source.count("raster_source_subtest") == calls + 1:
            spans.append((*definition.span(), ""))
        # Only the bodies of known platform test targets can be isolated.
        # Preserve headers, prerequisites and all other Makefile content.
        for recipe in PLATFORM_TEST_RECIPES.finditer(source):
            target, body = recipe.groups()
            if target in release_prefixes:
                # Preserve the initial syntax/help check byte for byte. Only
                # literal Python test invocations in the tail can be isolated.
                prefix, _, tests = body.partition("\n")
                platform = re.search(r"(?m)^test-platform-checks:\n(?:\t[^\n]*\n)+", source)
                if (source.count(target) == 3 and f".PHONY: {target}\n{target}:" in source
                        and platform and f"\n\t@$(MAKE) {target}\n" in platform[0]
                        and prefix == release_prefixes[target]
                        and re.fullmatch(r"(?:\t@python3 scripts/test/[a-z0-9-]+_test\.py\n)+", tests)):
                    recipes[target] = (tests, "")
                    spans.append((recipe.start(2) + len(prefix) + 1, recipe.end(2), ""))
                continue
            if (all(PLATFORM_TEST_COMMAND.fullmatch(line) for line in body.split("\n")[:-1])
                    and len(re.findall(rf"(?m)^(?!\t)[^:\n]*\b{re.escape(target)}\s*:", source)) == 1):
                recipes[target] = (body, "")
                spans.append((*recipe.span(2), ""))
        for recipe in TEST_RECIPE.finditer(source):
            target, variable = recipe.groups()
            if source[recipe.end():].startswith("\t") or len(re.findall(
                rf"(?m)^(?!\t)[^:\n]*\b{re.escape(target)}\s*:", source,
            )) != 1:
                continue
            setting = None
            if variable:
                settings = list(re.finditer(rf"(?m)^{variable} \?=[ \t]*\n", source))
                if len(settings) != 1 or source.count(variable) != 2:
                    continue
                setting = settings[0]
                spans.append((*setting.span(), ""))
            recipes[target] = (recipe[0], setting[0] if setting else "")
            spans.append((*recipe.span(), recipe[0].splitlines(keepends=True)[0]))
        for start, stop, replacement in sorted(spans, reverse=True):
            source = source[:start] + replacement + source[stop:]
        return source, recipes

    before_text, before_recipes = normalize(before)
    after_text, after_recipes = normalize(after)
    if before_text != after_text or before_recipes.keys() != after_recipes.keys():
        return frozenset()
    return frozenset(readme_targets | {
        target for target, recipe in before_recipes.items() if after_recipes[target] != recipe
    })


def make_targets_read_changes(repository: Path, targets: tuple[str, ...], changes: frozenset[str]) -> bool:
    source = (repository / "Makefile").read_text()
    pending = list(targets)
    seen = set()
    while pending:
        target = pending.pop()
        if target in changes:
            return True
        if target in seen:
            continue
        seen.add(target)
        for definition in re.finditer(
            rf"(?m)^{re.escape(target)}:([^\n]*)\n((?:\t[^\n]*\n)*)", source,
        ):
            references = definition[1].split("#", 1)[0] + "\n" + definition[2]
            pending.extend(re.findall(r"\btest-[a-z0-9-]+\b", references))
    return False


def documentation_only(files: list[str], *, standalone: bool = True) -> bool:
    # The platform report and its exports are not runtime or test fixtures.
    # Do not exempt other assets by directory or extension.
    if standalone and files and set(files) <= {
        "docs/README.md",
        "docs/ppt/一体化平台建设思路.md",
        "docs/ppt/一体化平台建设思路.html",
        "docs/ppt/一体化平台建设思路.docx",
        "docs/ppt/一体化平台建设思路.pptx",
        "docs/ppt/一体化平台建设思路（七章完整思维导图）.xmind",
    }:
        return True
    # Reviewed specifications can accompany narrative evidence, but never
    # expand mixed code shortcuts or exempt a whole specification directory.
    specifications = {
        "docs/README.md",
        "docs/concepts/addp引擎体系图.md",
        "docs/concepts/addp术语表.md",
        "docs/concepts/glossary/工作流与空间计算.md",
        "docs/concepts/glossary/智能体与语义.md",
        "docs/concepts/引擎模块消费关系.md",
        "docs/guide/微服务部署与地图服务.md",
        "docs/ppt/一体化平台建设思路.md",
        "docs/spec/Catalog业务语义与责任.md",
        "docs/spec/Catalog来源同步与影响分析.md",
        "docs/spec/Catalog管理与查询接口.md",
        "docs/spec/Cleanup请求与授权.md",
        "docs/spec/Security发现与策略治理.md",
        "docs/spec/Security投影同步与出口执行.md",
        "docs/spec/Workbench渲染与交互.md",
        "docs/spec/Workbench组件与应用模型.md",
        "docs/spec/addp AI推理接口规范.md",
        "docs/spec/addp-cleanup体系规范.md",
        "docs/spec/addp企业资源目录实现规范.md",
        "docs/spec/addp元数据attributes规范.md",
        "docs/spec/addp元数据扫描机制规范.md",
        "docs/spec/addp存储引擎路径体系规范.md",
        "docs/spec/addp工作流计算引擎接口规范.md",
        "docs/spec/addp平台运行观测规范.md",
        "docs/spec/addp引擎能力声明规范.md",
        "docs/spec/addp数据安全与隐私保护实现规范.md",
        "docs/spec/addp数据引擎扩展指南.md",
        "docs/spec/addp数据服务消费与数据应用规范.md",
        "docs/spec/addp数据类型与格式能力规范.md",
        "docs/spec/addp数据血缘能力规范.md",
        "docs/spec/addp本体定义与发布规范.md",
        "docs/spec/addp权限与角色发布规范.md",
        "docs/spec/addp栅格计算与成果契约规范.md",
        "docs/spec/addp登录认证的统一要求.md",
        "docs/spec/configuration/部署环境与密钥.md",
        "docs/spec/observability/主机与采集发现.md",
        "docs/spec/observability/引擎专业采集来源.md",
        "docs/spec/observability/追踪与日志关联.md",
        "docs/spec/observability/部署侧来源发现.md",
        "docs/spec/tasks/CDC事件与源类型.md",
        "docs/spec/tasks/CDC审批与捕获生命周期.md",
        "docs/spec/tasks/Graph构建与执行契约.md",
        "docs/spec/tasks/Kafka连续消费与位点.md",
        "docs/spec/tasks/Transfer同步执行.md",
        "docs/spec/tasks/Transfer数据库CDC.md",
        "docs/spec/tasks/执行监控.md",
        "docs/spec/tasks/模块任务契约.md",
        "docs/spec/tasks/租户执行诊断与阶段追踪.md",
        "docs/spec/tasks/连续同步告警与投递.md",
        "docs/spec/testing/CI作业选择与专项预算.md",
        "docs/spec/testing/Graph与Cleanup门禁.md",
        "docs/spec/testing/Owner补充门禁.md",
        "docs/spec/testing/Standard空目标恢复验收.md",
        "docs/spec/testing/T4-Online验收规范.md",
        "docs/spec/workflow/DEM与水文算子.md",
        "docs/spec/workflow/Develop资源与执行.md",
        "docs/spec/workflow/工作流执行输入与受控文件.md",
        "docs/spec/workflow/建筑处理与矢量叠加.md",
        "docs/spec/workflow/智能计算工作流.md",
        "docs/spec/workflow/栅格算子契约.md",
        "docs/spec/workflow/栅格采样统计与分类.md",
        "docs/spec/workflow/矢量拓扑与几何检查.md",
        "docs/spec/workflow/矢量算子契约.md",
        "docs/spec/元数据类型事实.md",
        "docs/spec/平台告警与通知.md",
        "docs/spec/引擎计算能力声明.md",
        "docs/spec/扫描深度与授权事实.md",
        "docs/spec/扫描选择与冻结计划.md",
        "docs/spec/栅格成果验收范围.md",
        "docs/spec/格式私有事实与横切能力.md",
        "docs/spec/登录会话与前端接入.md",
        "docs/spec/血缘图查询契约.md",
        "docs/spec/角色与作用域分配.md",
        "docs/spec/资源定位与扫描路径.md",
        "docs/spec/运行指标与资源查询.md",
    }
    # The CI guide and its extracted job budget must be checked together.
    # A change to the guide alone still takes the normal platform path.
    if "docs/spec/testing/CI作业选择与专项预算.md" in files:
        specifications.add("docs/spec/testing/CI与交付规范.md")
    if DEPLOYMENT_GUIDE in files and all(path.startswith("docs/") for path in files):
        specifications.add(DEPLOYMENT_GUIDE)
    if len(files) == 1 and files[0] in DOCUMENTATION_GATES:
        return True
    return bool(files) and all(
        guidance_document(path)
        or path == ORCHESTRATOR_TEMPLATE_GUIDE
        or (standalone and (path in specifications or path in REVIEWED_MODULE_DOCS))
        for path in files
    )


def guidance_document(path: str) -> bool:
    return (path in {"AGENTS.md", "CLAUDE.md", "docs/projects/hunan-bigdata/AGENTS.md",
                     "docs/projects/guoneng/AGENTS.md"}
            or path in MODULE_DOCUMENTATION or path in MODULE_GUIDE_PATHS
            or path.startswith("knowledge/docs/") and path.endswith(".md")
            or (path.startswith(NARRATIVE_DOCUMENTATION) and path.endswith(".md")))


def reviewed_module_docs(files: list[str]) -> set[str]:
    # Narrow only directory ownership. A mixed or unknown batch keeps the
    # original owners, and explicit readers always see the unfiltered diff.
    if all(path in REVIEWED_MODULE_DOCS or guidance_document(path) for path in files):
        return set(files).intersection(REVIEWED_MODULE_DOCS)
    return set()


def requires_platform_review(repository: Path, files: list[str]) -> bool:
    # A previously narrative document can become a frozen source without a
    # change to the selector. The full gate checks both content and SHA:path.
    if not REVIEWED_MODULE_DOCS.intersection(files):
        return False
    directory = repository / "ontology/backend/internal/platform"
    sources = {source["path"] for review in directory.glob("*.review.json")
               for source in json.loads(review.read_text(encoding="utf-8"))["sources"]}
    return not sources or not sources.isdisjoint(files)


def build_registration_only(files: list[str]) -> bool:
    inputs = BUILD_REGISTRATION_TESTS | {"monolith/deployment.py"}
    return bool(inputs.intersection(files)) and set(files) <= inputs | {DEPLOYMENT_GUIDE}


def book_only(files: list[str]) -> bool:
    return bool(files) and all(path.startswith(BOOKS_ROOT) for path in files)


def markdown_lines(document: str):
    fence = ""
    for line in document.splitlines():
        marker = re.match(r"^ {0,3}(`{3,}|~{3,})(.*)$", line)
        if fence:
            if marker and marker[1].startswith(fence) and not marker[2].strip():
                fence = ""
        elif marker:
            fence = marker[1]
        else:
            yield line


def markdown_links(document: str) -> set[str]:
    return {angle or plain for line in markdown_lines(document)
            for pattern in (MARKDOWN_LINK, MARKDOWN_REFERENCE) for angle, plain in pattern.findall(line)}


def markdown_anchors(document: str) -> set[str]:
    anchors = set()
    headings = set()
    for line in markdown_lines(document):
        anchors.update(EXPLICIT_ANCHOR.findall(line))
        if heading := MARKDOWN_HEADING.match(line):
            title = re.sub(r"<[^>]+>", "", heading[1].lower())
            slug = re.sub(r"[^\w\- ]", "", title).replace(" ", "-")
            unique = slug
            index = 1
            while unique in headings:
                unique = f"{slug}-{index}"
                index += 1
            headings.add(unique)
    return anchors | headings


def external_table_format_only(files: list[str]) -> bool:
    code_inputs = {
        "common/format/external/table.go",
        "common/format/external/table_test.go",
        "common/format/external_table_release.go",
        "common/format/external_table_release_test.go",
    }
    documentation = {
        "common/format/README.md",
        "docs/concepts/addp术语表.md",
        "docs/spec/addp外部格式插件协议.md",
        "docs/spec/addp数据类型与格式能力规范.md",
    }
    return bool(code_inputs.intersection(files)) and all(
        path in code_inputs or path in documentation
        or (path not in DOCUMENTATION_GATES and documentation_only([path], standalone=False)) for path in files
    )


def validate_whitespace(repository: Path, reference: str, files: list[str]) -> None:
    subprocess.run(["git", "diff", "--check", reference, "--"], cwd=repository, check=True)
    untracked = set(git_paths(repository, ["ls-files", "--others", "--exclude-standard", "-z"]))
    for relative_path in sorted(untracked.intersection(files)):
        source = repository / relative_path
        if source.is_symlink() or not source.is_file():
            continue
        # --no-index also sets bit 1 when the contents differ.
        check = subprocess.run(
            ["git", "diff", "--no-index", "--check", "--", "/dev/null", relative_path], cwd=repository,
        )
        if check.returncode not in (0, 1):
            check.check_returncode()


def validate_documentation(repository: Path, reference: str, files: list[str]) -> None:
    validate_whitespace(repository, reference, files)
    files = [path for path in files if path.endswith(".md")]
    if not files:
        return
    errors = []
    for relative_path in files:
        source = repository / relative_path
        if source.is_symlink():
            errors.append(f"{relative_path}: expected a Markdown file, found a symbolic link")
            continue
        if not source.is_file():
            continue
        for link in sorted(markdown_links(source.read_text(encoding="utf-8"))):
            url = urlsplit(link)
            if url.scheme or url.netloc:
                if (url.hostname == "github.com" and url.path.startswith("/pampa0629/addp/actions/runs")
                    and (url.scheme != "https" or not ACTION_EVIDENCE_PATH.fullmatch(url.path))):
                    errors.append(f"{relative_path}: invalid Actions evidence link {link}")
                continue
            target = (source.parent / unquote(url.path)).resolve() if url.path else source
            if not target.is_relative_to(repository) or not target.exists():
                errors.append(f"{relative_path}: missing repository link target {link}")
            elif url.fragment and target.suffix == ".md" and target.is_file():
                if unquote(url.fragment) not in markdown_anchors(target.read_text(encoding="utf-8")):
                    errors.append(f"{relative_path}: missing Markdown anchor {link}")
    if errors:
        raise MODULE_GATE.ModuleGateError("\n".join(errors))
    print(f"Documentation checks passed for {len(files)} changed Markdown paths.")


def ci_change_base(repository: Path, environment: dict[str, str]) -> str:
    event = environment["ADDP_CI_EVENT"]
    head = environment["ADDP_CI_HEAD"]
    base = ""
    if event == "pull_request":
        base = pull_request_base(repository, head, environment)
    elif event == "push":
        before = environment.get("ADDP_CI_BEFORE", "")
        # Image-only selection deliberately passes head as an empty comparison.
        if environment.get("GITHUB_REF") == "refs/heads/main":
            main_base = environment.get("ADDP_CI_MAIN_BASE")
            if main_base and (before != head or main_base == "0" * 40):
                before = main_base
        if before != "0" * 40:
            base = before
    return base


PLATFORM_SWAGGER_MODULES = (
    "system", "manager", "meta", "transfer", "orchestrator", "develop", "service",
    "monitor", "standard", "model", "quality", "security", "portal", "graph", "asset",
    "inference", "catalog", "workbench", "ontology", "agent", "copilot", "knowledge",
)
PLATFORM_SWAGGER_FASTAPI = frozenset(("agent", "copilot", "knowledge"))


def _platform_consumer_targets(files: list[str], platform_checks: str, event: str, base: str) -> list[str]:
    """Select route-coverage runtimes without weakening scheduled full coverage.

    The route checker has a dependency-free regression suite, while only the
    changed API owner's runtime is needed for the projection comparison. Shared
    Python, Make, workflow and selector changes remain conservative and retain
    every owner. An unknown or unbased range also keeps the complete set.
    """
    if platform_checks != "full":
        return []
    if event in {"schedule", "workflow_dispatch"} or not base:
        return list(PLATFORM_SWAGGER_MODULES)
    controls = {
        "Makefile", ".node-version", ".github/workflows/platform-ci.yml",
        "scripts/swagger/check-route-coverage.sh", "scripts/test/swagger-route-coverage_test.py",
        "scripts/ci/check-python-ci-registration.py", "scripts/ci/check-python-ci-registration_test.py",
        "scripts/test/changed-gate.py", "scripts/test/changed-gate_test.py",
    }
    if controls.intersection(files) or any(path.startswith(("common/", "common-python/")) for path in files):
        return list(PLATFORM_SWAGGER_MODULES)
    owners = {path.split("/", 1)[0] for path in files if "/" in path}
    if not owners or not owners <= set(PLATFORM_SWAGGER_MODULES):
        return list(PLATFORM_SWAGGER_MODULES)
    return sorted(owners)


def platform_swagger_targets(files: list[str], platform_checks: str, event: str, base: str) -> list[str]:
    return _platform_consumer_targets(files, platform_checks, event, base)


def platform_prepare_targets(files: list[str], platform_checks: str, event: str, base: str) -> list[str]:
    """Return only environments needed by the selected Platform consumers."""
    if platform_checks == "knowledge-backend":
        return ["knowledge"]
    targets = _platform_consumer_targets(files, platform_checks, event, base)
    if set(targets) == set(PLATFORM_SWAGGER_MODULES):
        return ["agent", "copilot", "knowledge", "console", "manager"]
    result = [name for name in targets if name in PLATFORM_SWAGGER_FASTAPI]
    # The full Platform gate always runs browser-backed targets through
    # test-online-runner. SQL-pool uses Console's Playwright binary and
    # vector-topology imports Manager's browser support, so both locked
    # development dependency trees are required even when the PR's changed
    # consumer is a different module.
    if platform_checks == "full":
        result.extend(("console", "manager"))
    if any(path.startswith("console/frontend/") for path in files):
        result.append("console")
    if any(path.startswith("manager/frontend/") for path in files):
        result.append("manager")
    return sorted(set(result))


def geopython_fixture_input(path: str) -> bool:
    # Shared by the module gate and the hosted native suite. Its Python tests
    # also import the independent Online fixtures and their helpers.
    if path.startswith("business/testdata/netcdf4/") or fnmatchcase(path, "business/fixtures/manager/*.grib2"):
        return True
    return path in {
        "business/scripts/online-vector-topology-fixture.py",
        "business/scripts/online-raster-minio-fixture.py",
        "business/scripts/online-raster-capacity-fixture.py",
        "business/scripts/online-raster-contour-fixture.py",
        "business/scripts/online-raster-polygonize-fixture.py",
        "business/scripts/online-vector-rasterize-fixture.py",
        "business/scripts/online-vector-zonal-statistics-fixture.py",
        "scripts/test/vector-zonal-statistics-persistence-online.py",
        "business/scripts/online-raster-proximity-fixture.py",
        "scripts/test/raster-proximity-persistence-online.py",
        "business/scripts/online-raster-boundary-clean-fixture.py",
        "business/scripts/online-raster-fill-depressions-fixture.py",
        "business/scripts/online-raster-flow-direction-d8-fixture.py", "business/scripts/online-raster-flow-accumulation-d8-fixture.py", "business/scripts/online-raster-drainage-basins-d8-fixture.py", "business/scripts/online-raster-flow-length-d8-fixture.py", "business/scripts/online-raster-flow-accumulation-area-d8-fixture.py", "business/scripts/online-raster-distance-to-stream-d8-fixture.py", "business/scripts/online-raster-hand-d8-fixture.py", "business/scripts/online-raster-curvature-fixture.py", "business/scripts/online-raster-profile-curvature-fixture.py", "business/scripts/online-raster-cut-fill-fixture.py", "business/scripts/online-raster-surface-area-fixture.py", "business/scripts/online-raster-line-of-sight-fixture.py", "business/scripts/online-raster-twi-fixture.py", "business/scripts/online-raster-spi-fixture.py", "business/scripts/online-raster-sieve-fixture.py", "business/scripts/online-raster-focal-percentile-fixture.py", 'business/scripts/online-raster-focal-variety-fixture.py','business/scripts/online-raster-focal-circle-fixture.py', 'business/scripts/online-raster-focal-circle-orthogonal-fixture.py', 'business/scripts/online-raster-focal-circle-weighted-fixture.py', 'business/scripts/online-raster-boundary-clean-two-rounds-fixture.py','business/scripts/online-raster-region-group-fixture.py','business/scripts/online-raster-focal-weighted-mean-fixture.py','business/scripts/online-raster-focal-weighted-stddev-fixture.py','business/scripts/online-raster-focal-weighted-sum-fixture.py','business/scripts/online-raster-proximity-rectangular-fixture.py', 'business/scripts/online-raster-proximity-orthogonal-fixture.py', 'business/scripts/online-raster-sieve-protected-fixture.py','business/scripts/online-raster-sieve-area-fixture.py', "business/scripts/online-raster-tangential-curvature-fixture.py", "business/scripts/online-raster-plan-curvature-fixture.py", "business/scripts/online-raster-tpi-fixture.py", "business/scripts/online-raster-tri-fixture.py", "business/scripts/online-raster-roughness-fixture.py", "business/scripts/online-raster-flow-length-upstream-d8-fixture.py", "business/scripts/online-raster-stream-order-d8-fixture.py", "business/scripts/online-raster-stream-shreve-d8-fixture.py","business/scripts/online-raster-stream-to-vector-d8-fixture.py", "business/scripts/online-raster-stream-link-d8-fixture.py", "business/scripts/online-raster-flow-accumulation-weighted-d8-fixture.py", "business/scripts/online-raster-watershed-d8-fixture.py", "business/scripts/online-raster-subcatchments-d8-fixture.py", "business/scripts/online-raster-snap-pour-points-fixture.py",
        "scripts/test/raster-fill-depressions-persistence-online.py",
        "scripts/test/raster-flow-direction-d8-persistence-online.py", "scripts/test/raster-flow-accumulation-d8-persistence-online.py", "scripts/test/raster-drainage-basins-d8-persistence-online.py", "scripts/test/raster-flow-length-d8-persistence-online.py", "scripts/test/raster-flow-accumulation-area-d8-persistence-online.py", "scripts/test/raster-distance-to-stream-d8-persistence-online.py", "scripts/test/raster-hand-d8-persistence-online.py", "scripts/test/raster-curvature-persistence-online.py", "scripts/test/raster-profile-curvature-persistence-online.py", "scripts/test/raster-cut-fill-persistence-online.py", "scripts/test/raster-surface-area-persistence-online.py", "scripts/test/raster-line-of-sight-persistence-online.py", "scripts/test/raster-twi-persistence-online.py", "scripts/test/raster-spi-persistence-online.py", "scripts/test/raster-sieve-persistence-online.py", "scripts/test/raster-focal-percentile-persistence-online.py", 'scripts/test/raster-focal-variety-persistence-online.py','scripts/test/raster-focal-circle-persistence-online.py', 'scripts/test/raster-focal-circle-orthogonal-persistence-online.py', 'scripts/test/raster-focal-circle-weighted-persistence-online.py', 'scripts/test/raster-boundary-clean-two-rounds-persistence-online.py','scripts/test/raster-region-group-persistence-online.py','scripts/test/raster-focal-weighted-mean-persistence-online.py','scripts/test/raster-focal-weighted-stddev-persistence-online.py','scripts/test/raster-focal-weighted-sum-persistence-online.py','scripts/test/raster-proximity-rectangular-persistence-online.py', 'scripts/test/raster-proximity-orthogonal-persistence-online.py', 'scripts/test/raster-sieve-protected-persistence-online.py','scripts/test/raster-sieve-area-persistence-online.py', "scripts/test/raster-tangential-curvature-persistence-online.py", "scripts/test/raster-plan-curvature-persistence-online.py", "scripts/test/raster-tpi-persistence-online.py", "scripts/test/raster-tri-persistence-online.py", "scripts/test/raster-roughness-persistence-online.py", "scripts/utils/online_raster_lineage.py", "scripts/test/online-raster-lineage_test.py", "scripts/test/raster-flow-length-upstream-d8-persistence-online.py", "scripts/test/raster-stream-order-d8-persistence-online.py", "scripts/test/raster-stream-shreve-d8-persistence-online.py","scripts/test/raster-stream-to-vector-d8-persistence-online.py", "scripts/test/raster-stream-link-d8-persistence-online.py", "scripts/test/raster-flow-accumulation-weighted-d8-persistence-online.py", "scripts/test/raster-watershed-d8-persistence-online.py", "scripts/test/raster-subcatchments-d8-persistence-online.py", "scripts/test/raster-snap-pour-points-persistence-online.py",
        "business/scripts/online-raster-thin-fixture.py",
        "scripts/test/raster-thin-persistence-online.py",
        "scripts/test/raster-boundary-clean-persistence-online.py",
        "business/scripts/online-raster-focal-mode-fixture.py",
        "scripts/test/raster-focal-mode-persistence-online.py",
        "business/scripts/online-raster-band-recommendation-fixture.py",
        "scripts/test/raster-band-recommendation-workflow-online.py",
        "business/scripts/online-raster-statistics-percentile-fixture.py", "business/scripts/online-raster-statistics-percentiles-fixture.py", 'business/scripts/online-raster-zonal-percentile-fixture.py', 'business/scripts/online-raster-zonal-percentiles-fixture.py','business/scripts/online-raster-zonal-class-frequency-fixture.py','business/scripts/online-raster-zonal-weighted-fixture.py','business/scripts/online-raster-zonal-weighted-stddev-fixture.py', 'business/scripts/online-vector-zonal-percentile-fixture.py', 'business/scripts/online-vector-zonal-percentiles-fixture.py','business/scripts/online-raster-sample-points-fixture.py','business/scripts/online-raster-sample-points-bilinear-fixture.py', 'business/scripts/online-vector-zonal-class-frequency-fixture.py', 'business/scripts/online-raster-sample-lines-fixture.py', 'business/scripts/online-raster-interpolate-idw-fixture.py', 'business/scripts/online-raster-interpolate-idw-min-points-fixture.py', 'business/scripts/online-raster-interpolate-idw-max-points-fixture.py', 'business/scripts/online-raster-interpolate-idw-power-fixture.py', 'business/scripts/online-raster-point-density-fixture.py', 'business/scripts/online-raster-line-density-fixture.py', 'business/scripts/online-raster-line-density-weighted-fixture.py', 'business/scripts/online-raster-line-kernel-density-fixture.py', 'business/scripts/online-raster-point-kernel-density-fixture.py', 'business/scripts/online-raster-point-density-weighted-fixture.py', 'business/scripts/online-raster-focal-percentiles-fixture.py', 'business/scripts/online-raster-focal-square-seven-fixture.py','business/scripts/online-vector-zonal-weighted-fixture.py','business/scripts/online-vector-zonal-weighted-stddev-fixture.py','business/scripts/online-vector-zonal-area-weighted-fixture.py','business/scripts/online-vector-zonal-area-weighted-stddev-fixture.py',
        "scripts/test/raster-statistics-percentile-workflow-online.py", "scripts/test/raster-statistics-percentiles-workflow-online.py", 'scripts/test/raster-zonal-percentile-persistence-online.py', 'scripts/test/raster-zonal-percentiles-persistence-online.py','scripts/test/raster-zonal-class-frequency-persistence-online.py','scripts/test/raster-zonal-weighted-persistence-online.py','scripts/test/raster-zonal-weighted-stddev-persistence-online.py', 'scripts/test/vector-zonal-percentile-persistence-online.py', 'scripts/test/vector-zonal-percentiles-persistence-online.py','scripts/test/raster-sample-points-persistence-online.py','scripts/test/raster-sample-points-bilinear-persistence-online.py', 'scripts/test/vector-zonal-class-frequency-persistence-online.py', 'scripts/test/raster-sample-lines-persistence-online.py', 'scripts/test/raster-interpolate-idw-persistence-online.py', 'scripts/test/raster-interpolate-idw-min-points-persistence-online.py', 'scripts/test/raster-interpolate-idw-max-points-persistence-online.py', 'scripts/test/raster-interpolate-idw-power-persistence-online.py', 'scripts/test/raster-point-density-persistence-online.py', 'scripts/test/raster-line-density-persistence-online.py', 'scripts/test/raster-line-density-weighted-persistence-online.py', 'scripts/test/raster-line-kernel-density-persistence-online.py', 'scripts/test/raster-point-kernel-density-persistence-online.py', 'scripts/test/raster-point-density-weighted-persistence-online.py', 'scripts/test/raster-focal-percentiles-persistence-online.py', 'scripts/test/raster-focal-square-seven-persistence-online.py','scripts/test/vector-zonal-weighted-persistence-online.py','scripts/test/vector-zonal-weighted-stddev-persistence-online.py','scripts/test/vector-zonal-area-weighted-persistence-online.py','scripts/test/vector-zonal-area-weighted-stddev-persistence-online.py',
        "business/scripts/online-raster-nibble-capacity-fixture.py",
        "scripts/test/raster-nibble-capacity-online.py",
        "business/scripts/online-raster-disk-pressure-fixture.py",
        "scripts/test/raster-disk-pressure-online.py",
        "business/scripts/online-raster-nibble-fixture.py",
        "scripts/test/raster-nibble-persistence-online.py",
        "business/scripts/online-raster-focal-statistics-fixture.py",
        "scripts/test/raster-focal-statistics-persistence-online.py",
        "business/scripts/online-raster-zonal-statistics-fixture.py",
        "scripts/test/raster-zonal-statistics-persistence-online.py",
        "scripts/test/vector-rasterize-persistence-online.py",
        "scripts/utils/online_vector_persistence.py",
        "scripts/utils/online_nfs_fixture.py",
        "scripts/test/raster-polygonize-persistence-online.py",
        "scripts/test/raster-contour-persistence-online.py",
        "scripts/test/raster-workflow-online.py",
        "scripts/test/raster-image-export-online.py",
        "scripts/test/raster-image-export-online_test.py",
        "scripts/test/raster-workflow-capacity-online.py",
        "scripts/test/vector-topology-capacity.py",
        "scripts/test/vector-topology-capacity_test.py",
        "scripts/utils/capacity_resources.py",
        "business/ftp/seed.py",
        "business/scripts/online-avro-fixture.py",
        "business/scripts/online-delimited-fixture.py",
        "business/scripts/online-envi-fixture.py",
        "business/scripts/online-feather-fixture.py",
        "business/scripts/online-grib-fixture.py",
        "business/scripts/online-netcdf-fixture.py",
        "business/scripts/online-orc-fixture.py",
        "business/scripts/online-raster-aspect-orthogonal-fixture.py",
        "business/scripts/online-raster-hillshade-orthogonal-fixture.py",
        "business/scripts/online-raster-sight-orthogonal-fixture.py",
        "business/scripts/online-raster-slope-orthogonal-fixture.py",
        "business/scripts/online-raster-viewshed-fixture.py",
        "business/scripts/online-vector-pmtiles-fixture.py",
        "common/format/plugins/kml/testdata/simple-features.kml",
        "scripts/test/continuous-execution-faults.py",
        "scripts/test/execution-retention-readonly-online.py",
        "scripts/test/ftp-consumer-flow-online.py",
        "scripts/test/manager-avro-online.py",
        "scripts/test/manager-delimited-online.py",
        "scripts/test/manager-envi-online.py",
        "scripts/test/manager-feather-online.py",
        "scripts/test/manager-filegdb-export-online.py",
        "scripts/test/manager-filegdb-online.py",
        "scripts/test/manager-filegdb-physical.py",
        "scripts/test/manager-grib-online.py",
        "scripts/test/manager-img-online.py",
        "scripts/test/manager-internal-artifact-lineage-online.py",
        "scripts/test/manager-kml-export-online.py",
        "scripts/test/manager-netcdf-online.py",
        "scripts/test/manager-orc-online.py",
        "scripts/test/manager-tiff-metadata-grant-online.py",
        "scripts/test/manager-upload-initial-online.py",
        "scripts/test/metadata-refresh-scope-online.py",
        "scripts/test/online-engine-registration.py",
        "scripts/test/online-file-model-minio-fixture.py",
        "scripts/test/online-file-model-nfs-fixture.py",
        "scripts/test/online-table-fixture-support.py",
        "scripts/test/orchestrator-execution-faults.py",
        "scripts/test/raster-aspect-orthogonal-persistence-online.py",
        "scripts/test/raster-hillshade-orthogonal-persistence-online.py",
        "scripts/test/raster-sight-orthogonal-persistence-online.py",
        "scripts/test/raster-slope-orthogonal-persistence-online.py",
        "scripts/test/raster-viewshed-persistence-online.py",
        "scripts/test/security-transfer-protection-online.py",
        "scripts/test/vector-pmtiles-workflow-online.py",
        "scripts/test/vector-topology-persistence-online.py",
        "scripts/utils/online-api.py",
    }


def unchanged_platform_consumers(repository: Path, base: str, head: str, files: list[str]) -> set[str]:
    if ".github/workflows/platform-ci.yml" not in files:
        return set()
    selector = runpy.run_path(str(Path(__file__).parents[1] / "ci/select-module-gate.py"))
    return selector["unchanged_platform_jobs"](repository, base, head)


def select_runtime_jobs(repository: Path, environment: dict[str, str]) -> None:
    base = (environment.get("ADDP_CI_SCHEDULE_BASE") if environment["ADDP_CI_EVENT"] == "schedule"
            else ci_change_base(repository, environment))
    files = module_paths_between(repository, base, environment["ADDP_CI_HEAD"]) if base else []
    platform = ".github/workflows/platform-ci.yml"
    unchanged = unchanged_platform_consumers(repository, base, environment["ADDP_CI_HEAD"], files)
    shared = ("Makefile", platform, ".github/actions/ci-gate-summary/*",
              "scripts/test/changed-gate.py", "scripts/test/module-gate.py")
    python_setup = (".github/actions/prepare-python-gate/*", "scripts/ci/check-python-ci-registration.py")
    extra_inputs = {
        "ai-workflow": ("scripts/dev/ai-workflow.sh", "scripts/dev/gdal-env.sh", "scripts/dev/lifecycle-lock.sh"),
        "document-workflow": ("scripts/dev/document-workflow.sh", "business/fixtures/manager/addp_online_preview_fixture.pptx"),
        "jupyter": ("scripts/dev/jupyter-env.sh", "scripts/dev/node-dependencies.sh", "scripts/utils/node-runtime.sh", ".node-version"),
        "geopython-workflow": ("engines/docs/*", "scripts/dev/geopython-workflow.sh", "scripts/dev/gdal-env.sh",
                              "scripts/dev/gdal-arrow.py", "scripts/dev/lifecycle-lock.sh"),
        "math-workflow": (),
        "model3d-workflow": ("common/format/plugins/fbx/testdata/*", "common/format/plugins/gltf/testdata/*",
                             "business/fixtures/manager/addp_online_model_fixture.gltf",
                             "business/fixtures/manager/addp_online_gltf_geometry.mesh",
                             "business/fixtures/manager/addp_online_obj_*.png", "scripts/test/ftp-consumer-flow-online.py",
                             "scripts/test/online-engine-registration.py", "scripts/test/manager-internal-artifact-lineage-online.py",
                             "scripts/utils/*.py"),
        "pointcloud-workflow": ("scripts/dev/pointcloud-workflow.sh", "scripts/dev/ports.sh", "scripts/dev/lifecycle-lock.sh"),
    }
    runtime_inputs = {
        runtime: ("common-python/*", "engines/docs/workflow_operator_contract.py", f"engines/{runtime}/*", *extra)
        for runtime, extra in extra_inputs.items()
    }
    runtime_inputs["raster-mosaic-runtime"] = (
        "manager/raster-mosaic-runtime/*", "manager/backend/internal/service/raster_mosaic_*",
        "manager/backend/internal/api/raster_mosaic_*", "manager/backend/internal/models/raster_mosaic.go",
        "manager/backend/internal/config/config.go", "manager/backend/internal/api/router.go",
        "manager/backend/cmd/server/main.go", "manager/backend/cmd/app/main.go", "scripts/dev/raster-mosaic-runtime.sh",
        "scripts/dev/gdal-env.sh", "scripts/dev/gdal-arrow.py", "scripts/dev/lifecycle-lock.sh",
    )
    runtime_inputs["spark-workflow"] = ("engines/spark-workflow/*", "common-python/*")
    runtime_inputs = {runtime: (*inputs, *python_setup) for runtime, inputs in runtime_inputs.items()}
    # Only the manual SGM entry check reads unrelated workflow text.
    # Check the exact revision, including during historical and scheduled selection.
    if any(path.startswith(".github/workflows/") and path.endswith((".yml", ".yaml")) for path in files):
        manual = "make test-engines-supermap-sgm"
        result = subprocess.run(
            ["git", "grep", "-lF", manual, environment["ADDP_CI_HEAD"], "--",
             ".github/workflows/*.yml", ".github/workflows/*.yaml"],
            cwd=repository, stdout=subprocess.PIPE, text=True,
        )
        if result.returncode == 0:
            raise MODULE_GATE.ModuleGateError(f"{manual} is manual only: {result.stdout.strip()}")
        if result.returncode != 1:
            result.check_returncode()
    runtime_inputs["supermap-workflow"] = (
        "engines/supermap-workflow/*", "scripts/test/engines-supermap-sgm-gate.sh",
        *sorted(SUPERMAP_TABLE_INPUTS),
        "scripts/test/supermap-sgm-*.py", "scripts/ci/check-t2-ci-registration.py",
    )
    make_changes = scoped_make_changes(repository, base, environment["ADDP_CI_HEAD"]) if "Makefile" in files else frozenset()
    job_names = {"jupyter": "jupyter-runtime-tests", "supermap-workflow": "supermap-workflow-core-tests"}
    related_targets = {"document-workflow": "test-document-native", "pointcloud-workflow": "test-pointcloud-native",
                       "supermap-workflow": "test-engines-supermap-sgm"}
    selector_path = "scripts/test/changed-gate.py"
    affected = None
    if selector_path in files:
        selector = runpy.run_path(str(Path(__file__).parents[1] / "ci/select-module-gate.py"))
        affected = selector["runtime_selector_changes"](repository, base, environment["ADDP_CI_HEAD"])
        if affected is not None and not affected.issubset(runtime_inputs):
            affected = None
    with Path(environment["GITHUB_OUTPUT"]).open("a", encoding="utf-8") as output:
        for runtime, inputs in runtime_inputs.items():
            targets = (f"test-{runtime}",)
            if runtime in related_targets:
                targets += (related_targets[runtime],)
            patterns = (*shared, *inputs)
            matches = [path for path in files if any(fnmatchcase(path, pattern) for pattern in patterns)
                       or (runtime == "geopython-workflow" and geopython_fixture_input(path))]
            job = job_names.get(runtime, f"{runtime}-tests")
            if affected is not None and runtime not in affected:
                matches.remove(selector_path)
            if job in unchanged:
                matches.remove(platform)
            if make_changes and not make_targets_read_changes(repository, targets, make_changes):
                matches = [path for path in matches if path != "Makefile"]
            selected = bool(matches) or not base
            if (selected and base and environment["ADDP_CI_EVENT"] == "push"
                    and environment.get("GITHUB_REF") == "refs/heads/main"
                    and base == environment.get("ADDP_CI_BEFORE")
                    and (source := environment.get("ADDP_CI_PR_" + runtime.replace("-", "_")))):
                selected = False
                matches = [f"reused successful same-tree PR job {source}"]
                if summary := environment.get("GITHUB_STEP_SUMMARY"):
                    with Path(summary).open("a") as stream:
                        print(f"- {runtime}: {matches[0]}", file=stream)
            print(f"{runtime}: {', '.join(matches) if matches else ('full run' if not base else 'skipped')}")
            print(f"{runtime.replace('-', '_')}={str(selected).lower()}", file=output)


def select_go_workspace(repository: Path, environment: dict[str, str]) -> None:
    event = environment["ADDP_CI_EVENT"]
    head = environment["ADDP_CI_HEAD"]
    base = environment.get("ADDP_CI_SCHEDULE_BASE") if event == "schedule" else ci_change_base(repository, environment)
    files = runtime_paths_between(repository, base, head) if base else []
    reviewed = reviewed_module_docs(files)
    unchanged = unchanged_platform_consumers(repository, base, head, files)
    # The platform-only command does not select Go or JVM inputs. Keep the
    # original paths for the explicit Go test fixture scan below.
    selector_path = "scripts/test/changed-gate.py"
    scope_predicates_only = False
    if selector_path in files:
        selector = runpy.run_path(str(Path(__file__).parents[1] / "ci/select-module-gate.py"))
        scope_predicates_only = selector["scoped_selector_unchanged"](
            repository, base, head, selector_path, consumer="go-workspace",
        )
    modules = set()
    if files:
        for revision in (base, head):
            paths = git_paths(repository, ["ls-tree", "-r", "-z", "--name-only", revision])
            modules.update(path.removesuffix("go.mod") for path in paths if Path(path).name == "go.mod")
    make_changes = scoped_make_changes(repository, base, head) if "Makefile" in files else frozenset()
    if "Makefile" in files and not make_changes:
        selector = runpy.run_path(str(Path(__file__).parents[1] / "ci/select-module-gate.py"))
        original = selector["frontend_make_base"](repository, base, head)
        # Both entry points are direct recipes. Do not infer independence
        # if they acquire prerequisites, recursive calls or another definition.
        if original is not None and all(
            len(re.findall(rf"(?m)^[^:\n\t]*\b{target}\s*:", original)) == 1
            and (recipe := re.search(rf"(?m)^{target}:[ \t]*(?:#[^\n\\]*)?\n((?:\t[^\n]*\n)+)", original))
            and not re.search(r"\bmake\b|\$[({]MAKE[)}]|frontend|test-sql-pool-online-runner", recipe[1])
            for target in ("test-go", "test-transfer-cdc-source-guard")
        ):
            files.remove("Makefile")
    # These development scripts are not Go inputs unless read by a test or part of a Go module.
    node_scripts = {"scripts/dev/doctor.sh", "scripts/dev/jupyter-env.sh", "scripts/dev/node-dependencies.sh",
                    "scripts/dev/start.sh", "scripts/dev/update-element-plus.sh"}
    node_scripts = {path for path in node_scripts if not path.startswith(tuple(modules))}
    controls = (
        ".github/workflows/platform-ci.yml", ".github/actions/ci-gate-summary/",
        "scripts/test/changed-gate.py", "go.work", "go.work.sum",
    )
    go_inputs = (
        # Go tests also read shared fixtures and configuration outside their module.
        "scripts/test/fixtures/", "business/fixtures/", "scripts/dev/", "scripts/infra/", "nginx/",
        "docs/concepts/addp数据类型和格式体系图.md", "docs/spec/addp内置数据类型与文件格式规范.md",
        "docs/spec/builtin-formats/",
    )
    cdc_inputs = (
        "transfer/connect/src/io/addp/cdc/", "transfer/connect/test/SourceLeaseProbe.java",
        "system/backend/internal/api/cdc_source_", "common/client/system_cdc_source.go",
        "system/backend/go.mod", "system/backend/go.sum", "common/go.mod", "common/go.sum",
    )
    choices = {
        "go": ("test-go", (*sorted(modules), *go_inputs)),
        "cdc": ("test-transfer-cdc-source-guard", cdc_inputs),
    }
    with Path(environment["GITHUB_OUTPUT"]).open("a", encoding="utf-8") as output:
        for key, (target, inputs) in choices.items():
            # Site packaging and the Python installer are tested by build
            # registration. Neither is compiled or read by the Go workspace.
            matches = [path for path in files if path not in {"monolith/Dockerfile.prebuilt", "monolith/deployment.py", "monolith/addp"}
                       and path not in node_scripts and path not in reviewed
                       and not (scope_predicates_only and path == selector_path)
                       and path.startswith((*controls, *inputs))]
            # Only the Go manifest tests also read the production owner job.
            if "go-tests" in unchanged and (key == "cdc" or "production-owner-registration" in unchanged):
                matches.remove(".github/workflows/platform-ci.yml")
            if key == "go" and not matches:
                # Go tests also reference individual scripts and documents by name.
                fixtures = [path for path in files
                            if path in node_scripts or path in reviewed or path.startswith(("scripts/test/", "docs/spec/"))]
                if fixtures:
                    # The operator catalogue shares a basename with unrelated module READMEs.
                    names = {Path(path).name for path in fixtures if path != GEOPYTHON_CATALOGUE}
                    if GEOPYTHON_CATALOGUE in fixtures:
                        names.update({"operators/README.md", '"operators", "README.md"'})
                    args = [argument for name in sorted(names) for argument in ("-e", name)]
                    reads = subprocess.run(
                        ["git", "grep", "-lF", *args, base, head, "--", "*_test.go"],
                        cwd=repository, capture_output=True, text=True,
                    )
                    if reads.returncode not in {0, 1}:
                        raise subprocess.CalledProcessError(reads.returncode, reads.args, stderr=reads.stderr)
                    if reads.stdout:
                        matches.extend(fixtures)
            if "Makefile" in files and (
                not make_changes or make_targets_read_changes(repository, (target,), make_changes)
            ):
                matches.append("Makefile")
            selected = not base or bool(matches)
            source = None
            if selected and base:
                if event == "schedule":
                    source = environment.get(f"ADDP_CI_PUSH_{key}")
                elif (event == "push" and environment.get("GITHUB_REF") == "refs/heads/main"
                      and base == environment.get("ADDP_CI_BEFORE")):
                    source = environment.get(f"ADDP_CI_PR_{key}")
            if source:
                selected = False
                origin = "main push" if event == "schedule" else "same-tree PR job"
                matches = [f"reused successful {origin} {source}"]
                if summary := environment.get("GITHUB_STEP_SUMMARY"):
                    with Path(summary).open("a") as stream:
                        print(f"- Go workspace {key}: {matches[0]}", file=stream)
            print(f"Go workspace {key}: {', '.join(matches) if matches else ('full run' if selected else 'skipped')}")
            print(f"{key}={str(selected).lower()}", file=output)


def raster_fixture_only(repository: Path, base: str, head: str, files: list[str]) -> bool:
    """Only edit the reviewed GDAL test in place. Its imports are tested separately."""
    fixture = "engines/geopython-workflow/test_online_raster_fixture.py"
    return bool(base) and files == [fixture] and all(
        subprocess.check_output(["git", "ls-tree", revision, "--", fixture], cwd=repository)
        .startswith(b"100644 blob ") for revision in (base, head)
    )


def redis_browser_only(repository: Path, base: str, head: str, files: list[str]) -> bool:
    """The Hosted Redis spec is excluded from the ordinary Console browser gate."""
    spec = "console/frontend/e2e/online/redis-consumer-flow.spec.js"
    if files != [spec] or not base:
        return False
    for revision in (base, head):
        entry = subprocess.check_output(["git", "ls-tree", revision, "--", spec], cwd=repository)
        if not entry.startswith(b"100644 blob "):
            return False
    # A mixed change (including the Playwright config) never reaches here.
    config = subprocess.run(
        ["git", "show", f"{head}:console/frontend/playwright.config.js"], cwd=repository, text=True, capture_output=True,
    )
    if (config.returncode or config.stdout.count("testIgnore") != 1
            or "  testIgnore: '**/online/**'," not in config.stdout.splitlines()):
        return False
    selector = runpy.run_path(str(Path(__file__).parents[1] / "ci/select-module-gate.py"))
    return all(selector["frontend_literal_consumers"](repository, revision, [Path(spec).stem]) == set()
               for revision in (base, head))


def frontend_platform_only(files: list[str]) -> bool:
    # Local browser specs are distinct from Online scenarios, support modules
    # and discovery fixtures read by test-online-runner.
    preview_doc = "manager/docs/数据预览与资源树实现规范.md"
    if preview_doc in files and not any(path.startswith("manager/frontend/") for path in files):
        return False
    for path in files:
        if path in {
            preview_doc,
            "manager/frontend/src/stores/explorer.js",
            "common-frontend/basic/src/components/ImagePreview.vue",
            "common-frontend/map/src/components/GeoJsonPreview.vue",
            "common-frontend/basic/src/index.js",
            "common-frontend/basic/src/api/resourceTree.js",
            "common-frontend/basic/src/components/ResourceTreePicker.vue",
            "common-frontend/basic/src/utils/engineApprovalInitialization.mjs",
            "common-frontend/basic/tests/engineApprovalInitialization.test.mjs",
        }:
            continue
        if re.fullmatch(r"common-frontend/basic/src/components/previews/\w+Preview\.vue", path):
            continue
        owner, sep, relative = path.partition("/frontend/")
        if not sep or owner not in {"console", "manager", "system", "develop"}:
            return False
        if relative.startswith(("src/components/", "src/views/")) and relative.endswith(".vue"):
            continue
        if relative.startswith(("src/api/", "src/utils/")) and relative.endswith((".js", ".mjs")):
            continue
        if owner in {"manager", "system"} and relative in {"src/i18n/en.json", "src/i18n/zh-cn.json"}:
            continue
        if re.fullmatch(r"e2e/[^/]+\.(?:spec|e2e)\.m?js", relative) and relative != "e2e/catalog-domain-overview.spec.js":
            continue
        if (relative.startswith("tests/") and relative.endswith((".test.js", ".test.mjs"))
                and relative != "tests/previewGeometryWire.test.js"):
            continue
        return False
    return bool(files)


def selector_checks_only(repository: Path, base: str, head: str, files: list[str]) -> bool:
    selector = "scripts/ci/select-module-gate.py"
    change = "scripts/test/changed-gate.py"
    # Combined image and module/change maintenance runs the full selector suite.
    # Pure image maintenance retains its dedicated scope.
    images = {"scripts/ci/select-image-services.py", "scripts/ci/select-image-services_test.py"}
    if selector in files or change in files:
        files = [path for path in files if path not in images]
    controls = {selector, "scripts/ci/select-module-gate_test.py", change, "scripts/test/changed-gate_test.py"}
    # Changes to Online registration itself retain its complete suite.
    controls.update(path for path in REGISTRATION_ONLY_FILES if path.startswith("scripts/ci/"))
    changed = set(files) - {"docs/spec/testing/CI与交付规范.md"}
    if "Makefile" in changed:
        # Only the dedicated permission invocations can change here. Execution
        # runs the parent and all affected suites; Platform validates the plan.
        if not changed <= controls | {"Makefile"}:
            return False
        targets = scoped_make_changes(repository, base, head)
        if not targets or not all(re.fullmatch(r"test-raster-[a-z0-9-]+-preparation", t) for t in targets):
            return False
        source = (repository / "Makefile").read_text()
        roots = re.findall(r"(?m)^test-execution-online-ci-runner:([^\n]*)", source)
        required = targets | {"test-raster-focal-neighborhood-preparation"}
        if len(roots) != 1 or not required <= set(roots[0].partition("#")[0].split()):
            return False
        controls.add("Makefile")
    workflow = ".github/workflows/platform-ci.yml"
    frontend = "scripts/ci/check-frontend-ci-registration.py"
    controls.update({workflow, frontend, "scripts/ci/check-frontend-ci-registration_test.py"})
    if not changed or not changed <= controls:
        return False
    if not changed.intersection({selector, change, workflow, frontend}):
        return True
    module = runpy.run_path(str(Path(__file__).parents[1] / "ci/select-module-gate.py"))
    if workflow in changed:
        # The changed-gate suite exercises the actual shell cases and failure
        # propagation. Do not mask preflight, conditions, environment or other jobs.
        before, after = module["workflow_snapshots"](repository, base, head, workflow)
        for snapshot in (before, after):
            steps = (snapshot or {}).get("jobs", {}).get("platform-consistency", {}).get("steps", [])
            gates = [step for step in steps if step.get("id") == "selector-gate"]
            if len(gates) != 1 or not gates[0].pop("run", ""):
                return False
        if before != after:
            return False

        if change in changed:
            # Permit the matching suite dispatch only. Keep the decision to
            # enter selector scope, shared functions and every other output.
            def outside_suite(revision: str) -> str | None:
                import ast

                try:
                    tree = ast.parse(module["_selector_source"](repository, revision, change))
                except (SyntaxError, subprocess.CalledProcessError):
                    return None
                scopes = [node for node in tree.body
                          if isinstance(node, ast.FunctionDef) and node.name == "select_platform_scope"]
                if len(scopes) != 1:
                    return None
                blocks = [node for node in ast.walk(scopes[0]) if isinstance(node, ast.If)
                          and ast.unparse(node.test) == "platform_checks == 'selector'"]
                if len(blocks) != 1 or blocks[0].orelse:
                    return None
                # Only local suite selection may differ. Preserve the output write.
                body = blocks[0].body
                if not ast.unparse(body[-1]).startswith("output.write(f'selector_suite="):
                    return None
                for stmt in body[:-1]:
                    for node in ast.walk(stmt):
                        if isinstance(node, ast.stmt) and not isinstance(node, (ast.Assign, ast.If)):
                            return None
                        if isinstance(node, ast.Assign) and any(not isinstance(t, ast.Name) for t in node.targets):
                            return None
                        if isinstance(node, ast.Call) and ast.unparse(node.func) not in {
                            "set", "len", "next", "iter", "controls.intersection", "tests.keys",
                        }:
                            return None
                blocks[0].body = body[-1:]
                return ast.dump(tree)

            # Only immutable Git revisions may enter the source cache.
            head = subprocess.check_output(["git", "rev-parse", "--verify", "--end-of-options",
                                            f"{head}^{{commit}}"], cwd=repository, text=True).strip()
            original = outside_suite(module["merge_base"](repository, base, head))
            if original is not None and original == outside_suite(head):
                changed.remove(change)
    # Registration runs inside Platform consistency only if the matrix inputs
    # are unchanged. Changes to evidence lookup still run its own tests.
    return all(module["scoped_selector_unchanged"](repository, base, head, path, consumer=consumer)
               for path, consumer in ((selector, "frontend"), (change, "selector-suite"),
                                      (frontend, "frontend")) if path in changed)


def select_platform_scope(repository: Path, environment: dict[str, str]) -> None:
    source = "engines/geopython-workflow/operators/raster_compute.py"
    cases = "engines/geopython-workflow/test_raster_compute.py"
    contract = "docs/spec/workflow/栅格算子契约.md"
    iceberg_doc = "docs/plan/Iceberg接入验收清单.md"

    # Multiple contract families inspect the same two revisions. Never mutate
    # parsed nodes shared by those comparisons or retain them across selections.
    @lru_cache(maxsize=4)
    def raster_tree(revision: str, path: str):
        import ast
        return ast.parse(subprocess.check_output(["git", "show", f"{revision}:{path}"], cwd=repository))

    def raster_body_only(changed: set[str], functions: set[str], helpers: set[str], *, grid: bool = False) -> bool:
        import ast

        if source not in changed:
            return False

        def shared_code(revision: str, path: str) -> str:
            from copy import copy
            tree = copy(raster_tree(revision, path))
            shared = []
            names = set()
            for node in tree.body:
                if (grid and path == source and isinstance(node, ast.Assign)
                        and len(node.targets) == 1 and isinstance(node.targets[0], ast.Name)
                        and node.targets[0].id == "_BAND_TILE_OPTIONS"
                        and isinstance(node.value, ast.Tuple)
                        and all(isinstance(v, ast.Constant) and isinstance(v.value, str) for v in node.value.elts)):
                    if "_BAND_TILE_OPTIONS" in names:
                        raise ValueError("duplicate raster tile options")
                    names.add("_BAND_TILE_OPTIONS")
                    continue
                if isinstance(node, ast.FunctionDef):
                    # The whole test module runs. Imported fixtures and helpers stay in the comparison.
                    if path == cases and node.name.startswith("test_") and not any(
                        isinstance(ref, ast.Attribute) and ref.attr == "fixture" for ref in ast.walk(node)
                    ):
                        continue
                    if path == source and node.name in functions | helpers:
                        if node.name in names or node.decorator_list:
                            raise ValueError("ambiguous raster implementation")
                        names.add(node.name)
                        if node.name in helpers:
                            continue
                        # Keep the public signature and operator registration in the comparison.
                        node = copy(node)
                        node.body = []
                shared.append(node)
            tree.body = shared
            # Grid helpers are shared. Keep the unfiltered GDAL suite for every caller.
            if path == source and (not functions <= names or (not grid and any(
                isinstance(ref, ast.Name) and ref.id in helpers for ref in ast.walk(tree)
            ))):
                raise ValueError("missing raster function or shared helper")
            return ast.dump(tree)

        try:
            return all(shared_code(base, path) == shared_code(head, path)
                       for path in (source, cases) if path in changed)
        except (SyntaxError, ValueError):
            return False

    def modified_only() -> bool:
        return not subprocess.check_output(
            ["git", "diff", "--summary", "--no-renames", base, head], cwd=repository)

    def knowledge_search_only(changed: set[str]) -> bool:
        # The independent Knowledge PostgreSQL job exercises search and revocation.
        # Swagger imports main and flow, so retain all import-time code and signatures.
        import ast

        flow = "knowledge/backend/flow.py"
        if (flow not in changed or not changed <= {
            flow, "knowledge/backend/tests/test_backend.py", "docs/plan/Knowledge知识库接入.md",
        } or not all(row.startswith(":100644 100644 ") for row in git_paths(
            repository, ["diff", "--raw", "--no-renames", "-z", base, head, "--"])[::2])):
            return False

        def contract(revision: str) -> str:
            tree = ast.parse(subprocess.check_output(["git", "show", f"{revision}:{flow}"], cwd=repository))
            owner, = (node for node in tree.body if isinstance(node, ast.ClassDef) and node.name == "Knowledge")
            search, = (node for node in owner.body if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef))
                       and node.name == "search")
            if not isinstance(search, ast.AsyncFunctionDef):
                raise ValueError("expected async Knowledge search")
            if search.decorator_list or any(isinstance(n, (ast.Yield, ast.YieldFrom)) for n in ast.walk(search)):
                raise ValueError("ambiguous Knowledge search")
            search.body = []
            return ast.dump(tree)

        try:
            return contract(base) == contract(head)
        except (SyntaxError, ValueError):
            return False

    def knowledge_backend_only(changed: set[str]) -> bool:
        """Keep private Knowledge backend changes out of the full platform matrix."""
        return bool(changed) and all(path.startswith("knowledge/backend/") for path in changed)

    def iam_database_options_only(changed: set[str]) -> bool:
        release = ".github/workflows/release-and-t2-gates.yml"
        if (release not in changed or not changed <= {release, "docs/spec/testing/CI与交付规范.md"}
                or not modified_only()):
            return False
        selector = runpy.run_path(str(Path(__file__).parents[1] / "ci/select-module-gate.py"))
        before, after = selector["workflow_snapshots"](repository, base, head, release)
        options = []
        for snapshot in (before, after):
            job = (snapshot or {}).get("jobs", {}).get("system-iam-postgres-verification", {})
            option = job.get("services", {}).get("postgres", {}).pop("options", None)
            if not isinstance(option, str) or not option:
                return False
            options.append(option)
        return before == after and options[0] != options[1]

    def online_contracts(changed: set[str]) -> str:
        if source in changed and changed <= {source, cases} and modified_only() and raster_body_only(
            changed, {"raster_info", "raster_clip", "raster_mosaic", "raster_align",
                      "raster_stack", "raster_select_bands", "raster_update"},
            {"_warp_dataset", "_warp", "_raster_extent", "_clip_outside", "_mosaic_masked_source",
             "_numeric_output", "_copy_data_bands", "_align_tile_options", "_band_copy_tile_options"}, grid=True,
        ):
            return "raster-grid"
        # The two length methods share one operator. The topological order
        # also feeds basins, catchments and streams, so it must compare equal.
        if source in changed and changed <= {source, cases} and modified_only():
            if raster_body_only(changed, {"_d8_flow_length", "_d8_upstream_flow_length"}, set()):
                return "d8-length"
            if raster_body_only(changed, {"_d8_weighted_accumulation"}, set()):
                return "d8-weighted"
            if raster_body_only(changed, {"_d8_drainage_basins"}, set()):
                return "d8-basins"
        # Sieve and region grouping share component labels. Both boundary
        # cleaning rounds consume the same expansion. Keep the full GDAL job.
        if source in changed and changed <= {source, cases} and modified_only() and raster_body_only(
            changed, {"raster_sieve", "raster_region_group", "raster_boundary_clean",
                      "_classification_components", "_sieve_donors", "_boundary_clean_round"},
            {"_boundary_expand"},
        ):
            return "raster-classification"
        if raster_fixture_only(repository, base, head, files):
            return "raster-fixture"
        if redis_browser_only(repository, base, head, files):
            return "redis"
        fixture = "system/backend/cmd/online-test-fixture/main.go"
        iceberg = {fixture, "scripts/test/iceberg-table-read-online.py", "scripts/test/iceberg-table-read-online_test.py"}
        raster = changed & {source, cases}
        if not changed <= iceberg | raster | {iceberg_doc} or not changed & (iceberg | raster):
            return ""
        if not modified_only() or (iceberg_doc in changed and not changed & iceberg):
            return ""
        if raster and not raster_body_only(raster, {"_focal_moments"}, {"_focal_kernel_sum"}):
            return ""
        if fixture in changed:
            # Accept only literal permission lists with one consumer per role.
            # Compare all other bytes, including account binding and lifecycle.
            snapshots = []
            for revision in (base, head):
                code = subprocess.check_output(["git", "show", f"{revision}:{fixture}"], cwd=repository)
                for name in (b"icebergApplicantPermissions", b"icebergReviewerPermissions"):
                    declaration = rb'(?m)^var ' + name + rb' = \[\]string\{\n(?:\s*"[a-z0-9_.]+",)+\n\}$'
                    code, count = re.subn(declaration, name, code)
                    if count != 1 or code.count(name) != 2:
                        return ""
                snapshots.append(code)
            if snapshots[0] != snapshots[1]:
                return ""
        if iceberg_doc in changed:
            validate_documentation(repository, base, [iceberg_doc])
        if not raster:
            return "iceberg"
        return "both" if changed & iceberg else "focal"

    head = environment["ADDP_CI_HEAD"]
    base = ci_change_base(repository, environment)
    files: list[str] = []
    scope = "full"
    platform_checks = "full"
    if base:
        base = subprocess.check_output(["git", "merge-base", base, head], cwd=repository, text=True).strip()
        files = changed_files_between(repository, base, head)
        if documentation_only(files) and not requires_platform_review(repository, files):
            scope = "documentation"
            platform_checks = "documentation"
        elif (build_registration_only(files) or standalone_package_only(repository, files, base, head)
              or oceanbase_runner_only(repository, files, base, head)
              or oceanbase_cluster_gate_only(repository, files, base, head)):
            platform_checks = "build-registration"
        elif book_only(files):
            scope = "documentation"
            platform_checks = "book"
        else:
            subprocess.run(["git", "diff", "--check", f"{base}...{head}"], cwd=repository, check=True)
            # The workspace, owner, runtime and integration gates select independently.
            # Match a single reviewed area including both sides of renames.
            registry = {
                "system/backend/internal/api/module_registry_handler.go",
                "system/backend/internal/api/module_registry_handler_test.go",
                "system/backend/internal/middleware/logger.go",
                "system/backend/internal/middleware/logger_test.go",
                "system/backend/internal/repository/module_declaration_postgres_test.go",
                "system/backend/internal/service/module_registry_configuration_test.go",
                "system/backend/internal/service/module_registry_watch.go",
                "system/backend/internal/service/module_registry_watch_test.go",
                "system/backend/internal/repository/module_registry_repository.go",
                "system/backend/internal/service/module_registry_service.go",
                "system/backend/internal/service/module_registry_observation_test.go",
                "system/backend/internal/repository/engine_address_mysql_test.go",
                "system/backend/internal/repository/engine_capabilities_postgres_test.go",
                "system/backend/internal/repository/engine_repository.go",
                "system/backend/internal/service/engine_service.go",
                "system/backend/internal/service/health_checker_test.go",
            }
            registry_docs = {
                "docs/concepts/modules/Gateway注册与路由.md",
                "docs/spec/addp模块服务运行日志规范.md",
                "system/CLAUDE.md",
            }
            transfer_progress = {
                "common/execution/events.go", "common/execution/events_test.go",
                "transfer/backend/internal/service/execution_service.go",
                "transfer/backend/internal/service/execution_service_test.go",
            }
            queue = {
                "orchestrator/backend/internal/service/execution_advance.go",
                "orchestrator/backend/internal/service/execution_ownership.go",
                "orchestrator/backend/internal/service/execution_supervisor.go",
                "orchestrator/backend/internal/service/execution_reliability_test.go",
            }
            pool = {
                "common/engine/plugin/pool_manager.go",
                "common/engine/plugin/pool_manager_test.go",
            }
            gateway = {
                "gateway/internal/module_discovery.go",
                "gateway/internal/module_renewal_test.go",
                "gateway/internal/proxy/proxy.go",
            }
            curvature = []
            if files and all("curvature" in path and path.startswith((
                "business/scripts/online-raster-", "engines/geopython-workflow/test_online_",
            )) for path in files):
                online = runpy.run_path(str(Path(__file__).parents[1] / "ci/check-online-ci-registration.py"))
                curvature = online["curvature_targets"](files)
            changed = set(files)
            if changed & registry and changed <= registry | registry_docs:
                if changed & registry_docs:
                    validate_documentation(repository, base, sorted(changed & registry_docs))
                platform_checks = "system"
            elif knowledge_search_only(changed):
                if docs := [path for path in files if path.endswith(".md")]:
                    validate_documentation(repository, base, docs)
                platform_checks = "preflight"
            elif knowledge_backend_only(changed):
                platform_checks = "knowledge-backend"
            elif changed == {"engines/spark-workflow/spark_dependencies.py"}:
                # Connector loading is exercised by Spark workflow and its real
                # storage integrations. Keep all independent selectors enabled.
                platform_checks = "preflight"
            elif changed and changed <= transfer_progress:
                platform_checks = "transfer"
            elif changed and changed <= queue:
                platform_checks = "orchestrator"
            elif changed and changed <= pool:
                # Keep workspace, image, and database selection independent.
                platform_checks = "common-pool"
            elif changed and changed <= gateway:
                platform_checks = "gateway"
            elif (source in changed and changed <= {source, cases, contract} and modified_only()
                  and raster_body_only(changed, {"raster_histogram"}, {"_histogram_edges"})):
                if contract in changed:
                    validate_documentation(repository, base, [contract])
                platform_checks = "raster-histogram"
            elif suite := online_contracts(changed):
                platform_checks = "online-contracts"
            elif curvature:
                platform_checks = "raster-curvature"
            elif environment["ADDP_CI_EVENT"] == "pull_request" and external_table_format_only(files):
                platform_checks = "external-format"
            elif files and all(
                path.endswith("_test.go") and path.rpartition("/")[0] in {
                    "common/client", "common/execution", "common/engine/plugin", "system/backend/internal/api",
                } for path in files
            ):
                # Keep scope=full for Go workspace and the independent product selectors.
                platform_checks = "preflight"
            elif iam_database_options_only(changed):
                if docs := [path for path in files if path.endswith(".md")]:
                    validate_documentation(repository, base, docs)
                platform_checks = "selector"
            elif selector_checks_only(repository, base, head, files):
                platform_checks = "selector"
            elif (files and all(path.startswith("scripts/") for path in files)
                  and Path(__file__).with_name("platform_test_scope.py").is_file()
                  and runpy.run_path(str(Path(__file__).with_name("platform_test_scope.py")))["plan"](
                      repository, files, base, head)):
                if any(path.endswith(".md") for path in files):
                    validate_documentation(repository, base, files)
                platform_checks = "test-files"
            elif (files and all(path.startswith("manager/frontend/e2e/") for path in files)
                  and any(path.endswith("-support.js") for path in files)):
                selector = runpy.run_path(str(Path(__file__).parents[1] / "ci/select-module-gate.py"))
                if not selector["console_frontend_inputs"](repository, base, head, files):
                    platform_checks = "frontend"
            elif (files and environment["ADDP_CI_EVENT"] in {"pull_request", "push"}
                  and all(re.fullmatch(r"common-frontend/(basic|chart|map|graph)/tests/[A-Za-z0-9_-]+\.test\.mjs", path)
                          for path in files)
                  and all(row.startswith(":100644 100644 ") for row in git_paths(
                      repository, ["diff", "--raw", "--no-renames", "-z", base, head, "--"])[::2])):
                # These direct test files run in test-common-frontend. Subdirectories
                # include cross-module browser fixtures and retain the full gate.
                platform_checks = "frontend"
            elif frontend_platform_only(files):
                platform_checks = "frontend"
    else:
        subprocess.run(["git", "show", "--check", "--format=", head], cwd=repository, check=True)

    def redis_readiness_only() -> bool:
        # The format test compiles Common with GOWORK=off. Other packages'
        # tests are not linked, but builtin tests and all transitive imports are.
        redis = {"common/modulelifecycle/redis.go", "common/modulelifecycle/redis_test.go",
                 "common/modulelifecycle/redis_batch_test.go"}
        docs = {"docs/spec/api/健康与平台控制面.md", "scripts/infra/docs/指标中心与来源.md"}
        if not redis.intersection(files) or not set(files) <= redis | docs:
            return False
        changes = git_paths(repository, ["diff", "--raw", "--no-renames", "-z", base, head, "--"])
        if sorted(changes[1::2]) != sorted(files):
            return False
        for row, path in zip(changes[::2], changes[1::2]):
            if not (row.startswith(":100644 100644 ") or
                    path.endswith("_test.go") and row.startswith(":000000 100644 ")):
                return False
        imports = subprocess.run(
            ["git", "grep", "-zlF", "github.com/addp/common/modulelifecycle", base, head, "--", "common/*.go"],
            cwd=repository, capture_output=True, text=True, check=False)
        if imports.returncode == 1:
            return True
        return imports.returncode == 0 and bool(imports.stdout) and all(
            path.endswith("_test.go") and not path.partition(":")[2].startswith("common/format/builtin/")
            for path in imports.stdout.split("\0") if path)

    def format_workflow_unchanged() -> bool:
        # Only the history preparation validated by build registration is
        # independent of the Go toolchain and the format command.
        selector = runpy.run_path(str(Path(__file__).parents[1] / "ci/select-module-gate.py"))
        before, after = selector["workflow_snapshots"](repository, base, head, ".github/workflows/platform-ci.yml")
        for workflow in (before, after):
            job = (workflow or {}).get("jobs", {}).get("platform-consistency", {})
            steps = job.get("steps", [])
            gates = [s for s in steps if s.get("id") == "platform-gate"]
            if len(gates) != 1:
                return False
            gates[0].get("env", {}).pop("GIT_ALTERNATE_OBJECT_DIRECTORIES", None)
            job["steps"] = [s for i, s in enumerate(steps) if not (
                s.get("id") == "platform-sources" or
                (i > 0 and s.get("uses", "").startswith("actions/checkout@")
                 and s.get("with", {}).get("fetch-depth") == "0"))]
        return before == after

    def platform_online_targets(files: list[str]) -> list[str]:
        # Only narrow the Online part of the full platform gate. Never turn a
        # changed filename into a Make argument. Empty output means full coverage.
        # Keep the complete System fixture, dispatcher, registration and public
        # origin checks. Develop also shares execution submission with raster workflows.
        service = (r"service/backend/internal/(?:service/(?:periodic|registered_service_service)"
                   r"|repository/registered_service_repository)(?:_test)?\.go")
        grants = r"system/backend/internal/(?:engineaccess/[a-z0-9_]+|service/table_write_target(?:_test)?)\.go"
        query = (r"develop/backend/internal/(?:api/query_handler"
                 r"|service/(?:federated_query_service|query_preflight_service))(?:_test)?\.go")
        execution_handler = "develop/backend/internal/api/execution_handler.go"
        for owner, related in (
            (query, (
                re.escape(execution_handler),
                r"develop/backend/internal/api/federated_sample_query_test\.go",
                r"develop/backend/docs/(?:docs\.go|swagger\.json|swagger\.yaml)",
                r"develop/backend/i18n/locales/(?:en|zh-cn)\.toml",
                r"develop/frontend/(?:src/views/QueryEditor\.vue|e2e/query-workbench\.spec\.mjs)",
                r"develop/CLAUDE\.md",
            )),
            (service, (
                r"scripts/test/module-platform-deployment\.sh",
                r"service/backend/cmd/app/main\.go",
                r"service/backend/internal/models/runtime_policy\.go",
                r"service/backend/internal/repository/(?:database\.go|prepare\.go|tables\.mysql\.sql)",
                r"service/docs/(?:tables/registered_service_layers表|数据库架构)\.md",
            )),
            (grants, (
                r"system/backend/(?:internal/api/router\.go|docs/(?:docs\.go|swagger\.json|swagger\.yaml))",
                r"system/backend/internal/migration/(?:catalog_node_scopes_postgres|catalog|runner_postgres)_test\.go",
                r"system/backend/internal/migration/sql/[0-9]+_table_creator_grants\.up\.sql",
                r"system/frontend/e2e/engine-data-authorization\.e2e\.js",
                r"system/frontend/src/components/engines/EngineSourceGrants\.vue",
                r"system/frontend/src/i18n/(?:en|zh-cn)\.json",
                r"system/docs/IAM数据模型与迁移规范\.md",
                r"docs/spec/authorization/(?:目录责任与来源权限|直接授权与业务交接)\.md",
            )),
        ):
            if (any(re.fullmatch(owner, path) for path in files)
                    and all(any(re.fullmatch(pattern, path) for pattern in (owner, *related)) for path in files)):
                # Reject deletes, renames, symlinks and mode changes.
                changes = git_paths(repository, ["diff", "--raw", "--no-renames", "-z", f"{base}...{head}", "--"])
                if (sorted(changes[1::2]) == sorted(files)
                        and all(re.fullmatch(r":(?:000000|100644) 100644 [0-9a-f]+ [0-9a-f]+ [AM]", entry)
                                for entry in changes[::2])):
                    if owner != query:
                        return ["test-online-core-runner"]
                    # The full preflight already ran changed-gate. Keep the execution
                    # goal explicit so its Go parent covers the raster subtests once.
                    targets = [
                        "test-online-registration-unit", "test-online-dispatcher-unit",
                        "test-online-go-fixture-unit", "test-execution-online-ci-runner",
                        "test-security-online-runner", "test-online-shared-unit",
                        "test-iceberg-online-runner", "test-notebook-storage-online-runner",
                        "test-opengauss-online-runner", "test-execution-retention-online-runner",
                        "test-execution-events-pagination-runner", "test-sql-pool-online-runner",
                        "test-starrocks-online-runner", "test-common-gaussdb-unit",
                        "test-highgo-online-runner", "test-pg-authorization-online-runner",
                        "test-transfer-online-runner", "test-elasticsearch-online-runner",
                        "test-orchestrator-online-runner", "test-hdfs-online-runner",
                    ]
                    if execution_handler in files:
                        targets.extend([
                            "test-workflow-runtime-health-online-runner", "test-vector-pmtiles-online-runner",
                            "test-vector-topology-online-runner", "test-raster-workflow-online-runner",
                        ])
                    return targets
                return []
        controls = set(files) - {"docs/spec/testing/CI与交付规范.md"}
        # The Online registration reads both selectors. Its dispatcher is the
        # other direct gate. None of the three product fixtures reads these files.
        # Check the original paths before reducing Make or test-plan inputs.
        if controls and controls <= {
            "scripts/ci/select-module-gate.py", "scripts/ci/select-module-gate_test.py",
            "scripts/test/changed-gate.py", "scripts/test/changed-gate_test.py",
        }:
            return ["test-online-registration-unit", "test-online-dispatcher-unit"]
        registration = "scripts/ci/check-online-ci-registration.py"
        identity = {"scripts/test/pinned_identity.py", "scripts/test/infra-object-storage-online_test.py"}
        extra = []
        if "Makefile" in controls:
            changes = scoped_make_changes(repository, base, head)
            if changes == {"test-platform-checks"}:
                # A platform recipe can also change the Online invocation.
                # Ignore only relocation of the two independent schema guards.
                guards = b"\t@$(MAKE) test-execution-fixtures\n\t@$(MAKE) test-projection-store-ownership\n"
                old, new = (subprocess.check_output(["git", "show", f"{rev}:Makefile"], cwd=repository)
                            for rev in (base, head))
                if old.count(guards) != 1 or new.count(guards) != 1 or old.replace(guards, b"") != new.replace(guards, b""):
                    return []
            else:
                extra = ["test-raster-online-runner", "test-vector-topology-online-runner"]
                if changes != {*extra, "test-raster-contour-fixture-unit"}:
                    return []
            controls.remove("Makefile")
        elif "scripts/test/platform_test_scope.py" in controls:
            # Test-plan maintenance often includes the isolated tests it owns.
            # Keep the full platform gate and add their original Online owners.
            scope_rules = runpy.run_path(str(Path(__file__).with_name("platform_test_scope.py")))
            manager_tests = (*scope_rules["MANAGER_TABLE_TESTS"], "scripts/test/online-manager-nfs-fixture_test.py")
            owners = {**scope_rules["ONLINE_OWNERS"], **dict.fromkeys(manager_tests, "test-manager-online-runner")}
            if isolated := controls & owners.keys():
                if not modified_only():
                    return []
                extra = sorted({owners[path] for path in isolated})
                controls -= isolated
        if not (controls or extra) or not controls <= {
            ".github/workflows/platform-ci.yml",
            # Review and topology run unconditionally in the full gate.
            *identity,
            "scripts/test/prepare-platform-sources.py", "scripts/test/platform_test_scope.py",
            "scripts/ci/select-module-gate.py", "scripts/ci/select-module-gate_test.py",
            "scripts/test/redis-core-http-online_test.py",
            "scripts/ci/select-image-services.py", "scripts/ci/select-image-services_test.py",
            "scripts/test/changed-gate.py", "scripts/test/changed-gate_test.py",
            "scripts/ci/check-build-registration.py", "scripts/ci/check-build-registration_test.py",
            registration, "scripts/ci/check-online-ci-registration_test.py",
        }:
            return []
        # These checks are owned by Platform, not the independent Execution job.
        targets = [
            "test-online-registration-unit", "test-online-dispatcher-unit",
            "test-redis-core-online-runner", "test-notebook-storage-online-runner",
            "test-workflow-runtime-health-online-runner",
        ]
        if controls & identity:
            targets.append("test-infra-object-online-runner")
        if registration in controls:
            # Direct imports of the registration module. HTTP and Trace already
            # run through test-dev-lifecycle in the same Make invocation.
            targets.extend([
                "test-execution-retention-online-runner", "test-execution-events-pagination-runner",
                "test-catalog-browser-local-runner", "test-sql-pool-online-runner",
                "test-highgo-online-runner", "test-raster-image-export-online-runner",
                "test-manager-sgm-local-runner", "test-quality-online-runner",
            ])
        return targets + extra

    with Path(environment["GITHUB_OUTPUT"]).open("a", encoding="utf-8") as output:
        output.write(f"scope={scope}\nbase={base}\nplatform_checks={platform_checks}\n")
        if environment.get("ADDP_CI_PLATFORM_SWAGGER_TARGETS") == "true":
            swagger_targets = platform_swagger_targets(files, platform_checks, environment["ADDP_CI_EVENT"], base)
            output.write(f"swagger_targets={' '.join(swagger_targets)}\n")
            prepare_targets = platform_prepare_targets(files, platform_checks, environment["ADDP_CI_EVENT"], base)
            output.write(f"platform_prepare_targets={' '.join(prepare_targets)}\n")
        # The selector has the same checkout and merge base as Platform consistency.
        # Keep books and documentation with extra Make targets on the dedicated runner.
        if (platform_checks == "documentation" and environment.get("GITHUB_JOB") == "platform-build-scope"
                and environment["ADDP_CI_EVENT"] in {"pull_request", "push"}
                and all(path.endswith(".md") and path not in DOCUMENTATION_GATES for path in files)):
            validate_documentation(repository, base, files)
            output.write("documentation_checked=true\n")
        if platform_checks == "documentation" and GEOPYTHON_CATALOGUE in reviewed_module_docs(files):
            output.write("geopython_suite=operator-metadata\n")
        # Keep the full gate unless the independent image-only check also agrees.
        image = "scripts/ci/select-image-services.py"
        if (base and platform_checks == "full" and image in files
                and set(files) <= {image, "scripts/ci/select-image-services_test.py", "docs/spec/testing/CI与交付规范.md"}
                and not subprocess.check_output(["git", "diff", "--summary", "--no-renames", base, head, "--", image],
                                                cwd=repository)):
            selector = runpy.run_path(str(Path(__file__).parents[1] / "ci/select-module-gate.py"))
            if selector["scoped_selector_unchanged"](repository, base, head, image):
                output.write("selector_suite=image-evidence\n")
        if (base and platform_checks == "full" and files
                and environment["ADDP_CI_EVENT"] in {"pull_request", "push"}
                and (redis_readiness_only() or all(
                    path.startswith(("scripts/ci/", "scripts/test/", "docs/plan/", "docs/spec/testing/"))
                        or (path == ".github/workflows/platform-ci.yml" and format_workflow_unchanged())
                        or re.fullmatch(r"(?!common/)[a-z][a-z0-9-]*/backend/.+\.go", path)
                    for path in files))):
            output.write("format_docs=unaffected\n")
        if base and platform_checks == "full" and (targets := platform_online_targets(files)):
            output.write(f"online_targets={' '.join(targets)}\n")
        if platform_checks == "selector":
            controls = set(files) - {"docs/spec/testing/CI与交付规范.md"}
            module = "scripts/ci/select-module-gate.py"
            change = "scripts/test/changed-gate.py"
            tests = {"scripts/ci/select-module-gate_test.py": "module-test",
                     "scripts/test/changed-gate_test.py": "change-test"}
            frontend = {"scripts/ci/check-frontend-ci-registration.py",
                        "scripts/ci/check-frontend-ci-registration_test.py"}
            suite = "all"
            if controls == {".github/workflows/release-and-t2-gates.yml"}:
                suite = "iam-service"
            elif controls and controls <= tests.keys():
                suite = tests[next(iter(controls))] if len(controls) == 1 else "selector-tests"
            elif controls and controls <= {"scripts/ci/check-online-ci-registration.py",
                                           "scripts/ci/check-online-ci-registration_test.py"}:
                # changed-gate imports the Online curvature selector.
                suite = "online"
            elif controls.intersection(frontend) and controls <= tests.keys() | frontend:
                # Only matrix-neutral edits reach this branch. Preflight still checks
                # all three selectors, including their registration consumers.
                suite = "frontend-registration"
            elif controls.intersection({module, change}) and controls <= tests.keys() | {module, change} | frontend:
                # Only changed-gate is imported by the T2 owner/plan fixtures.
                suite = "change-source" if change in controls else "module-source"
            output.write(f"selector_suite={suite}\n")
        if platform_checks == "online-contracts":
            output.write(f"online_suite={suite}\n")
        if platform_checks == "raster-curvature":
            output.write("curvature_targets=" + " ".join(curvature) + "\n")
        if platform_checks == "frontend":
            manager_labels = any(path.startswith("manager/frontend/src/i18n/") for path in files)
            output.write(f"manager_labels={str(manager_labels).lower()}\n")
    print(f"Platform consistency scope: {platform_checks}.")


def file_consumers(repository: Path, pattern: str, marker: str) -> set[str]:
    consumers = set()
    for relative_path in MODULE_GATE.git_files(repository, pattern):
        path = repository / relative_path
        # git ls-files still reports tracked paths deleted in the worktree. A
        # rename or removal must not make the changed gate try to read them.
        if not path.is_file():
            continue
        if marker in path.read_text(encoding="utf-8", errors="ignore"):
            consumers.add(relative_path.split("/", 1)[0])
    return consumers


FRONTEND_PRIVATE_STORAGE_INPUTS = (
    "asset/backend/internal/repository/",
    "graph/backend/internal/repository/",
    "meta/backend/internal/repository/",
    "service/backend/internal/repository/",
    "model/backend/internal/migration/",
    "quality/backend/internal/migration/",
)


def declared_gate_inputs(scripts: dict[str, str]) -> dict[str, tuple[str | None, list[str]]]:
    """Only these declarations affect module ownership, including non-service gates."""
    declarations = {}
    for script, content in scripts.items():
        compose = re.search(r"(?m)^# ADDP_T2_COMPOSE_FILE=(\S+)\s*$", content)
        inputs = re.search(r"(?m)^# ADDP_T2_INPUT_FILES=([^\n]+)$", content)
        if compose or inputs:
            declarations[script] = (compose[1] if compose else None, inputs[1].split() if inputs else [])
    return declarations


def affected_modules(
    repository: Path, files: list[str], *, frontend: bool = False, include_t2_inputs: bool = True,
    release_selection: bool = False, registry: MODULE_GATE.ModuleRegistry | None = None,
    release_inputs: dict | None = None,
) -> list[str]:
    reviewed = reviewed_module_docs(files)
    files = [path for path in files if path not in MODULE_DOCUMENTATION]
    if release_inputs is None:
        registry = registry or MODULE_GATE.ModuleRegistry(repository)
        registered = registry.modules
    else:
        registered = set(release_inputs["modules"])
    frontend_reads_backend_catalog = frontend and any(
        path.startswith("common/middleware/i18n/locales/") for path in files
    )
    if frontend:
        include_t2_inputs = False
        files = [
            path for path in files
            if path not in REGISTRATION_ONLY_FILES and path not in {
                ".github/workflows/online-t4-gates.yml",
                ".github/workflows/release-and-t2-gates.yml",
                "scripts/ci/check-t2-ci-registration_test.py",
                "model/backend/internal/service/platform_deployment_test.go",
            }
            # A backend go.mod dependency does not make its frontend a Go source consumer.
            and not (path.startswith("common/") and path.endswith(".go"))
            and not path.startswith((
                "common/engine/plugins/", "common/middleware/i18n/locales/",
                "transfer/backend/internal/capture/", *FRONTEND_PRIVATE_STORAGE_INPUTS,
            ))
        ]
    if any(
        path in GLOBAL_GATE_CONTROL_FILES
        or (path.startswith(GLOBAL_GATE_CONTROL_PATHS)
            and path not in SCOPED_CI_CONTROL_FILES and path not in REGISTRATION_ONLY_FILES)
        for path in files
    ):
        return sorted(registered)

    # Keep the original files for declared T2 consumers. These paths alone
    # do not select the entire backend group through directory ownership.
    owner_files = files
    if release_selection:
        owner_files = [path for path in files if not path.startswith("business/trino/")
                       and path not in {"security/CLAUDE.md", "transfer/CLAUDE.md", "workbench/CLAUDE.md"}
                       and not (path.startswith("manager/docs/") and path.endswith(".md"))]
    if reviewed:
        owner_files = [path for path in owner_files if path not in reviewed]
    affected = {
        path.split("/", 1)[0]
        for path in owner_files
        if path != ORCHESTRATOR_TEMPLATE_GUIDE and "/" in path and path.split("/", 1)[0] in registered
    }
    roots = {path.split("/", 1)[0] for path in files
             if path != ORCHESTRATOR_TEMPLATE_GUIDE and path not in reviewed and "/" in path}
    # The Develop workbench browser oracle reads the backend rejection catalog.
    if frontend_reads_backend_catalog:
        affected.add("develop")

    if any(path in {".node-version", "scripts/utils/node-runtime.sh"} for path in files):
        affected.update(file_consumers(repository, "*/frontend/package.json", ""))

    if "scripts/test/frontend-browser-gate.mjs" in files:
        affected.update(file_consumers(repository, "*/frontend/package.json", "frontend-browser-gate.mjs"))

    if {"scripts/build/build-images.sh", "scripts/build/push-images.sh"}.intersection(files):
        affected.update(file_consumers(repository, "*/frontend/tests/*", "scripts/build/"))

    if any(geopython_fixture_input(path) for path in files):
        affected.add("engines")

    # Owned disposable service definitions are gate inputs, regardless of their
    # filename. Resolve their owner from the gate declaration, not a DB list.
    separate_gate = "scripts/test/system-cleanup-gate.sh" if release_selection else None
    if include_t2_inputs:
        declarations = (release_inputs["declarations"] if release_inputs is not None
                        else declared_gate_inputs(registry.scripts))
        for script, (compose, inputs) in declarations.items():
            if script == separate_gate:
                continue  # Its own Release output reads the same declaration.
            if compose in files:
                affected.add(Path(script).name.split("-", 1)[0])
            if inputs and any(MODULE_GATE.gate_input_covers(inputs, path) for path in files):
                affected.add(Path(script).name.split("-", 1)[0])

    # Native preparation is consumed by the real GDAL owners, not only by
    # platform shell fixtures. Keep the existing module/CI selection shared.
    if any(path in {"scripts/dev/gdal-env.sh", "scripts/dev/gdal-arrow.py"} for path in files):
        affected.update({"engines", "manager"})
    if any(path in {"scripts/dev/geopython-workflow.sh", "scripts/dev/jupyter-env.sh"} for path in files):
        affected.add("engines")

    # Agent loads platform Skill bodies, references, and runtime configuration from skills/.
    if "skills" in roots:
        affected.add("agent")

    # Agent's component gate mounts the Manager and Portal login adapters. A
    # translation change in an unrelated module does not alter that contract.
    if any(
        path.split("/", 1)[0] in {"manager", "portal"}
        and path.split("/", 1)[-1] in {
            "frontend/src/views/Login.vue",
            "frontend/src/i18n/zh-cn.json",
        }
        for path in files
    ):
        affected.add("agent")

    # Agent model fixtures consume this owner definition, including its revision.
    if "ontology/backend/internal/platform/transfer.json" in files:
        affected.add("agent")

    # The Quality PostgreSQL gate includes Orchestrator's Quality-plan reference migration.
    if "orchestrator" in roots:
        affected.add("quality")

    # Console's preview permission gate mounts the real Manager iframe.
    if any(path.startswith("manager/frontend/") for path in files):
        affected.add("console")

    # Console's iframe browser gate mounts the real Service query editor.
    if any(path.startswith("service/frontend/") for path in files):
        affected.add("console")

    # Console consumes only the shared Develop route helpers and the online
    # browser contract. Other Develop views, task pages and private specs run
    # in their owner gate.
    if any(path in {
        "develop/frontend/src/utils/developTaskRoute.js",
        "develop/frontend/src/utils/executionDetailRouteState.js",
    } or path.startswith("develop/frontend/e2e/online/") for path in files):
        affected.add("console")

    # Console's execution result navigation mounts these Owner detail pages.
    if any(path.startswith(("transfer/frontend/", "quality/frontend/", "orchestrator/frontend/")) for path in files):
        affected.add("console")

    # Console's browser gate mounts Meta's production manual-scan dialog.
    if any(path.startswith("meta/frontend/") for path in files):
        affected.add("console")

    # Console's deterministic browser gate mounts the real Catalog coverage page.
    if any(path.startswith("catalog/frontend/") for path in files):
        affected.add("console")

    # Console's iframe browser gate mounts the real System module instance query.
    if any(path.startswith("system/frontend/") for path in files):
        affected.add("console")

    # Console's iframe browser gate mounts the real Monitor target management page.
    if any(path.startswith("monitor/frontend/") for path in files):
        affected.add("console")

    # Console's authorization refresh gate mounts real Security enrollment and policy forms.
    if any(path.startswith("security/frontend/") for path in files):
        affected.add("console")

    # Console's navigation gate mounts the real Graph ontology list and detail.
    if any(path.startswith("graph/frontend/") for path in files):
        affected.add("console")

    # Console's navigation gate mounts real Agent sessions and their page descriptors.
    if any(path.startswith("agent/frontend/") for path in files):
        affected.add("console")

    # Workbench's browser gate loads its delivery runtime through the Console Vite proxy.
    if any(path in {
        "console/frontend/vite.config.js",
        "console/frontend/src/config/portalConfig.js",
        "console/frontend/package.json",
        "console/frontend/package-lock.json",
    } for path in files):
        affected.add("workbench")

    for path in files:
        evaluation_match = re.fullmatch(r"evals/([a-z][a-z0-9-]*)-scenarios(?:/.*)?", path)
        if evaluation_match:
            affected.add(evaluation_match.group(1))
        if include_t2_inputs and path != separate_gate:
            for module in registered:
                if re.fullmatch(
                    rf"scripts/test/{re.escape(module)}-.+-gate\.sh",
                    path,
                ):
                    affected.add(module)

    # Importing Common does not compile its schema tests. Direct test runners
    # register the package above. Keep Common itself and all other inputs.
    if release_selection:
        common_files = [path for path in files if path.startswith("common/")]
        if common_files and all(re.fullmatch(r"common/schema/[^/]+_test\.go", path) for path in common_files):
            roots.remove("common")
    if "common" in roots:
        affected.add("common")
        # Git pathspec * in */go.mod already includes nested Go modules.
        affected.update(release_inputs["common_go"] if release_inputs is not None else
                        file_consumers(repository, "*/go.mod", "github.com/addp/common"))
    if "common-frontend" in roots:
        affected.update(
            file_consumers(
                repository,
                "*/frontend/*",
                "common-frontend",
            )
        )
    # Shared wire/configuration fixtures are consumed by both language gates.
    if any(path == "scripts/infra/init-minio.sh" or path.startswith("common/infra/objectstore/testdata/") for path in files):
        affected.add("common-python")
    if "common-python" in roots:
        affected.add("common-python")
        affected.update(
            file_consumers(repository, "*/backend/requirements*.txt", "common-python")
        )
        # Standalone runtimes install Common Python through their image/CI
        # editable-install, rather than a backend requirements file. Their
        # actual imports must also select the existing engines owner gates.
        affected.update(file_consumers(repository, "engines/*/*.py", "addp_common"))
    return sorted(affected & registered)


def plan_changed(repository: Path, files: list[str], *, report: bool = False) -> list:
    registry = MODULE_GATE.ModuleRegistry(repository)
    modules = affected_modules(repository, files, registry=registry)
    if report:
        print("Affected registered modules: " + (", ".join(modules) or "none"), flush=True)
    steps = [MODULE_GATE.platform_step(repository)]
    seen = {(steps[0].command, steps[0].cwd)}
    for module in modules:
        for step in MODULE_GATE.plan_module(repository, module, include_platform=False, registry=registry):
            identity = (step.command, step.cwd)
            if identity not in seen:
                steps.append(step)
                seen.add(identity)
    return steps


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser()
    parser.add_argument("--repository", type=Path, default=Path.cwd())
    parser.add_argument("--base-ref")
    parser.add_argument("--dry-run", action="store_true")
    ci = parser.add_mutually_exclusive_group()
    ci.add_argument("--runtime-paths", nargs=2, metavar=("BASE", "HEAD"))
    ci.add_argument("--runtime-jobs", action="store_true")
    ci.add_argument("--go-workspace", action="store_true")
    ci.add_argument("--platform-ci", action="store_true")
    ci.add_argument("--ci-pr-base", action="store_true")
    return parser.parse_args()


def main() -> int:
    args = parse_args()
    repository = args.repository.resolve()
    try:
        if args.runtime_paths:
            files = runtime_paths_between(repository, *args.runtime_paths)
            if os.environ.get("ADDP_CI_OUTPUT_KEY") == "connect":
                # Only the Connect path selector uses this output. Forced runs
                # never reach this branch. Keep all other matching paths.
                base, head = args.runtime_paths
                if "Makefile" in files:
                    changes = scoped_make_changes(repository, base, head)
                    if changes and not make_targets_read_changes(
                        repository, ("test-transfer-connect-management",), changes
                    ):
                        files.remove("Makefile")
                if "connect-cdc-authorization" in unchanged_platform_consumers(repository, base, head, files):
                    files.remove(".github/workflows/platform-ci.yml")
                if "scripts/test/changed-gate.py" in files:
                    selector = runpy.run_path(str(Path(__file__).parents[1] / "ci/select-module-gate.py"))
                    if selector["frontend_change_selector_unchanged"](repository, base, head):
                        files.remove("scripts/test/changed-gate.py")
                # Only the unforced Connect selector reads this list. A verified
                # full PR run covers every input in this exact merge.
                if (files and os.environ.get("ADDP_CI_EVENT") == "push"
                        and os.environ.get("GITHUB_REF") == "refs/heads/main"
                        and base == os.environ.get("ADDP_CI_BEFORE") and head == os.environ.get("ADDP_CI_HEAD")
                        and (source := os.environ.get("ADDP_CI_PR_connect"))):
                    message = f"Connect CDC authorization: reused successful same-tree PR job {source}"
                    print(message, file=sys.stderr)
                    if summary := os.environ.get("GITHUB_STEP_SUMMARY"):
                        with Path(summary).open("a") as stream:
                            print(f"- {message}", file=stream)
                    return 0
            elif not os.environ.get("ADDP_CI_OUTPUT_KEY") and "scripts/test/changed-gate.py" in files:
                # Production Owner uses the default output of the Platform path selector.
                selector = runpy.run_path(str(Path(__file__).parents[1] / "ci/select-module-gate.py"))
                if selector["scoped_selector_unchanged"](repository, *args.runtime_paths,
                                                        "scripts/test/changed-gate.py", consumer="platform-checks"):
                    files.remove("scripts/test/changed-gate.py")
            for path in files:
                print(path, end="\0")
            return 0
        if args.runtime_jobs:
            select_runtime_jobs(repository, dict(os.environ))
            return 0
        if args.go_workspace:
            select_go_workspace(repository, dict(os.environ))
            return 0
        if args.ci_pr_base:
            head = os.environ.get("ADDP_CI_HEAD", "")
            if not head:
                raise MODULE_GATE.ModuleGateError("ADDP_CI_HEAD is required")
            print(pull_request_base(repository, head, dict(os.environ)))
            return 0
        if args.platform_ci:
            select_platform_scope(repository, dict(os.environ))
            return 0
        files = changed_files(repository, args.base_ref)
        print("Changed files: " + (str(len(files)) if files else "none"), flush=True)
        if files and all(path.startswith("scripts/") for path in files):
            from platform_test_scope import run_local
            if run_local(repository, files, args, MODULE_GATE, validate_documentation, declared_gate_inputs):
                return 0
        if book_only(files):
            print("==> book T0: Git whitespace checks", flush=True)
            if not args.dry_run:
                validate_whitespace(repository, args.base_ref or "HEAD", files)
            if any(path.startswith(DATA_GOVERNANCE_BOOK_ROOT) for path in files):
                MODULE_GATE.run_steps([MODULE_GATE.Step("book T0", ("make", "test-book"), repository)], args.dry_run)
            return 0
        base_ref = args.base_ref or "HEAD"
        is_cluster_gate_only = oceanbase_cluster_gate_only(repository, files, base_ref, "HEAD")
        if oceanbase_runner_only(repository, files, base_ref) or is_cluster_gate_only:
            if not args.dry_run:
                validate_documentation(repository, base_ref, files)
            targets = ["test-python-ci-registration", "test-build-registration", OCEANBASE_CLUSTER]
            # The real three-node gate is dispatched by release-and-t2-gates.
            # Platform consistency only needs its registration and local
            # runner-contract checks, so it must not expand the full module plan.
            if not is_cluster_gate_only and (
                any(path.startswith("scripts/test/platform-oceanbase-local-vm") for path in files)
                or "Makefile" in files
                or OCEANBASE_VM in (repository / "Makefile").read_text()
            ):
                targets.append(OCEANBASE_VM)
            MODULE_GATE.run_steps([MODULE_GATE.Step("OceanBase T0", ("make", *targets), repository)], args.dry_run)
            return 0
        build = build_registration_only(files) or standalone_package_only(repository, files, args.base_ref or "HEAD")
        if build or (documentation_only(files) and not requires_platform_review(repository, files)):
            if not build or DEPLOYMENT_GUIDE in files:
                print("==> documentation T0", flush=True)
            if not args.dry_run:
                validate_documentation(repository, args.base_ref or "HEAD", files)
            steps = [MODULE_GATE.Step(f"{path} T0", ("make", DOCUMENTATION_GATES[path]), repository)
                     for path in files if path in DOCUMENTATION_GATES]
            if DEPLOYMENT_GUIDE in files and not build:
                # The offline release embeds the standalone manual from this guide.
                steps.append(MODULE_GATE.Step("release manual", (
                    sys.executable, "-m", "unittest",
                    "scripts.ci.check-build-registration_test.MonolithSiteTest.test_release_unpacked_commands_and_optional_extensions",
                ), repository))
            if build:
                steps.append(MODULE_GATE.Step("build registration", ("make", "test-build-registration"), repository))
            MODULE_GATE.run_steps(steps, args.dry_run)
            return 0
        if not args.dry_run:
            subprocess.run(["make", "check-node-runtime"], cwd=repository, check=True)
        MODULE_GATE.run_steps(plan_changed(repository, files, report=True), args.dry_run)
    except (MODULE_GATE.ModuleGateError, subprocess.CalledProcessError) as error:
        print(f"Changed gate failed: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
