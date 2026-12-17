#!/usr/bin/env python3
"""Accept the unique Meta -> Catalog -> Asset -> Portal route through Gateway APIs."""

from __future__ import annotations

import json
import os
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import uuid
from dataclasses import dataclass
from datetime import datetime, timedelta, timezone
from importlib import import_module
from pathlib import Path
from typing import Any, Callable, Iterable

if not __package__:
    sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
from scripts.test.online_browser import RUNTIME, USER_API, browser_env, select


FIXTURE_TABLE = "addp_online_catalog_fixture"
TERMINAL_EXECUTION_STATUSES = {"success", "failed", "timeout", "cancelled"}
GOVERNANCE_STATUSES = {"discovered", "curated", "certified", "deprecated"}
COVERAGE_DIMENSIONS = {
    "business_definition",
    "primary_domain",
    "accountable_department",
    "business_owner",
    "data_steward",
    "glossary",
    "component_standard_mapping",
}


class SuiteError(RuntimeError):
    pass


@dataclass
class Response:
    status: int
    payload: Any


class GatewayClient:
    def __init__(self, base_url: str, token: str, timeout: float, name: str = "GATEWAY_URL") -> None:
        parsed = urllib.parse.urlsplit(base_url)
        if parsed.scheme not in {"http", "https"} or not parsed.netloc:
            raise SuiteError(f"{name} must be an absolute HTTP(S) URL")
        self.base_url = base_url.rstrip("/")
        self.token = token
        self.timeout = timeout

    def request(
        self,
        method: str,
        path: str,
        expected: Iterable[int],
        body: dict[str, object] | None = None,
    ) -> Response:
        data = None if body is None else json.dumps(body).encode()
        request = urllib.request.Request(
            self.base_url + path,
            data=data,
            method=method,
            headers={
                "Accept": "application/json",
                "Content-Type": "application/json",
                "Authorization": f"Bearer {self.token}",
            },
        )
        try:
            with urllib.request.urlopen(request, timeout=self.timeout) as response:
                status = response.status
                raw = response.read()
        except urllib.error.HTTPError as error:
            status = error.code
            raw = error.read()
        except (urllib.error.URLError, TimeoutError) as error:
            raise SuiteError(f"{method} {path} transport failed: {error}") from error
        try:
            payload = json.loads(raw) if raw else {}
        except json.JSONDecodeError as error:
            raise SuiteError(f"{method} {path} returned invalid JSON") from error
        if status not in set(expected):
            code = payload.get("error_code", "unknown") if isinstance(payload, dict) else "unknown"
            raise SuiteError(f"{method} {path} returned HTTP {status} ({code})")
        return Response(status=status, payload=payload)


REQUIRED_PERMISSIONS = {
    "meta.catalog.read",
    "meta.scan_task.execute",
    "meta.scan_task.read",
    "catalog.entry.read",
    "catalog.entry.update",
    "catalog.entry.deprecate",
    "catalog.inventory.read",
    "catalog.sharing_decision.create",
    "system.engine_access_fulfillment.create",
    "asset.management.read",
    "asset.category.create",
    "asset.category.delete",
    "asset.category.read",
    "asset.entry.delete",
    "asset.entry.offline",
    "asset.entry.publish",
    "asset.entry.read",
    "asset.entry.update",
}


def _object(payload: Any, resource: str) -> dict[str, object]:
    if not isinstance(payload, dict):
        raise SuiteError(f"{resource} response must be an object")
    return payload


def _array(payload: Any, resource: str) -> list[object]:
    if not isinstance(payload, list):
        raise SuiteError(f"{resource} response must be an array")
    return payload


def positive_int(value: object, field: str) -> int:
    if isinstance(value, bool):
        raise SuiteError(f"{field} must be a positive integer")
    try:
        parsed = int(value)
    except (TypeError, ValueError) as error:
        raise SuiteError(f"{field} must be a positive integer") from error
    if parsed <= 0 or str(parsed) != str(value):
        raise SuiteError(f"{field} must be a canonical positive integer")
    return parsed


def non_negative_int(value: object, field: str) -> int:
    if isinstance(value, bool):
        raise SuiteError(f"{field} must be a non-negative integer")
    try:
        parsed = int(value)
    except (TypeError, ValueError) as error:
        raise SuiteError(f"{field} must be a non-negative integer") from error
    if parsed < 0 or str(parsed) != str(value):
        raise SuiteError(f"{field} must be a canonical non-negative integer")
    return parsed


def validate_user_identity(system: GatewayClient, tenant_id: int) -> dict[str, object]:
    payload = _object(system.request("GET", "/api/v1/system/auth/context", (200,)).payload, "AuthContext")
    principal = _object(payload.get("principal"), "AuthContext principal")
    context = _object(payload.get("context"), "AuthContext context")
    token = _object(payload.get("token"), "AuthContext token")
    authorization = _object(payload.get("authorization"), "AuthContext authorization")
    if principal.get("type") != "user":
        raise SuiteError("Online catalog token must belong to a User")
    principal_id = positive_int(principal.get("id"), "AuthContext principal.id")
    if context.get("type") != "tenant" or context.get("tenant_id") != str(tenant_id):
        raise SuiteError("Online catalog token must use the configured Tenant Context")
    if token.get("type") not in {"first_party_access_token", "oauth_access_token"}:
        raise SuiteError("Online catalog token must be a User Access Token")
    assignments = authorization.get("role_assignments")
    if not isinstance(assignments, list):
        raise SuiteError("AuthContext role_assignments must be an array")
    roles: set[str] = set()
    permissions: set[str] = set()
    for assignment in assignments:
        item = _object(assignment, "AuthContext role assignment")
        role = item.get("role_key")
        granted = item.get("permissions")
        if not isinstance(role, str) or not isinstance(granted, list) or not all(isinstance(key, str) for key in granted):
            raise SuiteError("AuthContext role assignment is incomplete")
        roles.add(role)
        permissions.update(granted)
    missing = REQUIRED_PERMISSIONS - permissions
    if missing:
        raise SuiteError("Online catalog token is missing required permissions: " + ", ".join(sorted(missing)))
    return {
        "principal_id": str(principal_id),
        "principal_type": "user",
        "context_type": "tenant",
        "tenant_id": str(tenant_id),
        "roles": sorted(roles),
        "permissions_verified": sorted(REQUIRED_PERMISSIONS),
    }


def wait_for_scan(client: GatewayClient, engine_id: int, deadline: float) -> dict[str, object]:
    run = _object(
        client.request(
            "POST",
            "/api/v1/meta/scan/run/manual",
            (201,),
            {"engine_id": engine_id, "scan_depth": "deep", "trigger_type": "manual", "force": True},
        ).payload,
        "Meta scan execution",
    )
    execution_id = run.get("execution_id")
    if not isinstance(execution_id, str) or not execution_id:
        raise SuiteError("Meta scan execution_id is missing")
    while time.monotonic() < deadline:
        execution = _object(
            client.request("GET", f"/api/v1/meta/executions/{urllib.parse.quote(execution_id)}", (200,)).payload,
            "Meta execution",
        )
        status = execution.get("status")
        if status == "success":
            return execution
        if status in TERMINAL_EXECUTION_STATUSES:
            raise SuiteError(f"Meta scan ended with status {status}")
        time.sleep(1)
    raise SuiteError("Meta scan did not finish before the convergence timeout")


def find_fixture_item(client: GatewayClient, engine_id: int) -> dict[str, object]:
    items = _array(
        client.request("GET", f"/api/v1/meta/engines/{engine_id}/items", (200,)).payload,
        "Meta engine items",
    )
    matches = [item for item in items if isinstance(item, dict) and item.get("name") == FIXTURE_TABLE]
    if len(matches) != 1:
        raise SuiteError(f"Meta must return exactly one {FIXTURE_TABLE} DataItem")
    item = matches[0]
    fingerprint = item.get("fingerprint")
    if not isinstance(fingerprint, str) or not fingerprint:
        raise SuiteError("Meta fixture DataItem fingerprint is missing")
    return item


