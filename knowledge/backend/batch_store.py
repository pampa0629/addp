"""Persist Knowledge batch progress, never identity credentials or execution leases.

Callers authorize the immutable plan before mutation. Transactions cover only
state changes, not source reads or calls to other services.
"""

from dataclasses import replace
from uuid import UUID, uuid4, uuid5

from psycopg.types.json import Jsonb

from access import require_library_member
from batch_ingest import BatchPlan
from batch_state import BatchRecord
from batch_worker import (
    BatchClaim,
    BatchWorkerConflict,
    ItemOutcome,
    RemoteWriteState,
    claim_next,
    complete_item,
    request_cancel,
    retry_failed,
    settle_remote_writes,
)


_COLUMNS = "batch,state,plan,item_states,cancel_requested,unknown_remote_writes,created_at,updated_at"


def batch_record_from_row(row, *, tenant: int, library: int) -> BatchRecord:
    if not row or len(row) != 8:
        raise PermissionError("batch is unavailable")
    batch, state, plan, states, cancel, unknown, created, updated = row
    record = BatchRecord.from_payload({
        "batch": batch,
        "tenant": tenant,
        "library": library,
        "state": state,
        "plan": plan,
        "item_states": states,
        "cancel_requested": cancel,
        "unknown_remote_writes": unknown,
    })
    return replace(record, created_at=created, updated_at=updated)


