"""Private executor input for a single claimed item. No API or login-token fallback."""

import asyncio
from dataclasses import dataclass, field
from datetime import datetime
from hashlib import sha256
import json
import re
from typing import BinaryIO
from uuid import UUID

from access import protect_document_parts
from batch_authorization import BatchGrant, BatchLease, _manifest, _unique, access_batch_document
from batch_store import BatchStore
from batch_worker import BatchClaim, BatchWorkerConflict
from batch_publication import Publication
from flow import Document, parse_index_parts
from index_delivery import Delivery, recover_writes
from protection import ProjectionStore
from search import IndexTaskFailed, SearchIndex


_INPUT_LIMIT = 512 * 1024 + 1024


@dataclass(frozen=True)
class PreparedDocument:
    """Transient, protected parser output. It is not permission to publish."""

    document: Document
    source_format: str
    digest: str
    parts: list[dict] = field(repr=False)
    protection_binding: dict | None = field(repr=False)


def _decode(raw: bytes, claim: BatchClaim, *, reserved: bool, publish_protected: bool | None):
    # Only the executor supplies this pipe. It has already validated the complete
    # config with Common. Compare to the owner's claim before using credentials.
    try:
        if not 0 < len(raw) <= _INPUT_LIMIT:
            raise ValueError
        data = json.loads(raw.decode(), object_pairs_hook=_unique)
        fields = {
            "execution_id", "attempt", "lease_token", "tenant_id", "membership_id", "authorization_id",
            "expires_at", "config_digest", "item_id", "config",
        }
        if reserved:
            fields.add("generation")
        if publish_protected is not None:
            fields.add("publish_protected")
            if not reserved or not isinstance(data, dict) or data.get("publish_protected") is not publish_protected:
                raise ValueError
        if not isinstance(data, dict) or set(data) != fields:
            raise ValueError
        generation = UUID(data["generation"]) if reserved else None
        if reserved and (not generation.int or str(generation) != data["generation"]):
            raise ValueError
        if (type(data["attempt"]) is not int or data["attempt"] != 1
                or type(data["item_id"]) is not int or type(data["tenant_id"]) is not int):
            raise ValueError
        lease = BatchLease(UUID(data["execution_id"]), data["attempt"], UUID(data["lease_token"]))
        if (not lease.token.int or str(lease.execution) != data["execution_id"]
                or str(lease.token) != data["lease_token"]):
            raise ValueError
        config = json.dumps(data["config"], ensure_ascii=False, separators=(",", ":")).encode()
        record = claim.record
        digest, entries = _manifest(config, record)
        grant = BatchGrant(
            data["authorization_id"], data["tenant_id"], data["membership_id"], lease.execution,
            data["config_digest"], datetime.fromisoformat(data["expires_at"]),
        )
        grant.require_current(record.tenant, lease.execution, digest)
        entry = next(e for e, planned in zip(entries, record.plan.entries)
                     if planned.idempotency_key == claim.item_key)
        if (entry["item_id"] != data["item_id"] or type(entry["engine_id"]) is not int
                or not 0 < entry["engine_id"] < 2**63 or entry["format"] not in ("pdf", "text", "markdown")
                or not re.fullmatch("[0-9a-f]{64}", entry["fingerprint"])):
            raise ValueError
    except (AttributeError, KeyError, TypeError, ValueError, StopIteration, RecursionError):
        raise PermissionError("invalid leased document input") from None
    return grant, lease, config, entry, generation


