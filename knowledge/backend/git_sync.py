"""Bounded Git indexing owned by the published link, independent of a user session."""

import asyncio
import logging
import re
from contextlib import asynccontextmanager, suppress
from hashlib import sha256
from uuid import UUID, uuid4

import httpx
import psycopg
from addp_common.httptrace.client import trace_transport

from access import protect_document_parts, verify_git_blob
from flow import Document, Knowledge, SourceVersionChanged
from protection import ProjectionStore
from source import read_document_response

log = logging.getLogger(__name__)


class GitRun:
    def __init__(self, state, db, scope):
        config = state.settings
        self.state, self.db = state, db
        self.doc = Document(scope["tenant_id"], scope["library_id"], scope["engine_id"], scope["item_id"])
        self.fingerprint = scope["item_fingerprint"]
        self.format = scope["source_format"]
        self.job = UUID(scope["execution_id"])
        self.token = UUID(scope["lease_token"])
        self.previous, self.indexed = UUID(scope["generation"]), scope["git_blob"]
        self.ticket = self.blob = self.digest = None
        self.protection = ProjectionStore(db, config.security_url, state.security_tokens, config.security_enabled)
        self.service = Knowledge(db, state.parser, state.inference, config.profile, state.index)

    async def step(self, db, operation):
        row = await (await db.execute(
            "SELECT step_git_sync(%s,%s,%s)", (self.job, self.token, operation)
        )).fetchone()
        if not row[0]:
            raise PermissionError("Git execution fence rejected")

    async def request(self, operation):
        params = {"execution_id": str(self.job), "lease_token": str(self.token), "operation": operation}
        if self.ticket:
            params["authorization_id"] = self.ticket
        token = await self.state.runtime_tokens.token(self.doc.tenant)
        origin = self.state.settings.system_url
        async with httpx.AsyncClient(
            base_url=origin, transport=trace_transport(origin), trust_env=False, timeout=30
        ) as client:
            async with client.stream(
                "POST", "/api/v1/system/knowledge/git-sync-accesses",
                headers={"Authorization": "Bearer " + token}, json=params,
            ) as response:
                if response.status_code == 403:
                    raise PermissionError("Git sync denied")
                response.raise_for_status()
                if operation == "issue" and response.status_code == 201:
                    await response.aread()
                    self.ticket = str(UUID(response.json()["authorization_id"]))
                    return
                blob = response.headers.get("X-ADDP-Git-Blob", "")
                if not re.fullmatch(r"[0-9a-f]{40}(?:[0-9a-f]{24})?", blob):
                    raise SourceVersionChanged
                if operation == "probe" and response.status_code == 204:
                    return blob
                if operation == "read":
                    data = await read_document_response(response, self.format)
                    verify_git_blob(data, blob)
                    return data, blob
                raise PermissionError("unexpected Git response")

    async def index_snapshot(self, doc, source_format):
        if doc != self.doc or source_format != self.format:
            raise PermissionError
        if self.protection.enabled:
            policy = await self.protection.require_index_policy(doc.tenant, self.fingerprint, doc.engine)
        data, self.blob = await self.request("read")
        if self.protection.enabled and policy != await self.protection.require_index_policy(
            doc.tenant, self.fingerprint, doc.engine
        ):
            raise PermissionError("Git protection changed during read")
        self.digest = sha256(data).hexdigest()
        return data, self.blob

    async def current_digest(self, doc, operation):
        return await self.current_digest_for(doc, operation, ("pdf",))

    async def current_digest_for(self, doc, operation, formats):
        if doc != self.doc or formats != (self.format,) or operation != "index":
            raise PermissionError
        if self.blob != await self.request("probe"):
            raise SourceVersionChanged
        return self.digest

    async def protect_parts(self, doc, parts, action, parser_version, normalization_profile):
        if not self.protection.enabled:
            return parts
        protected, self.last_protection_metadata = await protect_document_parts(
            self.protection, doc.tenant, self.fingerprint, parts, action, parser_version, normalization_profile
        )
        return protected

    async def lock_publication(self, db, doc):
        if doc != self.doc or db is not self.db:
            raise PermissionError
        if self.protection.enabled:
            await self.protection.lock_current(doc.tenant, self.last_protection_metadata)
        # Within the same transaction as the old/new generation CAS.
        await self.step(db, "published")

    async def refresh(self):
        await self.request("issue")
        current = await self.request("probe")
        if current == self.indexed:
            await self.step(self.db, "unchanged")
            return
        await self.service._build(self, self.doc, self.format, self.job, self.previous, current, fence=self.step)

    async def heartbeat(self):
        async with await psycopg.AsyncConnection.connect(self.state.settings.dsn, autocommit=True) as db:
            while True:
                await asyncio.sleep(15)
                await self.step(db, "renew")

    async def execute(self):
        try:
            async with asyncio.timeout(900), asyncio.TaskGroup() as group:
                renew = group.create_task(self.heartbeat())
                try:
                    await self.refresh()
                finally:
                    renew.cancel()
        except (Exception, asyncio.CancelledError):
            with suppress(psycopg.Error, PermissionError):
                await self.step(self.db, "failed")
            # A revoked source may never be swept again. Collect only this
            # unpublished candidate, leaving unresolved writes behind their barrier.
            if self.blob is not None:
                try:
                    await self.service.collect(self.doc, only_generation=self.job)
                except (psycopg.Error, httpx.HTTPError, TimeoutError, RuntimeError) as exc:
                    log.warning("Git candidate cleanup failed (%s)", type(exc).__name__)
            raise
        await self.service.collect(self.doc)


