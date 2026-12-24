"""Request-bound knowledge access. Only Manager opens Business objects."""

from datetime import UTC, datetime
from hashlib import sha256
from urllib.parse import quote

import httpx
from addp_common.auth import (
    AuthorizationContext,
    allows_permissions,
    resolve_authorization_context,
)
from addp_common.client.manager import ManagerClient
from addp_common.client.meta import MetaClient
from addp_common.client.system import SystemClient
from addp_common.httptrace.client import trace_transport
from authorization_permissions_generated import (
    KNOWLEDGE_LIBRARY_READ,
    KNOWLEDGE_LIBRARY_UPDATE,
)
from flow import Document

MAX_BYTES = 8 * 1024 * 1024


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


def pdf_target(doc, item):
    # Meta exposes only safe structural attributes. Manager re-resolves the
    # current primary reference and physical layout before opening the object.
    if (
        not isinstance(item, dict)
        or any(
            type(item.get(k)) is not int or item[k] != v
            for k, v in (("id", doc.item), ("engine_id", doc.engine), ("tenant_id", doc.tenant))
        )
        or item.get("item_type") != "object"
    ):
        raise PermissionError
    info = item["attributes"]["item"]
    path = item["full_name"]
    if (
        info.get("layout") != "single"
        or info.get("format") != "pdf"
        or not isinstance(path, str)
        or path.strip() != path
        or "/" not in path
        or any(p in ("", ".", "..") for p in path.split("/"))
        or "\\" in path
        or not path.isprintable()
    ):
        raise PermissionError
    locator = f"addp://engine/{doc.engine}/path/{quote(path, safe='/')}?type=object&item_id={doc.item}"
    return {"locator": locator, "storage_ref": path}


class RequestAccess:
    def __init__(self, db, settings, token: str, actor: AuthorizationContext):
        self.db, self.settings, self._token, self.user = db, settings, token, actor

    async def require_permission(self, permission):
        current = await authenticate(self.settings.system_url, self._token)
        if (current.tenant_id, current.tenant_membership_id, current.principal_id) != (
            self.user.tenant_id,
            self.user.tenant_membership_id,
            self.user.principal_id,
        ) or not allows_permissions(current, (permission,)):
            raise PermissionError

    async def library(self, library, write):
        await self.require_permission(KNOWLEDGE_LIBRARY_UPDATE if write else KNOWLEDGE_LIBRARY_READ)
        member = self.user.tenant_membership_id
        row = await (
            await self.db.execute(
                """
                SELECT l.owner_membership, m.membership, m.role FROM library l
            LEFT JOIN library_member m ON m.tenant=l.tenant AND m.library=l.id AND m.membership=%s
            WHERE l.tenant=%s AND l.id=%s""",
                (member, self.user.tenant_id, library),
            )
        ).fetchone()
        if not row or (row[0] != member and ((write and row[2] != "editor") or (not write and row[1] != member))):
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

    async def require_unlink(self, doc):
        await self.require_library(doc, "index")

    async def _source(self, doc, operation):
        await self.require_library(doc, operation)
        if not self.settings.manager_url:
            raise RuntimeError("No protected PDF source configured")
        async with MetaClient(self.settings.meta_url, user_token=self._token) as meta:
            item = await meta.get(f"/api/v1/meta/items/{doc.item}")
        target = pdf_target(doc, item)
        async with ManagerClient(self.settings.manager_url, user_token=self._token) as manager:
            engines = (await manager.get_engines())["data"]
            matches = [e for e in engines if type(e.get("id")) is int and e["id"] == doc.engine]
            if len(matches) != 1 or matches[0].get("engine_type") != "rustfs":
                raise PermissionError

        # The user-bound storage stream checks current System grants and
        # Security protection projections. No user supplied URL or storage key.
        origin = self.settings.manager_url
        async with (
            httpx.AsyncClient(
                base_url=origin, transport=trace_transport(origin), trust_env=False, timeout=30
            ) as client,
            client.stream(
                "GET",
                "/api/v1/manager/storage-stream",
                params=target,
                headers={"Authorization": "Bearer " + self._token, "Accept-Encoding": "identity"},
            ) as response,
        ):
            response.raise_for_status()
            size = int(response.headers.get("content-length", "0"))
            if (
                response.status_code != 200
                or not 0 < size <= MAX_BYTES
                or "content-range" in response.headers
            ):
                raise PermissionError
            data = bytearray()
            async for block in response.aiter_bytes(65536):
                if len(data) + len(block) > size:
                    raise PermissionError
                data.extend(block)
            if len(data) != size or not data.startswith(b"%PDF-"):
                raise PermissionError
        await self.require_library(doc, operation)
        return bytes(data)

    async def current_digest(self, doc, operation):
        return sha256(await self._source(doc, operation)).hexdigest()

    async def read(self, doc, operation="read"):
        return await self._source(doc, operation)
