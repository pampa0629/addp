#!/usr/bin/env python3
"""Compare a running module build with the source commit used for acceptance.

The check deliberately uses Git ancestry instead of comparing SHA strings.  A
running descendant of the target commit is safe to continue with, while an
older ancestor needs the normal lifecycle restart before product acceptance.
"""

from __future__ import annotations

import argparse
import json
import subprocess
import sys
import time
import urllib.error
import urllib.request
from dataclasses import asdict, dataclass
from pathlib import Path
from typing import Sequence


class LineageError(RuntimeError):
    """Raised when a commit cannot be resolved or compared."""


@dataclass(frozen=True)
class LineageResult:
    expected_commit: str
    runtime_commit: str | None
    classification: str
    reload_required: bool
    reason: str


def _git(repository: Path, *args: str) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        ["git", "-C", str(repository), *args],
        check=False,
        capture_output=True,
        text=True,
    )


def _resolve_commit(repository: Path, value: str) -> str:
    result = _git(repository, "rev-parse", "--verify", f"{value}^{{commit}}")
    if result.returncode != 0:
        raise LineageError(f"无法在 {repository} 解析提交 {value!r}")
    commit = result.stdout.strip()
    if not commit:
        raise LineageError(f"提交 {value!r} 没有解析为有效 SHA")
    return commit


def _is_ancestor(repository: Path, ancestor: str, descendant: str) -> bool:
    result = _git(repository, "merge-base", "--is-ancestor", ancestor, descendant)
    if result.returncode == 0:
        return True
    if result.returncode == 1:
        return False
    detail = result.stderr.strip() or "git merge-base 执行失败"
    raise LineageError(detail)


def compare_lineage(repository: Path, expected_commit: str, runtime_commit: str | None) -> LineageResult:
    """Classify the runtime commit relative to the accepted source commit."""

    expected = _resolve_commit(repository, expected_commit)
    if not runtime_commit:
        return LineageResult(expected, None, "unknown", True, "运行就绪响应没有提供 git_commit")
    try:
        runtime = _resolve_commit(repository, runtime_commit)
    except LineageError:
        return LineageResult(expected, runtime_commit, "unknown", True, "运行 git_commit 不在当前提交图中")

    if runtime == expected:
        return LineageResult(expected, runtime, "same", False, "运行提交就是目标提交")
    if _is_ancestor(repository, runtime, expected):
        return LineageResult(expected, runtime, "older", True, "运行提交是目标提交的祖先，需要按标准入口换载")
    if _is_ancestor(repository, expected, runtime):
        return LineageResult(expected, runtime, "newer", False, "运行提交是目标提交的同一主线后代，可继续验收")
    return LineageResult(expected, runtime, "diverged", True, "运行提交与目标提交不在同一可判定主线，拒绝直接验收")


def _ready_payload(url: str, timeout: float) -> dict[str, object]:
    request = urllib.request.Request(url, headers={"Accept": "application/json"})
    try:
        with urllib.request.urlopen(request, timeout=timeout) as response:
            payload = json.load(response)
    except (OSError, urllib.error.URLError, json.JSONDecodeError) as exc:
        raise LineageError(f"无法读取运行就绪响应 {url}: {exc}") from exc
    if not isinstance(payload, dict):
        raise LineageError("运行就绪响应不是 JSON 对象")
    if payload.get("status") != "ready":
        raise LineageError(f"运行状态不是 ready: {payload.get('status')!r}")
    if payload.get("registration_state") != "registered":
        raise LineageError(f"运行注册状态不可用于验收: {payload.get('registration_state')!r}")
    return payload


def _run_restart(command: Sequence[str]) -> None:
    if not command:
        raise LineageError("旧版本需要换载，但没有提供标准换载命令")
    result = subprocess.run(command, check=False)
    if result.returncode != 0:
        raise LineageError(f"标准换载命令退出码为 {result.returncode}")


def _parse_args(argv: Sequence[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repository", type=Path, default=Path.cwd())
    parser.add_argument("--expected-commit", required=True)
    parser.add_argument("--runtime-commit", help="直接提供运行 SHA，省略时读取 --health-url")
    parser.add_argument("--health-url", help="模块 /health/ready 地址")
    parser.add_argument("--timeout", type=float, default=5.0)
    parser.add_argument("--auto-reload", action="store_true", help="旧版本时执行标准换载命令并再次验收")
    parser.add_argument("--restart-command", nargs="+", help="标准换载命令及其参数")
    parser.add_argument("--poll-seconds", type=float, default=1.0)
    parser.add_argument("--poll-count", type=int, default=30)
    return parser.parse_args(argv)


def main(argv: Sequence[str] | None = None) -> int:
    args = _parse_args(argv or sys.argv[1:])
    try:
        repository = args.repository.resolve()
        runtime_commit = args.runtime_commit
        if runtime_commit is None:
            if not args.health_url:
                raise LineageError("省略 --runtime-commit 时必须提供 --health-url")
            runtime_commit = str(_ready_payload(args.health_url, args.timeout).get("git_commit") or "")
        result = compare_lineage(repository, args.expected_commit, runtime_commit)

        if result.classification == "older" and args.auto_reload:
            _run_restart(args.restart_command or ())
            if not args.health_url:
                raise LineageError("自动换载后必须提供 --health-url 复核运行身份")
            latest: dict[str, object] | None = None
            for _ in range(max(args.poll_count, 1)):
                try:
                    latest = _ready_payload(args.health_url, args.timeout)
                    refreshed = compare_lineage(repository, args.expected_commit, str(latest.get("git_commit") or ""))
                except LineageError:
                    latest = None
                else:
                    if refreshed.classification in {"same", "newer"}:
                        result = refreshed
                        break
                    if refreshed.classification in {"unknown", "diverged"}:
                        raise LineageError(refreshed.reason)
                time.sleep(max(args.poll_seconds, 0))
            else:
                raise LineageError("换载后未在规定时间内得到可接受的运行提交")

        print(json.dumps(asdict(result), ensure_ascii=False, sort_keys=True))
        return 0 if not result.reload_required else 2 if result.classification == "older" else 3
    except LineageError as exc:
        print(json.dumps({"classification": "error", "reload_required": True, "reason": str(exc)}, ensure_ascii=False))
        return 4


if __name__ == "__main__":
    raise SystemExit(main())