class BatchStore:
    """Use the caller's connection and tenant/library scope for every query."""

    def __init__(self, db, tenant: int, library: int):
        self.db, self.tenant, self.library = db, tenant, library

    def _decode(self, row) -> BatchRecord:
        return batch_record_from_row(row, tenant=self.tenant, library=self.library)

    async def recent(self, limit: int) -> list[BatchRecord]:
        rows = await (await self.db.execute(
            f"SELECT {_COLUMNS} FROM knowledge_batch WHERE tenant=%s AND library=%s "
            "ORDER BY updated_at DESC,batch DESC LIMIT %s",
            (self.tenant, self.library, limit),
        )).fetchall()
        return [self._decode(row) for row in rows]

    async def get(self, batch: UUID, *, for_update: bool = False) -> BatchRecord:
        lock = " FOR UPDATE" if for_update else ""
        row = await (await self.db.execute(
            f"SELECT {_COLUMNS} FROM knowledge_batch WHERE tenant=%s AND library=%s AND batch=%s" + lock,
            (self.tenant, self.library, batch),
        )).fetchone()
        return self._decode(row)

    async def resolve_directories(self, plan: BatchPlan) -> dict[tuple[str, ...], int]:
        """Resolve all planned parent chains in one query, without creating directories."""
        if (plan.tenant, plan.library) != (self.tenant, self.library):
            raise PermissionError("batch scope mismatch")
        paths = plan.directory_paths
        directories = {}
        if paths:
            rows = await (await self.db.execute(
                "SELECT id,parent,name FROM library_directory WHERE tenant=%s AND library=%s AND name=ANY(%s)",
                (self.tenant, self.library, sorted({path[-1] for path in paths})),
            )).fetchall()
            by_name = {}
            for ident, parent, name in rows:
                by_name.setdefault((parent, name), []).append(ident)
            for path in paths:
                ids = by_name.get((directories.get(path[:-1]), path[-1]), [])
                if len(ids) != 1:
                    raise BatchWorkerConflict("batch directory missing or ambiguous")
                directories[path] = ids[0]
        plan.resolve_directory_bindings(directories)
        return directories

    async def require_new_item(self, expected: BatchRecord, engine: int, item: int) -> None:
        """Stop before the next read without fetching a full plan for every entry."""
        row = await (await self.db.execute(
            "SELECT 1 FROM knowledge_batch b WHERE tenant=%s AND library=%s AND batch=%s "
            "AND updated_at=%s AND state='planned' AND NOT cancel_requested AND NOT unknown_remote_writes "
            "AND NOT EXISTS (SELECT 1 FROM pdf_generation g WHERE g.tenant=b.tenant AND g.library=b.library "
            "AND g.engine=%s AND g.item=%s AND g.state IN ('building','active'))",
            (self.tenant, self.library, expected.batch, expected.updated_at, engine, item),
        )).fetchone()
        if row is None:
            raise BatchWorkerConflict("batch or document changed during confirmation")

    async def _locked(self, expected: BatchRecord) -> BatchRecord:
        current = await self.get(expected.batch, for_update=True)
        if current.plan != expected.plan:
            raise PermissionError("batch plan changed")
        return current

    async def require_new_selection(self, batch: UUID, items: list[int]) -> None:
        row = await (await self.db.execute(
            "SELECT EXISTS (SELECT FROM knowledge_batch WHERE tenant=%s AND library=%s AND batch=%s) "
            "OR EXISTS (SELECT FROM pdf_generation WHERE tenant=%s AND library=%s "
            "AND item=ANY(%s) AND state IN ('building','active'))",
            (self.tenant, self.library, batch, self.tenant, self.library, items),
        )).fetchone()
        if row[0]:
            raise BatchWorkerConflict("batch or item already exists")

    async def create(self, plan: BatchPlan, *, member: int, submission: UUID | None = None) -> BatchRecord:
        async with self.db.transaction():
            record = await self._insert(plan, submission or uuid4(), exclusive=submission is not None)
            await require_library_member(self.db, self.tenant, self.library, member, True, lock=True)
            return record

    async def _insert(self, plan: BatchPlan, batch: UUID, *, exclusive: bool = False) -> BatchRecord:
        if (plan.tenant, plan.library) != (self.tenant, self.library):
            raise PermissionError("batch scope mismatch")
        states = {entry.idempotency_key: "pending" for entry in plan.entries}
        row = await (await self.db.execute(
            "INSERT INTO knowledge_batch(batch,tenant,library,state,plan,item_states) "
            "VALUES (%s,%s,%s,'planned',%s,%s) ON CONFLICT (batch) DO NOTHING "
            f"RETURNING {_COLUMNS}",
            (batch, self.tenant, self.library, Jsonb(plan.to_payload()), Jsonb(states)),
        )).fetchone()
        if exclusive and not row:
            raise BatchWorkerConflict("duplicate submission")
        record = self._decode(row) if row else await self.get(batch)
        if record.plan != plan:
            raise BatchWorkerConflict("batch identity already in use")
        return record

    async def _save(self, record: BatchRecord) -> BatchRecord:
        row = await (await self.db.execute(
            "UPDATE knowledge_batch SET state=%s,item_states=%s,cancel_requested=%s,"
            "unknown_remote_writes=%s,updated_at=clock_timestamp() "
            f"WHERE tenant=%s AND library=%s AND batch=%s RETURNING {_COLUMNS}",
            (record.state, Jsonb(dict(record.item_states)), record.cancel_requested,
             record.unknown_remote_writes, self.tenant, self.library, record.batch),
        )).fetchone()
        return self._decode(row)

    async def cancel(self, expected: BatchRecord, *, member: int) -> BatchRecord:
        async with self.db.transaction():
            record = await self._save(request_cancel(await self._locked(expected)))
            await require_library_member(self.db, self.tenant, self.library, member, True, lock=True)
            return record

    async def claim(self, expected: BatchRecord, item_key: str) -> BatchClaim:
        async with self.db.transaction():
            current = await self._locked(expected)
            claim = claim_next(current, item_key=item_key)
            return BatchClaim(await self._save(claim.record), claim.item_key)

    async def complete(
        self, claim: BatchClaim, outcome: ItemOutcome, *, remote_write_state: RemoteWriteState
    ) -> BatchRecord:
        async with self.db.transaction():
            current = await self._locked(claim.record)
            updated = complete_item(current, claim.item_key, outcome, remote_write_state=remote_write_state)
            return current if updated == current else await self._save(updated)

    async def settle_reconciled(self, verified: BatchRecord) -> BatchRecord:
        """Only the owner that verified every external write may submit this snapshot."""
        async with self.db.transaction():
            current = await self._locked(verified)
            if current != verified:
                raise BatchWorkerConflict("batch changed during reconciliation")
            updated = settle_remote_writes(current)
            return current if updated == current else await self._save(updated)

    async def retry(self, expected: BatchRecord) -> BatchRecord:
        async with self.db.transaction():
            current = await self._locked(expected)
            # A repeated request for the same failed batch returns the same
            # child, even after that child has started. Never reset its states.
            return await self._insert(retry_failed(current), uuid5(current.batch, "retry-failed"))
