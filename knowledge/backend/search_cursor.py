"""Authenticated continuation cursors for Knowledge search.

This module deliberately contains no search-engine or database code.  It only
defines the request-bound state that a future search owner may carry between
pages.  The token is opaque to callers and does not contain query text,
credentials, authorization decisions, names, passages, or highlights.

The owner must still re-check the current authorization and observation before
delivering a page.  A valid cursor proves integrity and binding only.  It is
not an authorization ticket.
"""

from __future__ import annotations

import base64
import hashlib
import hmac
import json
import secrets
import re
import time
from collections import OrderedDict
from dataclasses import dataclass
from datetime import datetime, timezone
from typing import Any, Iterable, Protocol


SCHEMA = "knowledge.search-continuation/v1"
DEFAULT_TTL_SECONDS = 5 * 60
MAX_TTL_SECONDS = DEFAULT_TTL_SECONDS
_HANDLE_BYTES = 32
MAX_TOKEN_LENGTH = 128
MAX_BATCH_IDS = 100
MAX_STRING_LENGTH = 256
_HEX_DIGEST = re.compile(r"^[0-9a-f]{64}$")
_OBSERVATION_TAG = re.compile(r"^[A-Za-z0-9._~:-]{1,256}$")


class SearchCursorError(ValueError):
    """Base error for cursor parsing and context validation."""

    code = "invalid_search_cursor"


class SearchCursorExpired(SearchCursorError):
    code = "search_continuation_expired"


class SearchCursorChanged(SearchCursorError):
    code = "search_context_changed"


def _positive_int(value: Any, field: str) -> int:
    if type(value) is not int or value <= 0:
        raise SearchCursorError(f"{field} must be a positive integer")
    return value


def _optional_positive_int(value: Any, field: str) -> int | None:
    if value is None:
        return None
    return _positive_int(value, field)


def _bounded_text(value: Any, field: str, *, allow_empty: bool = False) -> str:
    if not isinstance(value, str) or (not allow_empty and not value) or len(value) > MAX_STRING_LENGTH:
        raise SearchCursorError(f"{field} is invalid")
    if any(ord(char) < 0x20 or ord(char) == 0x7F for char in value):
        raise SearchCursorError(f"{field} is invalid")
    return value


def _timestamp(value: Any, field: str) -> int:
    if type(value) is not int or value < 0:
        raise SearchCursorError(f"{field} is invalid")
    return value


@dataclass(frozen=True)
class SearchCursorContext:
    """The facts that make a continuation cursor specific to one search."""

    principal: int
    tenant: int
    membership: int
    scope: str
    library: int | None
    limit: int
    query_digest: str
    filter_digest: str
    search_revision: str
    sort: str
    observation_tag: str
    engine: int | None = None
    model_revision: str = ""
    run_id: str = ""

    def __post_init__(self) -> None:
        _positive_int(self.principal, "principal")
        _positive_int(self.tenant, "tenant")
        _positive_int(self.membership, "membership")
        if self.scope not in {"library", "tenant"}:
            raise SearchCursorError("scope is invalid")
        if self.scope == "library":
            _positive_int(self.library, "library")
        elif self.library is not None:
            raise SearchCursorError("tenant cursor cannot contain a library")
        _optional_positive_int(self.engine, "engine")
        if type(self.limit) is not int or not 1 <= self.limit <= 20:
            raise SearchCursorError("limit is invalid")
        if not isinstance(self.query_digest, str) or not _HEX_DIGEST.fullmatch(self.query_digest):
            raise SearchCursorError("query_digest is invalid")
        if not isinstance(self.filter_digest, str) or not _HEX_DIGEST.fullmatch(self.filter_digest):
            raise SearchCursorError("filter_digest is invalid")
        _bounded_text(self.search_revision, "search_revision")
        _bounded_text(self.sort, "sort")
        if not isinstance(self.observation_tag, str) or not _OBSERVATION_TAG.fullmatch(self.observation_tag):
            raise SearchCursorError("observation_tag is invalid")
        _bounded_text(self.model_revision, "model_revision", allow_empty=True)
        _bounded_text(self.run_id, "run_id", allow_empty=True)

    @classmethod
    def from_query(
        cls,
        *,
        principal: int,
        tenant: int,
        membership: int,
        scope: str,
        library: int | None,
        limit: int,
        query: str,
        filters: dict[str, Any] | None = None,
        search_revision: str,
        sort: str,
        observation_tag: str,
        engine: int | None = None,
        model_revision: str = "",
        run_id: str = "",
    ) -> "SearchCursorContext":
        """Build a context without putting the query itself into the token."""

        if not isinstance(query, str):
            raise SearchCursorError("query is invalid")
        if filters is None:
            filters = {}
        if not isinstance(filters, dict):
            raise SearchCursorError("filters are invalid")
        try:
            filter_json = json.dumps(
                filters, ensure_ascii=True, separators=(",", ":"), sort_keys=True, allow_nan=False
            ).encode("ascii")
        except (TypeError, ValueError):
            raise SearchCursorError("filters are invalid") from None
        return cls(
            principal=principal,
            tenant=tenant,
            membership=membership,
            scope=scope,
            library=library,
            limit=limit,
            query_digest=hashlib.sha256(query.encode("utf-8")).hexdigest(),
            filter_digest=hashlib.sha256(filter_json).hexdigest(),
            search_revision=search_revision,
            sort=sort,
            observation_tag=observation_tag,
            engine=engine,
            model_revision=model_revision,
            run_id=run_id,
        )


