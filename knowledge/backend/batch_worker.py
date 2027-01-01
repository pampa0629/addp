"""Pure batch worker transitions for Knowledge folder ingestion.

This module deliberately does not start a task, read a source, access a storage
provider or write a database.  The batch store serializes transitions under a row lock.
Source operations run outside that transaction.  Keeping transitions pure
prevents a second document lifecycle from being introduced while still making
claim, completion, recovery and failed-item retry semantics testable.
"""

from __future__ import annotations

from dataclasses import dataclass, replace
from typing import Literal

from batch_ingest import BatchPlan, aggregate_batch_state
from batch_state import BatchRecord


ItemOutcome = Literal["succeeded", "skipped", "failed", "canceled"]
RemoteWriteState = Literal["confirmed", "unknown"]
_TERMINAL_BATCH_STATES = frozenset(("succeeded", "partial_failed", "failed", "canceled"))
_TERMINAL_ITEM_STATES = frozenset(("succeeded", "skipped", "failed", "canceled"))


class BatchWorkerConflict(ValueError):
    """The requested transition is unsafe for the current durable snapshot."""


@dataclass(frozen=True)
class BatchClaim:
    """A deterministic claim result returned to the executor."""

    record: BatchRecord
    item_key: str


def _entry_keys(record: BatchRecord) -> tuple[str, ...]:
    return tuple(entry.idempotency_key for entry in record.plan.entries)


def claim_next(record: BatchRecord, *, item_key: str | None = None) -> BatchClaim:
    """Atomically project one pending item to ``building`` in memory.

    The caller must persist the returned record in the same transaction used to
    claim the row.  An explicit key is accepted for a retryable queue, while the
    default chooses the first plan entry, preserving deterministic order.  A
    cancellation request or a terminal batch never dispatches new work.
    """

    if not isinstance(record, BatchRecord):
        raise TypeError("record must be a BatchRecord")
    if record.state in _TERMINAL_BATCH_STATES:
        raise BatchWorkerConflict("batch is already terminal")
    if record.cancel_requested:
        raise BatchWorkerConflict("batch cancellation requested")

    if record.unknown_remote_writes:
        raise BatchWorkerConflict("batch has unresolved writes")
    pending = [key for key in _entry_keys(record) if record.item_states[key] == "pending"]
    if item_key is None:
        if not pending:
            raise BatchWorkerConflict("batch has no pending work item")
        selected = pending[0]
    else:
        if not isinstance(item_key, str) or item_key not in record.item_states:
            raise BatchWorkerConflict("unknown batch work item")
        if record.item_states[item_key] != "pending":
            raise BatchWorkerConflict("batch work item is not pending")
        selected = item_key

    states = dict(record.item_states)
    states[selected] = "building"
    updated = replace(record, item_states=states, state="running")
    return BatchClaim(updated, selected)


def request_cancel(record: BatchRecord) -> BatchRecord:
    """Cancel undispatched work without treating an in-flight writer as stopped."""
    if record.state in _TERMINAL_BATCH_STATES:
        raise BatchWorkerConflict("batch is already terminal")
    states = {key: "canceled" if state == "pending" else state for key, state in record.item_states.items()}
    unknown = record.unknown_remote_writes or "building" in states.values()
    state = aggregate_batch_state(
        states.values(), started=True, cancel_requested=True, unknown_remote_writes=unknown,
    )
    return replace(record, item_states=states, state=state, cancel_requested=True, unknown_remote_writes=unknown)


def complete_item(
    record: BatchRecord,
    item_key: str,
    outcome: ItemOutcome,
    *,
    remote_write_state: RemoteWriteState = "confirmed",
) -> BatchRecord:
    """Record a claimed item outcome without reviving or hiding old work.

    Replaying the same terminal outcome is idempotent.  A different outcome or
    completing a pending item is rejected.  ``remote_write_state='unknown'``
    keeps the aggregate batch in ``running`` until an explicit
    :func:`settle_remote_writes` call proves all external writes are stopped or
    cleaned.  Cancellation of an in-flight item therefore requires confirmed
    remote-write completion at this boundary.
    """

    if not isinstance(record, BatchRecord):
        raise TypeError("record must be a BatchRecord")
    if not isinstance(item_key, str) or item_key not in record.item_states:
        raise BatchWorkerConflict("unknown batch work item")
    if outcome not in _TERMINAL_ITEM_STATES:
        raise ValueError("invalid batch item outcome")
    if remote_write_state not in {"confirmed", "unknown"}:
        raise ValueError("invalid remote write state")

    if outcome == "canceled" and not record.cancel_requested:
        raise BatchWorkerConflict("batch cancellation was not requested")
    if outcome == "canceled" and remote_write_state != "confirmed":
        raise BatchWorkerConflict("cannot cancel with unknown remote write")

    current = record.item_states[item_key]
    if current in _TERMINAL_ITEM_STATES:
        if current != outcome:
            raise BatchWorkerConflict("batch work item is already terminal")
        if remote_write_state == "unknown":
            state = aggregate_batch_state(
                tuple(record.item_states.values()),
                started=True,
                cancel_requested=record.cancel_requested,
                unknown_remote_writes=True,
            )
            return replace(record, state=state, unknown_remote_writes=True)
        return record
    if current != "building":
        raise BatchWorkerConflict("batch work item must be claimed before completion")

    states = dict(record.item_states)
    states[item_key] = outcome
    unknown = record.unknown_remote_writes or remote_write_state == "unknown"
    state = aggregate_batch_state(
        tuple(states.values()),
        started=True,
        cancel_requested=record.cancel_requested,
        unknown_remote_writes=unknown,
    )
    return replace(
        record,
        item_states=states,
        state=state,
        unknown_remote_writes=unknown,
    )


def settle_remote_writes(record: BatchRecord) -> BatchRecord:
    """Clear the global unknown-write barrier after an explicit all-clear.

    The caller must have independently reconciled every external index write and
    cleanup receipt before invoking this helper.  Any still-building item keeps
    the barrier closed and is rejected rather than inferred to be stopped.
    """

    if not isinstance(record, BatchRecord):
        raise TypeError("record must be a BatchRecord")
    if any(state == "building" for state in record.item_states.values()):
        raise BatchWorkerConflict("batch still has an in-flight work item")
    if not record.unknown_remote_writes:
        return record
    state = aggregate_batch_state(
        tuple(record.item_states.values()),
        started=True,
        cancel_requested=record.cancel_requested,
        unknown_remote_writes=False,
    )
    return replace(record, state=state, unknown_remote_writes=False)


def retry_failed(record: BatchRecord) -> BatchPlan:
    """Build a new in-memory plan containing only recorded failed items.

    This does not mutate the old batch or create a new database record.  The
    eventual executor must persist a new plan revision and retain the old batch
    as audit history.  Pending, building, canceled and unknown-write batches
    are rejected so retry cannot duplicate an active or uncertain generation.
    """

    if not isinstance(record, BatchRecord):
        raise TypeError("record must be a BatchRecord")
    if record.state not in {"failed", "partial_failed"}:
        raise BatchWorkerConflict("only failed batches can be retried")
    if record.cancel_requested:
        raise BatchWorkerConflict("canceled batch cannot be retried")
    if record.unknown_remote_writes or any(
        state in {"pending", "building"} for state in record.item_states.values()
    ):
        raise BatchWorkerConflict("batch has unresolved work")

    generation_states = {
        key: ("failed" if state == "failed" else "active")
        for key, state in record.item_states.items()
    }
    plan = record.plan.retry_failed(generation_states)
    if not plan.entries:
        raise BatchWorkerConflict("batch has no failed work item")
    return plan