def wait_for_catalog_entry(client: GatewayClient, fingerprint: str, deadline: float) -> dict[str, object]:
    query = urllib.parse.urlencode({"view": "inventory", "source_identity": fingerprint, "page": 1, "page_size": 2})
    while time.monotonic() < deadline:
        result = _object(client.request("GET", f"/api/v1/catalog/entries?{query}", (200,)).payload, "Catalog list")
        data = result.get("data")
        if isinstance(data, list) and len(data) == 1 and isinstance(data[0], dict):
            entry_id = data[0].get("id")
            if not isinstance(entry_id, str) or not entry_id:
                raise SuiteError("CatalogEntry id is missing")
            return _object(client.request("GET", f"/api/v1/catalog/entries/{entry_id}", (200,)).payload, "CatalogEntry")
        if isinstance(data, list) and len(data) > 1:
            raise SuiteError("one Meta fingerprint resolved to multiple CatalogEntries")
        time.sleep(1)
    raise SuiteError("CatalogEntry did not appear before the convergence timeout")


def validate_catalog_source_resolution(
    client: GatewayClient, fingerprint: str, entry_id: str
) -> dict[str, object]:
    result = _object(
        client.request(
            "POST",
            "/api/v1/catalog/entries/resolve-sources",
            (200,),
            {
                "references": [
                    {
                        "source_module": "meta",
                        "source_type": "data_item",
                        "source_identity": fingerprint,
                    }
                ]
            },
        ).payload,
        "Catalog source resolution",
    )
    resolutions = result.get("results")
    if not isinstance(resolutions, list) or len(resolutions) != 1:
        raise SuiteError("Catalog source resolution must return exactly one result")
    resolution = _object(resolutions[0], "Catalog source resolution result")
    resolved_entry = _object(resolution.get("entry"), "resolved CatalogEntry")
    expected = {
        "source_module": "meta",
        "source_type": "data_item",
        "source_identity": fingerprint,
        "found": True,
    }
    if any(resolution.get(key) != value for key, value in expected.items()):
        raise SuiteError("Catalog source resolution did not preserve the exact Meta source identity")
    if resolved_entry.get("id") != entry_id or resolved_entry.get("source_status") != "active":
        raise SuiteError("Catalog source resolution did not return the active canonical CatalogEntry")
    return {
        "source_module": "meta",
        "source_type": "data_item",
        "source_identity": fingerprint,
        "catalog_entry_id": entry_id,
        "found": True,
    }


def validate_governance_coverage(client: GatewayClient) -> dict[str, object]:
    coverage = _object(
        client.request("GET", "/api/v1/catalog/governance/coverage", (200,)).payload,
        "Catalog governance coverage",
    )
    if coverage.get("view") != "inventory":
        raise SuiteError("Catalog governance coverage must use the inventory view")
    total = positive_int(coverage.get("total_entries"), "governance coverage total_entries")

    statuses = coverage.get("governance_statuses")
    if not isinstance(statuses, list) or len(statuses) != len(GOVERNANCE_STATUSES):
        raise SuiteError("Catalog governance coverage must return all governance statuses")
    status_counts: dict[str, int] = {}
    for raw_status in statuses:
        status = _object(raw_status, "governance status coverage")
        key = status.get("status")
        if not isinstance(key, str) or key in status_counts:
            raise SuiteError("Catalog governance coverage contains an invalid governance status")
        status_counts[key] = non_negative_int(status.get("count"), f"governance status {key} count")
    if set(status_counts) != GOVERNANCE_STATUSES or sum(status_counts.values()) != total:
        raise SuiteError("Catalog governance status distribution does not match total_entries")

    dimensions = coverage.get("dimensions")
    if not isinstance(dimensions, list) or len(dimensions) != len(COVERAGE_DIMENSIONS):
        raise SuiteError("Catalog governance coverage must return all fixed dimensions")
    dimension_summary: dict[str, dict[str, object]] = {}
    for raw_dimension in dimensions:
        dimension = _object(raw_dimension, "governance coverage dimension")
        key = dimension.get("key")
        if not isinstance(key, str) or key in dimension_summary:
            raise SuiteError("Catalog governance coverage contains an invalid dimension key")
        covered = non_negative_int(dimension.get("covered"), f"{key} covered")
        applicable = non_negative_int(dimension.get("applicable"), f"{key} applicable")
        not_covered = non_negative_int(dimension.get("not_covered"), f"{key} not_covered")
        not_applicable = non_negative_int(dimension.get("not_applicable"), f"{key} not_applicable")
        rate = dimension.get("coverage_rate")
        if not isinstance(rate, (int, float)) or isinstance(rate, bool) or rate < 0 or rate > 100:
            raise SuiteError(f"{key} coverage_rate must be between 0 and 100")
        if covered + not_covered != applicable or applicable + not_applicable != total:
            raise SuiteError(f"{key} governance coverage denominator is inconsistent")
        dimension_summary[key] = {
            "covered": covered,
            "applicable": applicable,
            "not_covered": not_covered,
            "not_applicable": not_applicable,
            "coverage_rate": rate,
        }
    if set(dimension_summary) != COVERAGE_DIMENSIONS:
        raise SuiteError("Catalog governance coverage dimension set is incomplete")
    return {
        "total_entries": total,
        "governance_statuses": status_counts,
        "dimensions": dimension_summary,
    }


def assert_catalog_entry_in_view(
    client: GatewayClient, view: str, fingerprint: str, entry_id: str
) -> None:
    query = urllib.parse.urlencode(
        {"view": view, "source_identity": fingerprint, "page": 1, "page_size": 2}
    )
    result = _object(
        client.request("GET", f"/api/v1/catalog/entries?{query}", (200,)).payload,
        f"Catalog {view} view",
    )
    data = result.get("data")
    if not isinstance(data, list) or len(data) != 1 or not isinstance(data[0], dict):
        raise SuiteError(f"Catalog {view} view must return exactly one fixture entry")
    if data[0].get("id") != entry_id:
        raise SuiteError(f"Catalog {view} view changed the fixture CatalogEntry identity")


def find_portal_category(nodes: list[object], category_id: int) -> dict[str, object] | None:
    for raw_node in nodes:
        node = _object(raw_node, "Portal AssetCategory node")
        if positive_int(node.get("id"), "Portal AssetCategory id") == category_id:
            return node
        children = node.get("children") or []
        if not isinstance(children, list):
            raise SuiteError("Portal AssetCategory children must be an array")
        found = find_portal_category(children, category_id)
        if found is not None:
            return found
    return None


def validate_portal_category_navigation(
    client: GatewayClient,
    category_id: int,
    category_name: str,
    asset_id: int,
) -> dict[str, object]:
    tree = _array(
        client.request("GET", "/api/v1/portal/categories", (200,)).payload,
        "Portal AssetCategory tree",
    )
    category = find_portal_category(tree, category_id)
    if category is None:
        raise SuiteError("published AssetCategory is missing from the Portal tree")
    if category.get("name") != category_name:
        raise SuiteError("Portal AssetCategory name does not match the Asset owner fact")
    if positive_int(category.get("count"), "Portal AssetCategory count") != 1:
        raise SuiteError("temporary Portal AssetCategory must contain exactly one published Asset")

    path = f"/api/v1/portal/categories/{category_id}/assets?page=1&page_size=100"
    result = _object(client.request("GET", path, (200,)).payload, "Portal category assets")
    data = result.get("data")
    if not isinstance(data, list) or len(data) != 1 or not isinstance(data[0], dict):
        raise SuiteError("Portal category navigation must return exactly one temporary Asset")
    if positive_int(result.get("total"), "Portal category assets total") != 1:
        raise SuiteError("Portal category navigation total must be one")
    if positive_int(data[0].get("id"), "Portal category Asset id") != asset_id:
        raise SuiteError("Portal category navigation returned a different Asset")
    if positive_int(data[0].get("category_id"), "Portal category Asset category_id") != category_id:
        raise SuiteError("Portal category navigation lost the AssetCategory identity")
    return {
        "category_id": str(category_id),
        "asset_id": str(asset_id),
        "subtree_published_count": 1,
    }


