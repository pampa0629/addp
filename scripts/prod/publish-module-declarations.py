#!/usr/bin/env python3
"""Prepare per-module deployment credentials and publish the selected artifacts."""

import argparse
import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile
import sys
import time


def publisher_secret(directory, module):
    directory.mkdir(mode=0o700, parents=True, exist_ok=True)
    target = directory / module
    if not target.exists():
        with tempfile.NamedTemporaryFile(mode="w", dir=directory, delete=False) as temporary:
            temporary.write(secrets.token_hex(32))
        try:
            os.link(temporary.name, target)
        except FileExistsError:
            pass
        finally:
            os.unlink(temporary.name)
    return target.read_text()


def _transient_publish_failure(output):
    """Return true only for the platform's explicitly retryable responses."""
    text = output.decode("utf-8", "replace") if isinstance(output, bytes) else str(output or "")
    text = text.lower()
    return any(marker in text for marker in (
        "503", "module_not_ready", "temporarily_unavailable", "service_token_unavailable",
    ))


def _record_pending_publication(command, output):
    """Leave an auditable receipt for a request that needs a later retry."""
    state_dir = Path(os.environ.get("ADDP_LIFECYCLE_STATE_DIR", ".dev-state"))
    pending_dir = state_dir / "module-publish-pending"
    pending_dir.mkdir(mode=0o700, parents=True, exist_ok=True)
    action = next((value for value in command if value in ("publish-module-declaration", "provision-module-publisher")), "unknown")
    module = command[-1] if command else "unknown"
    target = pending_dir / f"{module}-{action}.json"
    rendered = output.decode("utf-8", "replace") if isinstance(output, bytes) else str(output)
    target.write_text(json.dumps({"module": module, "action": action, "output": rendered}, ensure_ascii=False) + "\n")
    status = pending_dir.parent / "module-publish-status.json"
    status.write_text(json.dumps({
        "state": "recovering",
        "module": module,
        "action": action,
        "reason": "transient_publish_failure",
        "output": rendered,
        "updated_at": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
    }, ensure_ascii=False) + "\n")


def run_publish_command(command, *, input_data):
    """Run one declaration request with bounded retry for transient readiness.

    The publisher is called while services are being brought up.  A temporary
    503 or module-not-ready response must not make the caller's `set -e` path
    tear down an otherwise healthy startup.  Authentication, schema and other
    non-transient failures still raise immediately after their output is
    emitted.
    """
    try:
        attempts = max(1, int(os.environ.get("ADDP_PUBLISH_RETRY_ATTEMPTS", "3")))
    except ValueError:
        attempts = 3
    try:
        delay = max(0.0, float(os.environ.get("ADDP_PUBLISH_RETRY_DELAY", "1")))
    except ValueError:
        delay = 1.0

    for attempt in range(1, attempts + 1):
        result = subprocess.run(command, input=input_data, check=False, capture_output=True)
        # A few deployment tests replace subprocess.run with a recorder that
        # intentionally returns None.  Preserve that contract as success.
        if result is None:
            return True
        stdout = getattr(result, "stdout", b"") or b""
        stderr = getattr(result, "stderr", b"") or b""
        if stdout:
            sys.stdout.buffer.write(stdout if isinstance(stdout, bytes) else str(stdout).encode())
            sys.stdout.buffer.flush()
        if stderr:
            sys.stderr.buffer.write(stderr if isinstance(stderr, bytes) else str(stderr).encode())
            sys.stderr.buffer.flush()
        if result.returncode == 0:
            return True
        if not _transient_publish_failure(stdout + stderr) or attempt >= attempts:
            if attempt >= attempts and _transient_publish_failure(stdout + stderr):
                _record_pending_publication(command, stdout + stderr)
                print("⚠ 声明发布暂时不可用，已记录待补发项并继续启动", file=sys.stderr)
                return False
            raise subprocess.CalledProcessError(result.returncode, command, output=stdout, stderr=stderr)
        print(f"⚠ 声明发布暂时不可用（第 {attempt}/{attempts} 次），{delay:g} 秒后重试", file=sys.stderr)
        time.sleep(delay * attempt)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    actions = parser.add_mutually_exclusive_group()
    actions.add_argument("--bootstrap-compose", action="store_true", help="publish the modules selected by the Compose configuration around System startup")
    actions.add_argument("--prepare", action="store_true", help="prepare deployment-side credentials before System starts")
    actions.add_argument("--provision", action="store_true", help="install publisher credentials using the System database administrator context")
    parser.add_argument("--compose-file", action="append", default=[])
    parser.add_argument("--artifact-dir", type=Path, default=Path.cwd())
    parser.add_argument("--credential-dir", type=Path, default=(Path(os.environ["ADDP_ONLINE_SECRET_DIR"]) / "publishers"
                        if "ADDP_ONLINE_SECRET_DIR" in os.environ else Path(".dev-state/module-publishers")))
    parser.add_argument("modules", nargs="*")
    args = parser.parse_args()
    compose = ["docker", "compose"]
    for filename in args.compose_file:
        compose.extend(["-f", filename])
    if args.bootstrap_compose:
        if not args.compose_file or args.modules:
            parser.error("--bootstrap-compose takes Compose files and discovers the selected modules")
        services = subprocess.check_output([*compose, "config", "--services"], text=True).splitlines()
        modules = ["system", *((s[:-8] if s.endswith("-backend") else s) for s in services
                              if s != "system-backend" and (s == "gateway" or s.endswith("-backend")))]
        for module in modules:
            publisher_secret(args.credential_dir, module)
        subprocess.run([*compose, "up", "-d", "--wait", "--wait-timeout", "120", "system-backend"], check=True)
        deploy_modules(args, compose, modules, provision=True)
        deploy_modules(args, compose, modules, provision=False)
        return
    if not args.modules:
        parser.error("at least one module is required")
    for module in args.modules:
        if not module.isascii() or not module.isalpha() or not module.islower():
            parser.error("invalid module name")
    if args.prepare:
        for module in args.modules:
            publisher_secret(args.credential_dir, module)
        return
    deploy_modules(args, compose, args.modules, args.provision)


