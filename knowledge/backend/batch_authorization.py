"""Private System client for confirmed batches. No task scheduling or user-token storage."""

from collections.abc import Awaitable, Callable
from dataclasses import dataclass, field
from datetime import UTC, datetime, timedelta
from hashlib import sha256
import json
import re
from typing import Literal
from uuid import UUID

import httpx
from addp_common.client.service_token import OAuthServiceTokenSource
from addp_common.httptrace.client import trace_transport

from access import RequestAccess, require_library_member
from batch_state import BatchRecord
from batch_store import BatchStore
from batch_worker import BatchClaim, BatchWorkerConflict
from common_json import common_json_digest
from source import read_document_response


def _unique(pairs):
    obj = dict(pairs)
    if len(obj) != len(pairs):
        raise ValueError("duplicate field")
    return obj


def _manifest(raw: bytes, record: BatchRecord) -> tuple[str, list[dict]]:
    """Compare the frozen execution with the Knowledge plan. System validates Meta facts."""
    if not record.batch.int or not 0 < len(raw) <= 512 * 1024:
        raise ValueError("invalid execution configuration")
    config = json.loads(raw.decode(), object_pairs_hook=_unique)
    if (not isinstance(config, dict) or set(config) != {"version", "batch_id", "library_id", "entries"}
            or type(config["version"]) is not int or config["version"] != 1
            or config["batch_id"] != str(record.batch)
            or type(config["library_id"]) is not int or config["library_id"] != record.library
            or not isinstance(config["entries"], list) or not 1 <= len(config["entries"]) <= 100):
        raise ValueError("invalid batch scope")
    for item, source in zip(config["entries"], record.plan.entries, strict=True):
        if (not isinstance(item, dict) or type(item.get("item_id")) is not int
                or item["item_id"] != source.item or item.get("relative_path") != source.relative_path
                or item.get("source_digest") != source.source_digest):
            raise ValueError("batch plan mismatch")
    return common_json_digest(config, sort_keys=True), config["entries"]


@dataclass(frozen=True)
class BatchGrant:
    authorization_id: int = field(repr=False)
    tenant: int
    membership: int
    execution: UUID
    config_digest: str
    expires_at: datetime

    def require_current(self, tenant: int, execution: UUID, digest: str) -> None:
        if (type(self.authorization_id) is not int or not 0 < self.authorization_id < 2**63
                or type(self.membership) is not int or self.membership <= 0
                or type(self.tenant) is not int or self.tenant != tenant or self.execution != execution
                or not execution.int or self.config_digest != digest
                or self.expires_at.tzinfo is None or self.expires_at <= datetime.now(UTC)
                or self.expires_at > datetime.now(UTC) + timedelta(hours=1)):
            raise PermissionError("batch authorization invalid or expired")


def _client(origin: str) -> httpx.AsyncClient:
    return httpx.AsyncClient(base_url=origin, transport=trace_transport(origin), timeout=30, trust_env=False)


def _require_status(response: httpx.Response, expected: int) -> None:
    if response.status_code in (401, 403):
        raise PermissionError("batch authorization denied")
    if response.status_code == 409:
        raise BatchWorkerConflict("execution or document changed")
    response.raise_for_status()
    if response.status_code != expected:
        raise PermissionError("unexpected authorization response")