async def sweep(state, worker, targets=None):
    async with await psycopg.AsyncConnection.connect(state.settings.dsn, autocommit=True) as db:
        await db.execute("SELECT expire_git_sync()")
        query = "SELECT revision FROM knowledge_git_publication WHERE stopped_at IS NULL"
        args = ()
        if targets:
            tenants, engines = zip(*targets)
            query += " AND (tenant,engine) IN (SELECT * FROM unnest(%s::bigint[],%s::bigint[]))"
            args = (list(tenants), list(engines))
        rows = await (await db.execute(query + " ORDER BY revision", args)).fetchall()
        for (revision,) in rows:
            try:
                row = await (await db.execute(
                    "SELECT claim_git_sync(%s,%s,%s)",
                    (revision, worker, "event" if targets else "scheduled"),
                )).fetchone()
                if row[0]:
                    await GitRun(state, db, row[0]).execute()
            except Exception as exc:
                # Never log request bodies, lease tokens, source data or raw SQL.
                cause = exc
                while isinstance(cause, BaseExceptionGroup):
                    cause = cause.exceptions[0]
                log.warning("Git sync failed (%s)", type(cause).__name__)


async def scan_hints(db, timeout):
    # Coalesce a burst across transactions. Never trust the sender for scope.
    hints = set()
    for wait, limit in ((timeout, 1), (0.25, 256)):
        async for notice in db.notifies(timeout=wait, stop_after=limit):
            if re.fullmatch(r"[1-9][0-9]{0,17}/[1-9][0-9]{0,17}", notice.payload):
                hints.add(tuple(map(int, notice.payload.split("/"))))
        if not hints:
            break
    return hints


async def follow(state):
    worker = uuid4()
    while True:
        try:
            async with await psycopg.AsyncConnection.connect(state.settings.dsn, autocommit=True) as db:
                await db.execute("LISTEN addp_meta_git_scan")
                loop = asyncio.get_running_loop()
                due = 0
                while True:
                    if loop.time() >= due:
                        await sweep(state, worker)
                        due = loop.time() + 300
                    hints = await scan_hints(db, max(0, due - loop.time()))
                    if hints:
                        await sweep(state, worker, hints)
        except psycopg.Error as exc:
            log.warning("Git sync listener unavailable (%s)", type(exc).__name__)
            await asyncio.sleep(5)


@asynccontextmanager
async def git_sync_worker(state):
    if state.runtime_tokens is None:
        raise RuntimeError("Git sync requires the Knowledge service credential")
    async with await psycopg.AsyncConnection.connect(state.settings.dsn, autocommit=True) as db:
        row = await (await db.execute(
            """SELECT current_user='addp_knowledge' AND current_schema()='knowledge'
               AND has_function_privilege('knowledge.claim_git_sync(uuid,uuid,text)','EXECUTE')
               AND has_function_privilege('knowledge.step_git_sync(uuid,uuid,text)','EXECUTE')
               AND has_function_privilege('knowledge.expire_git_sync()','EXECUTE')"""
        )).fetchone()
        if not row[0]:
            raise RuntimeError("Git sync requires the isolated Knowledge runtime")
    task = asyncio.create_task(follow(state))
    try:
        yield
    finally:
        task.cancel()
        with suppress(asyncio.CancelledError):
            await task