def assert_portal_category_absent(client: GatewayClient, category_id: int) -> None:
    tree = _array(
        client.request("GET", "/api/v1/portal/categories", (200,)).payload,
        "Portal AssetCategory tree after Asset cleanup",
    )
    if find_portal_category(tree, category_id) is not None:
        raise SuiteError("empty temporary AssetCategory remained visible in the Portal tree")


def editable_catalog_payload(entry: dict[str, object]) -> dict[str, object]:
    semantic_links = entry.get("semantic_links") or []
    responsibilities = entry.get("responsibilities") or []
    if not all(isinstance(values, list) for values in (semantic_links, responsibilities)):
        raise SuiteError("CatalogEntry editable associations must be arrays")
    return {
        "version": positive_int(entry.get("version"), "CatalogEntry version"),
        "business_name": entry.get("business_name"),
        "business_description": entry.get("business_description"),
        "governance_status": entry.get("governance_status"),
        "visibility": entry.get("visibility"),
        "domains": [
            {"id": str(link["semantic_id"]), "role": link["relation_role"]}
            for link in semantic_links
            if isinstance(link, dict) and link.get("semantic_type") == "domain"
        ],
        "glossary_ids": [
            str(link["semantic_id"])
            for link in semantic_links
            if isinstance(link, dict) and link.get("semantic_type") == "glossary"
        ],
        "responsibilities": [
            {"role": item["role"], "subject_type": item["subject_type"], "subject_id": str(item["subject_id"])}
            for item in responsibilities
            if isinstance(item, dict)
        ],
    }


def validate_fixture_curation(entry: dict[str, object], domain_id: int) -> dict[str, object]:
    original = editable_catalog_payload(entry)
    status = original["governance_status"]
    if status not in {"discovered", "curated"}:
        raise SuiteError("Online Catalog fixture must be discovered or curated")
    if status == "curated":
        primary_domains = [
            str(link["id"]) for link in original["domains"] if link["role"] == "primary"
        ]
        if primary_domains != [str(domain_id)]:
            raise SuiteError("Existing Online Catalog fixture does not belong to the configured business domain")
    return original


def curation_payload_facts(payload: dict[str, object]) -> dict[str, object]:
    editable = {key: value for key, value in payload.items() if key != "version"}
    for key in ("domains", "glossary_ids", "responsibilities"):
        editable[key] = sorted(editable[key], key=lambda item: json.dumps(item, sort_keys=True))
    return editable


def catalog_fixture_facts(entry: dict[str, object]) -> dict[str, object]:
    """Compare owner-editable facts, not volatile observations or association row IDs."""
    source = _object(entry.get("source"), "Catalog fixture source")
    return {
        **curation_payload_facts(editable_catalog_payload(entry)),
        "id": entry.get("id"),
        "source_identity": source.get("source_identity"),
        "recommended_successor_entry_id": entry.get("recommended_successor_entry_id"),
    }


def restore_catalog_fixture(
    client: GatewayClient, entry_id: str, baseline: dict[str, object], run_id: str
) -> None:
    path = f"/api/v1/catalog/entries/{entry_id}"
    current = _object(client.request("GET", path, (200,)).payload, "Catalog fixture cleanup")
    if current.get("governance_status") == "deprecated":
        current = _object(
            client.request("PUT", path + "/governance", (200,), {
                "version": positive_int(current.get("version"), "Catalog fixture cleanup version"),
                "governance_status": "curated",
                "reason": f"Restore dedicated Online fixture after {run_id}",
            }).payload,
            "Catalog fixture cleanup withdrawal",
        )
    if current.get("governance_status") != "curated" or baseline.get("governance_status") != "curated":
        raise SuiteError("Catalog fixture cleanup requires curated state; no implicit lifecycle bypass")
    restore = dict(baseline)
    restore["version"] = positive_int(current.get("version"), "Catalog fixture cleanup version")
    client.request("PUT", path, (200,), restore)
    restored = _object(client.request("GET", path, (200,)).payload, "restored Catalog fixture")
    actual = curation_payload_facts(editable_catalog_payload(restored))
    expected = curation_payload_facts(baseline)
    if actual != expected or restored.get("recommended_successor_entry_id") is not None:
        raise SuiteError("Catalog fixture complete curation aggregate was not restored")


def validate_deprecated_fixture_lifecycle(
    client: GatewayClient, entry: dict[str, object], run_id: str, principal_id: int
) -> dict[str, object]:
    entry_id = str(entry["id"])
    path = f"/api/v1/catalog/entries/{entry_id}"
    baseline = editable_catalog_payload(entry)
    if baseline["governance_status"] != "curated":
        raise SuiteError("Catalog lifecycle fixture must start curated")
    baseline_facts = catalog_fixture_facts(entry)
    original_version = baseline["version"]
    # Change a real responsibility without needing a second permanent User or Department.
    responsibilities = [item for item in baseline["responsibilities"] if item["role"] != "technical_owner"]
    if len(responsibilities) == len(baseline["responsibilities"]):
        responsibilities.append({"role": "technical_owner", "subject_type": "user", "subject_id": str(principal_id)})
    try:
        deprecated = _object(client.request("PUT", path + "/governance", (200,), {
            "version": original_version, "governance_status": "deprecated",
            "reason": f"Dedicated Online deprecation {run_id}",
        }).payload, "deprecated Catalog fixture")
        expected = dict(baseline_facts, governance_status="deprecated")
        if catalog_fixture_facts(deprecated) != expected:
            raise SuiteError("Catalog deprecation changed frozen curation facts or source identity")
        deprecated_version = positive_int(deprecated.get("version"), "deprecated Catalog fixture version")
        if deprecated_version != original_version + 1:
            raise SuiteError("Catalog deprecation did not increment the aggregate version")

        conflict = client.request("PUT", path + "/governance", (409,), {
            "version": original_version, "governance_status": "curated",
            "reason": f"Reject stale Online withdrawal {run_id}",
        })
        if _object(conflict.payload, "withdrawal conflict").get("error_code") != "catalog_entry_version_conflict":
            raise SuiteError("Catalog stale withdrawal did not return the canonical version conflict")
        current = _object(client.request("GET", path, (200,)).payload, "Catalog fixture after stale withdrawal")
        if current.get("version") != deprecated_version or catalog_fixture_facts(current) != expected:
            raise SuiteError("Catalog stale withdrawal produced side effects")

        transfer_body = {
            "version": deprecated_version, "reason": f"Dedicated Online responsibility transfer {run_id}",
            "responsibilities": responsibilities,
        }
        transferred = _object(client.request("PUT", path + "/responsibilities", (200,), transfer_body).payload,
                              "transferred Catalog fixture")
        expected["responsibilities"] = sorted(responsibilities, key=lambda item: json.dumps(item, sort_keys=True))
        if catalog_fixture_facts(transferred) != expected:
            raise SuiteError("Catalog responsibility transfer changed frozen facts or lost the replacement subjects")
        transferred_version = positive_int(transferred.get("version"), "transferred Catalog fixture version")
        if transferred_version != deprecated_version + 1:
            raise SuiteError("Catalog responsibility transfer did not increment the aggregate version")

        conflict = client.request("PUT", path + "/responsibilities", (409,), transfer_body)
        if _object(conflict.payload, "responsibility conflict").get("error_code") != "catalog_entry_version_conflict":
            raise SuiteError("Catalog stale responsibility transfer did not return the canonical version conflict")
        current = _object(client.request("GET", path, (200,)).payload, "Catalog fixture after stale transfer")
        if current.get("version") != transferred_version or catalog_fixture_facts(current) != expected:
            raise SuiteError("Catalog stale responsibility transfer produced side effects")

        withdrawn = _object(client.request("PUT", path + "/governance", (200,), {
            "version": transferred_version, "governance_status": "curated",
            "reason": f"Dedicated Online withdrawal {run_id}",
        }).payload, "Catalog fixture after withdrawal")
        expected["governance_status"] = "curated"
        if catalog_fixture_facts(withdrawn) != expected:
            raise SuiteError("Catalog withdrawal did not preserve curation facts and clear the successor")
        withdrawn_version = positive_int(withdrawn.get("version"), "withdrawn Catalog fixture version")
        if withdrawn_version != transferred_version + 1:
            raise SuiteError("Catalog withdrawal did not increment the aggregate version")
        return {
            "states": ["curated", "deprecated", "deprecated", "curated"],
            "versions": [original_version, deprecated_version, transferred_version, withdrawn_version],
            "responsibility_change": "optional_technical_owner",
            "stale_withdrawal": "rejected_without_side_effects",
            "stale_responsibility_transfer": "rejected_without_side_effects",
            "fixture_restoration": "passed",
        }
    finally:
        # Read first even if a write response was lost; never retry the old command.
        try:
            restore_catalog_fixture(client, entry_id, baseline, run_id)
        except Exception as error:
            raise SuiteError(f"Catalog lifecycle fixture cleanup failed: {error}") from error