async def issue_batch_grant(
    access: RequestAccess, pending: UUID, record: BatchRecord, config: bytes,
    *, confirmed_directories: dict[tuple[str, ...], int] | None = None,
) -> BatchGrant:
    """Only the online initiator requests a reference for an existing pending task.

    The owner must recheck the locked pending execution and plan before binding it.
    """
    if (not pending.int or record.tenant != access.user.tenant_id or record.state != "planned"
            or record.cancel_requested or record.unknown_remote_writes):
        raise BatchWorkerConflict("batch cannot be authorized")
    digest, _ = _manifest(config, record)
    store = BatchStore(access.db, record.tenant, record.library)

    async def confirm():
        await access.library(record.library, True)
        if await store.get(record.batch) != record:
            raise BatchWorkerConflict("batch changed during authorization")
        return await store.resolve_directories(record.plan)

    directories = await confirm()
    if confirmed_directories is not None and directories != confirmed_directories:
        raise BatchWorkerConflict("batch directories changed since confirmation")
    async with _client(access.settings.system_url) as client:
        response = await client.post(
            "/api/v1/system/auth/execution-authorizations/knowledge-batches",
            json={"execution_id": str(pending)}, headers={"Authorization": "Bearer " + access._token},
        )
    _require_status(response, 201)
    try:
        data = json.loads(response.content, object_pairs_hook=_unique)
        if (not isinstance(data, dict) or set(data) != {
                "id", "tenant_id", "audience", "execution_id", "config_digest", "expires_at"}
                or data["audience"] != "knowledge" or data["tenant_id"] != str(record.tenant)
                or data["execution_id"] != str(pending) or not re.fullmatch("[1-9][0-9]{0,18}", data["id"])):
            raise ValueError
        grant = BatchGrant(int(data["id"]), record.tenant, access.user.tenant_membership_id, pending,
                           data["config_digest"], datetime.fromisoformat(data["expires_at"]))
    except (TypeError, ValueError):
        raise PermissionError("malformed batch authorization") from None
    grant.require_current(record.tenant, pending, digest)
    if await confirm() != directories:
        raise BatchWorkerConflict("batch directories changed during authorization")
    grant.require_current(record.tenant, pending, digest)
    return grant


@dataclass(frozen=True)
class BatchLease:
    execution: UUID
    attempt: int
    token: UUID = field(repr=False)


async def access_batch_document(
    origin: str, tokens: OAuthServiceTokenSource, grant: BatchGrant, lease: BatchLease,
    claim: BatchClaim, config: bytes, operation: Literal["check", "read", "verify"],
    *, db, require_current: Callable[[BatchClaim, BatchLease, BatchGrant], Awaitable[None]],
) -> bytes | None:
    """Use the claimed item only. The owner checks current membership, cancellation,
    lease and protection before dispatch and before using any response.
    """
    record = claim.record
    if (operation not in ("check", "read", "verify") or type(lease.attempt) is not int
            or lease.attempt != 1 or not lease.token.int or record.state != "running"
            or record.cancel_requested or record.unknown_remote_writes
            or record.item_states.get(claim.item_key) != "building"):
        raise BatchWorkerConflict("batch item cannot be dispatched")
    digest, entries = _manifest(config, record)
    entry = next(item for item, source in zip(entries, record.plan.entries)
                 if source.idempotency_key == claim.item_key)
    grant.require_current(record.tenant, lease.execution, digest)
    store = BatchStore(db, record.tenant, record.library)

    async def confirm():
        # Check the execution owner, never the service principal's membership.
        await require_current(claim, lease, grant)
        await require_library_member(db, record.tenant, record.library, grant.membership, True)
        current = await store.get(record.batch)
        if (current.plan != record.plan or current.state != "running" or current.cancel_requested
                or current.unknown_remote_writes or current.item_states.get(claim.item_key) != "building"):
            raise BatchWorkerConflict("batch claim no longer active")
        grant.require_current(record.tenant, lease.execution, digest)

    token = await tokens.token(record.tenant)
    await confirm()
    data = None
    async with (
        _client(origin) as client,
        client.stream(
            "POST", f"/api/v1/system/execution-authorizations/{grant.authorization_id}/knowledge-document-accesses",
            headers={"Authorization": "Bearer " + token, "Accept-Encoding": "identity"},
            json={"execution_id": str(lease.execution), "attempt": lease.attempt, "lease_token": str(lease.token),
                  "batch_id": str(record.batch), "library_id": record.library, "item_id": entry["item_id"],
                  "source_digest": entry["source_digest"], "operation": operation},
        ) as response,
    ):
        _require_status(response, 200 if operation == "read" else 204)
        if operation == "read":
            if response.headers.get("content-type") != "application/octet-stream":
                raise PermissionError("unexpected document representation")
            data = await read_document_response(response, entry["format"])
            if sha256(data).hexdigest() != entry["source_digest"]:
                raise BatchWorkerConflict("document version changed")
    await confirm()
    return data