async def prepare_batch_document(
    raw: bytes, claim: BatchClaim, *, db, origin, tokens, require_current, parser, protection: ProjectionStore,
    index: SearchIndex | None = None, publication: Publication | None = None,
) -> PreparedDocument:
    """Read once through System. Check without opening bytes at parser boundaries,
    then verify the actual version again before returning protected parts.
    """
    if protection is None or type(protection.enabled) is not bool or protection.db is not db:
        raise PermissionError("missing protection configuration")
    grant, lease, config, entry, generation = _decode(
        raw, claim, reserved=index is not None, publish_protected=protection.enabled if publication else None,
    )
    doc = Document(grant.tenant, claim.record.library, entry["engine_id"], entry["item_id"])
    if publication:
        await require_current(claim, lease, grant)
        await publication.resolve(db, claim, doc.item)
    binding = None
    policy = None

    async def guard_read(current_claim, current_lease, current_grant):
        nonlocal policy
        current = await protection.require_index_policy(doc.tenant, entry["fingerprint"], doc.engine)
        if policy is not None and current != policy:
            raise PermissionError("index protection changed during read")
        policy = current
        await require_current(current_claim, current_lease, current_grant)

    async def consume(operation):
        guard = guard_read if protection.enabled and operation == "read" else require_current
        return await access_batch_document(
            origin, tokens, grant, lease, claim, config, operation, db=db, require_current=guard,
        )

    async def check():
        await consume("check")

    async def protect(target, parts, action, parser_version, normalization):
        nonlocal binding
        result, binding = await protect_document_parts(
            protection, target.tenant, entry["fingerprint"], parts, action, parser_version, normalization,
        )
        if (policy is None or policy.projection_id != binding["projection_id"]
                or policy.revision != binding["protection_revision"]
                or policy.source_snapshot_hash != binding["text_snapshot_hash"]):
            raise PermissionError("index protection changed during parsing")
        return result

    source = await consume("read")
    if source is None:
        raise BatchWorkerConflict("document unavailable")
    if publication:
        await publication.confirm_read()
    parts = await parse_index_parts(
        parser, doc, entry["format"], source, entry["source_digest"], check, protect if protection.enabled else None,
    )

    async def verify():
        if protection.enabled:
            await protection.sync(doc.tenant)
        await consume("verify")
        if protection.enabled:
            await protection.lock_current(doc.tenant, binding)

    await verify()
    if index is not None:
        # Only the generation inside the parent's authenticated pipe frame
        # may be staged. The delivery PK prevents a second writer.
        delivery = Delivery(db, index, generation, "write")
        if not await delivery.reserve(doc):
            raise BatchWorkerConflict("batch generation not writable")
        dispatched = False
        try:
            # Registration may have waited on the unique key. Recheck after it.
            await check()
            if protection.enabled:
                await protection.sync(doc.tenant)
                await protection.lock_current(doc.tenant, binding)
            await require_current(claim, lease, grant)
            dispatched = True
            try:
                await index.write(doc, generation, parts, None, submitted=delivery.submitted)
            except IndexTaskFailed:
                dispatched = False
                raise
            # A successful write is still hidden until the owner commits.
            await verify()
            if publication:
                await publication.commit(db, claim, delivery, parts, binding)
        except BaseException:
            # Even a successful task needs confirmed removal after a denied
            # publication. Leave its receipt and writer fence for reconciliation.
            await delivery.reject(doc, unresolved=dispatched)
            raise
    return PreparedDocument(doc, entry["format"], entry["source_digest"], parts, binding)


async def recover_from_executor(reader: BinaryIO, *, db, index: SearchIndex):
    """One exact cleanup on the trusted private pipe. Never fall back to all versions."""
    try:
        raw = await asyncio.to_thread(reader.read, 257)
        if not raw or len(raw) > 256:
            raise ValueError
        target = json.loads(raw.decode(), object_pairs_hook=_unique)
        fields = ("tenant_id", "library_id", "engine_id", "item_id")
        if not isinstance(target, dict) or set(target) != {*fields, "generation"}:
            raise ValueError
        ids = tuple(target[k] for k in fields)
        if any(type(ident) is not int or not 0 < ident < 2**63 for ident in ids):
            raise ValueError
        generation = UUID(target["generation"])
        if not generation.int or str(generation) != target["generation"]:
            raise ValueError
    except (AttributeError, TypeError, ValueError, RecursionError):
        raise PermissionError("invalid cleanup target") from None
    await recover_writes(db, index, Document(*ids), only_generation=generation)


async def prepare_from_executor(
    reader: BinaryIO, writer: BinaryIO, claim: BatchClaim | None, *, db, origin, tokens, parser, protection: ProjectionStore,
    index: SearchIndex | None = None, publish: bool = False,
) -> PreparedDocument:
    """Single-item child side of Attempt.GuardDocument. The parent owns the
    lifetime of the private pipes and closes them if the execution stops.
    """
    line = await asyncio.to_thread(reader.readline, _INPUT_LIMIT + 2)
    if not line.endswith(b"\n"):
        raise PermissionError("missing executor handoff")
    raw = line[:-1]
    if claim is None:
        # The parent has already committed the claim and reservation. Load
        # only that claim, then _decode checks the entire frozen scope.
        try:
            data = json.loads(raw.decode(), object_pairs_hook=_unique)
            config = data["config"]
            tenant, library, item = data["tenant_id"], config["library_id"], data["item_id"]
            if not publish or any(type(v) is not int or not 0 < v < 2**63 for v in (tenant, library, item)):
                raise ValueError
            batch = UUID(config["batch_id"])
            if not batch.int or str(batch) != config["batch_id"]:
                raise ValueError
            record = await BatchStore(db, tenant, library).get(batch)
            key = next(entry.idempotency_key for entry in record.plan.entries if entry.item == item)
            if record.item_states[key] != "building":
                raise PermissionError("document is not claimed")
            claim = BatchClaim(record, key)
        except (AttributeError, KeyError, TypeError, ValueError, StopIteration, RecursionError):
            raise PermissionError("invalid batch claim") from None
    request = sha256(raw).hexdigest().encode("ascii") + b"\n"

    def confirm():
        if writer.write(request) != len(request):
            raise PermissionError("incomplete executor check")
        writer.flush()
        if reader.readline(6) != b"true\n":
            raise PermissionError("executor rejected document")

    async def require_current(_claim, _lease, _grant):
        # This closure is private to this exact decoded input. The parent
        # re-locks the original execution, batch and membership every time.
        try:
            await asyncio.to_thread(confirm)
        except OSError:
            raise PermissionError("executor unavailable") from None

    return await prepare_batch_document(
        raw, claim, db=db, origin=origin, tokens=tokens, require_current=require_current,
        parser=parser, protection=protection, index=index,
        publication=Publication(reader, writer, request[:-1]) if publish else None,
    )