class SearchCursorStateStore(Protocol):
    """Durable state boundary for opaque continuation handles.

    Production callers must provide an Infra-backed implementation.  The
    cursor token only authenticates a random handle, so losing this state must
    fail closed instead of silently restarting a search.
    """

    def put(self, handle: bytes, cursor: "SearchCursor") -> None:
        ...

    def get(self, handle: bytes) -> "SearchCursor | None":
        ...

    def delete(self, handle: bytes) -> None:
        ...


class AsyncSearchCursorStateStore(Protocol):
    """Async state boundary used by the FastAPI/PostgreSQL runtime."""

    async def put(self, handle: bytes, cursor: "SearchCursor") -> None:
        ...

    async def get(self, handle: bytes) -> "SearchCursor | None":
        ...

    async def delete(self, handle: bytes) -> None:
        ...


class MemorySearchCursorStateStore:
    """Bounded in-memory store for unit tests and local contract exercises.

    This implementation is deliberately not a production default.  A new
    process has a new store, and eviction can invalidate a still-live cursor.
    """

    def __init__(self, *, max_entries: int = 1024) -> None:
        if type(max_entries) is not int or not 1 <= max_entries <= 4096:
            raise ValueError("search cursor store size is invalid")
        self._max_entries = max_entries
        self._states: OrderedDict[bytes, SearchCursor] = OrderedDict()

    def put(self, handle: bytes, cursor: "SearchCursor") -> None:
        if not isinstance(handle, bytes) or not handle:
            raise ValueError("search cursor handle is invalid")
        self._states.pop(handle, None)
        self._states[handle] = cursor
        while len(self._states) > self._max_entries:
            self._states.popitem(last=False)

    def get(self, handle: bytes) -> "SearchCursor | None":
        return self._states.get(handle)

    def delete(self, handle: bytes) -> None:
        self._states.pop(handle, None)


