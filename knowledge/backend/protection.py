"""Knowledge's independent Security projection and document-text executor.

The module deliberately keeps a local projection copy and cursor. A missing,
expired, released, or mismatched projection fails closed. Security is optional
at deployment level, but once enabled this owner never falls back to Manager.
"""
from __future__ import annotations

from dataclasses import dataclass
from datetime import UTC, datetime
import json
import re
from typing import TYPE_CHECKING, Any

import httpx

from common_json import common_json_digest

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
    return "sha256:" + common_json_digest(payload, sort_keys=False)


def _mask_parameters(decision: dict) -> tuple[int, int, str, int | None]:
    params = decision.get("parameters")
    algorithm = decision.get("algorithm")
    if not isinstance(params, dict) or algorithm not in (PHONE, KEEP):
        raise PermissionError("unsupported document protection algorithm")
    prefix, suffix = params.get("prefix_runes"), params.get("suffix_runes")
    exact = params.get("exact_runes") if algorithm == PHONE else None
    replacement = params.get("replacement", "*" if algorithm == KEEP else None)
    if (not all(type(v) is int and v >= 0 for v in (prefix, suffix)) or not isinstance(replacement, str)
            or (algorithm == PHONE and (type(exact) is not int or exact <= 0))):
        raise PermissionError("invalid document protection parameters")
    return prefix, suffix, replacement, exact


def _mask_phone(text: str, prefix: int, suffix: int, replacement: str, exact: int) -> str:
    pattern = re.compile(r"(?<![0-9])[0-9]{%d}(?![0-9])" % exact)
    def replace(match: re.Match[str]) -> str:
        value = match.group(0)
        return value[:prefix] + replacement + value[len(value)-suffix:] if prefix + suffix <= len(value) else replacement
    return pattern.sub(replace, text)


def _mask_keep(text: str, prefix: int, suffix: int, replacement: str) -> str:
    value = list(text)
    if len(value) <= prefix + suffix:
        return text
    return "".join(value[:prefix]) + replacement * (len(value) - prefix - suffix) + "".join(value[len(value)-suffix:])


def _document_decision(projection: Projection, action: str) -> dict:
    if projection.state != "active":
        raise PermissionError("document protection projection is stale")
    selected = [r for r in projection.rules if r.get("action") == action
                and isinstance(r.get("component"), dict) and r["component"].get("key") == "$document.text"]
    if len(selected) != 1 or not isinstance(selected[0].get("decision"), dict):
        raise PermissionError("document protection action is missing")
    return selected[0]["decision"]


