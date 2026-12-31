"""Stable revision facts for Knowledge collection search cursors."""

from __future__ import annotations

import hashlib
import json
from typing import Any, Iterable


_REVISION_SCHEMA = "knowledge.search-revision/v1"


def search_revision(rows: Iterable[tuple[Any, ...]], *, sort: str) -> str:
    """Hash the active index generation facts in deterministic order.

    Rows are expected to contain ``generation``, ``digest`` and
    ``source_format``. The function intentionally receives only technical
    identities and source digests. It never accepts or stores query text,
    passages or authorization decisions.
    """

    if not isinstance(sort, str) or not sort:
        raise ValueError("search sort is invalid")
    facts = []
    for row in rows:
        if not isinstance(row, (tuple, list)) or len(row) != 3:
            raise ValueError("search revision row is invalid")
        generation, digest, source_format = row
        if not isinstance(generation, str) or not generation:
            raise ValueError("search revision generation is invalid")
        if not isinstance(digest, str) or len(digest) != 64:
            raise ValueError("search revision digest is invalid")
        if source_format not in {"pdf", "text", "markdown"}:
            raise ValueError("search revision format is invalid")
        facts.append((generation, digest, source_format))
    payload = json.dumps(
        {"schema": _REVISION_SCHEMA, "sort": sort, "generations": sorted(facts)},
        ensure_ascii=True,
        separators=(",", ":"),
    ).encode("ascii")
    return hashlib.sha256(payload).hexdigest()
