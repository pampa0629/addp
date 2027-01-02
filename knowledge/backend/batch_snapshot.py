"""Online confirmation of a Knowledge batch. No task, lease or grant is created here."""

import json
import re
from uuid import UUID

from access import RequestAccess, document_target, visible_meta_items
from addp_common.client.meta import MetaClient
from batch_ingest import BatchSource, build_batch_plan
from batch_state import BatchRecord
from batch_store import BatchStore
from batch_worker import BatchWorkerConflict
from flow import Document, require_user


async def _catalog(access: RequestAccess, library: int, sources):
    await access.require_permission("meta.catalog.read")
    async with MetaClient(access.settings.meta_url, user_token=access._token) as meta:
        items = await visible_meta_items(meta, [source.item for source in sources])
    entries = []
    identities = set()
    for source in sources:
        item = items.get(source.item)
        if not item:
            raise PermissionError("batch item unavailable")
        doc = Document(access.user.tenant_id, library, item.get("engine_id"), source.item)
        require_user(access, doc)
        if max(doc.key) > 2**63 - 1:
            raise PermissionError("batch identifier out of range")
        target = document_target(doc, item, ("pdf", "text", "markdown"))
        # Meta projects catalog_path for provider-specific identities. A v1
        # file path cannot bind e.g. a Git branch and tag with the same name.
        if "catalog_path" in item["attributes"].get("storage", {}):
            raise PermissionError("typed catalog identity requires a structured execution scope")
        fingerprint = item.get("fingerprint")
        if not isinstance(fingerprint, str) or not re.fullmatch("[0-9a-f]{64}", fingerprint):
            raise PermissionError("batch item identity unavailable")
        if fingerprint in identities:
            raise PermissionError("duplicate batch source")
        identities.add(fingerprint)
        if (not source.relative_path.isprintable() or len(source.relative_path.encode()) > 4096
                or len(target["storage_ref"].encode()) > 4096):
            raise ValueError("invalid execution path")
        entries.append({
            "engine_id": doc.engine,
            "item_id": doc.item,
            "relative_path": source.relative_path,
            "format": target["format"],
            "item_type": item["item_type"],
            "storage_ref": target["storage_ref"],
            "fingerprint": fingerprint,
        })
    return entries, items


def _encode(batch, library, entries):
    config = json.dumps({
        "version": 1, "batch_id": str(batch), "library_id": library, "entries": entries,
    }, ensure_ascii=False, separators=(",", ":")).encode()
    if len(config) > 512 * 1024:
        raise ValueError("batch execution configuration exceeds 512 KiB")
    return config


async def confirm_selection(access: RequestAccess, library: int, batch: UUID, selections, *, pdf: bool):
    """Read each selected root file once. Only persist digests from authorized bytes."""
    await access.library(library, True)
    store = BatchStore(access.db, access.user.tenant_id, library)
    sources = sorted(selections, key=lambda s: s.relative_path)
    entries, items = await _catalog(access, library, sources)
    for source, entry in zip(sources, entries, strict=True):
        if (entry["engine_id"] != source.engine_id
                or entry["storage_ref"].rsplit("/", 1)[-1] != source.relative_path):
            raise BatchWorkerConflict("selection changed")
        if entry["format"] == "pdf" and not pdf:
            raise BatchWorkerConflict("PDF reader required")
    # Check the serialized size before opening any source, including the
    # 64 ASCII bytes per digest which are not yet available.
    _encode(batch, library, [dict(e, source_digest="0" * 64) for e in entries])
    await store.require_new_selection(batch, [entry["item_id"] for entry in entries])
    confirmed = []
    for entry in entries:
        doc = Document(store.tenant, library, entry["engine_id"], entry["item_id"])
        digest = await access.batch_source_digest(doc, items[doc.item], entry["format"])
        confirmed.append(BatchSource(doc.item, entry["relative_path"], digest))
    current, _ = await _catalog(access, library, sources)
    await access.library(library, True)
    if current != entries:
        raise BatchWorkerConflict("selection changed during confirmation")
    plan = build_batch_plan(store.tenant, library, confirmed)
    config = _encode(batch, library, [
        dict(entry, source_digest=source.source_digest)
        for entry, source in zip(entries, confirmed, strict=True)
    ])
    record = await store.create(plan, member=access.user.tenant_membership_id, submission=batch)
    return config, record, {}


async def freeze_batch_config(access: RequestAccess, library: int, batch: UUID) -> bytes:
    """Return only the confirmed v1 execution_config, never source bytes or credentials.

    This is not an authorization decision. Binding a pending execution must check
    the locked plan again, and System independently verifies the frozen targets.
    """
    config, _, _ = await confirm_sources(access, library, batch)
    return config


async def confirm_sources(
    access: RequestAccess, library: int, batch: UUID,
) -> tuple[bytes, BatchRecord, dict[tuple[str, ...], int]]:
    """Return the checked plan and directory identities alongside the frozen scope."""
    await access.library(library, True)
    store = BatchStore(access.db, access.user.tenant_id, library)
    record = await store.get(batch)
    if not batch.int or record.state != "planned" or record.cancel_requested or record.unknown_remote_writes:
        raise BatchWorkerConflict("batch is not awaiting confirmation")

    entries, items = await _catalog(access, library, record.plan.entries)
    config = _encode(batch, library, [
        dict(entry, source_digest=source.source_digest)
        for entry, source in zip(entries, record.plan.entries, strict=True)
    ])
    directories = await store.resolve_directories(record.plan)
    # No row locks across external reads. Abort on cancellation before moving
    # to another item, and never substitute a newer version for a planned one.
    for entry, source in zip(entries, record.plan.entries, strict=True):
        doc = Document(record.tenant, library, entry["engine_id"], entry["item_id"])
        await store.require_new_item(record, doc.engine, doc.item)
        digest = await access.batch_source_digest(doc, items[doc.item], entry["format"])
        if digest != source.source_digest:
            raise BatchWorkerConflict("batch source changed")

    current, _ = await _catalog(access, library, record.plan.entries)
    await access.library(library, True)
    if current != entries or await store.get(batch) != record:
        raise BatchWorkerConflict("batch changed during confirmation")
    if await store.resolve_directories(record.plan) != directories:
        raise BatchWorkerConflict("batch directories changed during confirmation")
    return config, record, directories
