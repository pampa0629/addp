"""Internal batch planning for Knowledge directory ingestion.

The public Knowledge API currently links one Meta item at a time.  This module
keeps folder-batch concerns at the planning boundary so a future worker can
reuse the existing ``pdf_generation`` lifecycle without adding a second state
machine or a second source-format registry.
"""

from __future__ import annotations

from dataclasses import dataclass
from typing import Iterable, Literal, Mapping


BatchState = Literal["building", "active", "failed", "retired"]
_ALLOWED_STATES = frozenset(("building", "active", "failed", "retired"))

BatchItemState = Literal["pending", "building", "succeeded", "skipped", "failed", "canceled"]
BatchAggregateState = Literal[
    "planned", "running", "succeeded", "partial_failed", "failed", "canceled"
]
_ALLOWED_ITEM_STATES = frozenset(
    ("pending", "building", "succeeded", "skipped", "failed", "canceled")
)


@dataclass(frozen=True)
class BatchSource:
    """One already-authorized Meta item and its path inside a library batch."""

    item: int
    relative_path: str
    source_digest: str

    @classmethod
    def from_payload(cls, payload: Mapping[str, object]) -> "BatchSource":
        """Decode one public batch entry without accepting implicit coercions.

        The API boundary must carry the exact Meta item identity, relative
        library path and source digest. Authorization and digest derivation
        remain the caller's responsibility, while this adapter keeps malformed
        payloads out of the planner and preserves its existing validation.
        """

        if not isinstance(payload, Mapping):
            raise TypeError("batch source payload must be an object")
        required = ("item", "relative_path", "source_digest")
        missing = [name for name in required if name not in payload]
        if missing:
            raise ValueError("batch source payload is missing " + ", ".join(missing))
        return cls(
            item=payload["item"],
            relative_path=payload["relative_path"],
            source_digest=payload["source_digest"],
        )

    def __post_init__(self) -> None:
        if type(self.item) is not int or self.item <= 0:
            raise ValueError("item must be a positive integer")
        if not isinstance(self.relative_path, str):
            raise TypeError("relative_path must be text")
        if not isinstance(self.source_digest, str):
            raise TypeError("source_digest must be text")
        if (
            len(self.source_digest) != 64
            or any(character not in "0123456789abcdef" for character in self.source_digest)
        ):
            raise ValueError("source digest must be a lowercase SHA-256 hex digest")

    @property
    def path_parts(self) -> tuple[str, ...]:
        return normalize_relative_path(self.relative_path)

    def directory_chain(self, directories: Mapping[tuple[str, ...], int]) -> list[int]:
        parts = self.path_parts
        return [directories[parts[:n]] for n in range(1, len(parts))]

    @property
    def idempotency_key(self) -> str:
        return f"{self.item}:{self.source_digest}"


@dataclass(frozen=True)
class BatchPlan:
    """Deterministic batch plan with no storage or database side effects."""

    tenant: int
    library: int
    entries: tuple[BatchSource, ...]

    def to_payload(self) -> dict[str, object]:
        """Serialize a deterministic plan for a future batch status API."""

        return {
            "tenant": self.tenant,
            "library": self.library,
            "entries": [
                {
                    "item": entry.item,
                    "relative_path": entry.relative_path,
                    "source_digest": entry.source_digest,
                    "idempotency_key": entry.idempotency_key,
                }
                for entry in self.entries
            ],
            "directory_paths": [list(path) for path in self.directory_paths],
        }

    @property
    def directory_paths(self) -> tuple[tuple[str, ...], ...]:
        directories: set[tuple[str, ...]] = set()
        for entry in self.entries:
            parts = entry.path_parts
            directories.update(parts[:index] for index in range(1, len(parts)))
        return tuple(sorted(directories))

    def resolve_directory_bindings(
        self, directories: Mapping[tuple[str, ...], int]
    ) -> tuple[tuple[int, int], ...]:
        """Resolve every planned file to an existing library directory ID.

        Directory creation and database writes stay outside the planner.  The
        caller must first create or load the complete directory map within the
        same library, then pass it here before starting any source reads.
        Missing or extra paths are rejected so a batch cannot silently bind a
        document to a different directory or leave a partially mapped plan.
        Files at the library root have no binding and are omitted.
        """
        if not isinstance(directories, Mapping):
            raise TypeError("directories must be a path-to-ID mapping")
        normalized: dict[tuple[str, ...], int] = {}
        for path, directory in directories.items():
            if not isinstance(path, tuple) or not path or any(
                not isinstance(segment, str) or not segment or segment != segment.strip()
                for segment in path
            ):
                raise ValueError("directory paths must be normalized tuples")
            if type(directory) is not int or directory <= 0:
                raise ValueError("directory IDs must be positive integers")
            normalized[path] = directory
        expected = set(self.directory_paths)
        supplied = set(normalized)
        if supplied != expected:
            missing = expected - supplied
            extra = supplied - expected
            if missing:
                raise ValueError("directory mapping is incomplete")
            if extra:
                raise ValueError("directory mapping contains an unknown path")
        bindings = []
        for entry in self.entries:
            parts = entry.path_parts
            if len(parts) > 1:
                bindings.append((entry.item, normalized[parts[:-1]]))
        return tuple(bindings)

    def retry_failed(self, states: Mapping[str, BatchState]) -> "BatchPlan":
        """Select failed entries for a new generation attempt.

        The caller supplies states read from the existing generation lifecycle.
        Entries with no state are omitted so a retry cannot accidentally create a
        generation for an item that was not part of the recorded batch.
        """

        for key, state in states.items():
            if state not in _ALLOWED_STATES:
                raise ValueError(f"unknown generation state: {state}")
            if key not in {entry.idempotency_key for entry in self.entries}:
                raise ValueError("state contains an unknown batch item")
        return BatchPlan(
            self.tenant,
            self.library,
            tuple(entry for entry in self.entries if states.get(entry.idempotency_key) == "failed"),
        )


