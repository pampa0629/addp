"""Knowledge's independent Security projection and document-text executor.

The module deliberately keeps a local projection copy and cursor. A missing,
expired, released, or mismatched projection fails closed. Security is optional
at deployment level, but once enabled this owner never falls back to Manager.
"""
from __future__ import annotations

from dataclasses import dataclass
from datetime import UTC, datetime
from hashlib import sha256
import json
import re
from typing import TYPE_CHECKING, Any

import httpx

if TYPE_CHECKING:
    from addp_common.client.service_token import OAuthServiceTokenSource

SNAPSHOT_SCHEMA = "addp.document_text_snapshot/v2"
OWNER = "knowledge"
INDEX = "index"
READ = "read"
PHONE = "addp.mask.phone_occurrences/v1"
KEEP = "addp.mask.keep_prefix_suffix/v2"


@dataclass(frozen=True)
class Projection:
    projection_id: str
    revision: str
    state: str
    source_snapshot_hash: str
    rules: tuple[dict[str, Any], ...]
    expires_at: str | None


def snapshot_hash(text: str, truncated: bool, parser_version: str, normalization_profile: str) -> str:
    if not parser_version.strip() or not normalization_profile.strip():
        raise PermissionError("document protection identity is incomplete")
    payload = {
        "schema": SNAPSHOT_SCHEMA,
        "text": text,
        "truncated": bool(truncated),
        "parser_version": parser_version,
        "normalization_profile": normalization_profile,
    }
    return "sha256:" + sha256(json.dumps(payload, ensure_ascii=False, separators=(",", ":")).encode()).hexdigest()


def _mask_phone(text: str, decision: dict[str, Any]) -> str:
    params = decision.get("parameters") or {}
    exact = params.get("exact_runes")
    prefix = params.get("prefix_runes")
    suffix = params.get("suffix_runes")
    replacement = params.get("replacement")
    if not all(isinstance(v, int) and not isinstance(v, bool) and v >= 0 for v in (exact, prefix, suffix)) or not isinstance(replacement, str):
        raise PermissionError("invalid phone protection parameters")
    pattern = re.compile(r"(?<![0-9])[0-9]{%d}(?![0-9])" % exact)
    def replace(match: re.Match[str]) -> str:
        value = match.group(0)
        return value[:prefix] + replacement + value[len(value)-suffix:] if prefix + suffix <= len(value) else replacement
    return pattern.sub(replace, text)


def _mask_keep(text: str, decision: dict[str, Any]) -> str:
    params = decision.get("parameters") or {}
    prefix = params.get("prefix_runes")
    suffix = params.get("suffix_runes")
    replacement = params.get("replacement", "*")
    if not all(isinstance(v, int) and not isinstance(v, bool) and v >= 0 for v in (prefix, suffix)) or not isinstance(replacement, str):
        raise PermissionError("invalid keep-prefix-suffix parameters")
    value = list(text)
    if len(value) <= prefix + suffix:
        return text
    return "".join(value[:prefix]) + replacement * (len(value) - prefix - suffix) + "".join(value[len(value)-suffix:])


def apply_projection(text: str, projection: Projection, action: str, expected_hash: str) -> str:
    if projection.state != "active" or projection.source_snapshot_hash != expected_hash:
        raise PermissionError("document protection projection is stale")
    selected = [r for r in projection.rules if r.get("action") == action and r.get("component", {}).get("key") == "$document.text"]
    if len(selected) != 1:
        raise PermissionError("document protection action is missing")
    decision = selected[0].get("decision") or {}
    effect = decision.get("effect")
    if effect == "allow":
        return text
    if effect == "deny":
        raise PermissionError("document protection denied")
    if effect == "suppress":
        return ""
    if effect != "mask":
        raise PermissionError("unsupported document protection effect")
    algorithm = decision.get("algorithm")
    if algorithm == PHONE:
        return _mask_phone(text, decision)
    if algorithm == KEEP:
        return _mask_keep(text, decision)
    raise PermissionError("unsupported document protection algorithm")