def apply_projection(text: str, projection: Projection, action: str, expected_hash: str) -> str:
    if projection.source_snapshot_hash != expected_hash:
        raise PermissionError("document protection projection is stale")
    decision = _document_decision(projection, action)
    effect = decision.get("effect")
    if effect == "allow":
        return text
    if effect == "deny":
        raise PermissionError("document protection denied")
    if effect == "suppress":
        return ""
    if effect != "mask":
        raise PermissionError("unsupported document protection effect")
    prefix, suffix, replacement, exact = _mask_parameters(decision)
    if exact is not None:
        return _mask_phone(text, prefix, suffix, replacement, exact)
    return _mask_keep(text, prefix, suffix, replacement)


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
        headers = {"Authorization": f"Bearer {token}"}
        seen = {cursor}
        async with httpx.AsyncClient(base_url=self.security_url, timeout=15, trust_env=False) as client:
            while True:
                params = {"limit": "200"}
                if cursor:
                    params["after_cursor"] = cursor
                response = await client.get("/api/v1/security/runtime/protection-projections/changes",
                                            params=params, headers=headers)
                if response.status_code != 200:
                    raise PermissionError("Security protection projection unavailable")
                try:
                    page = response.json()
                except ValueError:
                    raise PermissionError("invalid Security projection feed") from None
                if not isinstance(page, dict) or page.get("schema_version") != "security.protection_projection_changes/v1":
                    raise PermissionError("unsupported Security projection feed")
                changes, more, next_cursor = page.get("changes"), page.get("has_more"), page.get("next_cursor")
                if (not isinstance(changes, list) or type(more) is not bool or not isinstance(next_cursor, str)
                        or (not changes and (more or next_cursor != cursor))
                        or (changes and (not next_cursor.strip() or next_cursor in seen))):
                    raise PermissionError("invalid Security projection page")
                if changes:
                    await self._install_page(tenant, cursor, next_cursor, changes)
                    cursor = next_cursor
                    seen.add(cursor)
                if not more:
                    break

            # A replay can start behind Security's last acknowledged cursor.
            # An empty final page also retries a previously failed acknowledgement.
            if await self._can_acknowledge(tenant, cursor):
                ack = await client.post("/api/v1/security/runtime/protection-projection-acknowledgements",
                                        json={"applied_cursor": cursor}, headers=headers)
                if ack.status_code not in (200, 204):
                    raise PermissionError("Security projection acknowledgement failed")

    async def _can_acknowledge(self, tenant: int, cursor: str) -> bool:
        # A sync inside a writer cannot confirm the outcome of its own
        # pending publication. A later sync can acknowledge after it closes.
        current, idle = await (await self.db.execute(
            """SELECT COALESCE((SELECT cursor FROM knowledge_protection_checkpoint WHERE tenant=%s), ''),
                      NOT EXISTS (SELECT 1 FROM pdf_generation WHERE tenant=%s AND writer_open)""",
            (tenant, tenant),
        )).fetchone()
        if current != cursor:
            raise PermissionError("Security projection checkpoint changed concurrently")
        return bool(cursor) and idle

    async def _install_page(self, tenant: int, cursor: str, next_cursor: str, changes: list) -> None:
        # Serialize the first page too. No HTTP call runs under this transaction.
        async with self.db.transaction():
            if cursor:
                moved = await self.db.execute(
                    "UPDATE knowledge_protection_checkpoint SET cursor=%s WHERE tenant=%s AND cursor=%s",
                    (next_cursor, tenant, cursor),
                )
            else:
                moved = await self.db.execute(
                    "INSERT INTO knowledge_protection_checkpoint(tenant,cursor) VALUES (%s,%s) ON CONFLICT DO NOTHING",
                    (tenant, next_cursor),
                )
            if moved.rowcount != 1:
                raise PermissionError("Security projection checkpoint changed concurrently")
            for change in changes:
                await self._apply_change(tenant, change)

    async def _apply_change(self, tenant: int, change: dict) -> None:
        if not isinstance(change, dict) or not isinstance(change.get("change_id"), str) or not change["change_id"].strip():
            raise PermissionError("invalid Security projection change")
        operation = change.get("operation")
        if operation == "upsert" and change.get("release") is None:
            record = change.get("projection")
        elif operation == "release" and change.get("projection") is None:
            record = change.get("release")
        else:
            raise PermissionError("unsupported Security projection change")
        if not isinstance(record, dict) or not isinstance(record.get("target"), dict):
            raise PermissionError("missing Security projection target")
        fingerprint = record["target"].get("resource_identity")
        identity, revision = record.get("projection_id"), record.get("revision")
        if (not all(isinstance(value, str) and value.strip() for value in (fingerprint, identity, revision))
                or not re.fullmatch("[0-9]{20}", revision)):
            raise PermissionError("invalid Security projection identity")
        if operation == "release":
            result = await self.db.execute(
                """DELETE FROM knowledge_protection_projection
                   WHERE tenant=%s AND fingerprint=%s AND projection_id=%s AND revision<%s
                     AND payload->'target'=%s::jsonb""",
                (tenant, fingerprint, identity, revision, json.dumps(record["target"])),
            )
        else:
            if (record.get("consumer_owner") != OWNER or record.get("schema_version") != "addp.protection_projection/v5"
                    or record.get("state") not in ("active", "enrolling")
                    or not isinstance(record.get("source_snapshot_hash"), str)):
                raise PermissionError("invalid Knowledge protection projection")
            result = await self.db.execute(
                """INSERT INTO knowledge_protection_projection AS current
                   (tenant,fingerprint,projection_id,revision,state,source_snapshot_hash,payload,expires_at)
                   VALUES (%s,%s,%s,%s,%s,%s,%s,%s)
                   ON CONFLICT (tenant,fingerprint) DO UPDATE SET revision=EXCLUDED.revision,state=EXCLUDED.state,
                   source_snapshot_hash=EXCLUDED.source_snapshot_hash,payload=EXCLUDED.payload,expires_at=EXCLUDED.expires_at
                   WHERE current.projection_id=EXCLUDED.projection_id
                     AND current.payload->'target'=EXCLUDED.payload->'target'
                     AND (current.revision<EXCLUDED.revision OR
                          (current.revision=EXCLUDED.revision AND current.payload=EXCLUDED.payload))""",
                (tenant, fingerprint, identity, revision, record["state"], record["source_snapshot_hash"],
                 json.dumps(record), record.get("expires_at")),
            )
        if result.rowcount != 1:
            raise PermissionError("Security projection revision or target conflict")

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

    async def _current(self, tenant: int, fingerprint: str) -> tuple[Projection, dict]:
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
        return Projection(projection_id, revision, state, source_snapshot_hash, tuple(rules), expires_at), payload

    async def require_index_policy(self, tenant: int, fingerprint: str, engine: int) -> Projection:
        """Check the source policy before opening bytes. Only the later
        full-text check can establish that the actual snapshot matches.
        """
        projection, payload = await self._current(tenant, fingerprint)
        target = payload.get("target")
        if (payload.get("schema_version") != "addp.protection_projection/v5"
                or payload.get("consumer_owner") != OWNER or type(payload.get("target_engine_id")) is not int
                or payload["target_engine_id"] != engine
                or target != {"owner_module": "meta", "resource_type": "data_item", "resource_identity": fingerprint}
                or not re.fullmatch("[0-9]{20}", projection.revision)
                or not re.fullmatch("sha256:[0-9a-f]{64}", projection.source_snapshot_hash)):
            raise PermissionError("invalid Knowledge index protection target")
        try:
            start = datetime.fromisoformat(payload["valid_from"])
        except (KeyError, TypeError, ValueError):
            raise PermissionError("invalid protection validity") from None
        if start.tzinfo is None or start > datetime.now(UTC):
            raise PermissionError("protection projection not yet valid")
        decision = _document_decision(projection, INDEX)
        if decision.get("effect") == "allow":
            return projection
        if decision.get("effect") != "mask":
            raise PermissionError("document indexing is not permitted")
        _mask_parameters(decision)
        return projection

    async def require(self, tenant: int, fingerprint: str, text: str, truncated: bool, parser_version: str, normalization_profile: str) -> Projection:
        projection, _ = await self._current(tenant, fingerprint)
        expected = snapshot_hash(text, truncated, parser_version, normalization_profile)
        if projection.source_snapshot_hash != expected:
            raise PermissionError("Knowledge protection snapshot mismatch")
        return projection