def curate_fixture_entry(
    client: GatewayClient,
    entry: dict[str, object],
    run_id: str,
    domain_id: int,
    department_id: int,
    principal_id: int,
) -> tuple[dict[str, object], dict[str, object] | None, bool]:
    entry_id = entry.get("id")
    if not isinstance(entry_id, str) or not entry_id:
        raise SuiteError("CatalogEntry id is missing")
    original = validate_fixture_curation(entry, domain_id)
    status = original["governance_status"]
    initialized = status == "discovered"
    if initialized:
        update = {
            "version": original["version"],
            "business_name": "ADDP Online Catalog Fixture",
            "business_description": "Permanent CatalogEntry curated by the dedicated ADDP Online fixture",
            "governance_status": "curated",
            "visibility": "tenant",
            "domains": [{"id": str(domain_id), "role": "primary"}],
            "glossary_ids": [],
            "responsibilities": [
                {"role": "accountable_department", "subject_type": "department", "subject_id": str(department_id)},
                {"role": "business_owner", "subject_type": "user", "subject_id": str(principal_id)},
                {"role": "data_steward", "subject_type": "user", "subject_id": str(principal_id)},
            ],
        }
        restore = None
    else:
        update = dict(original)
        update["business_name"] = f"ADDP Online Catalog Fixture {run_id}"
        update["business_description"] = f"Temporary curation evidence for ADDP Online run {run_id}"
        restore = original
    curated = _object(
        client.request("PUT", f"/api/v1/catalog/entries/{entry_id}", (200,), update).payload,
        "curated CatalogEntry",
    )
    if curated.get("governance_status") not in {"curated", "certified"}:
        raise SuiteError("CatalogEntry did not become publishable after curation")
    return curated, restore, initialized


def aware_timestamp(value: object, field: str) -> datetime:
    try:
        parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
    except (AttributeError, TypeError, ValueError) as error:
        raise SuiteError(f"{field} must be a timezone-aware timestamp") from error
    if parsed.utcoffset() is None:
        raise SuiteError(f"{field} must be a timezone-aware timestamp")
    return parsed


def fulfillment_receipt(
    response: Response, request_id: str, tenant_id: int, decision: dict[str, object],
    target: dict[str, object], operator: dict[str, object],
) -> dict[str, object]:
    result = _object(response.payload, "formal fulfillment")
    if response.status != 200 or result.get("state") != "accepted" or result.get("request_id") != request_id:
        raise SuiteError(f"formal fulfillment {request_id} is not accepted; pending/closed is not success")
    receipt = _object(result.get("resolution"), "System fulfillment receipt")
    binding = _object(receipt.get("binding"), "fulfillment binding")
    expected = {
        "operator": operator, "path": target, "decision_id": decision["id"],
        "item_fingerprint": decision["item_fingerprint"], "boundary_hash": decision["boundary_hash"],
        "recipient_type": "user",
        "recipient_id": decision["recipient_id"], "action": "read",
        "expiry_mode": "at_time", "expires_at": decision["expires_at"],
    }
    caller = positive_int(binding.get("caller_principal_id"), "Catalog runtime principal")
    if (caller == positive_int(operator.get("principal_id"), "operator principal")
            or set(binding) != set(expected) | {"caller_principal_id"}
            or any(binding.get(key) != value for key, value in expected.items())
            or receipt.get("request_id") != request_id or receipt.get("tenant_id") != str(tenant_id)
            or receipt.get("outcome") != "accepted"):
        raise SuiteError(f"formal fulfillment {request_id} receipt binding mismatch")
    try:
        recorded = aware_timestamp(receipt.get("recorded_at"), "recorded_at")
        deadline = aware_timestamp(receipt.get("deadline"), "deadline")
        expires = aware_timestamp(decision.get("expires_at"), "expires_at")
        valid_window = recorded < deadline <= min(recorded + timedelta(minutes=5), expires)
    except SuiteError:
        valid_window = False
    if not valid_window:
        raise SuiteError(f"formal fulfillment {request_id} has an invalid acceptance window")
    return receipt


def observe_system_grant(request_id: str) -> dict[str, object]:
    """System-owned read-only oracle, never a borrowed machine Token or ACL."""
    repository = Path(os.environ.get("ADDP_ONLINE_REPOSITORY", Path(__file__).parents[2])).resolve()
    try:
        result = subprocess.run(
            ["go", "run", "./cmd/online-test-fixture", "--suite", "enterprise-catalog-publishing",
             "--observe-catalog-grant", request_id],
            cwd=repository / "system/backend", env=dict(select(os.environ, RUNTIME | {
                "ADDP_ONLINE_HOST", "ADDP_ONLINE_TEST", "ADDP_ONLINE_TEST_TENANT_ID", "ADDP_ONLINE_TEST_ENGINE_ID",
                "POSTGRES_HOST", "POSTGRES_PORT", "POSTGRES_DB", "POSTGRES_USER", "POSTGRES_PASSWORD",
                "GOCACHE", "GOMODCACHE", "GOPATH", "GOROOT", "GOTOOLCHAIN", "GOPROXY",
            }), GOWORK="off"),
            capture_output=True, text=True, timeout=45, check=False,
        )
    except (OSError, subprocess.TimeoutExpired) as error:
        raise SuiteError("System read-only issuance observation could not complete") from error
    if result.returncode != 0:
        # Do not archive owner config, raw database errors or CLI diagnostics.
        raise SuiteError("System read-only issuance observation failed")
    try:
        return _object(json.loads(result.stdout), "System issuance observation")
    except json.JSONDecodeError as error:
        raise SuiteError("System issuance observation returned invalid JSON") from error


def validate_issuance_observation(
    observation: dict[str, object], request_id: str, receipt: dict[str, object],
) -> dict[str, object] | None:
    observation = _object(observation, "System issuance observation")
    if (set(observation) != {"request_id", "receipt_count", "grant_count", "granted_at", "issuance_audit_count"}
            or observation.get("request_id") != request_id):
        raise SuiteError("System issuance observation identity/shape mismatch")
    counts = [observation[key] for key in ("receipt_count", "grant_count", "issuance_audit_count")]
    if any(type(value) is not int or value < 0 for value in counts) or counts[0] != 1:
        raise SuiteError("System issuance observation must match exactly one accepted receipt")
    if counts[1:] == [0, 0] and observation["granted_at"] == "":
        return None
    if counts[1:] != [1, 1]:
        raise SuiteError("System must contain exactly one Grant and one successful issuance audit")
    granted = aware_timestamp(observation["granted_at"], "Grant issuance time")
    if not aware_timestamp(receipt["recorded_at"], "receipt time") <= granted < aware_timestamp(receipt["deadline"], "receipt deadline"):
        raise SuiteError("Grant issuance was outside the original acceptance window")
    return {"request_id": request_id, "granted_at": granted.isoformat()}


