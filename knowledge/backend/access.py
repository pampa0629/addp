"""Request-bound knowledge access. A selected SourceReader opens Business objects."""

import base64
import json
import re
from datetime import UTC, datetime
from hashlib import sha1, sha256
from urllib.parse import quote

import httpx
from addp_common.auth import (
    AuthorizationContext,
    allows_permissions,
    resolve_authorization_context,
)
from addp_common.client.meta import MetaClient
from addp_common.client.system import SystemClient
from addp_common.httptrace.client import trace_transport
from authorization_permissions_generated import (
    KNOWLEDGE_LIBRARY_READ,
    KNOWLEDGE_LIBRARY_UPDATE,
)
from flow import Document, SourceVersionChanged
from format_facts import FormatFacts
from source import SourceAuthorizationBoundaryChanged, SourceAuthorizationRequired, SourceReader
from protection import ProjectionStore, apply_projection, snapshot_hash


def verify_git_blob(data: bytes, blob: str):
    if not re.fullmatch(r"[0-9a-f]{40}(?:[0-9a-f]{24})?", blob):
        raise SourceVersionChanged
    # Git object IDs cover the blob header as well as the exact raw bytes.
    # A moving ref must not bind the bytes of A to the version of B.
    header = b"blob %d\0" % len(data)
    actual = sha1(header, usedforsecurity=False) if len(blob) == 40 else sha256(header)
    actual.update(data)
    if actual.hexdigest() != blob:
        raise SourceVersionChanged


async def authenticate(system_url: str, token: str) -> AuthorizationContext:
    if not token.startswith("addp_at_") or len(token) <= 8 or any(c.isspace() for c in token):
        raise PermissionError
    actor = await resolve_authorization_context(system_url, token)
    if (
        actor.token_type != "first_party_access_token"
        or actor.principal_type != "user"
        or actor.context_type != "tenant"
        or not actor.tenant_id
        or not actor.tenant_membership_id
        or actor.scope_mode != "unrestricted"
        or "addp.api" not in actor.audiences
        or actor.expires_at <= datetime.now(UTC)
    ):
        raise PermissionError
    return actor


def _source_path(item):
    """Keep Meta's authorized segment boundaries, including slashes inside a ref."""
    storage = item["attributes"].get("storage", {})
    if not isinstance(storage, dict):
        raise PermissionError
    if "catalog_path" not in storage:
        path = item.get("full_name")
        if not isinstance(path, str):
            raise PermissionError
        return path.split("/"), "", False

    catalog = storage["catalog_path"]
    if (
        not isinstance(catalog, dict)
        or set(catalog) != {"version", "engine_id", "segments"}
        or catalog["version"] != "catalog.path/v1"
        or type(catalog["engine_id"]) is not int
        or catalog["engine_id"] != item["engine_id"]
    ):
        raise PermissionError
    parts = catalog["segments"]
    if not isinstance(parts, list) or len(parts) < 2:
        raise PermissionError
    for part in parts:
        if (
            not isinstance(part, dict)
            or set(part) != {"term", "kind", "name"}
            or not all(isinstance(value, str) for value in part.values())
            or not part["term"] or not part["kind"]
        ):
            raise PermissionError
    if parts[0]["name"] or parts[-1]["kind"] != item["item_type"] or parts[-1]["name"] != item.get("name"):
        raise PermissionError
    payload = json.dumps(catalog, ensure_ascii=False, separators=(",", ":")).encode()
    encoded = base64.urlsafe_b64encode(payload).rstrip(b"=").decode("ascii")
    return [part["name"] for part in parts[1:]], "&catalog_path=" + encoded, any(p["term"] == "ref" for p in parts)