@dataclass(frozen=True)
class SearchCursor:
    context: SearchCursorContext
    issued_at: int
    expires_at: int
    position: int
    pending_ids: tuple[str, ...] = ()
    previous_ids: tuple[str, ...] = ()

    def __post_init__(self) -> None:
        issued = _timestamp(self.issued_at, "issued_at")
        expires = _timestamp(self.expires_at, "expires_at")
        if expires <= issued:
            raise SearchCursorError("cursor expiry must be after issuance")
        if type(self.position) is not int or self.position < 0:
            raise SearchCursorError("position is invalid")
        for field, values in (("pending_ids", self.pending_ids), ("previous_ids", self.previous_ids)):
            if not isinstance(values, tuple) or len(values) > MAX_BATCH_IDS:
                raise SearchCursorError(f"{field} is invalid")
            for value in values:
                _bounded_text(value, field)

    def to_record(self) -> dict[str, Any]:
        """Return the storage-only state record, excluding the random handle.

        The record contains only validated request bindings and technical
        progress.  It is suitable for an Infra state table and deliberately
        excludes query text, credentials, authorization decisions and content.
        """

        return {
            "schema": SCHEMA,
            "context": {
                "principal": self.context.principal,
                "tenant": self.context.tenant,
                "membership": self.context.membership,
                "scope": self.context.scope,
                "library": self.context.library,
                "limit": self.context.limit,
                "query_digest": self.context.query_digest,
                "filter_digest": self.context.filter_digest,
                "search_revision": self.context.search_revision,
                "sort": self.context.sort,
                "observation_tag": self.context.observation_tag,
                "engine": self.context.engine,
                "model_revision": self.context.model_revision,
                "run_id": self.context.run_id,
            },
            "issued_at": self.issued_at,
            "expires_at": self.expires_at,
            "position": self.position,
            "pending_ids": list(self.pending_ids),
            "previous_ids": list(self.previous_ids),
        }

    @classmethod
    def from_record(cls, record: Any) -> "SearchCursor":
        """Validate and rebuild a cursor from an Infra state record."""

        if not isinstance(record, dict) or record.get("schema") != SCHEMA:
            raise SearchCursorError("search cursor state is invalid")
        if set(record) != {
            "schema", "context", "issued_at", "expires_at", "position", "pending_ids", "previous_ids"
        }:
            raise SearchCursorError("search cursor state is invalid")
        context_data = record.get("context")
        if not isinstance(context_data, dict):
            raise SearchCursorError("search cursor state is invalid")
        context_keys = {
            "principal", "tenant", "membership", "scope", "library", "limit",
            "query_digest", "filter_digest", "search_revision", "sort",
            "observation_tag", "engine", "model_revision", "run_id",
        }
        if set(context_data) != context_keys:
            raise SearchCursorError("search cursor state is invalid")
        try:
            context = SearchCursorContext(**context_data)
            pending_ids = record["pending_ids"]
            previous_ids = record["previous_ids"]
            if not isinstance(pending_ids, list) or not isinstance(previous_ids, list):
                raise SearchCursorError("search cursor state is invalid")
            return cls(
                context=context,
                issued_at=record["issued_at"],
                expires_at=record["expires_at"],
                position=record["position"],
                pending_ids=tuple(pending_ids),
                previous_ids=tuple(previous_ids),
            )
        except SearchCursorError:
            raise
        except (KeyError, TypeError, ValueError):
            raise SearchCursorError("search cursor state is invalid") from None

    def advance(self, *, position: int, pending_ids: Iterable[str] = (), previous_ids: Iterable[str] = ()) -> "SearchCursor":
        """Advance without changing issuance or expiry.

        A later page must not extend the original five-minute window, move
        backwards in the candidate stream, or discard IDs used for cross-page
        de-duplication.  The owner should call this only after the current
        observation has been checked and before encoding the next cursor.
        """

        if type(position) is not int or position < self.position:
            raise SearchCursorError("cursor position cannot move backwards")
        next_previous = tuple(previous_ids)
        if not set(self.previous_ids).issubset(next_previous):
            raise SearchCursorError("cursor de-duplication state cannot move backwards")
        return SearchCursor(
            context=self.context,
            issued_at=self.issued_at,
            expires_at=self.expires_at,
            position=position,
            pending_ids=tuple(pending_ids),
            previous_ids=next_previous,
        )


def _now_seconds(now: int | float | datetime | None) -> int:
    if now is None:
        return int(time.time())
    if isinstance(now, datetime):
        if now.tzinfo is None:
            now = now.replace(tzinfo=timezone.utc)
        return int(now.timestamp())
    if isinstance(now, (int, float)) and now >= 0:
        return int(now)
    raise SearchCursorError("now is invalid")


def _derive_key(secret: bytes | str, namespace: str) -> bytes:
    if isinstance(secret, str):
        secret = secret.encode("utf-8")
    if not isinstance(secret, bytes) or not secret:
        raise ValueError("search cursor secret is required")
    if not isinstance(namespace, str) or not namespace:
        raise ValueError("search cursor namespace is required")
    return hmac.new(secret, namespace.encode("utf-8"), hashlib.sha256).digest()


def _encode_token(key: bytes, handle: bytes) -> str:
    signature = hmac.new(key, handle, hashlib.sha256).digest()
    token = base64.urlsafe_b64encode(handle + signature).rstrip(b"=").decode("ascii")
    if len(token) > MAX_TOKEN_LENGTH:
        raise SearchCursorError("search cursor is too large")
    return token


def _decode_handle(key: bytes, token: str) -> bytes:
    if not isinstance(token, str) or not 1 <= len(token) <= MAX_TOKEN_LENGTH:
        raise SearchCursorError("search cursor is invalid")
    try:
        padded = token + "=" * (-len(token) % 4)
        encoded = base64.urlsafe_b64decode(padded.encode("ascii"))
        canonical = base64.urlsafe_b64encode(encoded).rstrip(b"=").decode("ascii")
        if token != canonical or len(encoded) != _HANDLE_BYTES + hashlib.sha256().digest_size:
            raise SearchCursorError("search cursor is invalid")
        raw, signature = encoded[:_HANDLE_BYTES], encoded[_HANDLE_BYTES:]
        expected_signature = hmac.new(key, raw, hashlib.sha256).digest()
        if not hmac.compare_digest(signature, expected_signature):
            raise SearchCursorError("search cursor is invalid")
        return raw
    except SearchCursorError:
        raise
    except (ValueError, TypeError, UnicodeError, json.JSONDecodeError):
        raise SearchCursorError("search cursor is invalid") from None


