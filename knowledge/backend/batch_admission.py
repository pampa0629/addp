"""One online confirmation on a private executor channel. No public HTTP endpoint."""

import asyncio
import json
from typing import BinaryIO
from uuid import UUID

from addp_common.client.system import SystemClient
from access import RequestAccess
from batch_authorization import _manifest, _unique, issue_batch_grant
from batch_snapshot import confirm_sources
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


async def admit_batch(access: RequestAccess, library: int, batch: UUID, reader: BinaryIO, writer: BinaryIO) -> UUID:
    """The online caller owns both pipes and closes them on failure or cancellation."""
    config, record, directories = await confirm_sources(access, library, batch)
    digest, _ = _manifest(config, record)

    def exchange(facts: bytes, payload: bytes):
        try:
            for block in (facts, payload):
                if writer.write(block + b"\n") != len(block) + 1:
                    raise BatchWorkerConflict("incomplete admission request")
            writer.flush()
            reply = reader.readline(1025)
            if len(reply) > 1024 or not reply.endswith(b"\n"):
                raise BatchWorkerConflict("missing admission response")
            return json.loads(reply.decode(), object_pairs_hook=_unique)
        except (OSError, ValueError, RecursionError):
            raise BatchWorkerConflict("invalid admission response") from None

    pending = await asyncio.to_thread(exchange, await _current_facts(access), config)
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
    if await asyncio.to_thread(exchange, facts, reference) != {"bound": str(execution)}:
        raise BatchWorkerConflict("binding not confirmed")
    return execution
