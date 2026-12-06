#!/usr/bin/env python3
"""Select one module gate from the shared ADDP change-impact matrix."""

from __future__ import annotations

import argparse
import importlib.util
import os
import re
import subprocess
import sys
from pathlib import Path


class SelectionError(RuntimeError):
    pass


def registered_t2_inputs(repository: Path, module_name: str, gate: str) -> tuple[str, ...]:
    if not re.fullmatch(rf"{re.escape(module_name)}-[a-z0-9-]+", gate):
        raise SelectionError(f"{gate}: expected a {module_name} T2 gate name")
    script = repository / f"scripts/test/{gate}-gate.sh"
    content = script.read_text(encoding="utf-8") if script.is_file() else ""
    declaration = re.search(r"(?m)^# ADDP_T2_INPUT_FILES=(.+)$", content)
    inputs = tuple(declaration[1].split()) if declaration else ()
    if not inputs:
        raise SelectionError(f"{gate}: registered inputs are required")
    compose = re.search(r"(?m)^# ADDP_T2_COMPOSE_FILE=(\S+)\s*$", content)
    if compose:
        inputs += (compose[1],)
    return (*inputs, script.relative_to(repository).as_posix())


def load_changed_gate(repository: Path):
    path = repository / "scripts/test/changed-gate.py"
    spec = importlib.util.spec_from_file_location("addp_changed_gate", path)
    if spec is None or spec.loader is None:
        raise SelectionError(f"cannot load shared change-impact matrix: {path}")
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module
    spec.loader.exec_module(module)
    return module


def required_environment(environment: dict[str, str], name: str) -> str:
    value = environment.get(name, "")
    if not value:
        raise SelectionError(f"{name} is required")
    return value


def selection_base(
    repository: Path,
    event: str,
    head: str,
    environment: dict[str, str],
) -> str | None:
    if event == "pull_request":
        return required_environment(environment, "ADDP_CI_PR_BASE")
    before = environment.get("ADDP_CI_BEFORE", "")
    if event == "push" and before and before != "0" * 40:
        return before
    parent = subprocess.run(
        ["git", "rev-parse", "--verify", f"{head}^"],
        cwd=repository,
        capture_output=True,
        text=True,
    )
    return f"{head}^" if parent.returncode == 0 else None


def select_module(
    repository: Path,
    module_name: str,
    environment: dict[str, str],
    *,
    t2_gate: str | None = None,
    frontend: bool = False,
    isolated_plugin_inputs: bool = False,
) -> tuple[bool, str]:
    changed_gate = load_changed_gate(repository)
    registered = changed_gate.MODULE_GATE.discover_modules(repository)
    if module_name not in registered:
        raise SelectionError(f"unknown module {module_name!r}")
    inputs = registered_t2_inputs(repository, module_name, t2_gate) if t2_gate else ()
    if isolated_plugin_inputs and not inputs:
        raise SelectionError("isolated plugin selection requires a registered T2 gate")

    if environment.get("ADDP_CI_FORCE", "false").lower() == "true":
        return True, "forced by caller"
    event = required_environment(environment, "ADDP_CI_EVENT")
    if event in {"schedule", "workflow_dispatch"}:
        return True, f"{event} event"

    head = required_environment(environment, "ADDP_CI_HEAD")
    base = selection_base(repository, event, head, environment)
    if base is None:
        return True, "no parent revision is available"
    files = changed_gate.changed_files_between(repository, base, head)
    if any(changed_gate.MODULE_GATE.gate_input_covers(inputs, path) for path in files):
        return True, f"{t2_gate}: matched its registered inputs"
    if (t2_gate or environment.get("ADDP_CI_BACKEND_SELECTION") == "true") and not frontend:
        frontends = ("common-frontend/", *(f"{owner}/frontend/" for owner in registered))
        files = [path for path in files if not path.startswith(frontends)]
    if isolated_plugin_inputs:
        files = [path for path in files if not path.startswith("common/engine/plugins/")]
    affected = changed_gate.affected_modules(repository, files, frontend=frontend, include_t2_inputs=t2_gate is None)
    if module_name in affected:
        return True, f"shared matrix selected {module_name} from {len(files)} changed files"
    return False, f"shared matrix did not select {module_name} from {len(files)} changed files"


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser()
    parser.add_argument("--repository", type=Path, default=Path.cwd())
    parser.add_argument("--module", required=True)
    parser.add_argument("--t2-gate", help="include the inputs declared by this T2 gate")
    parser.add_argument("--frontend", action="store_true", help="select inputs consumed by the frontend gate")
    parser.add_argument("--isolated-plugin-inputs", action="store_true",
                        help="select engine plugin paths only through the gate's declared inputs")
    return parser.parse_args()


def main() -> int:
    args = parse_args()
    repository = args.repository.resolve()
    try:
        selected, reason = select_module(repository, args.module, dict(os.environ), t2_gate=args.t2_gate,
                                         frontend=args.frontend, isolated_plugin_inputs=args.isolated_plugin_inputs)
        output = required_environment(dict(os.environ), "GITHUB_OUTPUT")
        with Path(output).open("a", encoding="utf-8") as handle:
            handle.write(f"run={'true' if selected else 'false'}\n")
        print(f"{args.module} gate {'selected' if selected else 'skipped'}: {reason}.")
    except (SelectionError, subprocess.CalledProcessError) as error:
        print(f"Module gate selection failed: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
