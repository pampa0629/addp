"""Canonical document identity shared with Common. Requires only the standard library."""

from common_json import common_json_digest

SNAPSHOT_SCHEMA = "addp.document_text_snapshot/v2"


def snapshot_hash(text: str, truncated: bool, parser_version: str, normalization_profile: str) -> str:
    if not parser_version.strip() or not normalization_profile.strip():
        raise PermissionError("document protection identity is incomplete")
    payload = {
        "schema": SNAPSHOT_SCHEMA,
        "text": text,
        "truncated": bool(truncated),
        "parser_version": parser_version,
        "normalization_profile": normalization_profile,
    }
    return "sha256:" + common_json_digest(payload, sort_keys=False)