def wait_for_issuance(
    observer: Callable[[str], dict[str, object]], request_id: str, receipt: dict[str, object],
) -> dict[str, object]:
    deadline = time.monotonic() + 120
    while True:
        grant = validate_issuance_observation(observer(request_id), request_id, receipt)
        if grant is not None:
            return grant
        if time.monotonic() >= deadline:
            raise SuiteError("accepted request did not converge to an issued Grant")
        time.sleep(1)


def validate_fixture_sharing(
    client: GatewayClient, entry_id: str, tenant_id: int, engine_id: int, principal_id: int, run_id: str,
    grant_observer: Callable[[str], dict[str, object]] | None = None,
) -> dict[str, object]:
    route = f"/api/v1/catalog/entries/{entry_id}"
    entry = _object(client.request("GET", route, (200,)).payload, "sharing fixture")
    if not any(row.get("role") == "business_owner" and row.get("subject_type") == "user"
               and row.get("subject_id") == str(principal_id) for row in entry.get("responsibilities") or []):
        raise SuiteError("dedicated Online User must already be the fixture business owner; no automatic reassignment")
    scope = _object(client.request("GET", f"/api/v1/system/engines/{engine_id}/access_handling_scope",
                                   (200,)).payload, "current handling scope")
    operator = _object(scope.get("operator"), "current operator")
    if (scope.get("tenant_id") != str(tenant_id) or scope.get("engine_id") != str(engine_id)
            or operator.get("principal_id") != str(principal_id)):
        raise SuiteError("dedicated Online User handling scope mismatch")
    for key in ("principal_id", "tenant_membership_id", "authorization_version"):
        positive_int(operator.get(key), "operator " + key)
    boundary = _object(client.request("GET", route + "/sharing_boundary", (200,)).payload, "sharing boundary")
    for key in ("item_fingerprint", "boundary_hash"):
        value = boundary.get(key)
        if not isinstance(value, str) or len(value) != 64 or any(c not in "0123456789abcdef" for c in value):
            raise SuiteError("sharing boundary identity is invalid")
    if boundary["item_fingerprint"] != entry.get("source", {}).get("source_identity"):
        raise SuiteError("sharing boundary does not match current entry source")
    decision_id = str(uuid.uuid4())
    decision_body = {
        "action": "read", "decision_id": decision_id, "version": str(positive_int(entry.get("version"), "sharing entry version")),
        "expected_boundary_hash": boundary["boundary_hash"],
        "recipient_type": "user", "recipient_id": str(principal_id), "expiry_mode": "at_time",
        "expires_at": (datetime.now(timezone.utc) + timedelta(minutes=10)).isoformat(),
        "reason": f"Dedicated Online read-only confirmation for {run_id}; automatic issuance, no source content read",
    }
    decision = _object(client.request("POST", route + "/sharing_decisions", (201,), decision_body).payload,
                       "sharing decision")
    if (decision.get("id") != decision_id or decision.get("catalog_entry_id") != entry_id
            or decision.get("confirmed_by") != str(principal_id)
            or decision.get("confirmer_membership_id") != operator["tenant_membership_id"]
            or decision.get("authorization_version") != operator["authorization_version"]
            or decision.get("recipient_id") != str(principal_id) or decision.get("recipient_type") != "user"
            or decision.get("action") != "read" or decision.get("expiry_mode") != "at_time"
            or decision.get("item_fingerprint") != boundary["item_fingerprint"]
            or decision.get("boundary_hash") != boundary["boundary_hash"]
            or decision.get("self_beneficiary") is not True
            or aware_timestamp(decision.get("expires_at"), "decision expiry") != aware_timestamp(
                decision_body["expires_at"], "requested expiry")):
        raise SuiteError("sharing decision does not preserve the explicit confirmation")
    for response in (
        client.request("GET", route + "/sharing_decisions/" + decision_id, (200,)),
        client.request("POST", route + "/sharing_decisions", (200,), decision_body),
    ):
        if response.payload != decision:
            raise SuiteError("sharing decision changed during same-parameter recovery")
    conflict = client.request("POST", route + "/sharing_decisions", (409,),
                              dict(decision_body, reason=decision_body["reason"] + "; changed purpose"))
    if (conflict.status != 409 or _object(conflict.payload, "decision conflict").get("error_code")
            != "catalog_sharing_decision_conflict"):
        raise SuiteError("sharing decision reuse with changed purpose was not rejected canonically")
    unchanged = client.request("GET", route + "/sharing_decisions/" + decision_id, (200,))
    if unchanged.payload != decision:
        raise SuiteError("rejected decision reuse changed the original immutable decision")
    target = dict(_object(decision.get("target"), "sharing target"))
    if target.get("engine_id") != str(engine_id):
        raise SuiteError("sharing target belongs to a different engine")
    target["engine_id"] = engine_id  # EngineCatalogPath owner wire contract uses a numeric engine ID.
    if target != boundary.get("native_target"):
        raise SuiteError("sharing decision target differs from observed boundary")
    segments = _array(target.get("segments"), "sharing target segments")
    if not segments or _object(segments[-1], "sharing target leaf").get("name") != FIXTURE_TABLE:
        raise SuiteError("sharing target is not the dedicated Online fixture table")
    request_id = str(uuid.uuid4())
    request = {"request_id": request_id, "decision_id": decision_id}
    try:
        first = fulfillment_receipt(client.request("POST", route + "/sharing_fulfillments", (200, 202), request),
                                    request_id, tenant_id, decision, target, operator)
        observer = grant_observer or observe_system_grant
        first_grant = wait_for_issuance(observer, request_id, first)
        conflict = client.request("POST", route + "/sharing_fulfillments", (409,),
                                  dict(request, decision_id=str(uuid.uuid4())))
        if (conflict.status != 409 or _object(conflict.payload, "fulfillment conflict").get("error_code")
                != "catalog_sharing_decision_conflict"):
            raise SuiteError("fulfillment reuse with changed business decision was not rejected canonically")
        # Discard the acknowledgement as a usable result; keep it only as the test oracle.
        # Replay contains just the original two identities. This is not an inter-service outage.
        recovered = fulfillment_receipt(client.request("POST", route + "/sharing_fulfillments", (200, 202), request),
                                        request_id, tenant_id, decision, target, operator)
    except SuiteError as error:
        raise SuiteError(f"formal fulfillment request={request_id}, decision={decision_id}: {error}") from error
    if first != recovered:
        raise SuiteError(f"formal fulfillment {request_id} retry changed its immutable receipt/deadline")
    recovered_grant = validate_issuance_observation(observer(request_id), request_id, recovered)
    if first_grant != recovered_grant:
        raise SuiteError("same-parameter recovery changed issuance history or duplicated its audit")
    for path in (
        f"/api/v1/catalog/runtime/sharing-fulfillments/{request_id}/basis",
        f"/api/v1/system/runtime/engine-access-fulfillments/{request_id}/accept",
        f"/api/v1/system/runtime/engine-access-fulfillments/{request_id}/grant",
        f"/api/v1/system/runtime/engine-access-fulfillments/{request_id}/grant/resolve",
    ):
        denial = client.request("POST", path, (403,), first["binding"])
        if denial.status != 403:
            raise SuiteError("human Token was not rejected at the machine-only boundary")
    return {
        "decision_id": decision_id, "request_id": request_id, "receipt": recovered,
        "recovery_boundary": "caller_response_discard_after_commit", "same_parameter_recovery": "passed",
        "changed_parameter_reuse": "rejected_without_changing_original_results",
        "human_runtime_denial": "passed", "grant_write": "passed", "source_content_read": "not-run",
        "grant": recovered_grant, "same_parameter_grant_recovery": "passed",
        "retained_audit_facts": {"sharing_decisions": 1, "settled_requests": 1, "system_receipts": 1,
                                 "system_grants": 1, "system_issuance_audits": 1},
    }


