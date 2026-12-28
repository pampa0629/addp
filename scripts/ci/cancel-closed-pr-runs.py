#!/usr/bin/env python3
"""Cancel only pull-request runs left after that PR has been closed."""

from __future__ import annotations

import json
import os
import subprocess
from pathlib import Path
from typing import Any, Iterable


ACTIVE_STATUSES = frozenset(("queued", "in_progress", "waiting", "requested", "pending"))


def runs_for_closed_pr(
    pages: Iterable[dict[str, Any]], *, pull_request: int, current_run: int,
) -> list[int]:
    """Return active pull_request run IDs for one PR, excluding this cleanup run."""
    selected: list[int] = []
    for page in pages:
        for run in page.get("workflow_runs", ()):
            if not isinstance(run, dict):
                continue
            run_id = run.get("id")
            if not isinstance(run_id, int) or run_id == current_run or run.get("status") not in ACTIVE_STATUSES:
                continue
            pull_requests = run.get("pull_requests")
            if not isinstance(pull_requests, list) or not any(
                isinstance(item, dict) and item.get("number") == pull_request for item in pull_requests
            ):
                continue
            selected.append(run_id)
    return sorted(set(selected))


def pull_request_numbers(pages: Iterable[dict[str, Any]]) -> list[int]:
    """Return PR numbers referenced by active or recent pull_request runs."""
    numbers: set[int] = set()
    for page in pages:
        for run in page.get("workflow_runs", ()):
            if not isinstance(run, dict):
                continue
            pull_requests = run.get("pull_requests")
            if not isinstance(pull_requests, list):
                continue
            for item in pull_requests:
                number = item.get("number") if isinstance(item, dict) else None
                if isinstance(number, int) and number > 0:
                    numbers.add(number)
    return sorted(numbers)


def runs_for_closed_pull_requests(
    pages: Iterable[dict[str, Any]], *, closed_pull_requests: set[int], current_run: int,
) -> list[int]:
    """Return active pull-request runs whose associated PR is closed."""
    selected: list[int] = []
    for page in pages:
        for run in page.get("workflow_runs", ()):
            if not isinstance(run, dict):
                continue
            run_id = run.get("id")
            if not isinstance(run_id, int) or run_id == current_run or run.get("status") not in ACTIVE_STATUSES:
                continue
            pull_requests = run.get("pull_requests")
            if not isinstance(pull_requests, list) or not any(
                isinstance(item, dict) and item.get("number") in closed_pull_requests
                for item in pull_requests
            ):
                continue
            selected.append(run_id)
    return sorted(set(selected))


def api(repository: str, token: str, *arguments: str) -> str:
    environment = {**os.environ, "GH_TOKEN": token}
    return subprocess.check_output(
        ["gh", "api", *arguments, "--header", "Accept: application/vnd.github+json"],
        cwd=Path.cwd(), env=environment, text=True,
    )


def main() -> int:
    event_path = os.environ.get("GITHUB_EVENT_PATH")
    repository = os.environ.get("GITHUB_REPOSITORY")
    token = os.environ.get("GH_TOKEN") or os.environ.get("GITHUB_TOKEN")
    if not event_path or not repository or not token:
        raise SystemExit("GITHUB_EVENT_PATH, GITHUB_REPOSITORY and GH_TOKEN are required")
    event = json.loads(Path(event_path).read_text(encoding="utf-8"))
    current_run = int(os.environ.get("GITHUB_RUN_ID", "0"))
    payload = json.loads(api(repository, token, f"repos/{repository}/actions/runs?event=pull_request&per_page=100",
                             "--paginate", "--slurp"))
    pages = payload if isinstance(payload, list) else [payload]
    if event.get("action") == "closed":
        pull_request = event.get("number")
        if not isinstance(pull_request, int) or pull_request < 1:
            raise SystemExit("closed pull request number is missing")
        run_ids = runs_for_closed_pr(pages, pull_request=pull_request, current_run=current_run)
        scope = f"PR #{pull_request}"
    elif os.environ.get("GITHUB_EVENT_NAME") in {"schedule", "workflow_dispatch"}:
        numbers = pull_request_numbers(pages)
        closed_pull_requests: set[int] = set()
        for number in numbers:
            pull = json.loads(api(repository, token, f"repos/{repository}/pulls/{number}"))
            if pull.get("state") == "closed":
                closed_pull_requests.add(number)
        run_ids = runs_for_closed_pull_requests(
            pages, closed_pull_requests=closed_pull_requests, current_run=current_run,
        )
        scope = f"closed PR sweep ({len(closed_pull_requests)} PRs)"
    else:
        print("No cleanup: unsupported event.")
        return 0
    for run_id in run_ids:
        subprocess.run(
            ["gh", "api", "--method", "POST", f"repos/{repository}/actions/runs/{run_id}/cancel"],
            check=True, env={**os.environ, "GH_TOKEN": token}, text=True,
        )
        print(f"::notice title=Closed PR run cancelled::{run_id}")
    print(f"{scope}: cancelled {len(run_ids)} active pull_request run(s).")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
