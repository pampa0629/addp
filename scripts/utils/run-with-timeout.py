#!/usr/bin/env python3
"""Run one command in an isolated process group with a hard timeout."""
from __future__ import annotations

import argparse
import os
import signal
import subprocess
import sys


def terminate_group(process: subprocess.Popen[bytes]) -> None:
    try:
        os.killpg(process.pid, signal.SIGTERM)
    except ProcessLookupError:
        return
    try:
        process.wait(timeout=2)
    except subprocess.TimeoutExpired:
        try:
            os.killpg(process.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
        process.wait()


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument('--timeout', type=float, required=True)
    parser.add_argument('--pass-fd', action='append', type=int, default=[])
    parser.add_argument('command', nargs=argparse.REMAINDER)
    args = parser.parse_args()
    command = args.command[1:] if args.command[:1] == ['--'] else args.command
    if not command:
        parser.error('missing command')
    process = subprocess.Popen(
        command,
        start_new_session=True,
        pass_fds=tuple(args.pass_fd),
    )
    try:
        return process.wait(timeout=args.timeout)
    except subprocess.TimeoutExpired:
        terminate_group(process)
        return 124


if __name__ == '__main__':
    raise SystemExit(main())
