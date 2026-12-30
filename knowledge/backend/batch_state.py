"""Durable contract for folder-ingest batch state.

This module only validates and serializes a batch plan and its aggregate state.
It deliberately does not start workers, read sources, or change authorization.
The database migration stores the returned plan and item-state objects so a
future API can query and resume work without introducing a second generation
state machine.
"""

from __future__ import annotations

from dataclasses import dataclass
from datetime import datetime
from typing import Mapping
from uuid import UUID

from batch_ingest import (
    BatchAggregateState,
    BatchItemState,
    BatchPlan,
    build_batch_plan_from_payload,
    aggregate_batch_state,
)

_ALLOWED_ITEM_STATES = frozenset(("pending", "building", "succeeded", "skipped", "failed", "canceled"))
_ALLOWED_BATCH_STATES = frozenset(("planned", "running", "succeeded", "partial_failed", "failed", "canceled"))


@dataclass(frozen=True)
class BatchRecord:
    """One persisted batch snapshot, independent from execution scheduling."""

    batch: UUID
    plan: BatchPlan
    item_states: Mapping[str, BatchItemState]
    state: BatchAggregateState
    cancel_requested: bool = False
    unknown_remote_writes: bool = False
    created_at: datetime | None = None
    updated_at: datetime | None = None

    def __post_init__(self) -> None:
        if not isinstance(self.batch, UUID):
            raise TypeError("batch must be a UUID")
        if not isinstance(self.plan, BatchPlan):
            raise TypeError("plan must be a BatchPlan")
        if not isinstance(self.state, str) or self.state not in _ALLOWED_BATCH_STATES:
            raise ValueError("unknown batch state")
        if type(self.cancel_requested) is not bool or type(self.unknown_remote_writes) is not bool:
            raise TypeError("batch flags must be boolean")
        if not isinstance(self.item_states, Mapping):
            raise TypeError("item states must be a mapping")
        states = dict(self.item_states)
        expected = {entry.idempotency_key for entry in self.plan.entries}
        if set(states) != expected:
            raise ValueError("item states must match the batch plan")
        if any(not isinstance(state, str) or state not in _ALLOWED_ITEM_STATES for state in states.values()):
            raise ValueError("unknown batch work-item state")
        projected = aggregate_batch_state(
            tuple(states.values()),
            started=self.state != "planned",
            cancel_requested=self.cancel_requested,
            unknown_remote_writes=self.unknown_remote_writes,
        )
        if projected != self.state:
            raise ValueError(f"batch state does not match item states: {projected}")

    @property
    def tenant(self) -> int:
        return self.plan.tenant

    @property
    def library(self) -> int:
        return self.plan.library

    def to_payload(self) -> dict[str, object]:
        """Return a JSON-compatible query/status response shape."""

        return {
            "batch": str(self.batch),
            "tenant": self.tenant,
            "library": self.library,
            "state": self.state,
            "plan": self.plan.to_payload(),
            "item_states": dict(self.item_states),
            "cancel_requested": self.cancel_requested,
            "unknown_remote_writes": self.unknown_remote_writes,
            **({"created_at": self.created_at.isoformat()} if self.created_at else {}),
            **({"updated_at": self.updated_at.isoformat()} if self.updated_at else {}),
        }

    @classmethod
    def from_payload(cls, payload: Mapping[str, object]) -> "BatchRecord":
        """Decode a persisted/status payload and re-project its aggregate state."""

        if not isinstance(payload, Mapping):
            raise TypeError("batch payload must be an object")
        required = ("batch", "tenant", "library", "state", "plan", "item_states")
        missing = [name for name in required if name not in payload]
        if missing:
            raise ValueError("batch payload is missing " + ", ".join(missing))
        raw_batch = payload["batch"]
        try:
            batch = raw_batch if isinstance(raw_batch, UUID) else UUID(str(raw_batch))
        except (TypeError, ValueError) as exc:
            raise ValueError("batch must be a UUID") from exc
        plan_payload = payload["plan"]
        if not isinstance(plan_payload, Mapping):
            raise TypeError("batch plan must be an object")
        tenant = payload["tenant"]
        library = payload["library"]
        plan_tenant = plan_payload.get("tenant", tenant)
        plan_library = plan_payload.get("library", library)
        if plan_tenant != tenant or plan_library != library:
            raise ValueError("batch plan scope does not match batch scope")
        entries = plan_payload.get("entries")
        if not isinstance(entries, list):
            raise ValueError("batch plan entries must be a list")
        plan = build_batch_plan_from_payload(tenant, library, entries)
        raw_states = payload["item_states"]
        if not isinstance(raw_states, Mapping):
            raise TypeError("batch item states must be an object")
        if any(not isinstance(key, str) for key in raw_states):
            raise TypeError("batch item state keys must be text")
        states = dict(raw_states)
        return cls(
            batch=batch,
            plan=plan,
            item_states=states,
            state=payload["state"],
            cancel_requested=payload.get("cancel_requested", False),
            unknown_remote_writes=payload.get("unknown_remote_writes", False),
        )
