"""Isolate the standard keepalive owner from the invoking terminal's process group."""

import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile
import time


def main(args):
    if os.environ.get("ADDP_LIFECYCLE_OWNER_PID"):
        print("不能从生命周期持有者内部派生第二个 keepalive", file=sys.stderr)
        return 1
    if not args or args[0] not in ("start", "restart"):
        return 2
    script = Path(__file__).resolve().with_name("keepalive.sh")
    root = script.parents[2]
    state = root / ".dev-state"
    state.mkdir(mode=0o700, exist_ok=True)
    ready = state / "lifecycle.lock/session-ready"
    session_id = secrets.token_hex(16)
    # Each attempt has its own private log. A competing launch cannot truncate
    # the live owner's log, and closing the caller's pipes cannot signal it.
    with tempfile.NamedTemporaryFile(dir=state, prefix="keepalive-", suffix=".log", delete=False) as log:
        owner = subprocess.Popen(
            ["/bin/bash", str(script), *args], cwd=root,
            env=dict(os.environ, ADDP_KEEPALIVE_SESSION_ID=session_id),
            stdin=subprocess.DEVNULL, stdout=log, stderr=subprocess.STDOUT,
            start_new_session=True, close_fds=True,
        )
        print(f"等待独立保活启动，PID={owner.pid}，日志 {log.name}", flush=True)

    # No timeout or retries here. The underlying lifecycle operation owns the
    # startup budget. The caller may disconnect without revoking ownership.
    while owner.poll() is None:
        try:
            acknowledged = ready.read_text().strip() == session_id
        except FileNotFoundError:
            acknowledged = False
        if acknowledged and owner.poll() is None:
            print(f"独立保活已就绪，PID={owner.pid}")
            return 0
        time.sleep(0.1)
    print(f"独立保活未就绪，退出码 {owner.returncode}，请核对 {log.name}", file=sys.stderr)
    if owner.returncode < 0:
        return 128 - owner.returncode
    return owner.returncode or 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
