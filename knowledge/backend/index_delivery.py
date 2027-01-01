"""Per-generation Meilisearch delivery. Never replay a lost submission."""

import asyncio

import httpx
from psycopg.pq import TransactionStatus


_SCOPE = "tenant=%s AND library=%s AND engine=%s AND item=%s"
_UNKNOWN = "writer_open AND state IN ('failed','retired') AND failure_code='index_write_unknown'"


class Delivery:
    def __init__(self, db, index, generation, operation):
        self.db, self.index = db, index
        self.generation, self.operation = generation, operation
        self.receipt = None
        self.key = (generation, operation, index.endpoint_hash)

    async def reserve(self, doc):
        # This commit precedes dispatch. The PK elects at most one cleanup sender.
        if not self.db.autocommit or self.db.info.transaction_status != TransactionStatus.IDLE:
            raise RuntimeError("delivery requires independent commit")
        # Serialize with expiry recovery. A foreign-key check alone can
        # wait for the generation lock without rechecking writer_open.
        condition = "writer_open AND state='building'" if self.operation == "write" else _UNKNOWN
        row = await self.db.execute(
            "INSERT INTO knowledge_index_delivery(generation,operation,endpoint_hash) "
            f"SELECT generation,%s,%s FROM pdf_generation WHERE {_SCOPE} AND generation=%s AND {condition} FOR UPDATE "
            "ON CONFLICT DO NOTHING",
            (self.operation, self.index.endpoint_hash, *doc.key, self.generation),
        )
        return row.rowcount == 1

    async def reject(self, doc, *, unresolved):
        """Only the elected writer may abandon its own unpublished version."""
        await self.db.execute(
            "UPDATE pdf_generation SET state=CASE WHEN state='building' THEN 'failed' ELSE state END, "
            "writer_open=%s,failure_code=%s "
            f"WHERE {_SCOPE} AND generation=%s AND writer_open AND state IN ('building','retired','failed')",
            (unresolved, "index_write_unknown" if unresolved else "publication_failed", *doc.key, self.generation),
        )

    async def submitted(self, uid, stamp):
        row = await self.db.execute(
            "UPDATE knowledge_index_delivery SET task_uid=%s,enqueued_at=%s "
            "WHERE generation=%s AND operation=%s AND endpoint_hash=%s AND task_uid IS NULL",
            (uid, stamp, *self.key),
        )
        if row.rowcount != 1:
            raise RuntimeError("index receipt changed")
        self.receipt = uid, stamp

    async def status(self):
        row = await (await self.db.execute(
            "SELECT task_uid,enqueued_at FROM knowledge_index_delivery "
            "WHERE generation=%s AND operation=%s AND endpoint_hash=%s", self.key,
        )).fetchone()
        if not row:
            return None
        kind = "documentAdditionOrUpdate" if self.operation == "write" else "documentDeletion"
        uid, stamp = row
        if uid is None:
            found = await self.index.find_task(kind, str(self.generation))
            if found is None:
                return None
            uid, stamp = found
            await self.submitted(uid, stamp)
        # The list only proves identity. The individual receipt proves finality.
        return await self.index.task_status(uid, kind=kind, enqueued=stamp, correlation=str(self.generation))


async def recover_writes(db, index, doc, *, only_generation=None):
    """Best effort on the next authorized maintenance of this exact document."""
    query = f"SELECT generation FROM pdf_generation WHERE {_SCOPE} AND {_UNKNOWN}"
    params = doc.key
    if only_generation is not None:
        query += " AND generation=%s"
        params = (*params, only_generation)
    rows = await (await db.execute(query, params)).fetchall()
    try:
        async with asyncio.timeout(3):
            for (generation,) in rows:
                try:
                    await _recover_generation(db, index, doc, generation)
                except (httpx.HTTPError, RuntimeError, TimeoutError, ValueError):
                    # A bad receipt must neither lift the barrier nor block other versions.
                    continue
    except TimeoutError:
        return


async def _recover_generation(db, index, doc, generation):
    write = Delivery(db, index, generation, "write")
    if await write.status() not in ("succeeded", "failed", "canceled"):
        return
    cleanup = Delivery(db, index, generation, "cleanup")
    if await cleanup.reserve(doc):
        await index.remove(generation, submitted=cleanup.submitted)
    elif await cleanup.status() != "succeeded":
        return
    # Never turn a recovered generation back into a visible one.
    await db.execute(
        "UPDATE pdf_generation SET writer_open=false,failure_code='index_write_reconciled' "
        f"WHERE {_SCOPE} AND generation=%s AND {_UNKNOWN}",
        (*doc.key, generation),
    )