def run_suite(
    client: GatewayClient,
    tenant_id: int,
    engine_id: int,
    run_id: str,
    domain_id: int,
    department_id: int,
    principal_id: int,
    convergence_timeout: float,
    browser_runner: Callable[[str, str, str, int, int, int, str], dict[str, object]] | None = None,
    grant_observer: Callable[[str], dict[str, object]] | None = None,
) -> dict[str, object]:
    deadline = time.monotonic() + convergence_timeout
    asset_id: int | None = None
    asset_category_id: int | None = None
    asset_category_version: int | None = None
    asset_status: str | None = None
    entry_id: str | None = None
    restore_payload: dict[str, object] | None = None
    cleanup_errors: list[str] = []
    fixture_initialized = False
    try:
        first_execution = wait_for_scan(client, engine_id, deadline)
        item = find_fixture_item(client, engine_id)
        fingerprint = str(item["fingerprint"])
        entry = wait_for_catalog_entry(client, fingerprint, deadline)
        entry_id = str(entry["id"])
        if not isinstance(entry.get("source"), dict) or entry["source"].get("source_identity") != fingerprint:
            raise SuiteError("CatalogEntry current source does not match the Meta fingerprint")
        first_entry_id = entry_id
        second_execution = wait_for_scan(client, engine_id, deadline)
        second_item = find_fixture_item(client, engine_id)
        if second_item.get("fingerprint") != fingerprint:
            raise SuiteError("repeated Meta scan changed the stable DataItem fingerprint")
        entry = wait_for_catalog_entry(client, fingerprint, deadline)
        entry_id = str(entry["id"])
        if entry_id != first_entry_id:
            raise SuiteError("repeated Meta scan created a second CatalogEntry")
        assert_catalog_entry_in_view(client, "inventory", fingerprint, entry_id)
        source_resolution = validate_catalog_source_resolution(client, fingerprint, entry_id)
        coverage_before = validate_governance_coverage(client)
        initial_editable = validate_fixture_curation(entry, domain_id)
        if initial_editable.get("governance_status") != "discovered":
            restore_payload = initial_editable
        curated, returned_restore, fixture_initialized = curate_fixture_entry(
            client, entry, run_id, domain_id, department_id, principal_id
        )
        if returned_restore is not None:
            restore_payload = returned_restore
        assert_catalog_entry_in_view(client, "governance", fingerprint, entry_id)
        coverage_after = validate_governance_coverage(client)
        if coverage_after["total_entries"] != coverage_before["total_entries"]:
            raise SuiteError("Catalog curation unexpectedly changed the active entry denominator")

        lifecycle = validate_deprecated_fixture_lifecycle(client, curated, run_id, principal_id)
        sharing = validate_fixture_sharing(client, entry_id, tenant_id, engine_id, principal_id, run_id, grant_observer)

        types = _array(client.request("GET", "/api/v1/asset/type-definitions", (200,)).payload, "Asset type definitions")
        enabled_types = [item for item in types if isinstance(item, dict) and item.get("enabled") is True]
        if not enabled_types:
            raise SuiteError("Asset has no enabled TypeDefinition")
        type_id = positive_int(enabled_types[0].get("id"), "Asset TypeDefinition id")

        asset_category = _object(
            client.request(
                "POST",
                "/api/v1/asset/categories",
                (201,),
                {"name": f"Online Catalog {run_id}", "description": f"Temporary Online run {run_id}", "sort_order": 0},
            ).payload,
            "Asset category",
        )
        asset_category_id = positive_int(asset_category.get("id"), "Asset category id")
        asset_category_version = positive_int(asset_category.get("version"), "Asset category version")
        asset_category_name = f"Online Catalog {run_id}"
        asset = _object(
            client.request(
                "POST",
                "/api/v1/asset/assets",
                (201,),
                {
                    "name": f"Online Asset {run_id}",
                    "description": f"Meta -> Catalog -> Asset -> Portal evidence for {run_id}",
                    "type_id": type_id,
                    "category_id": asset_category_id,
                    "tags": ["online", "enterprise-catalog"],
                    "components": [{"catalog_entry_id": entry_id, "role": "primary", "sort_order": 0}],
                },
            ).payload,
            "Asset",
        )
        asset_id = positive_int(asset.get("id"), "Asset id")
        asset_status = str(asset.get("status"))
        client.request("POST", f"/api/v1/asset/assets/{asset_id}/publish", (200,))
        asset_status = "published"

        portal_asset = _object(client.request("GET", f"/api/v1/portal/assets/{asset_id}", (200,)).payload, "Portal Asset")
        if portal_asset.get("status") != "published" or positive_int(portal_asset.get("id"), "Portal Asset id") != asset_id:
            raise SuiteError("Portal did not return the published Asset")
        components = portal_asset.get("components")
        if not isinstance(components, list) or len(components) != 1 or not isinstance(components[0], dict):
            raise SuiteError("Portal Asset components are incomplete")
        if components[0].get("catalog_entry_id") != entry_id:
            raise SuiteError("Portal Asset does not preserve the CatalogEntry identity")
        portal_category = validate_portal_category_navigation(
            client,
            asset_category_id,
            asset_category_name,
            asset_id,
        )
        browser_evidence: dict[str, object] = {}
        if browser_runner is not None:
            browser_evidence = browser_runner(
                entry_id,
                fingerprint,
                str(curated.get("business_name") or curated.get("display_name") or ""),
                int(coverage_after["total_entries"]),
                asset_category_id,
                asset_id,
                str(sharing["decision_id"]),
            )

        return {
            "schema_version": "addp.enterprise-catalog-publishing/v4",
            "suite": "enterprise-catalog-publishing",
            "run_id": run_id,
            "tenant_id": str(tenant_id),
            "engine_id": str(engine_id),
            "meta_execution_ids": [
                first_execution.get("execution_id"),
                second_execution.get("execution_id"),
            ],
            "meta_data_item_id": str(item.get("id")),
            "source_identity": fingerprint,
            "catalog_entry_id": entry_id,
            "asset_id": str(asset_id),
            "fixture_initialized": fixture_initialized,
            "route": ["meta", "catalog", "asset", "portal"],
            "cases": {
                "scan_idempotency": "passed",
                "inventory_and_governance_views": "passed",
                "source_identity_resolution": "passed",
                "governance_coverage": "passed",
                "deprecated_responsibility_transfer_and_withdrawal": "passed",
                "oauth_formal_fulfillment_acceptance": "passed",
                "same_parameter_receipt_recovery": "passed",
                "oauth_automatic_grant_issuance": "passed",
                "same_parameter_grant_recovery": "passed",
                "changed_parameter_reuse": "rejected_without_changing_original_results",
                "human_runtime_denial": "passed",
                "browser": "passed" if browser_runner is not None else "not-run",
                "asset_portal_publishing": "passed",
                "asset_category_portal_navigation": "passed",
                "cleanup": "passed",
            },
            "source_resolution": source_resolution,
            "governance_coverage": {
                "before": coverage_before,
                "after": coverage_after,
            },
            "browser": browser_evidence,
            "catalog_lifecycle": lifecycle,
            "catalog_sharing": sharing,
            "portal_category": portal_category,
            "temporary_resources_created": 2,
            "residual_resources": 0,
            "cleanup": "passed",
        }
    finally:
        original_failure = sys.exc_info()[1]
        if asset_id is not None:
            try:
                current_asset = client.request("GET", f"/api/v1/asset/assets/{asset_id}", (200, 404))
                if current_asset.status == 404:
                    asset_status = None
                else:
                    asset_status = str(_object(current_asset.payload, "Asset cleanup").get("status"))
                if asset_status == "published":
                    client.request("POST", f"/api/v1/asset/assets/{asset_id}/offline", (200,))
                    asset_status = "offline"
                if asset_status is not None:
                    client.request("DELETE", f"/api/v1/asset/assets/{asset_id}", (200,))
                client.request("GET", f"/api/v1/asset/assets/{asset_id}", (404,))
                client.request("GET", f"/api/v1/portal/assets/{asset_id}", (404,))
                if asset_category_id is not None:
                    assert_portal_category_absent(client, asset_category_id)
            except Exception as error:
                cleanup_errors.append(f"Asset: {error}")
        if asset_category_id is not None and asset_category_version is not None:
            try:
                client.request("DELETE", f"/api/v1/asset/categories/{asset_category_id}", (200,), {"version": asset_category_version})
                client.request("GET", f"/api/v1/asset/categories/{asset_category_id}", (404,))
            except Exception as error:
                cleanup_errors.append(f"Asset category: {error}")
        if entry_id is not None and restore_payload is not None:
            try:
                restore_catalog_fixture(client, entry_id, restore_payload, run_id)
            except Exception as error:
                cleanup_errors.append(f"CatalogEntry: {error}")
        if cleanup_errors:
            detail = "; original failure: " + str(original_failure) if original_failure else ""
            raise SuiteError("cleanup failed: " + "; ".join(cleanup_errors) + detail) from original_failure


