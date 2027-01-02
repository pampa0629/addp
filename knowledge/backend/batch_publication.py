"""One private result frame. Only the Go executor can commit a leased version."""

import asyncio
import json
from typing import BinaryIO

from batch_store import BatchStore
from batch_worker import BatchClaim, BatchWorkerConflict, complete_item
from index_delivery import Delivery


class Publication:
    def __init__(self, reader: BinaryIO, writer: BinaryIO, handoff: bytes):
        self.reader, self.writer, self.handoff = reader, writer, handoff
        self.directory = None

    async def confirm_read(self):
        def exchange():
            frame = self.handoff + b"+"
            if self.writer.write(frame) != len(frame):
                raise BatchWorkerConflict("incomplete read confirmation")
            self.writer.flush()
            if self.reader.readline(6) != b"true\n":
                raise BatchWorkerConflict("lease renewal rejected")

        await asyncio.to_thread(exchange)

    async def resolve(self, db, claim: BatchClaim, item: int):
        record = claim.record
        plan = record.plan
        paths = plan.directory_paths
        directories = {}
        if paths:
            rows = await (await db.execute(
                "SELECT id,parent,name FROM library_directory WHERE tenant=%s AND library=%s AND name=ANY(%s)",
                (record.tenant, record.library, sorted({path[-1] for path in paths})),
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
        parts = next(entry.path_parts for entry in plan.entries if entry.item == item)
        self.directory = [directories[parts[:n]] for n in range(1, len(parts))]

    async def commit(self, db, claim: BatchClaim, delivery: Delivery, parts, binding):
        if self.directory is None or delivery.receipt is None:
            raise BatchWorkerConflict("missing publication evidence")
        record = claim.record
        current = await BatchStore(db, record.tenant, record.library).get(record.batch)
        if (current.plan != record.plan or current.cancel_requested or current.unknown_remote_writes
                or current.state != "running" or current.item_states.get(claim.item_key) != "building"):
            raise BatchWorkerConflict("batch changed before publication")
        updated = complete_item(current, claim.item_key, "succeeded")
        uid, stamp = delivery.receipt
        payload = json.dumps({
            "endpoint_hash": delivery.index.endpoint_hash, "task_uid": uid, "enqueued_at": stamp,
            "directory": self.directory, "parts": parts, "protection": binding,
            "prior": current.item_states, "state": updated.state,
        }, ensure_ascii=False, allow_nan=False, separators=(",", ":")).encode()
        if len(payload) > 16 << 20:
            raise BatchWorkerConflict("publication frame too large")
        try:
            await asyncio.to_thread(self._send, payload)
        except OSError:
            raise BatchWorkerConflict("publication channel closed") from None

    def _send(self, payload):
        # A colon after the handoff digest distinguishes the final frame from a check.
        for block in (self.handoff + b":" + len(payload).to_bytes(4, "big"), payload):
            if self.writer.write(block) != len(block):
                raise BatchWorkerConflict("incomplete publication")
        self.writer.flush()
        if self.reader.readline(11) != b"published\n":
            raise BatchWorkerConflict("publication not confirmed")
