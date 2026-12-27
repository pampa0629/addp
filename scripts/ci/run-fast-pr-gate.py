#!/usr/bin/env python3
"""Run the short, deterministic PR feedback layer.

This workflow is advisory until the repository protection rule explicitly
includes its check. Deep Platform and Release/T2 workflows remain independent
and keep their own required checks and failure evidence.
"""

from __future__ import annotations

import argparse
import json
import os
import subprocess
import sys
import tempfile
from pathlib import Path


def changed_files(repository: Path, base: str, head: str) -> list[str]:
    output = subprocess.check_output(
        ["git", "diff", "--name-only", f"{base}...{head}"],
        cwd=repository,
        text=True,
    )
    return [line for line in output.splitlines() if line]


def run(command: list[str], repository: Path) -> None:
    print("$", " ".join(command), flush=True)
    subprocess.run(command, cwd=repository, check=True)


def run_selector_smoke(repository: Path, base: str, head: str) -> None:
    """Exercise the real platform selector without expanding any matrix jobs."""
    with tempfile.NamedTemporaryFile(prefix="addp-ci-selector-", delete=False) as output:
        output_path = output.name
    environment = os.environ.copy()
    environment.update(
        {
            "ADDP_CI_EVENT": "pull_request",
            "ADDP_CI_BASE": base,
            "ADDP_CI_PR_BASE": base,
            "ADDP_CI_HEAD": head,
            "GITHUB_OUTPUT": output_path,
        }
    )
    try:
        command = [
            "python3",
            "scripts/test/changed-gate.py",
            "--repository",
            str(repository),
            "--base-ref",
            base,
            "--dry-run",
            "--platform-ci",
        ]
        print("$", " ".join(command), flush=True)
        subprocess.run(command, cwd=repository, env=environment, check=True)
    finally:
        Path(output_path).unlink(missing_ok=True)


def run_fast_gate(repository: Path, base: str, head: str) -> dict[str, object]:
    files = changed_files(repository, base, head)
    run(["git", "diff", "--check", f"{base}...{head}"], repository)
    run(["python3", "scripts/ci/check-build-registration.py", "--repository", str(repository)], repository)
    run(["python3", "scripts/ci/check-frontend-ci-registration.py", "--repository", str(repository)], repository)
    run(["python3", "scripts/ci/check-t2-ci-registration.py", "--repository", str(repository)], repository)
    run_selector_smoke(repository, base, head)
    run(["python3", "-m", "unittest", "scripts.ci.run-fast-pr-gate_test"], repository)

    python_files = [path for path in files if path.endswith(".py")]
    if python_files:
        run(["python3", "-m", "py_compile", *python_files], repository)

    node_files = [path for path in files if path.endswith((".js", ".mjs", ".cjs"))]
    for path in node_files:
        run(["node", "--check", path], repository)

    yaml_files = [path for path in files if path.endswith((".yml", ".yaml"))]
    if yaml_files:
        script = (
            "require 'yaml'; ARGV.each { |path| begin; YAML.load_file(path, aliases: true); "
            "rescue ArgumentError => error; raise unless error.message.include?(\"unknown keyword: aliases\"); "
            "YAML.load_file(path); end; puts \"#{path}: YAML OK\" }"
        )
        run(["ruby", "-e", script, *yaml_files], repository)

    summary = {
        "changed_files": len(files),
        "python_syntax_files": len(python_files),
        "node_syntax_files": len(node_files),
        "yaml_files": len(yaml_files),
        "deep_workflows": "independent and unchanged",
        "required_replacement": False,
    }
    print("FAST_PR_GATE " + json.dumps(summary, ensure_ascii=False, sort_keys=True))
    return summary


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--repository", type=Path, required=True)
    parser.add_argument("--base-ref", required=True)
    parser.add_argument("--head", required=True)
    args = parser.parse_args()
    run_fast_gate(args.repository.resolve(), args.base_ref, args.head)
    return 0


if __name__ == "__main__":
    sys.exit(main())