def _validate_loaded_cursor(
    cursor: SearchCursor, expected: SearchCursorContext, now: int | float | datetime | None
) -> None:
    current = _now_seconds(now)
    if current >= cursor.expires_at:
        raise SearchCursorExpired("search continuation has expired")
    if cursor.issued_at > current:
        raise SearchCursorError("search cursor is invalid")
    if cursor.context != expected:
        raise SearchCursorChanged("search observation or request context changed")


class SearchCursorCodec:
    """Encode and decode a purpose-bound opaque state handle.

    The state store is explicit.  Production integration must provide an
    Infra-backed implementation so a handle survives a request across
    instances.  The token itself never contains context, offsets, candidate
    IDs, or JSON.
    """

    def __init__(
        self,
        secret: bytes | str,
        *,
        store: SearchCursorStateStore,
        ttl_seconds: int = DEFAULT_TTL_SECONDS,
        namespace: str = SCHEMA,
    ):
        if type(ttl_seconds) is not int or not 1 <= ttl_seconds <= MAX_TTL_SECONDS:
            raise ValueError("search cursor TTL is invalid")
        if not all(hasattr(store, method) for method in ("put", "get", "delete")):
            raise TypeError("search cursor state store is required")
        self._key = _derive_key(secret, namespace)
        self.ttl_seconds = ttl_seconds
        self._store = store

    def issue(
        self,
        context: SearchCursorContext,
        *,
        position: int = 0,
        pending_ids: Iterable[str] = (),
        previous_ids: Iterable[str] = (),
        now: int | float | datetime | None = None,
    ) -> str:
        issued = _now_seconds(now)
        cursor = SearchCursor(
            context=context,
            issued_at=issued,
            expires_at=issued + self.ttl_seconds,
            position=position,
            pending_ids=tuple(pending_ids),
            previous_ids=tuple(previous_ids),
        )
        return self.encode(cursor)

    def encode(self, cursor: SearchCursor) -> str:
        handle = secrets.token_bytes(_HANDLE_BYTES)
        self._store.put(handle, cursor)
        return _encode_token(self._key, handle)

    def decode(
        self,
        token: str,
        *,
        expected: SearchCursorContext,
        now: int | float | datetime | None = None,
    ) -> SearchCursor:
        raw = _decode_handle(self._key, token)
        cursor = self._store.get(raw)
        if cursor is None:
            raise SearchCursorError("search cursor is invalid")
        try:
            _validate_loaded_cursor(cursor, expected, now)
        except SearchCursorExpired:
            self._store.delete(raw)
            raise
        return cursor


class AsyncSearchCursorCodec:
    """Async counterpart for durable stores used by the web service.

    It shares the same token and state-record contract as SearchCursorCodec.
    The synchronous codec remains useful for pure tests, while this class
    avoids blocking the event loop when the store is PostgreSQL-backed.
    """

    def __init__(
        self,
        secret: bytes | str,
        *,
        store: AsyncSearchCursorStateStore,
        ttl_seconds: int = DEFAULT_TTL_SECONDS,
        namespace: str = SCHEMA,
    ):
        if type(ttl_seconds) is not int or not 1 <= ttl_seconds <= MAX_TTL_SECONDS:
            raise ValueError("search cursor TTL is invalid")
        if not all(hasattr(store, method) for method in ("put", "get", "delete")):
            raise TypeError("search cursor state store is required")
        self._key = _derive_key(secret, namespace)
        self.ttl_seconds = ttl_seconds
        self._store = store

    async def issue(
        self,
        context: SearchCursorContext,
        *,
        position: int = 0,
        pending_ids: Iterable[str] = (),
        previous_ids: Iterable[str] = (),
        now: int | float | datetime | None = None,
    ) -> str:
        issued = _now_seconds(now)
        cursor = SearchCursor(
            context=context,
            issued_at=issued,
            expires_at=issued + self.ttl_seconds,
            position=position,
            pending_ids=tuple(pending_ids),
            previous_ids=tuple(previous_ids),
        )
        return await self.encode(cursor)

    async def encode(self, cursor: SearchCursor) -> str:
        handle = secrets.token_bytes(_HANDLE_BYTES)
        await self._store.put(handle, cursor)
        return _encode_token(self._key, handle)

    async def decode(
        self,
        token: str,
        *,
        expected: SearchCursorContext,
        now: int | float | datetime | None = None,
    ) -> SearchCursor:
        raw = _decode_handle(self._key, token)
        cursor = await self._store.get(raw)
        if cursor is None:
            raise SearchCursorError("search cursor is invalid")
        try:
            _validate_loaded_cursor(cursor, expected, now)
        except SearchCursorExpired:
            await self._store.delete(raw)
            raise
        return cursor