class ProjectionStore:
    def __init__(self, db, security_url: str, token_source: "OAuthServiceTokenSource | None", enabled: bool):
        self.db = db
        self.security_url = security_url.rstrip("/")
        self.token_source = token_source
        self.enabled = enabled

    async def sync(self, tenant: int) -> None:
        if not self.enabled:
            return
        if not self.security_url or self.token_source is None:
            raise PermissionError("Knowledge protection is not configured")
        row = await (await self.db.execute("SELECT cursor FROM knowledge_protection_checkpoint WHERE tenant=%s", (tenant,))).fetchone()
        cursor = row[0] if row else ""
        token = await self.token_source.token(tenant)
        params = {"limit": "200"}
        if cursor:
            params["after_cursor"] = cursor
        async with httpx.AsyncClient(base_url=self.security_url, timeout=15, trust_env=False) as client:
            response = await client.get("/api/v1/security/runtime/protection-projections/changes", params=params, headers={"Authorization": f"Bearer {token}"})
        if response.status_code != 200:
            raise PermissionError("Security protection projection unavailable")
        payload = response.json()
        if payload.get("schema_version") != "security.protection_projection_changes/v1":
            raise PermissionError("unsupported Security projection feed")
        changes = payload.get("changes", [])
        next_cursor = payload.get("next_cursor") or cursor
        async with self.db.transaction():
            for change in changes:
                operation = change.get("operation")
                projection = change.get("projection")
                if operation == "upsert" and isinstance(projection, dict) and projection.get("consumer_owner") == OWNER:
                    target = projection.get("target") or {}
                    await self.db.execute(
                        """INSERT INTO knowledge_protection_projection
                           (tenant,fingerprint,projection_id,revision,state,source_snapshot_hash,payload,expires_at)
                           VALUES (%s,%s,%s,%s,%s,%s,%s,%s)
                           ON CONFLICT (tenant,fingerprint) DO UPDATE SET projection_id=EXCLUDED.projection_id,
                           revision=EXCLUDED.revision,state=EXCLUDED.state,source_snapshot_hash=EXCLUDED.source_snapshot_hash,
                           payload=EXCLUDED.payload,expires_at=EXCLUDED.expires_at""",
                        (tenant, target.get("resource_identity", ""), projection.get("projection_id"), projection.get("revision"),
                         projection.get("state"), projection.get("source_snapshot_hash"), json.dumps(projection), projection.get("expires_at")),
                    )
                elif operation == "release":
                    release = change.get("release") or {}
                    await self.db.execute("DELETE FROM knowledge_protection_projection WHERE tenant=%s AND projection_id=%s", (tenant, release.get("projection_id")))
            if next_cursor:
                await self.db.execute("""INSERT INTO knowledge_protection_checkpoint(tenant,cursor) VALUES (%s,%s)
                    ON CONFLICT (tenant) DO UPDATE SET cursor=EXCLUDED.cursor""", (tenant, next_cursor))
        if next_cursor:
            async with httpx.AsyncClient(base_url=self.security_url, timeout=15, trust_env=False) as client:
                ack = await client.post("/api/v1/security/runtime/protection-projection-acknowledgements", json={"applied_cursor": next_cursor}, headers={"Authorization": f"Bearer {token}"})
            if ack.status_code not in (200, 204):
                raise PermissionError("Security projection acknowledgement failed")

    async def lock_current(self, tenant: int, binding: dict | None) -> None:
        """Serialize publication against replacement and release of the local projection."""
        if not binding:
            raise PermissionError("protected generation binding is missing")
        # Evaluate expiry after the lock wait using the database clock.
        row = await (await self.db.execute(
            """WITH current_projection AS MATERIALIZED (
                   SELECT expires_at FROM knowledge_protection_projection
                   WHERE tenant=%s AND fingerprint=%s AND projection_id=%s AND revision=%s
                     AND source_snapshot_hash=%s AND state='active' FOR SHARE
               )
               SELECT 1 FROM current_projection WHERE expires_at IS NULL OR expires_at > clock_timestamp()""",
            (tenant, binding["fingerprint"], binding["projection_id"], binding["protection_revision"],
             binding["text_snapshot_hash"]),
        )).fetchone()
        if not row:
            raise PermissionError("protected generation projection changed before publication")

    async def require(self, tenant: int, fingerprint: str, text: str, truncated: bool, parser_version: str, normalization_profile: str) -> Projection:
        if not self.enabled:
            raise PermissionError("Knowledge protection is not enabled for this deployment")
        await self.sync(tenant)
        row = await (await self.db.execute("SELECT payload FROM knowledge_protection_projection WHERE tenant=%s AND fingerprint=%s", (tenant, fingerprint))).fetchone()
        if not row:
            raise PermissionError("Knowledge protection projection is missing")
        payload = row[0]
        if isinstance(payload, str):
            try:
                payload = json.loads(payload)
            except (TypeError, ValueError) as exc:
                raise PermissionError("Knowledge protection projection is malformed") from exc
        if not isinstance(payload, dict):
            raise PermissionError("Knowledge protection projection is malformed")
        projection_id = payload.get("projection_id")
        revision = payload.get("revision")
        state = payload.get("state")
        source_snapshot_hash = payload.get("source_snapshot_hash")
        rules = payload.get("rules")
        expires_at = payload.get("expires_at")
        if any(not isinstance(value, str) or not value.strip() for value in (projection_id, revision, state, source_snapshot_hash)):
            raise PermissionError("Knowledge protection projection is incomplete")
        if not isinstance(rules, (list, tuple)) or any(not isinstance(rule, dict) for rule in rules):
            raise PermissionError("Knowledge protection projection rules are malformed")
        if expires_at is not None and not isinstance(expires_at, str):
            raise PermissionError("Knowledge protection projection expiry is malformed")
        if expires_at is not None:
            try:
                expiry = datetime.fromisoformat(expires_at)
            except ValueError as exc:
                raise PermissionError("Knowledge protection projection expiry is malformed") from exc
            if expiry.tzinfo is None:
                expiry = expiry.replace(tzinfo=UTC)
            if expiry <= datetime.now(UTC):
                raise PermissionError("Knowledge protection projection is expired")
        projection = Projection(projection_id, revision, state, source_snapshot_hash, tuple(rules), expires_at)
        expected = snapshot_hash(text, truncated, parser_version, normalization_profile)
        if projection.source_snapshot_hash != expected:
            raise PermissionError("Knowledge protection snapshot mismatch")
        return projection