def document_target(doc, item, allowed_formats):
    """Bind a source target to Meta's canonical document facts.

    Knowledge never derives a format from a file suffix, MIME value or name.
    ``allowed_formats`` is an explicit consumer contract. Meta/Common remains
    the sole authority for the format, data type and layout facts.
    """
    # Meta exposes only safe structural attributes. The selected SourceReader
    # re-resolves current authorization and physical layout before opening.
    if (
        not isinstance(item, dict)
        or any(
            type(item.get(k)) is not int or item[k] != v
            for k, v in (("id", doc.item), ("engine_id", doc.engine), ("tenant_id", doc.tenant))
        )
        or item.get("item_type") not in {"object", "file"}
    ):
        raise PermissionError
    item_type = item["item_type"]
    facts = FormatFacts.from_meta_item(item)
    facts.require_single_document()
    if facts.format not in allowed_formats:
        raise PermissionError
    names, catalog_query, git = _source_path(item)
    path = "/".join(names)
    segments = path.split("/")
    if (
        path.strip() != path
        or not segments
        or (item_type == "object" and len(segments) < 2)
        or any(p in ("", ".", "..") for p in segments)
        or "\\" in path
        or not path.isprintable()
    ):
        raise PermissionError
    encoded_path = "/".join(quote(name, safe="") for name in names)
    locator = f"addp://engine/{doc.engine}/path/{encoded_path}?type={item_type}&item_id={doc.item}{catalog_query}"
    target = {"locator": locator, "storage_ref": path, "format": facts.format}
    if git:
        target["git"] = True
    return target


def pdf_target(doc, item):
    target = document_target(doc, item, ("pdf",))
    # Preserve the established PDF internal shape while the generic boundary
    # carries canonical format facts for new consumers.
    target.pop("format", None)
    return target


def text_target(doc, item):
    """Bind a TXT/Markdown target using Meta facts only.

    The public text-link route uses this same boundary. It keeps Meta/Common as
    the sole format authority and does not introduce a second format registry.
    """
    return document_target(doc, item, ("text", "markdown"))


async def visible_meta_items(meta, item_ids):
    """Read a bounded visible item batch from Meta.

    Meta applies the current user's catalog projection once for the batch and
    omits hidden or missing identities. Knowledge still validates each returned
    item against its generation's engine and canonical format before use.
    """
    ids = list(item_ids)
    if not ids:
        return {}
    if len(ids) > 100 or any(type(item_id) is not int or item_id <= 0 for item_id in ids):
        raise PermissionError("invalid metadata item batch")
    response = await meta.get_items_by_ids(ids)
    if not isinstance(response, list):
        raise PermissionError("invalid metadata item batch response")
    result = {}
    for item in response:
        if not isinstance(item, dict) or type(item.get("id")) is not int or item["id"] <= 0:
            raise PermissionError("invalid metadata item batch response")
        if item["id"] not in ids or item["id"] in result:
            raise PermissionError("unexpected metadata item")
        result[item["id"]] = item
    return result


async def require_library_member(db, tenant: int, library: int, member: int, write: bool, *, lock=False) -> bool:
    """Require membership and report whether the current library role allows edits."""
    if type(member) is not int or member <= 0:
        raise PermissionError
    hold = "FOR SHARE" if lock else ""
    row = await (
        await db.execute(
            f"""SELECT l.owner_membership,
                       (SELECT m.role FROM library_member m
                        WHERE m.tenant=l.tenant AND m.library=l.id AND m.membership=%s {hold})
                FROM library l WHERE l.tenant=%s AND l.id=%s {hold}""",
            (member, tenant, library),
        )
    ).fetchone()
    if not row or (row[0] != member and row[1] is None):
        raise PermissionError
    editable = row[0] == member or row[1] == "editor"
    if write and not editable:
        raise PermissionError
    return editable


async def protect_document_parts(protection, tenant, fingerprint, parts, action, parser_version, normalization_profile):
    """Apply the same Security snapshot and mapping rules to online and leased documents."""
    if not parts:
        raise PermissionError("empty document")
    full = "\ue000".join(part["text"] for part in parts)
    projection = await protection.require(tenant, fingerprint, full, False, parser_version, normalization_profile)
    text_snapshot_hash = snapshot_hash(full, False, parser_version, normalization_profile)
    protected = apply_projection(full, projection, action, text_snapshot_hash)
    output = protected.split("\ue000")
    if len(output) != len(parts):
        raise PermissionError("protected citation mapping unavailable")
    if any(not value.strip() for value in output):
        raise PermissionError("protected document is empty")
    binding = {
        "fingerprint": fingerprint,
        "text_snapshot_hash": text_snapshot_hash,
        "parser_version": parser_version,
        "normalization_profile": normalization_profile,
        "projection_id": projection.projection_id,
        "protection_revision": projection.revision,
    }
    return [dict(part, text=value) for part, value in zip(parts, output)], binding