def required_environment(name: str) -> str:
    value = os.environ.get(name, "").strip()
    if not value:
        raise SuiteError(f"{name} is required")
    return value


def validate_browser_report(
    report: object,
    run_id: str,
    tenant_id: str,
    entry_id: str,
    fingerprint: str,
    total_entries: int,
    category_id: int,
    asset_id: int,
    decision_id: str,
) -> dict[str, object]:
    payload = _object(report, "Enterprise Catalog browser report")
    expected = {
        "schema_version": "addp.enterprise-catalog-publishing-browser/v3",
        "suite": "enterprise-catalog-publishing",
        "run_id": run_id,
        "result": "passed",
        "tenant_id": tenant_id,
        "catalog_entry_id": entry_id,
        "source_identity": fingerprint,
        "coverage_total_entries": total_entries,
        "coverage_dimensions": len(COVERAGE_DIMENSIONS),
        "human_readable_filter_selectors": 3,
        "explicit_batch_governance_ui": True,
        "technical_source_names": True,
        "source_fingerprint_interactions": True,
        "source_layout_viewports": [1440, 900],
        "source_facts_reload": True,
        "sharing_current_account": True,
        "sharing_decision_id": decision_id,
        "sharing_browser_commands": 0,
        "portal_category_id": str(category_id),
        "portal_asset_id": str(asset_id),
        "portal_category_assets": 1,
        "browser_warning_errors": 0,
        "failed_business_responses": 0,
    }
    mismatches = [key for key, value in expected.items()
                  if type(payload.get(key)) is not type(value) or payload.get(key) != value]
    anonymous = payload.get("anonymous_refresh_401")
    if type(anonymous) is not int or not 0 <= anonymous <= 1:
        mismatches.append("anonymous_refresh_401")
    if mismatches:
        raise SuiteError("Enterprise Catalog browser report contract mismatch: " + ", ".join(mismatches))
    return payload


def run_browser(
    repository: Path,
    environment: dict[str, str],
    entry_id: str,
    fingerprint: str,
    business_name: str,
    total_entries: int,
    category_id: int,
    asset_id: int,
    decision_id: str,
) -> dict[str, object]:
    artifact_dir = Path(required_environment("ADDP_ONLINE_ARTIFACT_DIR"))
    report_path = artifact_dir / "enterprise-catalog-publishing-browser.json"
    report_path.unlink(missing_ok=True)
    browser_environment = browser_env(
        environment, *USER_API, "ADDP_ONLINE_TEST_CATALOG_DOMAIN_ID",
    )
    browser_environment.update(
        {
            "ADDP_ONLINE_REPOSITORY": str(repository),
            "ADDP_ONLINE_CATALOG_ENTRY_ID": entry_id,
            "ADDP_ONLINE_CATALOG_SOURCE_IDENTITY": fingerprint,
            "ADDP_ONLINE_CATALOG_BUSINESS_NAME": business_name,
            "ADDP_ONLINE_CATALOG_COVERAGE_TOTAL": str(total_entries),
            "ADDP_ONLINE_CATALOG_SHARING_DECISION_ID": decision_id,
            "ADDP_ONLINE_ASSET_CATEGORY_ID": str(category_id),
            "ADDP_ONLINE_ASSET_ID": str(asset_id),
        }
    )
    result = subprocess.run(
        [
            "npm", "exec", "--", "playwright", "test",
            "--config=playwright.online.config.js",
            "e2e/online/enterprise-catalog-publishing.spec.js",
        ],
        cwd=repository / "console/frontend",
        env=browser_environment,
        text=True,
        capture_output=True,
    )
    if result.stdout:
        print(result.stdout, end="" if result.stdout.endswith("\n") else "\n")
    if result.stderr:
        print(result.stderr, end="" if result.stderr.endswith("\n") else "\n", file=sys.stderr)
    if result.returncode != 0:
        raise SuiteError(f"Playwright exited with status {result.returncode}")
    if not report_path.is_file():
        raise SuiteError("Playwright did not write enterprise-catalog-publishing-browser.json")
    return validate_browser_report(
        json.loads(report_path.read_text(encoding="utf-8")),
        environment["ADDP_ONLINE_TEST_RUN_ID"],
        environment["ADDP_ONLINE_TEST_TENANT_ID"],
        entry_id,
        fingerprint,
        total_entries,
        category_id,
        asset_id,
        decision_id,
    )


def main() -> int:
    try:
        if os.environ.get("ADDP_ONLINE_TEST") != "1":
            raise SuiteError("ADDP_ONLINE_TEST must be exactly 1")
        tenant_id = positive_int(required_environment("ADDP_ONLINE_TEST_TENANT_ID"), "ADDP_ONLINE_TEST_TENANT_ID")
        engine_id = positive_int(required_environment("ADDP_ONLINE_TEST_ENGINE_ID"), "ADDP_ONLINE_TEST_ENGINE_ID")
        domain_id = positive_int(required_environment("ADDP_ONLINE_TEST_CATALOG_DOMAIN_ID"), "ADDP_ONLINE_TEST_CATALOG_DOMAIN_ID")
        department_id = positive_int(required_environment("ADDP_ONLINE_TEST_CATALOG_DEPARTMENT_ID"), "ADDP_ONLINE_TEST_CATALOG_DEPARTMENT_ID")
        run_id = required_environment("ADDP_ONLINE_TEST_RUN_ID")
        token = required_environment("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN")
        required_environment("CONSOLE_URL")
        required_environment("ADDP_ONLINE_TEST_USER_USERNAME")
        required_environment("ADDP_ONLINE_TEST_USER_PASSWORD")
        required_environment("ADDP_ONLINE_ARTIFACT_DIR")
        http_timeout = float(os.environ.get("ADDP_ONLINE_TEST_HTTP_TIMEOUT_SECONDS", "10"))
        convergence_timeout = float(os.environ.get("ADDP_ONLINE_CATALOG_CONVERGENCE_TIMEOUT_SECONDS", "180"))
        if http_timeout <= 0 or convergence_timeout <= 0:
            raise SuiteError("Online HTTP and convergence timeouts must be greater than zero")
        environment = dict(os.environ)
        repository = Path(environment.get("ADDP_ONLINE_REPOSITORY", Path(__file__).parents[2])).resolve()
        identity = validate_user_identity(
            GatewayClient(required_environment("SYSTEM_URL"), token, http_timeout, "SYSTEM_URL"), tenant_id
        )
        report = run_suite(
            GatewayClient(required_environment("GATEWAY_URL"), token, http_timeout),
            tenant_id,
            engine_id,
            run_id,
            domain_id,
            department_id,
            positive_int(identity["principal_id"], "Online principal id"),
            convergence_timeout,
            lambda entry_id, fingerprint, business_name, total_entries, category_id, asset_id, decision_id: run_browser(
                repository,
                environment,
                entry_id,
                fingerprint,
                business_name,
                total_entries,
                category_id,
                asset_id,
                decision_id,
            ),
        )
        report["identity"] = identity
    except (KeyError, OSError, ValueError, json.JSONDecodeError, SuiteError) as error:
        print(f"Enterprise Catalog Online suite failed: {error}", file=sys.stderr)
        return 1
    json.dump(report, sys.stdout, ensure_ascii=False, sort_keys=True)
    sys.stdout.write("\n")
    return 0


