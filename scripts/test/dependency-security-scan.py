#!/usr/bin/env python3
"""Collect dependency vulnerability reports for every ADDP module.

The first version is deliberately report-only.  A vulnerability finding is
recorded in the summary and does not fail the command.  Scanner failures do
fail the command so a missing or unusable audit cannot look like a clean scan.
"""

from __future__ import annotations

import argparse
import json
from pathlib import Path
import os
import subprocess
import sys
from typing import Any


GO_FINDING_EXIT = 3
NPM_FINDING_EXIT = 1


def _relative_name(path: Path, repository: Path) -> str:
    return path.relative_to(repository).as_posix()


def _run(
    command: list[str],
    cwd: Path,
    output: Path,
    environment: dict[str, str] | None = None,
) -> int:
    result = subprocess.run(
        command,
        cwd=cwd,
        env=environment,
        capture_output=True,
        text=True,
        check=False,
    )
    output.write_text(result.stdout + result.stderr, encoding="utf-8")
    return result.returncode


def _parse_json(path: Path) -> dict[str, Any] | None:
    try:
        return json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError):
        return None


def _npm_counts(report: dict[str, Any] | None) -> dict[str, int]:
    vulnerabilities = report.get("metadata", {}).get("vulnerabilities", {}) if report else {}
    return {
        severity: int(vulnerabilities.get(severity, 0) or 0)
        for severity in ("critical", "high", "moderate", "low", "info", "total")
    }


def scan(repository: Path, output: Path, govulncheck: str, npm_registry: str) -> int:
    output.mkdir(parents=True, exist_ok=True)
    go_output = output / "go"
    npm_output = output / "npm"
    go_output.mkdir(exist_ok=True)
    npm_output.mkdir(exist_ok=True)

    records: list[dict[str, Any]] = []
    execution_failures = 0

    for go_mod in sorted(repository.rglob("go.mod")):
        if "vendor" in go_mod.parts:
            continue
        module = go_mod.parent
        name = _relative_name(module, repository)
        raw = go_output / (name.replace("/", "__") + ".log")
        rc = _run([govulncheck, "-mode=source", "./..."], module, raw)
        status = "findings" if rc == GO_FINDING_EXIT else "clean" if rc == 0 else "error"
        if status == "error":
            execution_failures += 1
        records.append({
            "ecosystem": "go",
            "path": name,
            "status": status,
            "exit_code": rc,
            "raw_report": _relative_name(raw, output),
        })

    npm_environment = os.environ.copy()
    npm_environment["npm_config_registry"] = npm_registry
    for lockfile in sorted(repository.rglob("package-lock.json")):
        if "node_modules" in lockfile.parts:
            continue
        package = lockfile.parent
        name = _relative_name(package, repository)
        raw = npm_output / (name.replace("/", "__") + ".json")
        rc = _run(
            ["npm", "audit", "--package-lock-only", "--json"],
            package,
            raw,
            npm_environment,
        )
        report = _parse_json(raw)
        status = "findings" if rc == NPM_FINDING_EXIT and report else "clean" if rc == 0 else "error"
        if status == "error":
            execution_failures += 1
        records.append({
            "ecosystem": "npm",
            "path": name,
            "status": status,
            "exit_code": rc,
            "counts": _npm_counts(report),
            "raw_report": _relative_name(raw, output),
        })

    summary = {
        "schema_version": 1,
        "report_only": True,
        "go_scanner": govulncheck,
        "npm_registry": npm_registry,
        "execution_failures": execution_failures,
        "records": records,
    }
    (output / "summary.json").write_text(
        json.dumps(summary, indent=2, ensure_ascii=False) + "\n", encoding="utf-8"
    )
    lines = [
        "# ADDP dependency security scan",
        "",
        "This is a report-only baseline. Findings do not fail the scan. Scanner errors do.",
        "",
        "| Ecosystem | Path | Status | Details |",
        "| --- | --- | --- | --- |",
    ]
    for record in records:
        details = record.get("counts", {})
        detail = ", ".join(f"{key}={value}" for key, value in details.items() if value)
        lines.append(
            f"| {record['ecosystem']} | `{record['path']}` | {record['status']} | {detail or '-'} |"
        )
    (output / "summary.md").write_text("\n".join(lines) + "\n", encoding="utf-8")
    return 1 if execution_failures else 0


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--repository", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--govulncheck", default="govulncheck")
    parser.add_argument("--npm-registry", default="https://registry.npmjs.org")
    args = parser.parse_args()
    try:
        return scan(
            args.repository.resolve(),
            args.output.resolve(),
            args.govulncheck,
            args.npm_registry,
        )
    except OSError as error:
        print(f"Dependency security scan failed: {error}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