def deploy_modules(args, compose, modules, provision):
    publish_command = None
    pending = False
    if args.compose_file and not provision:
        system = subprocess.check_output([*compose, "ps", "-q", "system-backend"], text=True).strip()
        image = subprocess.check_output(["docker", "inspect", "-f", "{{.Image}}", system], text=True).strip()
        system_url = subprocess.check_output([*compose, "exec", "-T", "system-backend", "printenv", "SYSTEM_URL"], text=True).strip()
        publish_command = ["docker", "run", "--rm", "-i", "--network", "container:" + system,
                           "-e", "SYSTEM_URL=" + system_url, "-e", "NO_PROXY=*", "-e", "no_proxy=*",
                           "--entrypoint", "/app/server", image]
    for module in modules:
        if args.compose_file:
            service = "gateway" if module == "gateway" else module + "-backend"
            raw = None if provision else subprocess.check_output([*compose, "run", "--rm", "--no-deps", "-T",
                                           "--entrypoint", "cat", service, "/app/module-declaration.json"])
            command = publish_command or [*compose, "run", "--rm", "--no-deps", "-T",
                       "--entrypoint", "/app/server", "system-backend"]
        else:
            raw = None if provision else (args.artifact_dir / module / "module-declaration.json").read_bytes()
            command = [str(Path(".dev-bins/addp-system").resolve())]
        if provision:
            if module == "system":
                node = os.environ.get("ADDP_HOST_NODE_NAME")
                secret = os.environ.get("LOG_OBSERVER_SERVICE_CLIENT_SECRET")
                if os.environ.get("ADDP_OBSERVABILITY_LOGS_ENABLED", "true") != "true":
                    secret = ""
                if node:
                    if not run_publish_command([*command, "provision-log-observer", node],
                                               input_data=json.dumps({"secret": secret or ""}).encode()):
                        pending = True
            action = "provision-module-publisher"
            payload = {"secret": publisher_secret(args.credential_dir, module)}
        else:
            action = "publish-module-declaration"
            declaration = json.loads(raw)
            if declaration["module_name"] != module:
                raise ValueError(f"artifact module mismatch for {module}")
            payload = {"secret": (args.credential_dir / module).read_text(), "declaration": declaration}
        if not run_publish_command([*command, action, module], input_data=json.dumps(payload).encode()):
            pending = True
    if pending:
        raise SystemExit(75)


if __name__ == "__main__":
    main()