def check_portal_search(reader, outsider, backend, query, expected_index, visible):
    deadline = time.monotonic() + 90
    while True:
        page = reader.request("GET", query, (200,)).payload
        ids = [positive_int(row["id"], "Portal asset ID") for row in page["data"]]
        assert len(set(ids)) == len(ids) and set(ids) <= expected_index.keys(), "unexpected Asset search result"
        physical = backend()
        assert physical.keys() <= expected_index.keys(), "draft or unknown Asset entered the index"
        if set(ids) == visible and page["total"] == len(visible) and physical == expected_index:
            break
        if time.monotonic() >= deadline:
            raise SuiteError(f"Asset search did not converge to published IDs {sorted(visible)} and expected index statuses")
        time.sleep(1)
    outside = outsider.request("GET", query, (200,)).payload
    assert outside["total"] == 0 and outside["data"] == [], "Asset search leaked another tenant's published rows"
    return {"visible_ids": sorted(ids), "index_statuses": physical, "other_tenant_hits": 0}


def run_mysql_asset_search(work, artifacts):
    from scripts.utils import hosted_mysql_platform as hosted

    if (os.environ.get("ADDP_MYSQL_ONLINE_SUITE") != "asset-search"
            or os.environ.get("ADDP_INFRA_DATABASE_PROVIDER") != "mysql"
            or os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted"
            or os.environ.get("ADDP_PUBLIC_ORIGIN") != "http://127.0.0.1:18080"):
        raise SuiteError("Asset search requires its isolated MySQL Hosted deployment")
    catalog = import_module("scripts.test.catalog-domain-overview-online")
    facts = json.loads((work / "asset-search-tenant.json").read_text())
    foreign = json.loads((work / "asset-search-tenant.json.foreign").read_text())
    tenant = facts["tenant_id"]
    assert foreign["tenant_id"] != tenant

    def actor(name, fixture, permissions):
        client = hosted.login("asset-search-" + name, os.environ[f"ADDP_TEST_MYSQL_ASSET_{name.upper()}_PASSWORD"],
                              fixture["asset-search-" + name], fixture["tenant_id"])
        catalog.validate_identity(client, fixture["tenant_id"], permissions)
        return client

    author = actor("author", facts, catalog.SEARCH_AUTHOR_PERMISSIONS | {
        "catalog.entry.update", "asset.management.read", "asset.entry.read", "asset.entry.update",
        "asset.entry.publish", "asset.entry.offline", "asset.entry.delete",
    })
    reader = actor("reader", facts, {"asset.entry.read"})
    outsider = actor("outsider", foreign, {"asset.entry.read"})
    provider = os.environ["ADDP_INFRA_SEARCH_PROVIDER"]
    index = os.environ["ASSET_SEARCH_INDEX"]
    index_path = "/" + urllib.parse.quote(index, safe="")
    term = "assetscopepair"
    query = "/api/v1/portal/search?" + urllib.parse.urlencode({"keyword": term, "page": 1, "page_size": 20})
    assets_path = "/api/v1/asset/assets"
    assert reader.request("GET", assets_path, (403,)).status == 403
    standard_paths, assets = [], []
    report = {"platform_provider": "mysql", "search_provider": provider, "search_index": index, "tenant_id": tenant,
              "outsider_tenant_id": foreign["tenant_id"], "result": "failed"}

    def backend():
        if provider == "elasticsearch":
            search = import_module("scripts.test.mysql-manager-search-online")
            payload = search.elasticsearch_request(
                "POST", index_path + "/_search?allow_partial_search_results=false",
                os.environ["ADDP_ELASTICSEARCH_ASSET_USER"], os.environ["ADDP_ELASTICSEARCH_ASSET_PASSWORD"],
                {"query": {"term": {"tenant_id": tenant}}, "size": 20},
            )
            rows = [row["_source"] for row in payload["hits"]["hits"]]
        else:
            assert provider == "meilisearch"
            client = catalog.GatewayClient(os.environ["ADDP_MYSQL_SEARCH_FIXTURE_HTTP"], os.environ["ADDP_MEILISEARCH_ASSET_KEY"], 10)
            rows = client.request("POST", "/indexes" + index_path + "/search", (200,),
                                  {"q": "", "filter": f"tenant_id = {tenant}", "limit": 20}).payload["hits"]
        assert all(int(row["tenant_id"]) == tenant and row["name"].startswith(term + " ") for row in rows)
        statuses = {positive_int(row["id"], "Asset index document ID"): row["status"] for row in rows}
        assert len(statuses) == len(rows)
        return statuses

    try:
        glossary = author.request("POST", "/api/v1/standard/glossaries", (201,), {
            "scope_type": "tenant_common", "code": "assetscopepair_component",
            "name": "Asset search component", "definition": "Disposable Catalog source for Asset search", "tags": [],
        }).payload
        source = positive_int(glossary["id"], "Standard glossary")
        standard_paths.append(f"/api/v1/standard/glossaries/{source}")
        entry = wait_for_catalog_entry(author, str(source), time.monotonic() + 90)
        assert entry["entry_type"] == "glossary" and entry["source"]["source_module"] == "standard"
        author_id = str(facts["asset-search-author"])
        curated = author.request("PUT", f"/api/v1/catalog/entries/{entry['id']}", (200,), {
            "version": positive_int(entry["version"], "CatalogEntry revision"), "governance_status": "curated",
            "visibility": "tenant", "domains": [], "glossary_ids": [], "responsibilities": [
                {"role": "accountable_department", "subject_type": "department", "subject_id": str(facts["department_id"])},
                {"role": "business_owner", "subject_type": "user", "subject_id": author_id},
                {"role": "data_steward", "subject_type": "user", "subject_id": author_id},
            ],
        }).payload
        assert curated["id"] == entry["id"] and curated["governance_status"] == "curated"
        report.update(catalog_entry_id=entry["id"], standard_source_id=source)
        types = author.request("GET", "/api/v1/asset/type-definitions", (200,)).payload
        dataset, = [row for row in types if row["code"] == "dataset" and row["enabled"] is True]
        for suffix in ("orders", "shipments", "draft"):
            asset = author.request("POST", assets_path, (201,), {
                "name": f"{term} {suffix}", "type_id": positive_int(dataset["id"], "Dataset type"),
                "description": "Disposable Asset search fixture", "tags": [],
                "components": [{"catalog_entry_id": entry["id"], "role": "primary", "sort_order": 0}],
            }).payload
            assert asset["status"] == "draft"
            assets.append(positive_int(asset["id"], "created Asset"))
        kept, withdrawn, draft = assets
        report.update(retained_asset_id=kept, withdrawn_asset_id=withdrawn, draft_asset_id=draft)
        for asset_id in (kept, withdrawn):
            author.request("POST", f"{assets_path}/{asset_id}/publish", (200,))
        report["published"] = check_portal_search(reader, outsider, backend, query, {kept: "published", withdrawn: "published"}, {kept, withdrawn})
        author.request("POST", f"{assets_path}/{withdrawn}/offline", (200,))
        report["after_offline"] = check_portal_search(reader, outsider, backend, query, {kept: "published", withdrawn: "offline"}, {kept})
        report["result"] = "passed"
    finally:
        primary = sys.exc_info()[1]
        try:
            for asset_id in reversed(assets):
                path = f"{assets_path}/{asset_id}"
                current = author.request("GET", path, (200,)).payload
                if current["status"] == "published":
                    author.request("POST", path + "/offline", (200,))
                author.request("DELETE", path, (200,))
                author.request("GET", path, (404,))
            catalog.cleanup(author, standard_paths)
            report["business_cleanup"] = "passed"
        except (RuntimeError, KeyError, ValueError):
            report.update(business_cleanup="failed", result="failed")
            if primary is None:
                raise
        finally:
            (artifacts / "asset-search-visibility.json").write_text(json.dumps(report, indent=2) + "\n")
    print("Asset search: two published documents, one retained after offline, absent draft and cross-tenant results")
    return 0


if __name__ == "__main__":
    if sys.argv[1:2] == ["--mysql-asset-search"]:
        raise SystemExit(run_mysql_asset_search(Path(sys.argv[2]), Path(sys.argv[3])))
    raise SystemExit(main())
