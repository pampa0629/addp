"""Recover a live Lima host agent stranded in VZ error on the K3s host."""
import argparse
import fcntl
import json
import os
import plistlib
import subprocess
import time
from datetime import datetime
from pathlib import Path

VM = "addp-k3s"
LABEL = "com.addp.k3s-lima-watch"
LIMA = "/opt/homebrew/bin/limactl"
HOME = Path.home()
INSTANCE = HOME / ".lima" / VM
OPS = Path(__file__).resolve().parent
INTERVAL = 60
COOLDOWN = 3600


def lima(*args, timeout=15):
    try:
        result = subprocess.run([LIMA, *args], stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                                stderr=subprocess.DEVNULL, text=True, timeout=timeout)
    except (OSError, subprocess.TimeoutExpired):
        return None
    return result.stdout.strip() if not result.returncode else None


def status():
    return lima("list", "--format", "{{.Status}} {{.VMType}} {{.Dir}}", VM)


def recent_error(now):
    # The agent log can exceed 100 MiB. Never retain arbitrary log contents.
    with (INSTANCE / "ha.stderr.log").open("rb") as f:
        end = f.seek(0, os.SEEK_END)
        f.seek(max(0, end - 65536))
        for line in reversed(f.readlines()):
            if b"VZErrorDomain Code=3 " not in line:
                continue
            try:
                entry = json.loads(line)
                ts = datetime.fromisoformat(entry["time"].replace("Z", "+00:00")).timestamp()
                error = entry["error"]
            except (ValueError, KeyError, TypeError, AttributeError):
                continue
            if (0 <= now - ts <= 45 and "Invalid virtual machine state" in error
                    and "currently “error”" in error):
                return True
    return False


def sample():
    info = status()
    if info != f"Running vz {INSTANCE}":
        return ("stopped" if info == f"Stopped vz {INSTANCE}" else "unknown"), ""
    try:
        pid = (INSTANCE / "ha.pid").read_text().strip()
    except OSError:
        return "unknown", ""
    if not pid.isdecimal():
        return "unknown", ""
    # A failed K3s check with a responding guest must never restart the VM.
    reply = lima("shell", VM, "--", "sh", "-c",
                 "echo guest-up; sudo -n k3s kubectl --request-timeout=6s get --raw /readyz || :")
    if reply == "guest-up\nok":
        return "healthy", pid
    if reply is not None or lima("shell", VM, "--", "true") is not None:
        return "control-plane-unready", pid
    try:
        failed = recent_error(time.time())
    except OSError:
        failed = False
    return ("vz-error" if failed else "guest-unreachable"), pid


def save(state):
    path = OPS / "status.json"
    tmp = path.with_suffix(".new")
    tmp.write_text(json.dumps(state, sort_keys=True) + "\n")
    tmp.replace(path)


def check():
    path = OPS / "status.json"
    old = json.loads(path.read_text()) if path.exists() else {}
    paused = OPS / "maintenance"
    phase, pid = ("maintenance", "") if paused.exists() else sample()
    now = int(time.time())
    state = dict(old, checked=now, phase=phase, pid=pid, failures=0)
    if phase == "vz-error":
        consecutive = (old.get("pid") == pid and old.get("phase") == phase
                       and 40 <= now - old["checked"] <= 150)
        state["failures"] = 1 + (old["failures"] if consecutive else 0)
        if now - old.get("attempt", 0) < COOLDOWN:
            state["phase"] = "cooldown"
        elif state["failures"] >= 3:
            if sample() != (phase, pid) or paused.exists():
                state["phase"] = "cancelled"
            else:
                # Persist the budget before any side effect, including a timed out stop.
                state.update(attempt=now, phase="stopping", failures=0)
                save(state)
                if paused.exists() or (INSTANCE / "ha.pid").read_text().strip() != pid:
                    state["phase"] = "cancelled"
                elif (lima("stop", VM, timeout=90) is None or
                        status() != f"Stopped vz {INSTANCE}" or paused.exists()):
                    state["phase"] = "stop-unconfirmed"
                else:
                    state["phase"] = "starting"
                    save(state)
                    started = lima("start", "--tty=false", VM, timeout=240)
                    state["phase"] = "start-unconfirmed" if started is None else "started"
                state["last_action"] = state["phase"]
    save(state)
    if state["phase"] != old.get("phase"):
        subprocess.run(["/usr/bin/logger", "-t", LABEL, json.dumps(state)])
    return state


def verify_guest(min_cpus):
    # Separate from the automatic watch: a failed preflight never restarts a VM.
    if min_cpus < 1 or status() != f"Running vz {INSTANCE}":
        raise SystemExit("Require a running K3s VZ guest and a positive CPU count")
    result = lima("shell", VM, "--", "sh", "-ec", """
nproc
timedatectl show -p NTPSynchronized --value
systemctl is-active systemd-timesyncd.service
systemctl is-active lima-guestagent.service
systemctl show lima-guestagent.service -p CapabilityBoundingSet --value
""")
    lines = result.splitlines() if result else []
    if (len(lines) != 5 or not lines[0].isdecimal() or int(lines[0]) < min_cpus
            or lines[1:4] != ["yes", "active", "active"] or not lines[4].strip()
            or "cap_sys_time" in lines[4].lower().split()):
        raise SystemExit("Check guest CPU, NTP synchronization and Lima clock capability")
    print(f"CPUs={lines[0]} NTP=synchronized Lima CAP_SYS_TIME=absent")


def install():
    if status() != f"Running vz {INSTANCE}" or sample()[0] != "healthy":
        raise SystemExit("Require a healthy running K3s guest before enabling recovery")
    path = HOME / "Library/LaunchAgents" / (LABEL + ".plist")
    domain = f"gui/{os.getuid()}"
    data = {"Label": LABEL, "StartInterval": INTERVAL, "RunAtLoad": True,
            "ProgramArguments": ["/usr/bin/python3", str(Path(__file__).resolve()), "check"],
            "EnvironmentVariables": {"PATH": "/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin"}}
    path.parent.mkdir(exist_ok=True)
    with path.open("xb") as f:
        plistlib.dump(data, f)
    subprocess.run(["plutil", "-lint", path], check=True)
    subprocess.run(["launchctl", "bootstrap", domain, path], check=True)


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["install", "check", "probe", "verify-guest"])
    parser.add_argument("--min-cpus", type=int, default=1)
    args = parser.parse_args()
    action = args.action
    if action == "install":
        install()
    elif action == "verify-guest":
        verify_guest(args.min_cpus)
    elif action == "probe":
        print(sample()[0])
    else:
        with (OPS / "watch.lock").open("a") as lock:
            try:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError:
                return
            check()


if __name__ == "__main__":
    main()