class RequestAccess:
    def __init__(self, db, settings, token: str, actor: AuthorizationContext, source_reader: SourceReader, protection: ProjectionStore | None = None):
        self.db, self.settings, self._token, self.user = db, settings, token, actor
        self.source_reader = source_reader
        self.protection = protection
        self.last_protection_metadata = None

    async def require_permission(self, permission, *additional) -> AuthorizationContext:
        current = await authenticate(self.settings.system_url, self._token)
        if (current.tenant_id, current.tenant_membership_id, current.principal_id) != (
            self.user.tenant_id,
            self.user.tenant_membership_id,
            self.user.principal_id,
        ) or not allows_permissions(current, (permission, *additional)):
            raise PermissionError
        return current

    async def library(self, library, write, *additional) -> bool:
        """Require the requested access and report current index maintenance eligibility."""
        current = await self.require_permission(KNOWLEDGE_LIBRARY_UPDATE if write else KNOWLEDGE_LIBRARY_READ, *additional)
        editable = await require_library_member(
            self.db, self.user.tenant_id, library, self.user.tenant_membership_id, write
        )
        return editable and allows_permissions(current, (KNOWLEDGE_LIBRARY_UPDATE,))

    async def library_exists(self, library):
        """Check tenant ownership without requiring direct library membership."""
        await self.require_permission(KNOWLEDGE_LIBRARY_READ)
        row = await (
            await self.db.execute(
                "SELECT 1 FROM library WHERE tenant=%s AND id=%s",
                (self.user.tenant_id, library),
            )
        ).fetchone()
        if row is None or library == 0:
            raise PermissionError

    async def library_owner(self, library):
        await self.require_permission(KNOWLEDGE_LIBRARY_READ)
        row = await (
            await self.db.execute(
                "SELECT owner_membership FROM library WHERE tenant=%s AND id=%s",
                (self.user.tenant_id, library),
            )
        ).fetchone()
        if row is None or row[0] != self.user.tenant_membership_id:
            raise PermissionError

    async def directory(self, library, directory, write=False):
        await self.library(library, write)
        if directory is None:
            return
        row = await (
            await self.db.execute(
                "SELECT 1 FROM library_directory WHERE tenant=%s AND library=%s AND id=%s",
                (self.user.tenant_id, library, directory),
            )
        ).fetchone()
        if row is None:
            raise PermissionError

    async def require_reader_target(self, membership):
        # The owner must be allowed to look up this existing member in System.
        # Never pre-grant a future ID or bind a foreign tenant's membership.
        async with SystemClient(self.settings.system_url, user_token=self._token) as system:
            member = await system.get(f"/api/v1/system/tenant/memberships/{membership}")
        if (
            member.get("id") != str(membership)
            or member.get("principal_type") != "user"
            or member.get("principal_status") != "active"
            or member.get("status") != "active"
            or member.get("ended_at") is not None
            or membership == self.user.tenant_membership_id
        ):
            raise PermissionError
        if member.get("expires_at") is not None:
            expiry = datetime.fromisoformat(member["expires_at"])
            if expiry <= datetime.now(UTC):
                raise PermissionError

    async def require_library(self, doc: Document, operation):
        if doc.tenant != self.user.tenant_id or operation not in ("index", "read"):
            raise PermissionError
        await self.library(doc.library, operation == "index")

    async def _visible_target(self, doc: Document, allowed_formats, operation="read"):
        await self.require_library(doc, operation)
        async with MetaClient(self.settings.meta_url, user_token=self._token) as meta:
            try:
                item = await meta.get(f"/api/v1/meta/items/{doc.item}")
            except httpx.HTTPStatusError as exc:
                # Meta uses 404 for both missing and hidden items. Only that
                # candidate is unavailable. Catalog-wide failures must propagate.
                if exc.response.status_code == 404:
                    raise PermissionError("metadata item not visible") from exc
                raise
        return document_target(doc, item, allowed_formats)

    async def authorize_document(self, doc: Document, allowed_formats):
        """Recheck catalog visibility and canonical format without opening the source.

        Library search returns already published passages.  Meta is the authority
        for whether the current user can still see the catalog item, while source
        bytes remain reserved for association, refresh and citation delivery.
        """
        target = await self._visible_target(doc, allowed_formats)
        return target["format"]

    async def index_snapshot(self, doc: Document, source_format: str) -> tuple[bytes, str | None]:
        target = await self._visible_target(doc, (source_format,), "index")
        data = await self._read_target(doc, "index", target)
        if not target.get("git"):
            return data, None
        blob = await self._probe_source(doc, target)
        verify_git_blob(data, blob)
        return data, blob

    async def check_source_read(self, doc: Document, source_format: str) -> str | None:
        """Check current authorization and Git tree identity without reading bytes."""
        target = await self._visible_target(doc, (source_format,))
        return await self._probe_source(doc, target)

    async def _probe_source(self, doc, target):
        headers = {"Authorization": "Bearer " + self._token}
        git = target.get("git")
        if git:
            headers["X-ADDP-Git-Blob"] = "check"
        origin = self.settings.system_url
        async with httpx.AsyncClient(
            base_url=origin, transport=trace_transport(origin), trust_env=False, timeout=30
        ) as client:
            response = await client.head(
                "/api/v1/system/knowledge/source-stream",
                params={"locator": target["locator"], "storage_ref": target["storage_ref"]},
                headers=headers,
            )
        if response.status_code in (403, 409):
            # System carries the decision in a header because HEAD has no body.
            error_code = response.headers.get("x-addp-error-code")
            if not error_code and response.content:
                try:
                    payload = response.json()
                except ValueError:
                    payload = None
                if isinstance(payload, dict):
                    error_code = payload.get("error_code")
            if response.status_code == 403 and error_code == SourceAuthorizationRequired.error_code:
                raise SourceAuthorizationRequired
            if git and response.status_code == 409 and error_code == "source_version_changed":
                raise SourceVersionChanged
            if response.status_code == 409 and error_code == SourceAuthorizationBoundaryChanged.error_code:
                raise SourceAuthorizationBoundaryChanged
        if response.status_code in (401, 403):
            raise PermissionError("source read denied")
        if response.status_code != 204:
            response.raise_for_status()
            raise PermissionError("source read check unavailable")
        await self.require_library(doc, "read")

        if git:
            blob = response.headers.get("X-ADDP-Git-Blob", "")
            if not re.fullmatch(r"[0-9a-f]{40}(?:[0-9a-f]{24})?", blob):
                raise RuntimeError("Git file version unavailable")
            return blob
        return None

    async def require_unlink(self, doc):
        await self.require_library(doc, "index")

    async def _source(self, doc, operation):
        return await self._source_for(doc, operation, ("pdf",))

    async def _source_for(self, doc, operation, allowed_formats):
        target = await self._visible_target(doc, allowed_formats, operation)
        return await self._read_target(doc, operation, target)

    async def _read_target(self, doc, operation, target):
        try:
            data = await self.source_reader.read(
                token=self._token,
                locator=target["locator"],
                storage_ref=target["storage_ref"],
                source_format=target["format"],
            )
        except httpx.HTTPStatusError as exc:
            # Manager and System report a missing Git blob as a stream failure.
            # Only an authorized version check can distinguish deletion from
            # an outage. Never retry the content read or reinterpret a denial.
            if target.get("git") and exc.response.status_code in (500, 503):
                await self._probe_source(doc, target)
            raise
        await self.require_library(doc, operation)
        return data

    async def batch_source_digest(self, doc: Document, metadata: dict, source_format: str) -> str:
        """Read exactly the projected item, using the same protected stream as single links."""
        await self.require_library(doc, "index")
        target = document_target(doc, metadata, (source_format,))
        protection = self.protection
        enabled = self.settings.security_enabled
        if (type(enabled) is not bool or (enabled and protection is None)
                or (protection is not None and (protection.enabled is not enabled or protection.db is not self.db))):
            raise PermissionError("missing batch protection configuration")
        if not enabled:
            return sha256(await self._read_target(doc, "index", target)).hexdigest()

        # Confirmation hashes raw bytes but must still honor the same index
        # decision as the worker. Full text verification stays with the parser.
        fingerprint = metadata["fingerprint"]
        policy = await protection.require_index_policy(doc.tenant, fingerprint, doc.engine)
        digest = sha256(await self._read_target(doc, "index", target)).hexdigest()
        if policy != await protection.require_index_policy(doc.tenant, fingerprint, doc.engine):
            raise PermissionError("index protection changed during confirmation")
        return digest

    async def current_digest(self, doc, operation):
        return sha256(await self._source(doc, operation)).hexdigest()

    async def current_digest_for(self, doc, operation, allowed_formats):
        return sha256(await self._source_for(doc, operation, allowed_formats)).hexdigest()

    async def read(self, doc, operation="read"):
        return await self._source(doc, operation)

    async def read_for(self, doc, operation, allowed_formats):
        return await self._source_for(doc, operation, allowed_formats)

    async def text_format(self, doc):
        async with MetaClient(self.settings.meta_url, user_token=self._token) as meta:
            item = await meta.get(f"/api/v1/meta/items/{doc.item}")
        return text_target(doc, item)["format"]

    async def source_identity(self, doc):
        async with MetaClient(self.settings.meta_url, user_token=self._token) as meta:
            item = await meta.get(f"/api/v1/meta/items/{doc.item}")
        fingerprint = item.get("fingerprint")
        if not isinstance(fingerprint, str) or not fingerprint.strip():
            raise PermissionError("document identity unavailable")
        return fingerprint

    async def protect_parts(self, doc, parts, action, parser_version, normalization_profile):
        if self.protection is None or not self.protection.enabled:
            return parts
        fingerprint = await self.source_identity(doc)
        protected, self.last_protection_metadata = await protect_document_parts(
            self.protection, self.user.tenant_id, fingerprint, parts, action, parser_version, normalization_profile,
        )
        return protected

    async def lock_publication(self, db, doc: Document) -> None:
        """Only local row locks here. Network checks must finish before this transaction."""
        if db is not self.db or doc.tenant != self.user.tenant_id:
            raise PermissionError("publication scope mismatch")
        await require_library_member(db, doc.tenant, doc.library, self.user.tenant_membership_id, True, lock=True)
        if self.protection is not None and self.protection.enabled:
            await self.protection.lock_current(doc.tenant, self.last_protection_metadata)

    async def require_protected_generation(self, doc, generation):
        """Reject indexed text when its Security projection is no longer active.

        Search deliberately avoids reopening every source object.  The exact
        projection revision used to publish a generation is therefore compared
        with the current local Security projection after the change feed has
        been synchronized.  A missing, released, expired or mismatched row is
        fail-closed.
        """
        if self.protection is None or not self.protection.enabled:
            return
        if doc.tenant != self.user.tenant_id:
            raise PermissionError("protected generation tenant mismatch")
        await self.protection.sync(self.user.tenant_id)
        fingerprint = await self.source_identity(doc)
        # Read the published binding and current local projection in one
        # snapshot, scoped to this exact active document and tenant.
        row = await (await self.db.execute(
            """SELECT b.projection_id, b.protection_revision, b.text_snapshot_hash,
                      p.projection_id, p.revision, p.source_snapshot_hash, p.state, p.expires_at
               FROM pdf_generation g
               JOIN knowledge_generation_protection b ON b.generation=g.generation
               JOIN knowledge_protection_projection p ON p.tenant=g.tenant AND p.fingerprint=%s
               WHERE g.tenant=%s AND g.library=%s AND g.engine=%s AND g.item=%s
                 AND g.generation=%s AND g.state='active'""",
            (fingerprint, *doc.key, generation),
        )).fetchone()
        if not row:
            raise PermissionError("protected generation projection is missing")
        projection_id, revision, snapshot, current_id, current_revision, current_snapshot, state, expires_at = row
        if (current_id != projection_id or current_revision != revision or state != "active"
                or not snapshot or current_snapshot != snapshot):
            raise PermissionError("protected generation projection is stale")
        if expires_at is not None:
            if isinstance(expires_at, str):
                expires_at = datetime.fromisoformat(expires_at)
            if expires_at.tzinfo is None:
                expires_at = expires_at.replace(tzinfo=UTC)
            if expires_at <= datetime.now(UTC):
                raise PermissionError("protected generation projection is expired")
