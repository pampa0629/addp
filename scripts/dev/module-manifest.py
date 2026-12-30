#!/usr/bin/env python3
"""Read and validate the shared ADDP frontend module manifest."""

from __future__ import annotations

import argparse
import json
import re
import sys
from pathlib import Path


MANIFEST = Path("console/frontend/src/config/module-manifest.json")
PORTS = Path("scripts/dev/ports.sh")


def load(repository: Path) -> dict:
    path = repository / MANIFEST
    value = json.loads(path.read_text(encoding="utf-8"))
    if value.get("schema_version") != "addp.frontend-module-manifest/v1":
        raise ValueError("unsupported frontend module manifest schema")
    entries = value.get("frontends")
    if not isinstance(entries, list) or not entries:
        raise ValueError("frontend module manifest must contain entries")
    keys = set()
    console_keys = set()
    for entry in entries:
        if not isinstance(entry, dict):
            raise ValueError("frontend module manifest entries must be objects")
        required = {"key", "directory", "start_flag", "port_env", "default_port", "health_path"}
        if set(entry) - required - {"console_key", "url_segment"} or not required <= set(entry):
            raise ValueError(f"invalid manifest keys for {entry!r}")
        key = entry["key"]
        if not isinstance(key, str) or not re.fullmatch(r"[a-z][a-z0-9-]*", key) or key in keys:
            raise ValueError(f"invalid or duplicate frontend key: {key!r}")
        keys.add(key)
        directory = entry["directory"]
        if not isinstance(directory, str) or not re.fullmatch(r"[a-z][a-z0-9-]*/frontend", directory):
            raise ValueError(f"invalid frontend directory for {key}")
        if not (repository / directory / "package.json").is_file():
            raise ValueError(f"manifest frontend is missing package.json: {directory}")
        if not re.fullmatch(r"START_[A-Z0-9_]+", entry["start_flag"]):
            raise ValueError(f"invalid start flag for {key}")
        if not re.fullmatch(r"[A-Z][A-Z0-9_]*_FE_PORT", entry["port_env"]):
            raise ValueError(f"invalid port variable for {key}")
        if type(entry["default_port"]) is not int or not 1 <= entry["default_port"] <= 65535:
            raise ValueError(f"invalid default port for {key}")
        if not isinstance(entry["health_path"], str) or not entry["health_path"].startswith("/"):
            raise ValueError(f"invalid health path for {key}")
        console_key = entry.get("console_key")
        if console_key is not None:
            if not isinstance(console_key, str) or not re.fullmatch(r"[a-z][a-z0-9-]*", console_key) or console_key in console_keys:
                raise ValueError(f"invalid or duplicate Console key for {key}")
            console_keys.add(console_key)
            if not isinstance(entry.get("url_segment"), str) or not entry["url_segment"]:
                raise ValueError(f"Console frontend {key} must declare url_segment")
    manifest_names = {entry["directory"].split("/", 1)[0] for entry in entries}
    tracked_names = {
        path.relative_to(repository).parts[0] for path in repository.glob("*/frontend/package.json")
        if path.is_file()
    }
    if manifest_names != tracked_names:
        raise ValueError(
            "frontend manifest does not match tracked frontends: "
            f"missing={sorted(tracked_names - manifest_names)}, "
            f"extra={sorted(manifest_names - tracked_names)}"
        )
    ports = (repository / PORTS).read_text(encoding="utf-8")
    for entry in entries:
        expected = f"{entry['key']}-frontend {entry['port_env']} {entry['default_port']}"
        if expected not in ports:
            raise ValueError(f"ports.sh is missing manifest entry: {expected}")
    return value


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--repository", type=Path, default=Path.cwd())
    parser.add_argument("--shell", action="store_true", help="emit start.sh TSV rows")
    parser.add_argument("--repair-shell", action="store_true", help="emit repair rows including module-ui routes")
    parser.add_argument("--check", action="store_true")
    args = parser.parse_args()
    repository = args.repository.resolve()
    try:
        value = load(repository)
    except (OSError, ValueError, json.JSONDecodeError) as error:
        print(f"frontend module manifest check failed: {error}", file=sys.stderr)
        return 1
    if args.shell:
        for entry in value["frontends"]:
            print("\t".join((entry["key"], entry["start_flag"], entry["port_env"],
                              entry["directory"], entry["health_path"])))
    elif args.repair_shell:
        for entry in value["frontends"]:
            print("\t".join((entry["key"], entry["port_env"], entry["directory"],
                              entry.get("url_segment") or "")))
    else:
        print(f"frontend module manifest passed: {len(value['frontends'])} entries")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
