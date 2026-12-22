"""Deterministic Platform checks for edits to reviewed, isolated inputs."""

import os
from pathlib import Path
import subprocess


K3S_WATCH = {"scripts/prod/k3s-lima-watch.py", "scripts/test/k3s-lima-watch_test.py", "scripts/prod/k3s-release.md"}
MODULE_TEST = "scripts/ci/select-module-gate_test.py"
MANAGER_TEST = "scripts/test/manager-postgres-gate_test.py"
# Keep the exact grouped unittest invocation from test-manager-online-runner.
MANAGER_TABLE_TESTS = tuple(f"scripts/test/manager-{fmt}-online_test.py"
                            for fmt in ("orc", "avro", "feather", "delimited"))
# Only isolated Python/shell owners. Shared test helpers, e.g. the HDFS
# container fixture imported by several other suites, stay on the full path.
ONLINE_TESTS = {
    "test-elasticsearch-online-runner": (
        "elasticsearch-consumer-flow-online", "online-hosted-elasticsearch-gate",
        "online-elasticsearch-consumer-fixture",
    ),
    "test-meta-scan-claim-online-runner": ("meta-scan-claim-online", "standard-document-storage-online"),
    "test-orchestrator-online-runner": (
        "orchestrator-execution-online", "orchestrator-execution-faults",
        "online-hosted-orchestrator-gate", "orchestrator-scheduled-file-online",
    ),
    "test-oceanbase-online-runner": ("online-oceanbase-consumer-fixture",),
    "test-tidb-online-runner": ("online-tidb-consumer-fixture", "tidb-node-read-online"),
}
ONLINE_OWNERS = {f"scripts/test/{name}_test.py": target
                 for target, names in ONLINE_TESTS.items() for name in names}


def plan(repository: Path, files: list[str], base: str, head: str | None = None) -> list[tuple[str, ...]]:
    """Return only fixed commands. An empty plan leaves the original gates intact."""
    paths = set(files)
    isolated = ONLINE_OWNERS.keys() | {MODULE_TEST, MANAGER_TEST, *MANAGER_TABLE_TESTS}
    if not paths or not (paths <= K3S_WATCH or paths <= isolated):
        return []
    if not base or subprocess.check_output(
        ["git", "diff", "--summary", "--no-renames", base, *([head] if head else []), "--"], cwd=repository,
    ):
        return []
    if not head and set(subprocess.check_output(
        ["git", "ls-files", "-z", "--", *files], cwd=repository, text=True,
    ).split("\0")) - {""} != paths:
        return []
    commands = [
        ("python3", "scripts/ci/check-python-ci-registration.py", "--repository", "."),
        ("bash", "-n", "scripts/build/build-images.sh"),
        ("python3", "scripts/ci/check-build-registration.py", "--repository", "."),
    ]
    if paths <= K3S_WATCH:
        commands.append(("make", "test-k3s-release"))
    if MODULE_TEST in paths:
        commands.extend([("python3", MODULE_TEST), ("make", "test-frontend-ci-registration")])
    if MANAGER_TEST in paths:
        commands.extend([("python3", MANAGER_TEST),
                         ("python3", "scripts/ci/check-t2-ci-registration.py", "--repository", ".")])
    targets = sorted({ONLINE_OWNERS[path] for path in paths & ONLINE_OWNERS.keys()})
    tables = paths.intersection(MANAGER_TABLE_TESTS)
    if tables or targets:
        syntax = ("test-manager-online-syntax",) if tables else ()
        commands.append(("make", "-j1", *syntax, "test-online-registration-unit", "test-online-dispatcher-unit", *targets))
    if tables:
        commands.append(("python3", "-m", "unittest", *MANAGER_TABLE_TESTS))
    return commands


def run_local(repository, files, args, gate, validate, declarations):
    commands = plan(repository, files, args.base_ref or "HEAD")
    if not commands:
        return False
    if not args.dry_run:
        validate(repository, args.base_ref or "HEAD", files)
    steps = [gate.Step("platform test T0", command, repository, excluded_environment=gate.GO_T1_EXCLUDED_ENVIRONMENT)
             for command in commands]
    # The local T2 plan must retain the same opt-ins as the module gate.
    registry = gate.ModuleRegistry(repository)
    for script, (_, inputs) in declarations(registry.scripts).items():
        if script in registry.gates and any(gate.gate_input_covers(inputs, path) for path in files):
            target = "test-" + Path(script).name.removesuffix("-gate.sh")
            steps.append(gate.Step("integration T2", ("make", target), repository,
                                   required_environment=gate.required_t2_environment(registry.scripts[script])))
    gate.run_steps(steps, args.dry_run)
    return True


if __name__ == "__main__":
    # Recompute from the immutable checkout, never execute commands from a job output.
    root = Path.cwd()
    base = os.environ["BASE_REF"]
    paths = subprocess.check_output(
        ["git", "diff", "--name-only", "--no-renames", "-z", base, "HEAD", "--"], text=True,
    ).split("\0")
    checks = plan(root, [path for path in paths if path], base, "HEAD")
    if not checks:
        raise SystemExit("Expected a nonempty, reviewed platform test plan")
    for command in checks:
        print("==>", *command, flush=True)
        subprocess.run(command, check=True)
