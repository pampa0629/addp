"""Bind an online confirmation over the private executor channel."""

import asyncio
from contextlib import asynccontextmanager
import json
import os
from pathlib import Path
from uuid import UUID

from addp_common.client.system import SystemClient
from access import RequestAccess
from batch_authorization import _manifest, _unique, issue_batch_grant
from batch_snapshot import confirm_selection, confirm_sources
from batch_worker import BatchWorkerConflict


async def _current_facts(access: RequestAccess) -> bytes:
    # Forward only the canonical System response. Common validates its full
    # schema and permissions before Prepare and Bind. Never synthesize an actor.
    async with SystemClient(base_url=access.settings.system_url, user_token=access._token) as client:
        facts = await client.get_authorization_context()
    user = access.user
    try:
        if (facts["principal"]["id"] != str(user.principal_id)
                or facts["context"]["tenant_id"] != str(user.tenant_id)
                or facts["context"]["tenant_membership_id"] != str(user.tenant_membership_id)
                or facts["authorization"]["authorization_version"] != str(user.authorization_version)):
            raise PermissionError("batch initiator changed")
    except (KeyError, TypeError):
        raise PermissionError("invalid batch initiator") from None
    return json.dumps(facts, ensure_ascii=False, allow_nan=False, separators=(",", ":")).encode()


@asynccontextmanager
async def _helper(executable: Path, dsn: str):
    process = await asyncio.create_subprocess_exec(
        str(executable), env={"KNOWLEDGE_DSN": dsn},
        stdin=asyncio.subprocess.PIPE, stdout=asyncio.subprocess.PIPE,
        stderr=asyncio.subprocess.DEVNULL, limit=1024,
    )
    try:
        yield process.stdout, process.stdin
        process.stdin.close()
        # A valid reply follows commit. Give the helper time to close
        # its DB connection normally. Reaping it cannot undo that commit.
        try:
            async with asyncio.timeout(1):
                await process.wait()
        except TimeoutError:
            pass
    finally:
        process.stdin.close()
        if process.returncode is None:
            try:
                process.kill()
            except ProcessLookupError:
                pass
        # Drain any buffered output as well. wait() alone can hang on a
        # stopped stream if the response exceeded the pipe's read limit.
        await process.communicate()


async def admit_batch(access: RequestAccess, library: int, batch: UUID, *, executable: Path, selections=None, pdf=False) -> UUID:
    """The helper path is a trusted deployment input, never a request parameter."""
    if (not executable.is_absolute() or not executable.is_file()
            or not os.access(executable, os.X_OK) or not access.settings.dsn):
        raise BatchWorkerConflict("missing admission helper configuration")
    if selections is None:
        config, record, directories = await confirm_sources(access, library, batch)
    else:
        config, record, directories = await confirm_selection(access, library, batch, selections, pdf=pdf)
    digest, _ = _manifest(config, record)
    facts = await _current_facts(access)
    async with _helper(executable, access.settings.dsn) as (reader, writer):
        async def exchange(facts: bytes, payload: bytes):
            try:
                async with asyncio.timeout(30):
                    writer.writelines((facts, b"\n", payload, b"\n"))
                    await writer.drain()
                    reply = await reader.readline()
                if len(reply) > 1024 or not reply.endswith(b"\n"):
                    raise BatchWorkerConflict("missing admission response")
                return json.loads(reply.decode(), object_pairs_hook=_unique)
            except (OSError, ValueError, RecursionError):
                raise BatchWorkerConflict("invalid admission response") from None

        pending = await exchange(facts, config)
        try:
            execution = UUID(pending["execution_id"])
        except (AttributeError, KeyError, TypeError, ValueError):
            raise BatchWorkerConflict("invalid pending execution") from None
        if not execution.int or pending != {"execution_id": str(execution), "config_digest": digest}:
            raise BatchWorkerConflict("pending execution scope mismatch")

        grant = await issue_batch_grant(access, execution, record, config, confirmed_directories=directories)
        facts = await _current_facts(access)
        grant.require_current(record.tenant, execution, digest)
        reference = json.dumps({
            "execution_id": str(execution), "config_digest": digest,
            "authorization_id": grant.authorization_id, "expires_at": grant.expires_at.isoformat(),
            "directories": [entry.directory_chain(directories) for entry in record.plan.entries],
        }, separators=(",", ":")).encode()
        if await exchange(facts, reference) != {"bound": str(execution)}:
            raise BatchWorkerConflict("binding not confirmed")
        return execution
