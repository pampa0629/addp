#!/usr/bin/env python3
"""Write a compact, auditable summary of an existing CI selector run."""

from __future__ import annotations

import json
import os
from pathlib import Path
from typing import Any


SENSITIVE_KEYS = ("token", "password", "secret", "credential", "authorization", "url")


def visible_outputs(outputs: dict[str, Any]) -> list[tuple[str, str]]:
    visible = []
    for key, value in sorted(outputs.items()):
        lowered = key.lower()
        if any(marker in lowered for marker in SENSITIVE_KEYS):
            continue
        if value in (None, ""):
            continue
        text = str(value).replace("\n", " ").strip()
        if len(text) > 180:
            text = text[:177] + "..."
        visible.append((key, text))
    return visible


def render_summary(
    steps: dict[str, Any], *, workflow: str, event: str, head: str, before: str,
) -> str:
    lines = [
        "## CI selection summary",
        "",
        f"- Workflow: `{workflow or 'unknown'}`",
        f"- Event: `{event or 'unknown'}`",
        f"- Head: `{head or 'unknown'}`",
        f"- Before: `{before or 'unknown'}`",
        "",
        "| Selector step | Outcome | Outputs |",
        "| --- | --- | --- |",
    ]
    rows = 0
    for name, payload in steps.items():
        if not isinstance(payload, dict):
            continue
        outputs = payload.get("outputs")
        if not isinstance(outputs, dict):
            continue
        selected = visible_outputs(outputs)
        if not selected:
            continue
        formatted = ", ".join(f"`{key}={value}`" for key, value in selected)
        outcome = str(payload.get("outcome") or payload.get("conclusion") or "unknown")
        lines.append(f"| `{name}` | `{outcome}` | {formatted} |")
        rows += 1
    if not rows:
        lines.append("| _none_ | _none_ | No selector outputs were published. |")
    lines.append("")
    return "\n".join(lines)


def main() -> int:
    summary_path = os.environ.get("GITHUB_STEP_SUMMARY")
    if not summary_path:
        return 0
    raw_steps = os.environ.get("ADDP_CI_SELECTION_STEPS", "{}")
    try:
        steps = json.loads(raw_steps)
    except json.JSONDecodeError as error:
        raise SystemExit(f"invalid ADDP_CI_SELECTION_STEPS: {error}") from error
    if not isinstance(steps, dict):
        raise SystemExit("ADDP_CI_SELECTION_STEPS must be a JSON object")
    summary = render_summary(
        steps,
        workflow=os.environ.get("ADDP_CI_WORKFLOW", ""),
        event=os.environ.get("ADDP_CI_EVENT", ""),
        head=os.environ.get("ADDP_CI_HEAD", ""),
        before=os.environ.get("ADDP_CI_BEFORE", ""),
    )
    with Path(summary_path).open("a", encoding="utf-8") as output:
        output.write(summary)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
