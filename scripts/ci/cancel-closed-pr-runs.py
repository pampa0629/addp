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
    if event.get("action") != "closed":
        print("No cleanup: event is not pull_request.closed.")
        return 0
    pull_request = event.get("number")
    current_run = int(os.environ.get("GITHUB_RUN_ID", "0"))
    if not isinstance(pull_request, int) or pull_request < 1:
        raise SystemExit("closed pull request number is missing")
    payload = json.loads(api(repository, token, f"repos/{repository}/actions/runs?event=pull_request&per_page=100",
                             "--paginate", "--slurp"))
    pages = payload if isinstance(payload, list) else [payload]
    run_ids = runs_for_closed_pr(pages, pull_request=pull_request, current_run=current_run)
    for run_id in run_ids:
        subprocess.run(
            ["gh", "api", "--method", "POST", f"repos/{repository}/actions/runs/{run_id}/cancel"],
            check=True, env={**os.environ, "GH_TOKEN": token}, text=True,
        )
        print(f"::notice title=Closed PR run cancelled::{run_id} belongs to PR #{pull_request}")
    print(f"Closed PR #{pull_request}: cancelled {len(run_ids)} active pull_request run(s).")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