def normalize_relative_path(value: str) -> tuple[str, ...]:
    """Normalize a POSIX relative file path and reject traversal or ambiguity."""

    if not isinstance(value, str) or not value or "\x00" in value:
        raise ValueError("relative path must be non-empty text without NUL")
    if value.startswith("/") or value.endswith("/") or "\\" in value:
        raise ValueError("relative path must use POSIX file segments")
    parts = tuple(value.split("/"))
    # DirectoryInput stores the same names in library_directory. Reject values
    # that would be trimmed or rejected by that contract instead of planning a
    # path which cannot be persisted without silently changing the source path.
    if any(
        not part
        or part in {".", ".."}
        or part != part.strip()
        or len(part) > 120
        for part in parts
    ):
        raise ValueError("relative path contains an invalid directory segment")
    return parts


def build_batch_plan(tenant: int, library: int, sources: Iterable[BatchSource]) -> BatchPlan:
    """Build a sorted, idempotent plan from already-authorized source items."""

    if type(tenant) is not int or tenant <= 0:
        raise ValueError("tenant must be a positive integer")
    if type(library) is not int or library <= 0:
        raise ValueError("library must be a positive integer")

    by_key: dict[str, BatchSource] = {}
    by_item: dict[int, BatchSource] = {}
    by_path: dict[tuple[str, ...], BatchSource] = {}
    for source in sources:
        path = source.path_parts
        previous_key = by_item.get(source.item)
        if previous_key is not None and (
            previous_key.idempotency_key != source.idempotency_key
            or previous_key.path_parts != path
        ):
            raise ValueError("one item cannot have multiple paths or source versions in a batch")
        previous_path = by_path.get(path)
        if previous_path is not None and previous_path.idempotency_key != source.idempotency_key:
            raise ValueError("one path cannot refer to multiple source items")
        by_key.setdefault(source.idempotency_key, source)
        by_item[source.item] = source
        by_path[path] = source

    entries = tuple(sorted(by_key.values(), key=lambda source: (source.path_parts, source.item)))
    if not entries:
        raise ValueError("batch must contain at least one source")
    return BatchPlan(tenant=tenant, library=library, entries=entries)


def build_batch_plan_from_payload(
    tenant: int, library: int, payload: Iterable[Mapping[str, object]]
) -> BatchPlan:
    """Build a plan from the JSON entries accepted by a future public API.

    This is intentionally only a typed planning boundary. It does not read
    Meta, grant source access, create directories or start indexing work.
    """

    if isinstance(payload, (str, bytes, bytearray)):
        raise TypeError("batch payload must be a list of objects")
    return build_batch_plan(
        tenant,
        library,
        (BatchSource.from_payload(entry) for entry in payload),
    )


def aggregate_batch_state(
    item_states: Iterable[BatchItemState],
    *,
    started: bool = False,
    cancel_requested: bool = False,
    unknown_remote_writes: bool = False,
) -> BatchAggregateState:
    """Project recorded work-item facts into the public batch state.

    This function has no storage or authorization side effects. ``unknown_remote_writes``
    keeps a batch non-terminal until the external index write is known to be stopped or
    cleaned. A cancellation request only becomes ``canceled`` after all in-flight work
    has reached a terminal item state.
    """

    states = tuple(item_states)
    if not states:
        raise ValueError("batch must contain at least one work item")
    if any(state not in _ALLOWED_ITEM_STATES for state in states):
        raise ValueError("unknown batch work-item state")

    in_flight = any(state in {"pending", "building"} for state in states)
    if (
        cancel_requested
        and any(state == "canceled" for state in states)
        and not in_flight
        and not unknown_remote_writes
    ):
        return "canceled"
    if not started and all(state == "pending" for state in states):
        return "planned"
    if unknown_remote_writes or in_flight:
        return "running"

    successful = sum(state in {"succeeded", "skipped"} for state in states)
    failed = sum(state == "failed" for state in states)
    if failed == 0 and successful == len(states):
        return "succeeded"
    if successful:
        return "partial_failed"
    if failed == len(states):
        return "failed"
    raise ValueError("terminal batch contains unsupported work-item state")
