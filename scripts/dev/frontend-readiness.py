#!/usr/bin/env python3
"""Check the shared frontend manifest without touching any process."""

from __future__ import annotations

import argparse
import json
import sys
import urllib.error
import urllib.request
from pathlib import Path

import importlib.util

_manifest_path = Path(__file__).with_name("module-manifest.py")
_manifest_spec = importlib.util.spec_from_file_location("addp_module_manifest", _manifest_path)
if _manifest_spec is None or _manifest_spec.loader is None:
    raise RuntimeError(f"cannot load module manifest: {_manifest_path}")
_manifest = importlib.util.module_from_spec(_manifest_spec)
_manifest_spec.loader.exec_module(_manifest)


def check(repository: Path, host: str, timeout: float, routes: bool = False) -> list[dict[str, object]]:
    value = _manifest.load(repository)
    resolved_ports = {}
    state = repository / ".dev-state/ports.env"
    if state.is_file():
        for line in state.read_text(encoding="utf-8").splitlines():
            if "=" in line:
                key, port = line.split("=", 1)
                if port.isdigit():
                    resolved_ports[key] = port
    missing = []
    for entry in value["frontends"]:
        port = resolved_ports.get(entry["port_env"], entry["default_port"])
        env_name = entry["port_env"]
        # Runtime port overrides are passed explicitly by keepalive through the host URL.
        url = f"http://{host}:{port}{entry['health_path']}"
        try:
            with urllib.request.urlopen(url, timeout=timeout) as response:
                if response.status < 200 or response.status >= 400:
                    raise urllib.error.URLError(f"HTTP {response.status}")
        except (OSError, urllib.error.URLError, ValueError) as error:
            missing.append({"key": entry["key"], "port_env": env_name, "url": url,
                            "reason": str(error)[:160], "check": "root"})
            continue
        if routes and entry.get("console_key") and entry.get("url_segment"):
            route_url = f"http://{host}:{port}/module-ui/{entry['url_segment']}/"
            try:
                with urllib.request.urlopen(route_url, timeout=timeout) as response:
                    if response.status < 200 or response.status >= 400:
                        raise urllib.error.URLError(f"HTTP {response.status}")
            except (OSError, urllib.error.URLError, ValueError) as error:
                missing.append({"key": entry["key"], "port_env": env_name, "url": route_url,
                                "reason": str(error)[:160], "check": "module-ui"})
    return missing


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--repository", type=Path, default=Path.cwd())
    parser.add_argument("--host", default="127.0.0.1")
    parser.add_argument("--timeout", type=float, default=1.5)
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--routes", action="store_true", help="also probe Console module-ui routes")
    args = parser.parse_args()
    if not args.host or args.timeout <= 0:
        parser.error("host and timeout must be positive")
    try:
        missing = check(args.repository.resolve(), args.host, args.timeout, routes=args.routes)
    except (OSError, ValueError, json.JSONDecodeError) as error:
        print(f"frontend readiness manifest check failed: {error}", file=sys.stderr)
        return 2
    if args.json:
        print(json.dumps({"missing": missing}, sort_keys=True))
    elif missing:
        print("missing frontend listeners: " + ", ".join(item["key"] for item in missing), file=sys.stderr)
    else:
        print("all manifest frontends are ready")
    return 1 if missing else 0


if __name__ == "__main__":
    raise SystemExit(main())
