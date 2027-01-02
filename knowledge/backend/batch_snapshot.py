"""Online confirmation of a Knowledge batch. No task, lease or grant is created here."""

import json
import re
from uuid import UUID

from access import RequestAccess, document_target, visible_meta_items
from addp_common.client.meta import MetaClient
from batch_state import BatchRecord
from batch_store import BatchStore
from batch_worker import BatchWorkerConflict
from flow import Document, require_user


async def _catalog(access: RequestAccess, record: BatchRecord):
    await access.require_permission("meta.catalog.read")
    async with MetaClient(access.settings.meta_url, user_token=access._token) as meta:
        items = await visible_meta_items(meta, [source.item for source in record.plan.entries])
    entries = []
    identities = set()
    for source in record.plan.entries:
        item = items.get(source.item)
        if not item:
            raise PermissionError("batch item unavailable")
        doc = Document(record.tenant, record.library, item.get("engine_id"), source.item)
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
            "source_digest": source.source_digest,
            "format": target["format"],
            "item_type": item["item_type"],
            "storage_ref": target["storage_ref"],
            "fingerprint": fingerprint,
        })
    return entries, items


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

    entries, items = await _catalog(access, record)
    config = json.dumps({
        "version": 1, "batch_id": str(batch), "library_id": library, "entries": entries,
    }, ensure_ascii=False, separators=(",", ":")).encode()
    if len(config) > 512 * 1024:
        raise ValueError("batch execution configuration exceeds 512 KiB")

    directories = await store.resolve_directories(record.plan)
    # No row locks across external reads. Abort on cancellation before moving
    # to another item, and never substitute a newer version for a planned one.
    for entry in entries:
        doc = Document(record.tenant, library, entry["engine_id"], entry["item_id"])
        await store.require_new_item(record, doc.engine, doc.item)
        digest = await access.batch_source_digest(doc, items[doc.item], entry["format"])
        if digest != entry["source_digest"]:
            raise BatchWorkerConflict("batch source changed")

    current, _ = await _catalog(access, record)
    await access.library(library, True)
    if current != entries or await store.get(batch) != record:
        raise BatchWorkerConflict("batch changed during confirmation")
    if await store.resolve_directories(record.plan) != directories:
        raise BatchWorkerConflict("batch directories changed during confirmation")
    return config, record, directories
