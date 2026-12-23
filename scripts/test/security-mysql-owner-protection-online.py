#!/usr/bin/env python3
"""Accept relational and nested-document protection on disposable Hosted owners."""

from __future__ import annotations

import argparse
import copy
from contextlib import contextmanager
import csv
import hashlib
import io
from datetime import datetime, timezone, timedelta
import importlib.util
import json
import math
import re
import struct
import os
import signal
import stat
import subprocess
import sys
import tempfile
import time
import urllib.parse
import uuid
from pathlib import Path
from typing import Any, Callable, Iterable, Mapping

if not __package__:
    sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
from scripts.test import online_browser


SUPPORT_PATH = Path(__file__).with_name("security-transfer-protection-online.py")
SUPPORT_SPEC = importlib.util.spec_from_file_location(
    "security_transfer_protection_online_support", SUPPORT_PATH
)
SUPPORT = importlib.util.module_from_spec(SUPPORT_SPEC)
assert SUPPORT_SPEC.loader is not None
sys.modules[SUPPORT_SPEC.name] = SUPPORT
SUPPORT_SPEC.loader.exec_module(SUPPORT)
REGISTRATION_SPEC = importlib.util.spec_from_file_location('security_online_engine_registration', Path(__file__).with_name('online-engine-registration.py'))
REGISTRATION = importlib.util.module_from_spec(REGISTRATION_SPEC)
REGISTRATION_SPEC.loader.exec_module(REGISTRATION)

GatewayClient = SUPPORT.GatewayClient
SuiteError = SUPPORT.SuiteError
_array = SUPPORT._array
_object = SUPPORT._object
positive_int = SUPPORT.positive_int
nonnegative_int = SUPPORT.nonnegative_int
required_environment = SUPPORT.required_environment
wait_for_scan = SUPPORT.wait_for_scan
find_item = SUPPORT.find_item
build_item_locator = SUPPORT.build_item_locator
preview_rows = SUPPORT.preview_rows
create_and_run_task = SUPPORT.create_and_run_task
cleanup_tasks = SUPPORT.cleanup_tasks


SOURCE_TABLE = "customers"
TARGET_SCHEMA = "addp_online_security"
TARGET_TABLE = "mysql_email_transfer"
EMAIL_TYPE_CODE = "email"
EMAIL_DETECTOR = "addp.detector.email_metadata/v1"
PHONE_DETECTOR = "addp.detector.phone_metadata/v2"
BANK_DETECTOR = "addp.detector.bank_card_number_metadata/v1"
BANK_SOURCE = "bank_card_accounts"
BANK_TARGET = "bank_card_transfer"
BANK_FIELD = "bank_card_number"
BANK_FIELDS = ["id", "customer_code", BANK_FIELD, "bank_account_no",
               "card_id", "bank_card_verified", "credit_card_number"]
BANK_ROLE_SQL_OUTPUTS = {"id": "id", "customer_code": "customer_code", "card_alias": BANK_FIELD,
                         "card_copy": BANK_FIELD, "bank_account_no": "bank_account_no", "card_id": "card_id",
                         "bank_card_verified": "bank_card_verified", "credit_card_number": "credit_card_number"}
# Independent fixture expectations; no product algorithm is used to calculate them.
BANK_SOURCE_VALUES = {"1": "6222000000000000001", "2": "测试卡abc", "3": "abc", "4": None, "5": ""}
BANK_MASKED = {"1": "6" + "*" * 17 + "1", "2": "测****c", "3": "a*c", "4": None, "5": None}
MONGODB_SOURCE = "Outdoor.Persons"
MONGODB_FIELD = "userInfo.phone"
MONGODB_TRANSFER_TARGETS = ("mongodb_query_transfer", "mongodb_query_control", "mongodb_query_denied")
MONGODB_TRANSFER_FIELDS = ("_id", "display_name", "userInfo__phone", "nick_name")
DEFAULT_PROTECTION_PROBE_CODE = "online_default_protection_probe"
DEFAULT_PROTECTION_ROLLBACK_CODE = "online_default_protection_rollback_probe"
STRUCTURED_MASK_ALGORITHM = "addp.mask.keep_prefix_suffix/v2"
CONSTANT_ALGORITHM = "addp.mask.constant/v1"
SM3_ALGORITHM = "addp.mask.sm3/v1"
SPATIAL_SOURCE = "spatial_algorithm_source"
SPATIAL_TARGET = "spatial_algorithm_transfer"
POSTGRES_READ_TARGETS = (*MONGODB_TRANSFER_TARGETS, SPATIAL_SOURCE, SPATIAL_TARGET, TARGET_TABLE, BANK_TARGET)
SPATIAL_FIELDS = ["id", "value_a", "value_b", "value_c", "location_point"]
SOURCE_VALUES = {"1": "13812345678", "2": "张三abc", "3": "abc", "4": None, "5": ""}
# Independent OpenSSL SM3 vectors, including UTF-8 and the empty string.
SM3_VALUES = {
    "1": "a28b769072867c4cd1d2db46ebb6b4a93a03a1c9c2a9d9dfd14168eea03c8c0b",
    "2": "4f55976f4513cde4c9488850d4d3f8ea360e1a9565122c2e1cbc3b67e65382a4",
    "3": "66c7f0f462eeedd9d1f2d46bdc10e4e24167c4875cf2f7a2297da02b8f4ba8e0",
    "4": None,
    "5": "1ab21d8355cfa17f8e61194831e81a8f22bec8c728fefb747ed035eb5082aa2b",
}
ALGORITHM_CASES = [
    (STRUCTURED_MASK_ALGORITHM, {"prefix_runes": 1, "suffix_runes": 1, "mask_rune": "*"}),
    (CONSTANT_ALGORITHM, {"value": "已脱敏"}),
    (SM3_ALGORITHM, {}),
]
SERVICE_PREFIX = "addp-online-security-mysql-email-"
TASK_PREFIX = "addp_online_security_mysql_email_"
TERMINAL_STATUSES = {"success", "failed", "cancelled", "timeout"}
OWNER_ACTIONS = {
    "manager": "preview",
    "develop": "query",
    "service": "service_execute",
    "transfer": "export",
}
# Graph acknowledges protection but does not execute these tabular masking probes.
PROTECTION_OWNERS = (*OWNER_ACTIONS, "graph")
EXPECTED_IDS = {"1", "2", "3", "4", "5"}
FORBIDDEN_ADMIN_ROLES = SUPPORT.FORBIDDEN_ADMIN_ROLES
REQUIRED_PERMISSIONS = {
    "develop.data_read.execute",
    "develop.task.execute",
    "develop.task.read",
    "manager.data_item.read",
    "manager.content.read",
    "manager.search.execute",
    "manager.derived_artifact.create",
    "manager.derived_artifact.read",
    "monitor.execution.read",
    "meta.catalog.read",
    "meta.scan_task.execute",
    "meta.scan_task.read",
    "security.assessment.read",
    "security.assessment.create",
    "security.detector.read",
    "security.enrollment.create",
    "security.enrollment.read",
    "security.enrollment.update",
    "security.finding.read",
    "security.finding.update",
    "security.protection_baseline.read",
    "security.protection_baseline.update",
    "security.policy.read",
    "security.policy.create",
    "security.policy.update",
    "security.policy.delete",
    "security.sensitive_data_type.create",
    "security.sensitive_data_type.delete",
    "security.sensitive_data_type.read",
    "service.data_read.execute",
    "service.definition.create",
    "service.definition.delete",
    "service.definition.read",
    "service.definition.update", "service.definition.publish", "service.definition.offline",
    "transfer.task.create",
    "transfer.task.delete",
    "transfer.task.execute",
    "transfer.task.read",
}


def list_pages(
    client: GatewayClient, path: str, data_key: str = "data"
) -> list[dict[str, object]]:
    result: list[dict[str, object]] = []
    page = 1
    separator = "&" if "?" in path else "?"
    while True:
        payload = _object(
            client.request(
                "GET", f"{path}{separator}page={page}&page_size=100", (200,)
            ).payload,
            path,
        )
        result.extend(
            item
            for item in _array(payload.get(data_key), f"{path} {data_key}")
            if isinstance(item, dict)
        )
        total_pages = nonnegative_int(payload.get("total_pages"), f"{path} total_pages")
        if page >= total_pages:
            return result
        page += 1


def validate_user_identity(client: GatewayClient, tenant_id: int) -> dict[str, object]:
    context = _object(
        client.request("GET", "/api/v1/system/auth/context", (200,)).payload,
        "AuthContext",
    )
    principal = _object(context.get("principal"), "AuthContext principal")
    tenant = _object(context.get("context"), "AuthContext context")
    token = _object(context.get("token"), "AuthContext token")
    authorization = _object(context.get("authorization"), "AuthContext authorization")
    if principal.get("type") != "user":
        raise SuiteError("Online MySQL protection token must belong to a User")
    principal_id = positive_int(principal.get("id"), "AuthContext principal.id")
    if tenant.get("type") != "tenant" or tenant.get("tenant_id") != str(tenant_id):
        raise SuiteError("Online MySQL protection token must use the configured Tenant Context")
    if token.get("type") not in {"first_party_access_token", "oauth_access_token"}:
        raise SuiteError("Online MySQL protection token must be a User Access Token")
    assignments = _array(authorization.get("role_assignments"), "AuthContext role_assignments")
    roles: set[str] = set()
    permissions: set[str] = set()
    for raw in assignments:
        assignment = _object(raw, "AuthContext role assignment")
        role = assignment.get("role_key")
        granted = assignment.get("permissions")
        if not isinstance(role, str) or not isinstance(granted, list) or not all(
            isinstance(key, str) for key in granted
        ):
            raise SuiteError("AuthContext role assignment is incomplete")
        roles.add(role)
        permissions.update(granted)
    forbidden = roles & FORBIDDEN_ADMIN_ROLES
    if forbidden:
        raise SuiteError(
            "Online MySQL protection token must not use administrator roles: "
            + ", ".join(sorted(forbidden))
        )
    missing = REQUIRED_PERMISSIONS - permissions
    if missing:
        raise SuiteError(
            "Online MySQL protection token is missing required permissions: "
            + ", ".join(sorted(missing))
        )
    return {
        "principal_id": str(principal_id),
        "principal_type": "user",
        "tenant_id": str(tenant_id),
        "roles": sorted(roles),
        "permissions_verified": sorted(REQUIRED_PERMISSIONS),
    }


def definition_array(client: GatewayClient, path: str) -> list[dict[str, object]]:
    return [
        item
        for item in _array(client.request("GET", path, (200,)).payload, path)
        if isinstance(item, dict)
    ]


def validate_governance(client: GatewayClient) -> dict[str, object]:
    types = definition_array(client, "/api/v1/security/sensitive-data-types")
    email_types = [item for item in types if item.get("code") == EMAIL_TYPE_CODE]
    if len(email_types) != 1:
        raise SuiteError("the Tenant must define exactly one email sensitive data type")
    email_type = email_types[0]
    type_id = positive_int(email_type.get("id"), "email sensitive data type id")
    classification_id = positive_int(
        email_type.get("security_classification_id"),
        "email security classification id",
    )
    grade_id = positive_int(
        email_type.get("default_security_grade_id"), "email default security grade id"
    )

    detectors = definition_array(client, "/api/v1/security/detectors")
    bindings = [
        item
        for item in detectors
        if item.get("capability_key") == EMAIL_DETECTOR
        and str(item.get("sensitive_data_type_id")) == str(type_id)
        and item.get("enabled") is True
    ]
    if len(bindings) != 1:
        raise SuiteError("the Tenant must enable exactly one email metadata detector binding")

    baselines = definition_array(client, "/api/v1/security/protection-baselines")
    matches = [
        item
        for item in baselines
        if str(item.get("sensitive_data_type_id")) == str(type_id)
        and str(item.get("security_grade_id")) == str(grade_id)
        and item.get("enabled") is True
    ]
    if len(matches) != 1 or matches[0].get("effect") != "suppress":
        raise SuiteError("the email default protection baseline must be enabled with suppress effect")
    return {
        "sensitive_data_type_id": str(type_id),
        "security_classification_id": str(classification_id),
        "security_grade_id": str(grade_id),
        "detector_id": str(positive_int(bindings[0].get("id"), "email detector id")),
        "baseline_id": str(positive_int(matches[0].get("id"), "email baseline id")),
        "effect": "suppress",
    }


def _definition_matches(
    client: GatewayClient, path: str, key: str, value: object
) -> list[dict[str, object]]:
    return [item for item in definition_array(client, path) if item.get(key) == value]


def cleanup_default_protection_probe(client: GatewayClient, code: str) -> None:
    matches = _definition_matches(
        client, "/api/v1/security/sensitive-data-types", "code", code
    )
    if len(matches) > 1:
        raise SuiteError(f"default protection probe {code} is not unique")
    if not matches:
        return
    type_id = positive_int(matches[0].get("id"), f"{code} sensitive data type id")
    client.request(
        "DELETE",
        f"/api/v1/security/sensitive-data-types/{type_id}",
        (200,),
    )
    if _definition_matches(
        client, "/api/v1/security/sensitive-data-types", "code", code
    ):
        raise SuiteError(f"default protection probe {code} was not deleted")
    baselines = _definition_matches(
        client,
        "/api/v1/security/protection-baselines",
        "sensitive_data_type_id",
        str(type_id),
    )
    if baselines:
        raise SuiteError(f"default protection probe {code} left child baselines")


def default_protection_probe_payload(
    code: str,
    classification_id: int,
    grade_id: int,
    *,
    algorithm: str = STRUCTURED_MASK_ALGORITHM,
) -> dict[str, object]:
    return {
        "code": code,
        "name": "Online default protection probe",
        "description": "Disposable T4 transaction probe",
        "security_classification_id": classification_id,
        "default_security_grade_id": grade_id,
        "default_protection": {
            "effect": "mask",
            "algorithm": algorithm,
            "parameters": {"prefix_runes": 2, "suffix_runes": 2, "mask_rune": "*"},
            "allowed_algorithms": [STRUCTURED_MASK_ALGORITHM],
            "invalid_value_effect": "suppress",
        },
    }


def exercise_default_protection_transaction(
    client: GatewayClient,
    classification_id: int,
    grade_id: int,
) -> dict[str, object]:
    cleanup_default_protection_probe(client, DEFAULT_PROTECTION_PROBE_CODE)
    cleanup_default_protection_probe(client, DEFAULT_PROTECTION_ROLLBACK_CODE)
    evidence: dict[str, object] = {}
    created_type_id: int | None = None
    try:
        created = _object(
            client.request(
                "POST",
                "/api/v1/security/sensitive-data-types",
                (201,),
                default_protection_probe_payload(
                    DEFAULT_PROTECTION_PROBE_CODE, classification_id, grade_id
                ),
            ).payload,
            "default protection probe SensitiveDataType",
        )
        created_type_id = positive_int(
            created.get("id"), "default protection probe sensitive data type id"
        )
        if created.get("code") != DEFAULT_PROTECTION_PROBE_CODE:
            raise SuiteError("default protection probe returned a different code")

        current_types = _definition_matches(
            client,
            "/api/v1/security/sensitive-data-types",
            "code",
            DEFAULT_PROTECTION_PROBE_CODE,
        )
        if len(current_types) != 1 or str(current_types[0].get("id")) != str(
            created_type_id
        ):
            raise SuiteError("created default protection probe is not uniquely visible")
        baselines = _definition_matches(
            client,
            "/api/v1/security/protection-baselines",
            "sensitive_data_type_id",
            str(created_type_id),
        )
        if len(baselines) != 1:
            raise SuiteError("default protection probe must create exactly one baseline")
        baseline = baselines[0]
        if (
            str(baseline.get("security_grade_id")) != str(grade_id)
            or baseline.get("effect") != "mask"
            or baseline.get("algorithm") != STRUCTURED_MASK_ALGORITHM
            or baseline.get("parameters", {}).get("prefix_runes") != 2
            or baseline.get("parameters", {}).get("suffix_runes") != 2
            or baseline.get("invalid_value_effect") != "suppress"
            or baseline.get("enabled") is not True
        ):
            raise SuiteError("default protection probe baseline does not match the command")
        baseline_id = positive_int(
            baseline.get("id"), "default protection probe baseline id"
        )

        rollback = client.request(
            "POST",
            "/api/v1/security/sensitive-data-types",
            (400,),
            default_protection_probe_payload(
                DEFAULT_PROTECTION_ROLLBACK_CODE,
                classification_id,
                grade_id,
                algorithm="addp.mask.invalid/v1",
            ),
        )
        if _definition_matches(
            client,
            "/api/v1/security/sensitive-data-types",
            "code",
            DEFAULT_PROTECTION_ROLLBACK_CODE,
        ):
            raise SuiteError("invalid default protection left a sensitive data type")
        evidence = {
            "sensitive_data_type_id": str(created_type_id),
            "baseline_id": str(baseline_id),
            "effect": "mask",
            "algorithm": STRUCTURED_MASK_ALGORITHM,
            "invalid_request_status": rollback.status,
            "rollback_verified": True,
        }
    finally:
        cleanup_default_protection_probe(client, DEFAULT_PROTECTION_ROLLBACK_CODE)
        cleanup_default_protection_probe(client, DEFAULT_PROTECTION_PROBE_CODE)
    evidence["cleanup_verified"] = True
    return evidence


def current_enrollment(client: GatewayClient, engine_id: int, full_name: str) -> dict[str, object] | None:
    enrollments = list_pages(
        client, "/api/v1/security/protection-enrollments?scope=current"
    )
    matches = [
        item
        for item in enrollments
        if isinstance(item.get("target_snapshot"), dict)
        and item["target_snapshot"].get("engine_id") == engine_id
        and item["target_snapshot"].get("full_name") == full_name
    ]
    if len(matches) > 1:
        raise SuiteError("the protected fixture has multiple enrollments")
    return matches[0] if matches else None


def ensure_enrollment(
    client: GatewayClient,
    source_engine_id: int,
    source_full_name: str,
    source_locator: str,
) -> tuple[str, bool]:
    current = current_enrollment(client, source_engine_id, source_full_name)
    initialized = False
    if current is not None:
        enrollment_id = current.get("id")
    else:
        created = _object(
            client.request(
                "POST",
                "/api/v1/security/protection-enrollments",
                (201,),
                {"locator": source_locator},
            ).payload,
            "ProtectionEnrollment",
        )
        enrollment_id = created.get("id")
        initialized = True
    if not isinstance(enrollment_id, str) or not enrollment_id:
        raise SuiteError("ProtectionEnrollment id is missing")
    return enrollment_id, initialized


def ensure_detected_assessment(
    client: GatewayClient, enrollment_id: str, deadline: float, component_key: str, detector: str,
) -> tuple[str, bool, str]:
    while time.monotonic() < deadline:
        findings = list_pages(
            client,
            "/api/v1/security/findings?"
            + urllib.parse.urlencode(
                {"enrollment_id": enrollment_id, "snapshot_scope": "current"}
            ),
        )
        matched_findings = [
            item
            for item in findings
            if item.get("detector_version") == detector
            and isinstance(item.get("component"), dict)
            and item["component"].get("key") == component_key
        ]
        if len(matched_findings) > 1:
            raise SuiteError("the current snapshot has multiple matching findings")
        assessments = list_pages(
            client,
            "/api/v1/security/assessments?"
            + urllib.parse.urlencode({"enrollment_id": enrollment_id}),
        )
        current = [
            item
            for item in assessments
            if isinstance(item.get("current"), dict)
            and item["current"].get("conclusion") == "sensitive"
            and isinstance(item["current"].get("component"), dict)
            and item["current"]["component"].get("key") == component_key
        ]
        if len(current) == 1:
            assessment_id = current[0].get("id")
            if not isinstance(assessment_id, str) or not assessment_id:
                raise SuiteError("detected Assessment id is missing")
            if matched_findings:
                finding_id = matched_findings[0].get("id")
                if isinstance(finding_id, str) and finding_id:
                    return assessment_id, False, finding_id
        candidates = [
            item
            for item in matched_findings
            if item.get("review") is None
        ]
        if candidates:
            finding_id = candidates[0].get("id")
            if not isinstance(finding_id, str) or not finding_id:
                raise SuiteError("detected SensitiveFinding id is missing")
            reviewed = _object(
                client.request(
                    "POST",
                    f"/api/v1/security/findings/{urllib.parse.quote(finding_id)}/reviews",
                    (201,),
                    {
                        "decision": "confirm",
                        "rationale": "Dedicated Online metadata Finding confirmation: " + component_key,
                    },
                ).payload,
                "SensitiveFinding review",
            )
            assessment = _object(reviewed.get("assessment"), "detected Assessment")
            assessment_id = assessment.get("id")
            if not isinstance(assessment_id, str) or not assessment_id:
                raise SuiteError("confirmed detected Assessment id is missing")
            return assessment_id, True, finding_id
        time.sleep(1)
    raise SuiteError("metadata finding or Assessment was not available before the deadline")


def wait_for_owner_projections(
    client: GatewayClient, enrollment_id: str, deadline: float
) -> dict[str, object]:
    while time.monotonic() < deadline:
        enrollment = _object(
            client.request(
                "GET",
                f"/api/v1/security/protection-enrollments/{urllib.parse.quote(enrollment_id)}",
                (200,),
            ).payload,
            "ProtectionEnrollment",
        )
        progresses = enrollment.get("owner_progress")
        if enrollment.get("state") == "active" and isinstance(progresses, list):
            evidence: dict[str, object] = {}
            for owner, action in OWNER_ACTIONS.items():
                matches = [
                    item
                    for item in progresses
                    if isinstance(item, dict) and item.get("consumer_owner") == owner
                ]
                if len(matches) != 1 or matches[0].get("acknowledged") is not True:
                    break
                rules = matches[0].get("rules")
                if not isinstance(rules, list) or (action, "suppress") not in {
                    (rule.get("action"), rule.get("effect"))
                    for rule in rules
                    if isinstance(rule, dict)
                }:
                    break
                evidence[owner] = {"action": action, "effect": "suppress"}
            if len(evidence) == len(OWNER_ACTIONS):
                return evidence
        if enrollment.get("state") in {"releasing", "released"}:
            raise SuiteError("the permanent MySQL customers enrollment is released")
        time.sleep(1)
    raise SuiteError("MySQL email projections did not converge before the deadline")



def utc_timestamp(value: object, field: str) -> datetime:
    if not isinstance(value, str):
        raise SuiteError(field + " must be an ISO 8601 timestamp with a timezone")
    try:
        parsed = datetime.fromisoformat(value.replace("Z", "+00:00"))
    except ValueError as error:
        raise SuiteError(field + " must be an ISO 8601 timestamp with a timezone") from error
    if parsed.tzinfo is None or parsed.utcoffset() is None:
        raise SuiteError(field + " must be an ISO 8601 timestamp with a timezone")
    return parsed.astimezone(timezone.utc)


def rediscovery_owner_progress(enrollment: Mapping[str, object]) -> dict[str, dict[str, object]]:
    progress = _array(enrollment.get("owner_progress"), "rediscovery owner progress")
    result = {}
    for owner, action in OWNER_ACTIONS.items():
        matches = [item for item in progress if isinstance(item, dict) and item.get("consumer_owner") == owner]
        if len(matches) != 1:
            raise SuiteError("rediscovery requires one projection per owner: " + owner)
        item = matches[0]
        revision = item.get("revision")
        if not isinstance(revision, str) or re.fullmatch(r"[0-9]{20}", revision) is None or int(revision) <= 0:
            raise SuiteError("rediscovery projection revision is invalid: " + owner)
        if item.get("projection_state") != "active":
            raise SuiteError("rediscovery projection is not active: " + owner)
        for key in ("projection_id", "published_cursor"):
            if not isinstance(item.get(key), str) or not item[key]:
                raise SuiteError("rediscovery projection " + key + " is missing: " + owner)
        rules = _array(item.get("rules"), "rediscovery projection rules")
        if (action, "suppress") not in {(rule.get("action"), rule.get("effect")) for rule in rules if isinstance(rule, dict)}:
            raise SuiteError("rediscovery lost the email suppression rule: " + owner)
        result[owner] = {key: item.get(key) for key in ("projection_id", "revision", "published_cursor", "acknowledged", "acknowledged_at")}
    return result


def exercise_explicit_rediscovery(client: GatewayClient, enrollment_id: str,
                                 probes: Mapping[str, Callable[[], dict[str, object]]],
                                 deadline: float) -> dict[str, object]:
    if set(probes) != set(OWNER_ACTIONS):
        raise SuiteError("rediscovery must verify all four actual output owners")
    path = "/api/v1/security/protection-enrollments/" + urllib.parse.quote(enrollment_id, safe="")
    before = _object(client.request("GET", path, (200,)).payload, "rediscovery enrollment before")
    version = positive_int(before.get("version"), "rediscovery enrollment version")
    previous = rediscovery_owner_progress(before)
    if before.get("id") != enrollment_id or before.get("state") != "active" or any(item["acknowledged"] is not True for item in previous.values()):
        raise SuiteError("rediscovery requires a fully synchronized active enrollment")
    discovered_before = utc_timestamp(before.get("last_discovered_at"), "previous discovery time")
    snapshot = before.get("latest_source_snapshot_hash")
    if not isinstance(snapshot, str) or not snapshot:
        raise SuiteError("rediscovery source snapshot is missing")
    created = _object(client.request("POST", path + "/discovery-executions", (201,), {"version": version}).payload, "rediscovery execution")
    execution_id = created.get("execution_id")
    try:
        if str(uuid.UUID(str(execution_id))) != execution_id:
            raise ValueError
    except (ValueError, TypeError, AttributeError) as error:
        raise SuiteError("rediscovery execution UUID is invalid") from error
    created_at = utc_timestamp(created.get("created_at"), "rediscovery creation time")
    if (created.get("enrollment_id") != enrollment_id or created.get("status") != "pending"
            or positive_int(created.get("enrollment_version"), "created enrollment version") != version + 1
            or execution_id == before.get("latest_discovery_execution_id") or created_at < discovered_before):
        raise SuiteError("rediscovery execution does not match the requested enrollment/version")
    while time.monotonic() < deadline:
        current = _object(client.request("GET", path, (200,)).payload, "rediscovery enrollment after")
        if current.get("id") != enrollment_id or current.get("state") != "active":
            raise SuiteError("rediscovery changed the protected enrollment identity/state")
        latest = current.get("latest_discovery_execution_id")
        if latest not in (before.get("latest_discovery_execution_id"), execution_id):
            raise SuiteError("rediscovery completed a different execution")
        if latest != execution_id:
            time.sleep(1)
            continue
        if (positive_int(current.get("version"), "completed enrollment version") < version + 2
                or current.get("latest_source_snapshot_hash") != snapshot
                or _object(current.get("discovery_summary"), "rediscovery summary").get("status") != "completed"):
            raise SuiteError("rediscovery completion facts differ")
        discovered_at = utc_timestamp(current.get("last_discovered_at"), "rediscovery completion time")
        if discovered_at <= discovered_before or discovered_at < created_at:
            raise SuiteError("rediscovery did not advance the latest discovery time")
        renewed = rediscovery_owner_progress(current)
        for owner, item in renewed.items():
            if (item["projection_id"] != previous[owner]["projection_id"]
                    or item["revision"] <= previous[owner]["revision"]
                    or item["published_cursor"] == previous[owner]["published_cursor"]):
                raise SuiteError("rediscovery did not publish a newer stable owner projection: " + owner)
        if not all(item["acknowledged"] is True for item in renewed.values()):
            time.sleep(1)
            continue
        for owner, item in renewed.items():
            if utc_timestamp(item["acknowledged_at"], "rediscovery acknowledgement time") < discovered_at:
                raise SuiteError("rediscovery acknowledgement predates the new projection: " + owner)
        outputs = {owner: probe() for owner, probe in probes.items()}
        return {"execution_id": execution_id, "enrollment_id": enrollment_id,
                "version_before": version, "version_after": current["version"],
                "created_at": created["created_at"], "last_discovered_at": current["last_discovered_at"],
                "last_discovered_at_before": before["last_discovered_at"],
                "previous_discovery_execution_id": before["latest_discovery_execution_id"],
                "source_snapshot_hash": snapshot, "source_snapshot_unchanged": True, "projections_before": previous, "projections_after": renewed,
                "all_current_revisions_acknowledged": True, "outputs": outputs}
    raise SuiteError("explicit rediscovery did not synchronize output owner revisions before the deadline")


def normalize_id(value: object) -> str:
    if isinstance(value, float) and value.is_integer():
        return str(int(value))
    return str(value)


def run_suffix(run_id: str, separator: str) -> str:
    suffix = "".join(character.lower() if character.isascii() and character.isalnum() else separator for character in run_id).strip(separator)
    if not suffix:
        raise SuiteError("Online Run ID must contain ASCII letters or digits")
    return suffix


def assert_email_suppressed(
    rows: Iterable[Mapping[str, object]], owner: str, columns: Iterable[str] | None = None
) -> dict[str, object]:
    rows = list(rows)
    column_list = list(columns or [])
    if "email" in column_list or any("email" in row for row in rows):
        raise SuiteError(f"{owner} exposed the suppressed email field")
    ids = {normalize_id(row.get("id")) for row in rows if row.get("id") is not None}
    if len(rows) != 5 or ids != EXPECTED_IDS:
        raise SuiteError(f"{owner} did not return the five expected non-sensitive rows")
    return {"rows": len(rows), "email_field_present": False}



def assert_mysql_customer_rows(rows: Iterable[Mapping[str, object]], owner: str,
                               columns: Iterable[str] | None = None) -> dict[str, object]:
    rows = list(rows)
    output = assert_email_suppressed(rows, owner, columns)
    if columns is not None and "customer_code" not in columns or any(
            row.get("customer_code") != "CUST-1000" + normalize_id(row["id"]) for row in rows):
        raise SuiteError(owner + " changed non-sensitive customer fields")
    return {**output, "customer_codes_verified": True}


def develop_execution(
    client: GatewayClient, engine_id: int, source_locator: str, deadline: float,
    query: str, query_type: str, *, choices: list[dict[str, object]] | None = None,
    export_choices: list[dict[str, object]] | None = None,
) -> dict[str, object]:
    started = _object(
        client.request(
            "POST",
            "/api/v1/develop/executions",
            (200,),
            {
                "dev_type": "query",
                "trigger_type": "manual",
                "content": {
                    "query": query,
                    "query_type": query_type,
                    "target_locator": source_locator,
                    "query_parameters": [],
                    **({"protection_choices": choices} if choices is not None else {}),
                    **({"export_protection_choices": export_choices} if export_choices is not None else {}),
                },
                "execution_config": {"engine_id": engine_id},
                "parameters": {},
                "timeout": 120,
            },
        ).payload,
        "Develop execution",
    )
    execution_id = started.get("execution_id")
    if not isinstance(execution_id, str) or not execution_id:
        raise SuiteError("Develop execution_id is missing")
    while time.monotonic() < deadline:
        execution = _object(
            client.request(
                "GET",
                f"/api/v1/develop/executions/{urllib.parse.quote(execution_id)}",
                (200,),
            ).payload,
            "Develop execution",
        )
        status = execution.get("status")
        if status in TERMINAL_STATUSES:
            return execution
        time.sleep(1)
    raise SuiteError("Develop execution did not finish before the deadline")


def develop_rows(
    client: GatewayClient, engine_id: int, source_locator: str, deadline: float,
    query: str = "SELECT id, customer_code, email FROM customers ORDER BY id",
    query_type: str = "sql",
) -> list[dict[str, object]]:
    execution = develop_execution(client, engine_id, source_locator, deadline, query, query_type)
    if execution.get("status") != "success":
        raise SuiteError(f"Develop execution ended with status {execution.get('status')}")
    metadata = _object(execution.get("metadata"), "Develop execution metadata")
    result = _object(metadata.get("result"), "Develop query result")
    summary = _object(result.get("summary"), "Develop query result summary")
    return [row for row in _array(summary.get("preview_rows"), "Develop preview rows") if isinstance(row, dict)]


def publish_protection_change(client: GatewayClient, path: str, change: dict[str, object]) -> None:
    # These isolated fixtures have no delegates. Never confirm an unexpected audience.
    staged = _object(client.request("PUT", path + "/draft", (200,), change).payload, "staged service")
    draft = _object(staged.get("draft"), "staged definition")
    if staged.get("version") != change["version"] or not draft.get("revision"):
        raise SuiteError("staging changed the service version or produced no draft")
    ref = {"version": change["version"], "revision": draft["revision"]}
    review = _object(client.request("POST", path + "/draft/review", (200,), ref).payload, "draft review")
    if (review.get("expanded") is not True or review.get("public") is not False or not review.get("token")
            or review.get("members") != 0 or review.get("applications") != 0):
        raise SuiteError("unexpected impact for private protection fixture")
    client.request("POST", path + "/draft/publish", (204,), {**ref, "token": review["token"], "confirm_scope": True})


def service_payload(name: str, engine_id: int, locator: str, fields: list[str] | None = None) -> dict[str, object]:
    return {
        "service_name": name,
        "title": "Security four-owner Online fixture",
        "description": "Relational field protection acceptance",
        "keywords": ["security", "online"],
        "config_type": "table",
        "engine_id": engine_id,
        "data_config": {
            "locator": locator,
            "default_fields": fields if fields is not None else ["id", "customer_code", "email"],
            "filterable_fields": ["id"],
        },
        "protocols": {"rest_api": {"enabled": True, "formats": ["json"]}},
        "public_access": False,
        "max_features": 100,
    }


def service_rows(client: GatewayClient, name: str, fields: list[str] | None = None) -> list[dict[str, object]]:
    payload = _object(
        client.request(
            "POST",
            "/api/query/" + urllib.parse.quote(name, safe="") + "/query",
            (200,),
            {
                "select": fields if fields is not None else ["id", "customer_code", "email"],
                "order_by": [{"field": "id", "direction": "asc"}],
                "page": {"limit": 100},
                "format": "json",
            },
        ).payload,
        "Service query result",
    )
    return [
        row
        for row in _array(payload.get("data"), "Service query rows")
        if isinstance(row, dict)
    ]


def transfer_payload(
    name: str, source_locator: str, target_parent_locator: str, target_name: str = TARGET_TABLE
) -> dict[str, object]:
    return {
        "name": name,
        "description": "Dedicated Online relational field protection acceptance",
        "task_type": "sync",
        "config": {
            "runtime": {"boundary": "bounded"},
            "load": {"mode": "snapshot"},
            "source": {
                "locator": source_locator,
                "data_type": "table",
                "representation": "native",
            },
            "target": {
                "parent_locator": target_parent_locator,
                "name": target_name,
                "data_type": "table",
                "representation": "native",
                "policy": {"apply_mode": "replace"},
            },
            "transforms": [],
            "batch_size": 100,
        },
        "schedule": "",
        "enabled": False,
        "batch_size": 100,
        "auto_scan_metadata": False,
    }


def build_schema_locator(engine_id: int, item: Mapping[str, object]) -> str:
    node_id = positive_int(item.get("node_id"), "target schema node id")
    query = urllib.parse.urlencode({"type": "schema", "node_id": node_id})
    return (
        f"addp://engine/{engine_id}/path/"
        f"{urllib.parse.quote(TARGET_SCHEMA, safe='')}?{query}"
    )


def cleanup_service(client: GatewayClient, service_id: int | None) -> None:
    if service_id is None:
        return
    current = client.request("GET", f"/api/v1/service/query/{service_id}", (200, 404))
    if current.status == 200:
        client.request("DELETE", f"/api/v1/service/query/{service_id}", (200,), {"version": _object(current.payload, "Query Service")["version"]})
    client.request("GET", f"/api/v1/service/query/{service_id}", (404,))


def spatial_expected(algorithm: str, parameters: Mapping[str, object]) -> dict[str, object]:
    if algorithm == SM3_ALGORITHM:
        return dict(SM3_VALUES)
    if algorithm == CONSTANT_ALGORITHM:
        return {key: parameters["value"] if value is not None else None for key, value in SOURCE_VALUES.items()}
    prefix, suffix = int(parameters["prefix_runes"]), int(parameters["suffix_runes"])
    return {
        key: None if value is None or len(value) <= prefix + suffix else
        value[:prefix] + str(parameters["mask_rune"]) * (len(value) - prefix - suffix) + (value[-suffix:] if suffix else "")
        for key, value in SOURCE_VALUES.items()
    }


def point_coordinates(value: object) -> tuple[float, float]:
    # Current table protocols declare WKT, GeoJSON or hexadecimal EWKB.
    # Develop's query-only JSON envelope is checked before parsing its WKT.
    if isinstance(value, str) and (match := re.fullmatch(r"POINT\s*\(([^()]*)\)", value)):
        try:
            coordinates = tuple(float(part) for part in match[1].split())
            if len(coordinates) == 2 and all(math.isfinite(part) for part in coordinates):
                return coordinates
        except ValueError:
            pass
        raise SuiteError("spatial output must contain a two-dimensional Point")
    if isinstance(value, str) and value.startswith("{"):
        value = json.loads(value)
    if isinstance(value, dict) and value.get("type") == "Point":
        coordinates = value.get("coordinates")
        if isinstance(coordinates, list) and len(coordinates) == 2:
            return float(coordinates[0]), float(coordinates[1])
    if isinstance(value, str):
        try:
            raw = bytes.fromhex(value)
            if not raw or raw[0] not in (0, 1):
                raise ValueError("invalid endian marker")
            endian = "<" if raw[0] else ">"
            kind = struct.unpack_from(endian + "I", raw, 1)[0]
            if kind not in (1, 0x20000001):
                raise ValueError("expected a two-dimensional point")
            offset = 5
            if kind & 0x20000000:
                if struct.unpack_from(endian + "I", raw, 5)[0] != 4326:
                    raise ValueError("unexpected SRID")
                offset += 4
            if len(raw) != offset + 16:
                raise ValueError("unexpected EWKB length")
            return struct.unpack_from(endian + "dd", raw, offset)
        except (ValueError, struct.error):
            pass
    raise SuiteError("spatial output must contain a two-dimensional Point")


def assert_spatial_rows(rows: Iterable[Mapping[str, object]], owner: str,
                        expected: Mapping[str, Mapping[str, object]]) -> dict[str, object]:
    rows = list(rows)
    ids = [normalize_id(row.get("id")) for row in rows]
    if len(rows) != 5 or set(ids) != EXPECTED_IDS:
        raise SuiteError(f"{owner} spatial output lost or duplicated fixture rows")
    for key, row in zip(ids, rows):
        for field, values in expected.items():
            if row.get(field) != values[key] or (key == "4" and field not in row):
                raise SuiteError(f"{owner} returned an unexpected protected value for {field}")
        try:
            geometry = row.get("location_point")
            if owner == "develop":
                if (not isinstance(geometry, dict) or set(geometry) != {"wkt", "srid"}
                        or not isinstance(geometry["wkt"], str)
                        or type(geometry["srid"]) is not int or geometry["srid"] != 4326):
                    raise SuiteError("Develop query geometry requires exactly wkt and integer SRID 4326")
                geometry = geometry["wkt"]
            coordinates = point_coordinates(geometry)
        except SuiteError as error:
            raise SuiteError(f"{owner} spatial row {key}: {error}") from error
        if coordinates != (100 + int(key), 20 + int(key)):
            raise SuiteError(f"{owner} changed the spatial coordinates")
    return {"rows": 5, "protected_fields": sorted(expected), "coordinates_preserved": True,
            "null_preserved": True}


def assert_spatial_item(item: Mapping[str, object]) -> None:
    attributes = _object(item.get("attributes"), "spatial item attributes")
    table = _object(_object(attributes.get("type_info"), "spatial type info").get("table"), "spatial table")
    fields = _array(table.get("fields"), "spatial fields")
    if len([field for field in fields if isinstance(field, dict) and field.get("name") == "location_point" and field.get("type") == "geometry"]) != 1:
        raise SuiteError("spatial fixture must retain its geometry field type")
    spatial = _object(_object(attributes.get("capabilities"), "spatial capabilities").get("spatial"), "spatial facts")
    columns = _array(spatial.get("geometry_columns"), "geometry columns")
    if spatial.get("primary_geometry_column") != "location_point" or len(columns) != 1 or not isinstance(columns[0], dict) or columns[0].get("name") != "location_point" or columns[0].get("geometry_type") != "Point" or columns[0].get("srid") != 4326:
        raise SuiteError("spatial fixture must retain its Point geometry and SRID 4326")


def wait_for_algorithm_projections(client: GatewayClient, enrollment_id: str, deadline: float) -> None:
    while time.monotonic() < deadline:
        enrollment = _object(client.request("GET", f"/api/v1/security/protection-enrollments/{enrollment_id}", (200,)).payload, "algorithm Enrollment")
        progresses = _array(enrollment.get("owner_progress"), "algorithm owner progress")
        if enrollment.get("state") == "active" and len(progresses) == len(PROTECTION_OWNERS) and all(
            len(matches := [progress for progress in progresses if isinstance(progress, dict) and progress.get("consumer_owner") == owner]) == 1
            and matches[0].get("projection_state") == "active" and matches[0].get("acknowledged") is True
            for owner in PROTECTION_OWNERS
        ):
            return
        time.sleep(1)
    raise SuiteError("algorithm projections did not converge before the deadline")


def baseline_body(baseline: Mapping[str, object]) -> dict[str, object]:
    result = {key: baseline[key] for key in ("effect", "algorithm", "parameters", "allowed_algorithms", "invalid_value_effect", "enabled")}
    for key in ("sensitive_data_type_id", "security_grade_id", "version"):
        result[key] = positive_int(baseline[key], key)
    return result


def permitted_algorithms(default_algorithm: str) -> list[str]:
    # Prefix policies need retention limits from a prefix Baseline.
    return [algorithm for algorithm, _ in ALGORITHM_CASES
            if algorithm != STRUCTURED_MASK_ALGORITHM or default_algorithm == algorithm]


def restore_algorithm_state(client: GatewayClient, baseline_id: str, original: dict[str, object],
                          policies: list[str], service_id: int | None, tasks: list[int],
                          enrollment_id: str, timeout: float, expected_version: int) -> None:
    errors: list[str] = []
    for policy_id in policies:
        try:
            path = f"/api/v1/security/protection-policies/{policy_id}"
            current = _object(client.request("GET", path, (200,)).payload, "field Policy")
            if current.get("state") == "active":
                client.request("DELETE", path, (200,), {"version": current["version"], "rationale": "Online algorithm acceptance cleanup"})
            if _object(client.request("GET", path, (200,)).payload, "revoked Policy").get("state") != "revoked":
                raise SuiteError("algorithm field Policy is still active")
        except BaseException as error:
            errors.append(str(error))
    try:
        path = f"/api/v1/security/protection-baselines/{baseline_id}"
        current = _object(client.request("GET", path, (200,)).payload, "phone Baseline")
        if positive_int(current["version"], "Baseline version") != expected_version:
            raise SuiteError("phone Baseline changed outside this run; refusing to overwrite it during cleanup")
        body = dict(original, version=positive_int(current["version"], "Baseline version"))
        client.request("PUT", path, (200,), body)
        restored = baseline_body(_object(client.request("GET", path, (200,)).payload, "restored Baseline"))
        if {k: v for k, v in restored.items() if k != "version"} != {k: v for k, v in original.items() if k != "version"}:
            raise SuiteError("phone Baseline was not restored")
        wait_for_algorithm_projections(client, enrollment_id, time.monotonic() + min(timeout, 120))
    except BaseException as error:
        errors.append(str(error))
    for cleanup in (lambda: cleanup_tasks(client, tasks), lambda: cleanup_service(client, service_id)):
        try:
            cleanup()
        except BaseException as error:
            errors.append(str(error))
    if errors:
        raise SuiteError("algorithm cleanup failed: " + "; ".join(errors))


def manager_search_results(client: GatewayClient, engine_id: int, field_name: str,
                           deadline: float) -> list[object] | None:
    results: list[object] = []
    cursor = ""
    seen_cursors: set[str] = set()
    while time.monotonic() < deadline:
        params = {"q": field_name, "engine_id": engine_id, "page_size": 50}
        if cursor:
            params["cursor"] = cursor
        try:
            response = client.request("GET", "/api/v1/manager/search?" + urllib.parse.urlencode(params), (200, 403, 503))
        except SuiteError as error:
            if cursor:
                detail = str(error).replace(urllib.parse.quote_plus(cursor), "[redacted]").replace(cursor, "[redacted]")
                raise SuiteError(detail) from None
            raise
        payload = _object(response.payload, "Manager field search")
        if response.status == 403:
            if payload.get("error_code") != "security_protection_required":
                raise SuiteError("Manager field search was denied")
            return None
        if response.status == 503:
            if payload.get("error_code") != "manager_search_isolated":
                raise SuiteError("Manager field search is unavailable")
            return None
        data = _object(payload.get("data"), "Manager search data")
        batch = _array(data.get("results"), "Manager search results")
        if (set(data) - {"results", "page_size", "next_cursor", "exhausted"}
                or type(data.get("page_size")) is not int or data["page_size"] != 50
                or type(data.get("exhausted")) is not bool or len(batch) > 50):
            raise SuiteError("Manager search continuation has an invalid batch contract")
        following = data.get("next_cursor", "")
        if not isinstance(following, str) or (data["exhausted"] and following):
            raise SuiteError("Manager search continuation has an invalid terminal cursor")
        results.extend(batch)
        if data["exhausted"]:
            return results
        if not following or following in seen_cursors:
            raise SuiteError("Manager search continuation is missing or repeated")
        seen_cursors.add(following)
        cursor = following
    raise SuiteError("Manager search continuation exceeded the existing deadline")


def wait_for_manager_search_ready(client: GatewayClient, engine_id: int, field_name: str, deadline: float) -> None:
    # Meta's initial indexing write uses the same durable protection boundary.
    # Wait before scanning: a rejected initial batch cannot be repaired by
    # merely polling the field search after the scan has finished.
    while time.monotonic() < deadline:
        if manager_search_results(client, engine_id, field_name, deadline) is not None:
            return
        time.sleep(min(1, max(0, deadline - time.monotonic())))
    raise SuiteError("Manager protection/search boundary was not ready before the initial scan")


def wait_for_technical_field(client: GatewayClient, engine_id: int, item: Mapping[str, object],
                             field_name: str, deadline: float) -> dict[str, object]:
    while time.monotonic() < deadline:
        results = manager_search_results(client, engine_id, field_name, deadline)
        if results is not None:
            hits = [_object(raw, "Manager search hit") for raw in results]
            if any(positive_int(hit.get("engine_id"), "search Engine id") != engine_id for hit in hits):
                raise SuiteError("Manager field search crossed the requested Engine")
            matches = [hit for hit in hits if hit.get("document_id") == item.get("fingerprint")]
            if len(matches) > 1:
                raise SuiteError("Manager field search duplicated the DataItem")
            if matches:
                hit = matches[0]
                locator = urllib.parse.urlsplit(str(hit.get("locator", "")))
                expected_locator = urllib.parse.urlsplit(build_item_locator(engine_id, item))
                if (hit.get("full_name") != item.get("full_name")
                        or locator[:3] != expected_locator[:3]
                        or sorted(urllib.parse.parse_qsl(locator.query)) != sorted(urllib.parse.parse_qsl(expected_locator.query))
                        or locator.fragment):
                    raise SuiteError("Manager field search changed the DataItem identity")
                fields = _array(hit.get("field_matches"), "Manager matched fields")
                matched = [_object(raw, "Manager matched field") for raw in fields
                           if isinstance(raw, dict) and raw.get("name") == field_name]
                if len(matched) != 1 or matched[0].get("data_type") != "string":
                    raise SuiteError("Manager field search lost the protected field definition")
                highlight = _object(matched[0].get("highlights"), "Manager field highlights").get("name")
                if (not isinstance(highlight, str) or "<mark>" not in highlight or "</mark>" not in highlight
                        or re.sub(r"</?mark>", "", highlight) != field_name):
                    raise SuiteError("Manager field search has no actual field-name highlight")
                return {"document_id": hit["document_id"], "engine_id": str(engine_id),
                        "field_name": field_name, "field_type": "string", "field_highlight_verified": True,
                        "same_item_verified": True}
        time.sleep(min(1, max(0, deadline - time.monotonic())))
    raise SuiteError(f"protected technical field was not searchable before the deadline: Engine {engine_id}, {item.get('full_name')}, {field_name}")


def exercise_owner_unavailability(client: GatewayClient, tenant_id: int,
                                  probes: Mapping[str, Callable[[], dict[str, object]]], deadline: float) -> dict[str, object]:
    repository = Path(__file__).resolve().parents[2]
    SUPPORT.require_hosted_security_lifecycle(repository)
    identity = validate_user_identity(client, tenant_id)
    security_before = SUPPORT.ready_process("security")
    owners_before = {owner: SUPPORT.ready_process(owner) for owner in OWNER_ACTIONS}
    outputs: dict[str, object] = {}
    refusals: list[dict[str, str]] = []
    try:
        SUPPORT.run_security_lifecycle(repository, "stop", deadline)
        for name, probe in probes.items():
            if time.monotonic() >= deadline:
                raise SuiteError("Owner outage output exceeded the Online deadline")
            refusals.append({"phase": name, "boundary": "before", "observed_at": SUPPORT.security_listener_refused()})
            # Never retry an incorrect output or a failed execution.
            outputs[name] = probe()
            refusals.append({"phase": name, "boundary": "after", "observed_at": SUPPORT.security_listener_refused()})
            if time.monotonic() >= deadline:
                raise SuiteError("Owner outage output exceeded the Online deadline")
            if any(SUPPORT.ready_process(owner) != before for owner, before in owners_before.items()):
                raise SuiteError("Data Owner process changed during the Security outage")
    finally:
        SUPPORT.run_security_lifecycle(repository, "start", deadline)
    security_after = SUPPORT.ready_process("security")
    SUPPORT.verify_restarted_process("security", security_before, security_after)
    if any(SUPPORT.ready_process(owner) != before for owner, before in owners_before.items()):
        raise SuiteError("Data Owner process changed during Security restoration")
    if validate_user_identity(client, tenant_id) != identity:
        raise SuiteError("Security outage changed the ordinary User, Tenant or permissions")
    return {"outputs": outputs, "connection_refusals": refusals,
            "owner_processes": owners_before, "owner_processes_unchanged": True,
            "security_process": {"before": security_before, "after": security_after},
            "same_user_verified": True}


def verify_mysql_outage_transfer(client: GatewayClient, engine_id: int, locator: str,
                                 parent_locator: str, target_locator: str, name: str,
                                 identity: Mapping[str, object], deadline: float,
                                 tasks: list[int]) -> dict[str, object]:
    columns, rows = preview_rows(client, target_locator)
    if columns != ["id"] or rows:
        raise SuiteError("MySQL outage Transfer target must start empty with its fixture schema")
    return {**verify_mysql_transfer_output(client, engine_id, locator, parent_locator,
                                          name, identity, deadline, tasks), "target_empty_before": True}


def wait_for_postgres_item_scan(client: GatewayClient, engine_id: int, table: str, deadline: float) -> str:
    """Refresh only an already identified and precisely granted fixture table."""
    if table not in POSTGRES_READ_TARGETS:
        raise SuiteError("PostgreSQL refresh target is outside the original seven read Grants")
    full_name = TARGET_SCHEMA + "." + table
    item = find_item(client, engine_id, full_name, "table")
    if item.get("full_name") != full_name or item.get("item_type") != "table":
        raise SuiteError("PostgreSQL exact refresh cannot prove its table identity")
    return wait_for_scan(client, engine_id, deadline, item_id=positive_int(item.get("id"), "PostgreSQL refresh item id"))


def verify_mysql_transfer_output(client: GatewayClient, engine_id: int, locator: str,
                                parent_locator: str, name: str, identity: Mapping[str, object],
                                deadline: float, tasks: list[int]) -> dict[str, object]:
    previous_tasks = set(tasks)
    task_id, execution = create_and_run_task(client,
        transfer_payload(name, locator, parent_locator), deadline, tasks)
    if task_id in previous_tasks:
        raise SuiteError("MySQL Transfer reused a previous task")
    execution_id = execution.get("execution_id")
    try:
        if str(uuid.UUID(str(execution_id))) != execution_id:
            raise ValueError
    except (ValueError, TypeError, AttributeError) as error:
        raise SuiteError("MySQL Transfer execution UUID is invalid") from error
    if (positive_int(execution.get("task_id"), "Transfer task id") != task_id
            or positive_int(execution.get("trigger_by"), "Transfer initiator") != positive_int(identity["principal_id"], "ordinary User")
            or execution.get("status") != "success"
            or nonnegative_int(execution.get("records_read"), "Transfer rows read") != 5
            or nonnegative_int(execution.get("records_written"), "Transfer rows written") != 5):
        raise SuiteError("MySQL Transfer execution provenance or counts differ")
    scan = wait_for_postgres_item_scan(client, engine_id, TARGET_TABLE, deadline)
    target = find_item(client, engine_id, f"{TARGET_SCHEMA}.{TARGET_TABLE}", "table")
    columns, rows = preview_rows(client, build_item_locator(engine_id, target))
    evidence = assert_mysql_customer_rows(rows, "Transfer protected output", columns)
    return {**evidence, "task_id": task_id, "execution_id": execution_id,
            "records_read": 5, "records_written": 5, "same_user_verified": True,
            "target_rescan_execution_id": scan,
            "target_output_verified": True}


def exercise_restart_recovery(client: GatewayClient, engine_id: int, source: Mapping[str, object],
                              enrollment_id: str, baseline_id: str, policy_ids: list[str],
                              expected: Mapping[str, object], deadline: float, *,
                              field_name: str = "value_c", assert_rows=assert_spatial_rows) -> dict[str, object]:
    repository = Path(__file__).resolve().parents[2]
    SUPPORT.require_hosted_security_lifecycle(repository)
    tenant_id = positive_int(required_environment("ADDP_ONLINE_TEST_TENANT_ID"), "Tenant id")
    identity = validate_user_identity(client, tenant_id)
    paths = [f"/api/v1/security/protection-baselines/{baseline_id}"] + [
        f"/api/v1/security/protection-policies/{policy_id}" for policy_id in policy_ids]
    definitions = [client.request("GET", path, (200,)).payload for path in paths]
    before = {module: SUPPORT.ready_process(module) for module in ("security", "manager")}
    remaining = deadline - time.monotonic()
    if remaining <= 0:
        raise SuiteError("Security restart acceptance deadline expired before lifecycle execution")
    log_path = Path(required_environment("ADDP_ONLINE_ARTIFACT_DIR")) / "security-restart-lifecycle.log"
    # A file, rather than a PIPE, lets managed daemons inherit output without
    # keeping subprocess.run blocked after the lifecycle launcher exits.
    with log_path.open("a", encoding="utf-8") as log:
        try:
            result = subprocess.run(["bash", "scripts/dev/restart.sh", "-security", "-manager"],
                                    cwd=repository, stdout=log, stderr=subprocess.STDOUT,
                                    timeout=remaining, check=False)
        except subprocess.TimeoutExpired as error:
            raise SuiteError("Security restart lifecycle timed out; Hosted exit cleanup must run") from error
    if result.returncode != 0:
        raise SuiteError("Security restart lifecycle failed; see security-restart-lifecycle.log")
    after = {module: SUPPORT.ready_process(module) for module in before}
    for module in before:
        SUPPORT.verify_restarted_process(module, before[module], after[module])
    if validate_user_identity(client, tenant_id) != identity:
        raise SuiteError("Security restart changed the ordinary User or Tenant")
    if [client.request("GET", path, (200,)).payload for path in paths] != definitions:
        raise SuiteError("Security restart changed the Baseline or field Policies")
    wait_for_algorithm_projections(client, enrollment_id, deadline)
    search = wait_for_technical_field(client, engine_id, source, field_name, min(deadline, time.monotonic() + 60))
    _, rows = preview_rows(client, build_item_locator(engine_id, source))
    preview = assert_rows(rows, "manager after restart", expected)
    return {"processes": {module: {"before": before[module], "after": after[module]} for module in before},
            "same_user_verified": True, "definitions_preserved": True,
            "technical_field_search": search, "protected_preview": preview,
            "verified_before_rescan": True}


def exercise_spatial_algorithms(client: GatewayClient, engine_id: int, run_id: str,
                               deadline: float, timeout: float) -> dict[str, object]:
    types = [item for item in definition_array(client, "/api/v1/security/sensitive-data-types") if item.get("code") == "phone"]
    if len(types) != 1:
        raise SuiteError("spatial acceptance requires exactly one existing phone type")
    phone = types[0]
    matches = [item for item in definition_array(client, "/api/v1/security/protection-baselines")
               if item.get("sensitive_data_type_id") == phone["id"] and item.get("security_grade_id") == phone["default_security_grade_id"] and item.get("enabled") is True]
    if len(matches) != 1:
        raise SuiteError("spatial acceptance requires an enabled phone initial Baseline")
    baseline = matches[0]
    baseline_id = str(baseline["id"])
    original = baseline_body(baseline)
    baseline_version = positive_int(baseline["version"], "Baseline version")
    source = find_item(client, engine_id, f"{TARGET_SCHEMA}.{SPATIAL_SOURCE}", "table")
    assert_spatial_item(source)
    target = find_item(client, engine_id, f"{TARGET_SCHEMA}.{SPATIAL_TARGET}", "table")
    locator = build_item_locator(engine_id, source)
    enrollment_id, initialized = ensure_enrollment(client, engine_id, f"{TARGET_SCHEMA}.{SPATIAL_SOURCE}", locator)
    while time.monotonic() < deadline:
        enrollment = _object(client.request("GET", f"/api/v1/security/protection-enrollments/{enrollment_id}", (200,)).payload, "spatial Enrollment")
        if enrollment.get("latest_source_snapshot_hash"):
            break
        time.sleep(1)
    else:
        raise SuiteError("spatial Enrollment has no current Meta snapshot")
    components = _object(client.request("GET", f"/api/v1/security/protection-enrollments/{enrollment_id}/components", (200,)).payload, "spatial components")
    options = {_object(item, "component option")["component"]["key"]: item["component"] for item in _array(components.get("data"), "components")}
    if options.get("location_point", {}).get("value_type") != "geometry":
        raise SuiteError("Meta must identify location_point as a geometry component")
    assessments = list_pages(client, "/api/v1/security/assessments?" + urllib.parse.urlencode({"enrollment_id": enrollment_id}))
    assessed: dict[str, str] = {}
    for field in SPATIAL_FIELDS[1:4]:
        existing = [item for item in assessments if item.get("component_key") == field]
        if len(existing) > 1:
            raise SuiteError("duplicate spatial Assessment")
        if existing:
            current = _object(existing[0].get("current"), "spatial Assessment current")
            if current.get("conclusion") != "sensitive" or current.get("sensitive_data_type_id") != phone["id"] or current.get("security_grade_id") != phone["default_security_grade_id"]:
                raise SuiteError("existing spatial Assessment does not match the phone fixture")
            assessed[field] = str(existing[0]["id"])
        else:
            if options.get(field, {}).get("value_type") != "string":
                raise SuiteError("Meta must expose the spatial string component")
            current_enrollment = _object(client.request("GET", f"/api/v1/security/protection-enrollments/{enrollment_id}", (200,)).payload, "spatial Enrollment version")
            created = _object(client.request("POST", "/api/v1/security/assessments", (201,), {
                "enrollment_id": enrollment_id, "enrollment_version": current_enrollment["version"],
                "component_key": field, "sensitive_data_type_id": phone["id"], "security_grade_id": phone["default_security_grade_id"],
                "rationale": "Dedicated Online spatial scalar algorithm fixture",
            }).payload, "spatial Assessment")
            assessed[field] = str(created["id"])
    existing_policies = list_pages(client, "/api/v1/security/protection-policies")
    bound = [item for item in existing_policies if item.get("assessment_id") in assessed.values()]
    if any(item.get("state") == "active" for item in bound):
        raise SuiteError("spatial fixture has a stale active Policy; manual cleanup is required")
    policy_ids: list[str] = []
    task_ids: list[int] = []
    service_id: int | None = None
    service_name = ("addp-online-security-spatial-" + run_suffix(run_id, "-"))[:120].rstrip("-")
    evidence: list[dict[str, object]] = []
    scenario_error: BaseException | None = None
    try:
        created_service = _object(client.request("POST", "/api/v1/service/query", (201,), service_payload(service_name, engine_id, locator, SPATIAL_FIELDS)).payload, "spatial Service")
        service_id = positive_int(created_service["id"], "spatial Service id")
        for index, (algorithm, parameters) in enumerate(ALGORITHM_CASES):
            current = _object(client.request("GET", f"/api/v1/security/protection-baselines/{baseline_id}", (200,)).payload, "phone Baseline")
            if positive_int(current["version"], "Baseline version") != baseline_version:
                raise SuiteError("phone Baseline changed outside this run")
            body = dict(original, version=positive_int(current["version"], "Baseline version"), effect="mask", algorithm=algorithm, parameters=parameters,
                        allowed_algorithms=permitted_algorithms(algorithm), invalid_value_effect="suppress", enabled=True)
            updated = _object(client.request("PUT", f"/api/v1/security/protection-baselines/{baseline_id}", (200,), body).payload, "updated phone Baseline")
            baseline_version = positive_int(updated["version"], "Baseline version")
            wait_for_algorithm_projections(client, enrollment_id, deadline)
            defaults = {field: spatial_expected(algorithm, parameters) for field in assessed}
            expected_by_owner = {owner: dict(defaults) for owner in OWNER_ACTIONS}
            manager_expected = expected_by_owner["manager"]
            if index == 0:
                field_cases = [(STRUCTURED_MASK_ALGORITHM, {"prefix_runes": 0, "suffix_runes": 0, "mask_rune": "#"}), ALGORITHM_CASES[1], ALGORITHM_CASES[2]]
                for owner_index, (owner, action) in enumerate(OWNER_ACTIONS.items()):
                    for field_index, field in enumerate(assessed):
                        field_algorithm, field_parameters = field_cases[(field_index + owner_index) % len(field_cases)]
                        if owner == "transfer" and field_algorithm == STRUCTURED_MASK_ALGORITHM:
                            field_parameters = dict(field_parameters, mask_rune="@")
                        request = {"effect": "mask", "algorithm": field_algorithm, "parameters": field_parameters, "invalid_value_effect": "suppress", "rationale": "Online independent outlet and field acceptance"}
                        old = [item for item in bound if item.get("assessment_id") == assessed[field] and item.get("consumer_owner") == owner and item.get("action") == action]
                        if old:
                            path = f"/api/v1/security/protection-policies/{old[0]['id']}"
                            created = _object(client.request("PUT", path, (200,), dict(request, version=old[0]["version"])).payload, "field Policy")
                        else:
                            created = _object(client.request("POST", "/api/v1/security/protection-policies", (201,), dict(request, assessment_id=assessed[field], consumer_owner=owner, action=action)).payload, "field Policy")
                        policy_ids.append(str(created["id"]))
                        expected_by_owner[owner][field] = spatial_expected(field_algorithm, field_parameters)
                wait_for_algorithm_projections(client, enrollment_id, deadline)
            _, manager_rows = preview_rows(client, locator)
            manager = assert_spatial_rows(manager_rows, "manager", manager_expected)
            # Check immediately after protection changes, before the later target rescan.
            manager["technical_field_search"] = wait_for_technical_field(client, engine_id, source, "value_c", min(deadline, time.monotonic() + 60))
            if index == 0:
                manager["restart_recovery"] = exercise_restart_recovery(
                    client, engine_id, source, enrollment_id, baseline_id, policy_ids, manager_expected, deadline)
            query = "SELECT id, value_a, value_b, value_c, location_point FROM addp_online_security.spatial_algorithm_source ORDER BY id"
            develop = assert_spatial_rows(develop_rows(client, engine_id, locator, deadline, query), "develop", expected_by_owner["develop"])
            service = assert_spatial_rows(service_rows(client, service_name, SPATIAL_FIELDS), "service", expected_by_owner["service"])
            _, execution = create_and_run_task(client, transfer_payload("addp_online_security_spatial_" + run_suffix(run_id, "_") + "_" + str(index), locator, build_schema_locator(engine_id, target), SPATIAL_TARGET), deadline, task_ids)
            wait_for_postgres_item_scan(client, engine_id, SPATIAL_TARGET, deadline)
            target = find_item(client, engine_id, f"{TARGET_SCHEMA}.{SPATIAL_TARGET}", "table")
            assert_spatial_item(target)
            _, transferred = preview_rows(client, build_item_locator(engine_id, target))
            transfer = assert_spatial_rows(transferred, "transfer", expected_by_owner["transfer"])
            if positive_int(execution.get("records_written"), "spatial records_written") != 5:
                raise SuiteError("spatial Transfer must write exactly five rows")
            evidence.append({"algorithm": algorithm, "owners": {"manager": manager, "develop": develop, "service": service, "transfer": transfer}, "independent_outlet_fields": index == 0})
            if index == 0:
                for policy_id in policy_ids:
                    path = f"/api/v1/security/protection-policies/{policy_id}"
                    current_policy = _object(client.request("GET", path, (200,)).payload, "field Policy version")
                    client.request("DELETE", path, (200,), {"version": current_policy["version"], "rationale": "Online field case finished"})
    except BaseException as error:
        scenario_error = error
    try:
        restore_algorithm_state(client, baseline_id, original, policy_ids, service_id, task_ids, enrollment_id, timeout, baseline_version)
    except BaseException as error:
        if scenario_error:
            raise SuiteError(f"spatial scenario failed: {scenario_error}; {error}") from error
        raise
    if scenario_error:
        raise scenario_error
    return {"source_table": f"{TARGET_SCHEMA}.{SPATIAL_SOURCE}", "enrollment_initialized": initialized,
            "cases": evidence, "baseline_restored": True, "active_policy_residuals": 0,
            "temporary_resource_residuals": 0}


def postgres_target_fixture(action: str, target: str, deadline: float) -> tuple[dict[str, object], dict[str, object]] | None:
    repository = Path(__file__).resolve().parents[2]
    SUPPORT.require_hosted_security_lifecycle(repository)
    timeout = 30 if action.endswith("-clean") else min(30, deadline - time.monotonic())
    if timeout <= 0:
        raise SuiteError("PostgreSQL query physical proof exceeded its budget")
    try:
        result = subprocess.run(["bash", "business/scripts/online-security-owner-fixture.sh", action],
            cwd=repository, capture_output=True, text=True, timeout=timeout,
            env=dict(os.environ, ADDP_SECURITY_QUERY_TARGET=target))
        if result.returncode:
            raise ValueError()
        if action.endswith(("-prepare", "-clean")):
            return None
        target_state, source_state = [json.loads(line) for line in result.stdout.splitlines()]
        if (set(target_state) != {"oid", "rows"} or set(source_state) != {"left", "right"}
                or any(not isinstance(value, str) or re.fullmatch(r"[0-9a-f]{32}", value) is None
                       for value in source_state.values())):
            raise ValueError()
        return target_state, source_state
    except (ValueError, TypeError, subprocess.TimeoutExpired):
        raise SuiteError("PostgreSQL query fixture action failed: " + action) from None


def postgres_join_payload(left: str, right: str, parent: str, target: str, case: str) -> dict[str, object]:
    expression = "r.value_a" if case == "written" else "pg_catalog.lower(r.value_a)"
    query = (f"SELECT l.id AS row_id, l.value_a AS left_secret, {expression} AS right_secret "
             f"FROM {TARGET_SCHEMA}.{SPATIAL_SOURCE} l JOIN {TARGET_SCHEMA}.{SPATIAL_TARGET} r ON l.id=r.id "
             "WHERE l.id<=3 ORDER BY 3,l.id LIMIT 2 OFFSET 1")
    payload = transfer_payload(target + "_" + case, left, parent, target)
    payload["batch_size"] = payload["config"]["batch_size"] = 1
    payload["config"]["source"]["query"] = {"language": "sql", "statement": query, "inputs": [
        {"name": "left", "locator": left}, {"name": "right", "locator": right}]}
    payload["config"]["transforms"] = [{"type": "field_mapping", "version": "v1", "mode": "project", "fields": [
        {"source": name, "target": name, "target_type": "bigint" if name == "row_id" else "string",
         "nullable": name != "row_id"} for name in ("row_id", "left_secret", "right_secret")]}]
    return payload


def verify_postgres_join_execution(client: GatewayClient, execution: Mapping[str, object],
                                   task_id: int, principal_id: int, success: bool) -> dict[str, object]:
    execution_id = execution.get("execution_id")
    try:
        if str(uuid.UUID(execution_id)) != execution_id or uuid.UUID(execution_id).int == 0:
            raise ValueError()
    except (ValueError, TypeError, AttributeError):
        raise SuiteError("PostgreSQL JOIN requires an actual execution UUID") from None
    rows = 2 if success else 0
    if (execution.get("status") != ("success" if success else "failed")
            or positive_int(execution.get("task_id"), "JOIN task") != task_id
            or positive_int(execution.get("trigger_by"), "JOIN initiator") != principal_id
            or nonnegative_int(execution.get("records_read"), "JOIN read rows") != rows
            or nonnegative_int(execution.get("records_written"), "JOIN written rows") != rows):
        raise SuiteError("PostgreSQL JOIN execution identity, status or row counts differ")
    page = _object(client.request("GET", f"/api/v1/transfer/executions/{execution_id}/events", (200,)).payload,
                   "PostgreSQL JOIN Worker events")
    events = [_object(item, "JOIN Worker event") for item in _array(page.get("items"), "JOIN Worker events")]
    if (page.get("has_more") is not False or len(events) < 2 or events[0].get("kind") != "started"
            or events[-1].get("kind") != ("completed" if success else "failed")
            or any(event.get("execution_id") != execution_id or event.get("attempt") != 1 for event in events)
            or (not success and len(events) != 2)):
        raise SuiteError("PostgreSQL JOIN Worker must start and finish the same first attempt")
    proof = {"execution_id": execution_id, "task_id": task_id, "worker_attempt": 1,
             "records_read": rows, "records_written": rows}
    if not success:
        if nonnegative_int(execution.get("bytes_written"), "JOIN written bytes") != 0:
            raise SuiteError("denied PostgreSQL JOIN wrote bytes")
        return {**proof, **validate_transfer_protection_refusal(execution, "preparation",
                "data_protection_required", "protection_computed_output_unsupported")}
    metadata = _object(execution.get("metadata"), "JOIN execution metadata")
    if metadata.get("initial_authorization") is not None:
        raise SuiteError("prepared PostgreSQL JOIN target unexpectedly entered initial authorization")
    facts = _object(metadata.get("lineage_facts"), "JOIN lineage")
    operations = _array(facts.get("operations"), "JOIN lineage operations")
    if (facts.get("runtime_execution_id") != execution_id or len(operations) != 1
            or operations[0].get("field_lineage_status") != "complete"):
        raise SuiteError("PostgreSQL JOIN lineage is incomplete")
    actual = [tuple(mapping.get(key) for key in ("input_port", "source_field", "target_field", "transformation"))
              for mapping in _array(operations[0].get("field_mappings"), "JOIN field mappings")
              if mapping.get("target_field") in {"left_secret", "right_secret"}]
    if len(actual) != 2 or set(actual) != {("left", "value_a", "left_secret", "derived"), ("right", "value_a", "right_secret", "derived")}:
        raise SuiteError("PostgreSQL JOIN lost independent protected field lineage")
    return {**proof, "protected_lineage_verified": True}


def exercise_postgres_transfer_join(client: GatewayClient, engine_id: int, run_id: str,
                                    principal_id: int, deadline: float) -> dict[str, object]:
    suffix = hashlib.sha256(run_id.encode()).hexdigest()[:24]
    written, absent = (f"p145_join_{suffix}_{name}" for name in ("written", "absent"))
    tasks: list[int] = []
    cases = {}
    initial, source = postgres_target_fixture("join-target-proof", written, deadline)
    missing, other_source = postgres_target_fixture("join-target-proof", absent, deadline)
    if initial != {"oid": None, "rows": None} or missing != initial or other_source != source:
        raise SuiteError("PostgreSQL JOIN needs two absent targets and stable sources")
    left, right = (find_item(client, engine_id, f"{TARGET_SCHEMA}.{name}", "table")
                   for name in (SPATIAL_SOURCE, SPATIAL_TARGET))
    enrollment_id, initialized = ensure_enrollment(client, engine_id, f"{TARGET_SCHEMA}.{SPATIAL_TARGET}",
                                                  build_item_locator(engine_id, right))
    if not initialized:
        raise SuiteError("PostgreSQL JOIN requires a fresh right-source Enrollment")
    path = "/api/v1/security/protection-enrollments/" + enrollment_id
    while time.monotonic() < deadline:
        enrollment = _object(client.request("GET", path, (200,)).payload, "JOIN Enrollment")
        if enrollment.get("latest_source_snapshot_hash"):
            break
        time.sleep(1)
    else:
        raise SuiteError("PostgreSQL JOIN right source has no Meta snapshot")
    phones = [entry for entry in definition_array(client, "/api/v1/security/sensitive-data-types") if entry.get("code") == "phone"]
    if len(phones) != 1:
        raise SuiteError("PostgreSQL JOIN needs one phone type")
    phone = phones[0]
    assessment = _object(client.request("POST", "/api/v1/security/assessments", (201,), {
        "enrollment_id": enrollment_id, "enrollment_version": enrollment["version"], "component_key": "value_a",
        "sensitive_data_type_id": phone["id"], "security_grade_id": phone["default_security_grade_id"],
        "rationale": written + " right source",
    }).payload, "JOIN right-source Assessment")
    wait_for_algorithm_projections(client, enrollment_id, deadline)
    projection = role_projection(client, enrollment_id, "transfer")
    policy_path = "/api/v1/security/protection-policies"
    rationale = written + " constant export"
    policy = None
    try:
        policy = _object(client.request("POST", policy_path, (201,), {
            "assessment_id": assessment["id"], "consumer_owner": "transfer", "action": "export",
            "effect": "mask", "algorithm": CONSTANT_ALGORITHM, "parameters": {"value": "[hidden]"},
            "invalid_value_effect": "suppress", "rationale": rationale,
        }).payload, "JOIN right-source Policy")
        wait_role_projection(client, enrollment_id, projection, deadline, "transfer")
        postgres_target_fixture("join-target-prepare", written, deadline)
        for case, name in (("written", written), ("existing", written), ("missing", absent)):
            payload = postgres_join_payload(build_item_locator(engine_id, left), build_item_locator(engine_id, right),
                                            build_schema_locator(engine_id, right), name, case)
            success = case == "written"
            task_id, execution = create_and_run_task(client, payload, deadline, tasks,
                expected_status="success" if success else "failed")
            cases[case] = verify_postgres_join_execution(client, execution, task_id, principal_id, success)
            physical, current_source = postgres_target_fixture("join-target-proof", name, deadline)
            if current_source != source:
                raise SuiteError("PostgreSQL JOIN changed a source value")
            if success:
                positive_int(physical["oid"], "JOIN target oid")
                if physical["rows"] != [[1, "138****5678", "[hidden]"], [3, None, "[hidden]"]]:
                    raise SuiteError("PostgreSQL JOIN physical values or source-order pagination differ")
                written_state = physical
            elif physical != (written_state if case == "existing" else {"oid": None, "rows": None}):
                raise SuiteError("denied PostgreSQL JOIN mutated its physical target")
        if len({proof["execution_id"] for proof in cases.values()}) != 3:
            raise SuiteError("PostgreSQL JOIN reused an execution UUID")
    finally:
        try:
            cleanup_tasks(client, tasks)
            residuals = []
            for name in (written, absent):
                try:
                    postgres_target_fixture("join-target-clean", name, deadline)
                    physical, _ = postgres_target_fixture("join-target-proof", name, time.monotonic() + 30)
                    if physical != {"oid": None, "rows": None}:
                        residuals.append(name)
                except SuiteError:
                    residuals.append(name)
            if residuals:
                raise SuiteError("PostgreSQL JOIN could not verify cleanup of " + ", ".join(residuals))
        finally:
            candidates = [entry for entry in list_pages(client, policy_path) if entry.get("assessment_id") == assessment["id"]
                          and entry.get("consumer_owner") == "transfer" and entry.get("action") == "export"]
            if candidates:
                if len(candidates) != 1 or (policy is not None and candidates[0].get("id") != policy.get("id")):
                    raise SuiteError("PostgreSQL JOIN Policy ownership changed")
                current_path = policy_path + "/" + str(candidates[0]["id"])
                current = _object(client.request("GET", current_path, (200,)).payload, "JOIN Policy cleanup")
                if (current.get("state") != "active" or _object(current.get("current"), "JOIN Policy revision").get("rationale") != rationale
                        or (policy is not None and current.get("version") != policy.get("version"))):
                    raise SuiteError("PostgreSQL JOIN Policy changed outside the run")
                before = role_projection(client, enrollment_id, "transfer")
                revoked = _object(client.request("DELETE", current_path, (200,), {
                    "version": current["version"], "rationale": written + " cleanup"}).payload, "revoked JOIN Policy")
                if revoked.get("state") != "revoked":
                    raise SuiteError("PostgreSQL JOIN Policy still active")
                wait_role_projection(client, enrollment_id, before, time.monotonic() + 30, "transfer")
            elif policy is not None:
                raise SuiteError("PostgreSQL JOIN Policy disappeared before cleanup")
    return {"cases": cases, "original_order_and_protected_rows_verified": True,
            "existing_target_unchanged": True, "missing_target_absent": True, "sources_unchanged": True,
            "deleted_tasks": len(tasks), "active_policy_residuals": 0, "target_residuals": 0}


def postgres_grouped_sql() -> str:
    return (f"SELECT p.id AS bucket,p.value_a AS contact,count(*) AS n "
            f"FROM {TARGET_SCHEMA}.{SPATIAL_SOURCE} p GROUP BY p.id,p.value_a ORDER BY p.id")


def assert_postgres_grouped_rows(rows: list[object], ids: list[int], phase: str) -> dict[str, object]:
    expected = {
        "default": ["138****5678", None, None, None, None],
        "policy_default": ["1*********8", "张***c", "a*c", None, None],
        "selected": ["***********", "*****", "***", None, None],
    }[phase]
    if len(rows) != len(ids):
        raise SuiteError("PostgreSQL grouped output lost or collapsed source groups")
    for item, key in zip(rows, ids):
        row = _object(item, "PostgreSQL grouped row")
        wanted = expected[key - 1]
        allowed = [{"bucket", "contact", "n"}] + ([{"bucket", "n"}] if wanted is None else [])
        if (set(row) not in allowed or normalize_id(row.get("bucket")) != str(key)
                or normalize_id(row.get("n")) != "1" or row.get("contact") != wanted):
            raise SuiteError("PostgreSQL grouped values, order, count or output fields differ from fixture")
    return {"rows": len(rows), "phase": phase, "source_groups_preserved": True,
            "protected_values_verified": True, "null_and_empty_verified": True}


def postgres_grouped_transfer_payload(name: str, locator: str, parent: str, target: str,
                                      choices: list[dict[str, object]]) -> dict[str, object]:
    payload = transfer_payload(name, locator, parent, target)
    payload["batch_size"] = payload["config"]["batch_size"] = 2
    payload["config"]["source"].update(query={"language": "sql", "statement": postgres_grouped_sql()},
                                        protection_choices=choices)
    payload["config"]["transforms"] = [{"type": "field_mapping", "version": "v1", "mode": "project", "fields": [
        {"source": name, "target": name, "target_type": "string" if name == "contact" else "bigint",
         "nullable": name == "contact"} for name in ("bucket", "contact", "n")]}]
    return payload


def postgres_grouped_develop(client: GatewayClient, engine_id: int, locator: str, deadline: float,
                            phase: str, choices: list[dict[str, object]]) -> dict[str, object]:
    execution = develop_execution(client, engine_id, locator, deadline, postgres_grouped_sql(), "sql", choices=choices)
    identifier = execution.get("execution_id")
    if not isinstance(identifier, str) or str(uuid.UUID(identifier)) != identifier or uuid.UUID(identifier).int == 0:
        raise SuiteError("PostgreSQL grouped Develop requires an actual UUID")
    path = "/api/v1/develop/executions/" + identifier
    # Execution observations persist default protection; the workbench result is a separate delivery.
    history_phase = "policy_default" if choices else phase
    try:
        if execution.get("status") != "success":
            raise SuiteError("positive control did not succeed")
        result = _object(_object(execution.get("metadata"), "grouped metadata").get("result"), "grouped history result")
        if result.get("columns") != ["bucket", "contact", "n"]:
            raise SuiteError("history changed output columns")
        assert_postgres_grouped_rows(_array(_object(result.get("summary"), "grouped summary").get("preview_rows"),
                                          "grouped history preview"), [1, 2, 3, 4, 5], history_phase)
    except SuiteError as error:
        raise SuiteError(f"PostgreSQL grouped Develop {phase} default history {identifier}: {error}") from error
    try:
        response = client.request("GET", path + "/result", (200,))
        export_no_store(response)
        current = _object(response.payload, "grouped live result")
        if current.get("execution_id") != identifier or current.get("status") != "success":
            raise SuiteError("live execution identity or status differs")
        live = _object(_object(current.get("metadata"), "grouped live metadata").get("result"), "grouped live result")
        if live.get("columns") != ["bucket", "contact", "n"]:
            raise SuiteError("live result changed output columns")
        proof = assert_postgres_grouped_rows(_array(_object(live.get("summary"), "live summary").get("preview_rows"),
                                                   "grouped live rows"), [1, 2, 3, 4, 5], phase)
    except SuiteError as error:
        raise SuiteError(f"PostgreSQL grouped Develop {phase} live delivery {identifier}: {error}") from error
    history = _object(client.request("GET", path, (200,)).payload, "grouped repeated history")
    if (history.get("execution_id") != identifier or history.get("status") != "success"
            or _object(history.get("metadata"), "history metadata").get("result") != result):
        raise SuiteError(f"PostgreSQL grouped Develop {phase} repeated default history {identifier} changed")
    return {**proof, "execution_id": identifier, "history_matches": True, "history_phase": history_phase,
            "history_default_verified": True, "live_result_verified": True, "live_no_store": True}


def postgres_grouped_service_pages(client: GatewayClient, path: str, phase: str) -> tuple[dict[str, object], str]:
    cursor = ""
    first_cursor = ""
    version = None
    pages = []
    for ids in ([1, 2, 3], [4, 5]):
        request = {"select": ["bucket", "contact", "n"], "order_by": [{"field": "bucket", "direction": "asc"}],
                   "page": {"limit": 3, **({"cursor": cursor} if cursor else {})}, "format": "json"}
        response = client.request("POST", path, (200,), request)
        export_no_store(response)
        if response.content_type.split(";", 1)[0] != "application/json":
            raise SuiteError("PostgreSQL grouped JSON content type differs")
        data = _object(response.payload, "grouped Service page")
        rows = _array(data.get("data"), "grouped Service rows")
        proof = assert_postgres_grouped_rows(rows, ids, phase)
        page = _object(data.get("page"), "grouped pagination")
        more = ids[-1] != 5
        next_cursor = page.get("next_cursor", "")
        current_version = data.get("service_version")
        if (not isinstance(current_version, str) or not current_version or
                (version is not None and current_version != version) or page.get("has_more") is not more
                or not isinstance(next_cursor, str) or bool(next_cursor) != more or (more and next_cursor == cursor)):
            raise SuiteError("PostgreSQL grouped pagination or version changed")
        csv_response = client.request("POST", path, (200,), dict(request, format="csv"), raw_response=True)
        export_no_store(csv_response)
        if (csv_response.content_type.split(";", 1)[0] != "text/csv" or not isinstance(csv_response.payload, bytes)
                or csv_response.pagination_versions != (current_version,) or csv_response.pagination_has_more != (str(more).lower(),)):
            raise SuiteError("PostgreSQL grouped CSV protocol differs from JSON")
        reader = csv.DictReader(io.StringIO(csv_response.payload.decode("utf-8-sig")))
        expected = [{key: "" if row.get(key) is None else str(row[key]) for key in request["select"]} for row in rows]
        if reader.fieldnames != request["select"] or list(reader) != expected:
            raise SuiteError("PostgreSQL grouped CSV cells differ from JSON")
        pages.append({**proof, "csv_sha256": hashlib.sha256(csv_response.payload).hexdigest(),
                      "has_more": more, "json_csv_no_store": True, "csv_headers_match": True})
        version = current_version
        if more:
            first_cursor = next_cursor
        cursor = next_cursor
    return {"pages": pages, "service_version": version, "rows": 5}, first_cursor


def verify_postgres_grouped_transfer(client: GatewayClient, execution: Mapping[str, object],
                                     task_id: int, principal_id: int) -> dict[str, object]:
    identifier = execution.get("execution_id")
    if (not isinstance(identifier, str) or str(uuid.UUID(identifier)) != identifier or uuid.UUID(identifier).int == 0
            or execution.get("status") != "success" or execution.get("task_id") != task_id
            or positive_int(execution.get("trigger_by"), "grouped initiator") != principal_id
            or execution.get("trigger_type") != "manual"
            or execution.get("records_read") != 5 or execution.get("records_written") != 5):
        raise SuiteError("PostgreSQL grouped Transfer identity, status or counts differ")
    page = _object(client.request("GET", "/api/v1/transfer/executions/" + identifier + "/events", (200,)).payload,
                   "grouped Worker events")
    events = [_object(event, "grouped Worker event") for event in _array(page.get("items"), "grouped events")]
    if (page.get("has_more") is not False or len(events) < 2 or events[0].get("kind") != "started"
            or events[-1].get("kind") != "completed"
            or any(event.get("execution_id") != identifier or event.get("attempt") != 1 for event in events)):
        raise SuiteError("PostgreSQL grouped Worker must start and complete the same first attempt")
    return {"execution_id": identifier, "task_id": task_id, "records_read": 5, "records_written": 5,
            "worker_attempt": 1}


def exercise_postgres_grouped_outputs(client: GatewayClient, engine_id: int, run_id: str,
                                     identity: Mapping[str, object], deadline: float) -> dict[str, object]:
    source = find_item(client, engine_id, f"{TARGET_SCHEMA}.{SPATIAL_SOURCE}", "table")
    locator, parent = build_item_locator(engine_id, source), build_schema_locator(engine_id, source)
    enrollment = current_enrollment(client, engine_id, f"{TARGET_SCHEMA}.{SPATIAL_SOURCE}")
    if enrollment is None or enrollment.get("state") != "active":
        raise SuiteError("PostgreSQL grouped source requires its existing active Enrollment")
    enrollment_id = str(enrollment["id"])
    assessments = [item for item in list_pages(client, "/api/v1/security/assessments?" +
        urllib.parse.urlencode({"enrollment_id": enrollment_id})) if item.get("component_key") == "value_a"]
    if len(assessments) != 1 or assessments[0].get("current", {}).get("conclusion") != "sensitive":
        raise SuiteError("PostgreSQL grouped source requires one formal value_a Assessment")
    roles = service_subject_roles(client, identity)
    baselines = definition_array(client, "/api/v1/security/protection-baselines")
    suffix = hashlib.sha256(run_id.encode()).hexdigest()[:24]
    targets = {phase: f"p145_group_{suffix}_{phase}" for phase in ("default", "selected")}
    source_proof = None
    for target in targets.values():
        physical, original = postgres_target_fixture("group-target-proof", target, deadline)
        if physical != {"oid": None, "rows": None} or (source_proof is not None and source_proof != original):
            raise SuiteError("PostgreSQL grouped targets must be absent and sources stable")
        source_proof = original
    tasks: list[int] = []
    policies: dict[str, dict[str, object]] = {}
    service_id = None
    failure = None
    cleanup_errors = []
    result = {}
    try:
        for target in targets.values():
            postgres_target_fixture("group-target-prepare", target, deadline)
        name = "online-pg-group-" + suffix
        contract = client.request("POST", "/api/v1/service/sql/output-contract", (200,), {
            "engine_id": engine_id, "sql": postgres_grouped_sql(), "parameters": {}}).payload
        body = service_payload(name, engine_id, locator, ["bucket", "contact", "n"])
        body.update(config_type="sql", sql_query=postgres_grouped_sql(), named_parameters=[], output_contract=contract)
        body["data_config"] = {"stable_key": ["bucket"], "default_fields": ["bucket", "contact", "n"],
                               "filterable_fields": [], "protection_choices": []}
        body["protocols"]["rest_api"]["formats"] = ["json", "csv"]
        created = _object(client.request("POST", "/api/v1/service/query", (201,), body).payload, "grouped SQL Service")
        service_id = positive_int(created.get("id"), "grouped Service ID")
        service_path = "/api/v1/service/query/" + str(service_id)
        query_path = "/api/query/" + name + "/query"
        initial_definition = client.request("GET", service_path, (200,)).payload
        if (created.get("public_access") is not False or created.get("status") != "active"
                or initial_definition.get("sql_query") != postgres_grouped_sql()):
            raise SuiteError("PostgreSQL grouped Service changed private SQL identity")
        default_develop = postgres_grouped_develop(client, engine_id, locator, deadline, "default", [])
        default_service, _ = postgres_grouped_service_pages(client, query_path, "default")
        default_body = postgres_grouped_transfer_payload(name + "-default", locator, parent, targets["default"], [])
        default_task, default_execution = create_and_run_task(client, default_body, deadline, tasks)
        def physical_target(target: str, phase: str) -> dict[str, object]:
            physical, current_source = postgres_target_fixture("group-target-proof", target, deadline)
            if current_source != source_proof:
                raise SuiteError("PostgreSQL grouped query changed source data")
            positive_int(physical.get("oid"), "grouped physical target")
            values = _array(physical.get("rows"), "grouped physical rows")
            if any(not isinstance(row, list) or len(row) != 3 for row in values):
                raise SuiteError("PostgreSQL grouped physical column shape differs")
            assert_postgres_grouped_rows([dict(zip(("bucket", "contact", "n"), row)) for row in values], [1, 2, 3, 4, 5], phase)
            return physical
        physical_target(targets["default"], "default")
        default_transfer = verify_postgres_grouped_transfer(client, default_execution, default_task, int(identity["principal_id"]))
        choices = {}
        for owner in ("develop", "service", "transfer"):
            before = role_projection(client, enrollment_id, owner)
            policy = create_role_policy(client, str(assessments[0]["id"]), roles["role_keys"], owner)
            policies[owner] = policy
            wait_role_projection(client, enrollment_id, before, deadline, owner)
            choices[owner] = owner_role_choice(client, locator, source, policy, owner, engine_id,
                service_sql=postgres_grouped_sql() if owner == "service" else None, component="value_a")
        policy_default = postgres_grouped_develop(client, engine_id, locator, deadline, "policy_default", [])
        selected_develop = postgres_grouped_develop(client, engine_id, locator, deadline, "selected", [choices["develop"]])
        publish_protection_change(client, service_path, {"version": initial_definition["version"],
            "data_config": {"protection_choices": [choices["service"]]}})
        selected_definition = client.request("GET", service_path, (200,)).payload
        if selected_definition["data_config"].get("protection_choices") != [choices["service"]]:
            raise SuiteError("PostgreSQL grouped Service did not save its source selection")
        selected_service, cursor = postgres_grouped_service_pages(client, query_path, "selected")
        selected_body = postgres_grouped_transfer_payload(name + "-selected", locator, parent, targets["selected"], [choices["transfer"]])
        selected_task, selected_execution = create_and_run_task(client, selected_body, deadline, tasks)
        selected_transfer = verify_postgres_grouped_transfer(client, selected_execution, selected_task, int(identity["principal_id"]))
        selected_physical = physical_target(targets["selected"], "selected")
        task_path = "/api/v1/transfer/task-definitions/" + str(selected_task)
        saved_task = client.request("GET", task_path, (200,)).payload
        if saved_task["config"]["source"].get("protection_choices") != [choices["transfer"]]:
            raise SuiteError("PostgreSQL grouped task did not save its source selection")
        history = transfer_role_execution_ids(client, task_path)
        if history != [selected_execution["execution_id"]] or selected_execution.get("records_written") != 5 or selected_execution.get("records_read") != 5:
            raise SuiteError("PostgreSQL grouped selected task history or counts differ")
        for owner, policy in policies.items():
            before = role_projection(client, enrollment_id, owner)
            client.request("DELETE", "/api/v1/security/protection-policies/" + str(policy["id"]), (200,),
                {"version": policy["version"], "rationale": "Revoke grouped role option; preserve saved selection"})
            wait_role_projection(client, enrollment_id, before, deadline, owner)
        denied = develop_execution(client, engine_id, locator, deadline, postgres_grouped_sql(), "sql", choices=[choices["develop"]])
        refusal = validate_develop_protection_refusal(denied, "preparation", "protection_role_choice_unavailable")
        again = client.request("GET", "/api/v1/develop/executions/" + denied["execution_id"], (200,)).payload
        validate_develop_protection_refusal(again, "preparation", "protection_role_choice_unavailable")
        if again.get("execution_id") != denied["execution_id"]:
            raise SuiteError("PostgreSQL grouped refusal history changed execution identity")
        service_denials = {}
        for format_name in ("json", "csv"):
            for label, old in (("new", ""), ("old_cursor", cursor)):
                request = {"select": ["bucket", "contact", "n"], "order_by": [{"field": "bucket", "direction": "asc"}],
                           "page": {"limit": 3, **({"cursor": old} if old else {})}, "format": format_name}
                service_denials[format_name + "_" + label] = assert_service_role_refusal(client.request("POST", query_path, (409,), request))
        task_denial = exact_role_conflict(client.request("POST", task_path + "/start", (409,)), "transfer_protection_choice_invalid")
        if (client.request("GET", service_path, (200,)).payload != selected_definition
                or client.request("GET", task_path, (200,)).payload != saved_task
                or transfer_role_execution_ids(client, task_path) != history
                or physical_target(targets["selected"], "selected") != selected_physical):
            raise SuiteError("PostgreSQL grouped refusal mutated definitions, execution history or target")
        recovered_develop = postgres_grouped_develop(client, engine_id, locator, deadline, "default", [])
        publish_protection_change(client, service_path, {"version": selected_definition["version"], "data_config": {"protection_choices": []}})
        recovered_service, _ = postgres_grouped_service_pages(client, query_path, "default")
        if [page["csv_sha256"] for page in recovered_service["pages"]] != [page["csv_sha256"] for page in default_service["pages"]]:
            raise SuiteError("PostgreSQL grouped default recovery CSV bytes changed")
        cleared_config = copy.deepcopy(saved_task["config"])
        cleared_config["source"]["protection_choices"] = []
        cleared = client.request("PUT", task_path, (200,), {"config": cleared_config}).payload
        if cleared["config"]["source"].get("protection_choices") != []:
            raise SuiteError("PostgreSQL grouped recovery did not explicitly clear task selection")
        recovered_transfer = transfer_role_execution(client, task_path, selected_task, str(identity["principal_id"]), deadline)
        recovered_execution = client.request("GET", "/api/v1/transfer/executions/" + recovered_transfer["execution_id"], (200,)).payload
        recovered_transfer = verify_postgres_grouped_transfer(client, recovered_execution, selected_task, int(identity["principal_id"]))
        physical_target(targets["selected"], "default")
        current_roles = service_subject_roles(client, identity)
        if current_roles != roles or definition_array(client, "/api/v1/security/protection-baselines") != baselines:
            raise SuiteError("PostgreSQL grouped role options changed roles, authority or default Baseline")
        execution_ids = [default_develop["execution_id"], policy_default["execution_id"], selected_develop["execution_id"],
            denied["execution_id"], recovered_develop["execution_id"], default_execution["execution_id"],
            selected_execution["execution_id"], recovered_transfer["execution_id"]]
        if len(set(execution_ids)) != 8 or any(uuid.UUID(value).int == 0 for value in execution_ids):
            raise SuiteError("PostgreSQL grouped lifecycle reused execution UUIDs")
        result = {"default": {"develop": default_develop, "service": default_service, "transfer": default_transfer},
            "policy_default": policy_default, "selected": {"develop": selected_develop, "service": selected_service,
                "transfer": selected_transfer},
            "refusals": {"develop": {**refusal, "execution_id": denied["execution_id"], "history_result_absent": True},
                         "service": service_denials, "transfer": task_denial},
            "recovery": {"develop": recovered_develop, "service": recovered_service, "transfer": recovered_transfer},
            "sources_unchanged": True, "no_execution_or_target_write_after_refusal": True,
            "roles_and_baselines_unchanged": True, "default_csv_restored_exactly": True}
    except BaseException as error:
        failure = error
    try:
        cleanup_tasks(client, tasks)
    except BaseException as error:
        cleanup_errors.append(str(error))
    try:
        cleanup_service(client, service_id)
    except BaseException as error:
        cleanup_errors.append(str(error))
    for owner, policy in policies.items():
        try:
            path = "/api/v1/security/protection-policies/" + str(policy["id"])
            current = _object(client.request("GET", path, (200,)).payload, "grouped Policy cleanup")
            if current.get("state") == "active":
                before = role_projection(client, enrollment_id, owner)
                client.request("DELETE", path, (200,), {"version": current["version"], "rationale": "Grouped acceptance cleanup"})
                wait_role_projection(client, enrollment_id, before, time.monotonic() + 30, owner)
            elif current.get("state") != "revoked":
                raise SuiteError("PostgreSQL grouped Policy cleanup state differs")
        except BaseException as error:
            cleanup_errors.append(str(error))
    for target in targets.values():
        try:
            postgres_target_fixture("group-target-clean", target, time.monotonic() + 30)
            physical, current_source = postgres_target_fixture("group-target-proof", target, time.monotonic() + 30)
            if physical != {"oid": None, "rows": None} or current_source != source_proof:
                raise SuiteError("PostgreSQL grouped cleanup left a target or changed a source")
        except BaseException as error:
            cleanup_errors.append(str(error))
    if cleanup_errors:
        raise SuiteError((f"grouped scenario failed: {failure}; " if failure else "") + "grouped cleanup failed: " + "; ".join(cleanup_errors)) from failure
    if failure is not None:
        raise failure
    return {**result, "created_resources": 1 + len(tasks), "deleted_resources": 1 + len(tasks),
            "active_policy_residuals": 0, "target_residuals": 0, "residual_resources": 0}


def assert_mongodb_rows(rows: list[dict[str, object]], owner: str,
                        expected: Mapping[str, object]) -> dict[str, object]:
    """Validate nested values and sparse objects against independent fixture facts."""
    if len(rows) != 7 or {row.get("_id") for row in rows} != set("1234567"):
        raise SuiteError(owner + " must retain all seven MongoDB Persons exactly once")
    for row in rows:
        key = str(row["_id"])
        if MONGODB_FIELD in row or "userInfo__phone" in row:
            raise SuiteError(owner + " exposed a second flattened MongoDB phone representation")
        if row.get("displayName") != "person-" + key:
            raise SuiteError(owner + " changed the unprotected MongoDB displayName")
        if key == "7":
            if "userInfo" in row:
                raise SuiteError(owner + " synthesized the missing MongoDB parent object")
            continue
        info = _object(row.get("userInfo"), owner + " userInfo")
        if info.get("nickName") != "nickname-" + key:
            raise SuiteError(owner + " changed the sibling MongoDB nickName")
        value = expected.get(key)
        if key in SOURCE_VALUES and SOURCE_VALUES[key] is None:
            if "phone" not in info or info["phone"] is not None:
                raise SuiteError(owner + " did not preserve the null MongoDB phone at row " + key)
        elif value is None:
            if "phone" in info:
                raise SuiteError(owner + " retained a suppressed or missing MongoDB phone at row " + key)
        elif info.get("phone") != value:
            raise SuiteError(owner + " MongoDB nested phone differs from its independent expected value")
    return {"rows": 7, "nested_field_verified": True, "sparse_objects_verified": True,
            "null_values_preserved": True, "sibling_attributes_preserved": True}


MONGODB_FIND_QUERY = '{"find":"Persons","filter":{}}'
MONGODB_COUNT_QUERY = '{"count":"Persons","query":{}}'
MONGODB_DERIVED_QUERY = '{"aggregate":"Persons","pipeline":[{"$project":{"_id":1,"phone":{"$concat":["$userInfo.phone",""]}}}]}'


def verify_unprotected_mongodb_derived_query(client: GatewayClient, engine_id: int,
                                            locator: str, deadline: float) -> dict[str, object]:
    rows = develop_rows(client, engine_id, locator, deadline, MONGODB_DERIVED_QUERY, "mql")
    expected = [{"_id": key, "phone": SOURCE_VALUES.get(key)} for key in "1234567"]
    if sorted(rows, key=lambda row: str(row.get("_id"))) != expected:
        raise SuiteError("unprotected MongoDB derived query differs from fixture source values")
    return {"rows": 7, "source_values_verified": True}


def validate_develop_protection_refusal(execution: Mapping[str, object], stage: str, reason: str) -> dict[str, object]:
    metadata = _object(execution.get("metadata") or {}, "denied Develop metadata")
    details = _object(execution.get("error_details"), "Develop protection diagnostics")
    diagnostic = _object(details.get("diagnostic"), "Develop protection diagnostic")
    expected = {"schema_version": "addp.execution-failure/v3", "stage": stage, "reason": reason}
    if (execution.get("status") != "failed" or "result" in metadata
            or details.get("code") != "develop.query.protection_required"
            or set(details) - {"category", "code", "diagnostic"} or diagnostic != expected):
        raise SuiteError("Develop protection refusal must have the precise safe diagnostic and no result")
    return {"diagnostic_code": "develop.query.protection_required", "diagnostic_stage": stage,
            "diagnostic_reason": reason, "denied_result_absent": True}


def validate_transfer_protection_refusal(execution: Mapping[str, object], stage: str, code: str, reason: str) -> dict[str, object]:
    details = _object(execution.get("error_details"), "Transfer protection diagnostics")
    expected = {"schema_version": "addp.execution-failure/v3", "stage": stage, "reason": reason}
    if (execution.get("status") != "failed" or details.get("code") != code
            or set(details) - {"category", "code", "diagnostic"} or details.get("diagnostic") != expected):
        raise SuiteError("Transfer protection refusal must have the precise safe diagnostic")
    return {"diagnostic_code": code, "diagnostic_stage": stage, "diagnostic_reason": reason}


def validate_manager_protection_refusal(response: SUPPORT.Response) -> None:
    payload = _object(response.payload, "Manager protection refusal")
    if (response.status != 403 or set(payload) != {"error", "error_code"}
            or payload.get("error_code") != "security_protection_required"
            or not isinstance(payload.get("error"), str) or not payload["error"].strip()):
        raise SuiteError("Manager refusal must preserve its safe localized 403 contract")


def validate_service_protection_refusal(response: SUPPORT.Response, reason: str) -> None:
    # Independent fixed expectations for the existing controlled causes. The
    # fixture supplies the cause; response text is never used to infer one.
    expected = {
        "protection_not_ready": "数据保护配置尚未就绪，本次查询已被阻止。请等待保护纳管和规则同步完成；持续未就绪时，联系安全管理员检查同步状态。",
        "protection_expired": "该资源的数据保护规则已到期，本次查询已被阻止。请联系安全管理员续期或设为长期有效，规则同步后重新查询。",
        "protection_schema_mismatch": "当前数据结构与保护规则不匹配，本次查询已被阻止。请联系管理员更新元数据并重新确认保护规则，完成同步后重新查询。",
        "protection_computed_output_unsupported": "计算或组合输出引用了受保护字段，暂时无法安全脱敏，本次查询已被阻止。请直接读取受保护字段，由系统执行脱敏；原值授权不能解除此限制。",
        "protection_operation_unsupported": "当前操作暂不支持所需的数据脱敏保护，本次查询已被阻止。请改用支持该保护规则的执行方式，或联系管理员核对当前引擎和操作的保护能力。",
    }.get(reason)
    payload = _object(response.payload, "Service protection refusal")
    if (expected is None or response.status != 403 or set(payload) != {"error", "error_code"}
            or payload.get("error_code") != "data_protection_required" or payload.get("error") != expected):
        raise SuiteError("Service refusal must preserve its safe 403 contract and explain the expected cause and recovery action")


def verify_mongodb_query_boundaries(client: GatewayClient, engine_id: int,
                                   locator: str, deadline: float) -> dict[str, object]:
    rows = develop_rows(client, engine_id, locator, deadline, MONGODB_COUNT_QUERY, "mql")
    if rows != [{"count": 7}]:
        raise SuiteError("MongoDB count must return seven without field values")
    execution = develop_execution(client, engine_id, locator, deadline, MONGODB_DERIVED_QUERY, "mql")
    evidence = validate_develop_protection_refusal(execution, "preparation", "protection_lineage_unverified")
    return {"count": 7, "derived_output_denied": True, "execution_id": execution["execution_id"], "history_result_absent": True, **evidence}


def verify_mongodb_raw_export(client: GatewayClient, locator: str, identity: Mapping[str, object],
                              expected: Mapping[str, object], deadline: float) -> dict[str, object]:
    """Validate the actual Canonical Extended JSONL artifact, never preview substitutes."""
    created = _object(client.request("POST", "/api/v1/manager/exports", (202,), {
        "source_item_locator": locator, "format": "mongodb_extended_jsonl",
        "file_name": "security-mongodb-" + uuid.uuid4().hex,
    }).payload, "MongoDB export session")
    session_id = positive_int(created.get("id"), "export session id")
    execution_id = created.get("transfer_execution_id")
    try:
        if not isinstance(execution_id, str) or str(uuid.UUID(execution_id)) != execution_id:
            raise ValueError("not a canonical UUID")
    except ValueError as error:
        raise SuiteError("MongoDB export requires a canonical Transfer execution UUID") from error
    session_path = f"/api/v1/manager/exports/{session_id}"
    while time.monotonic() < deadline:
        session = _object(client.request("GET", session_path, (200,)).payload, "MongoDB export session")
        if any(session.get(key) != value for key, value in {
            "id": session_id, "source_item_locator": locator, "format": "mongodb_extended_jsonl",
            "transfer_execution_id": execution_id,
        }.items()):
            raise SuiteError("MongoDB export session identity or source changed")
        if session.get("status") == "success":
            break
        if session.get("status") not in {"pending", "running"}:
            raise SuiteError("MongoDB raw record export did not succeed")
        time.sleep(1)
    else:
        raise SuiteError("MongoDB raw record export exceeded its deadline")
    file_path = session_path + "/file"
    if session.get("download_url") != file_path:
        raise SuiteError("MongoDB export download URL must be its authenticated session file path")
    raw = client.request("GET", file_path, (200,), raw_response=True).payload
    if not isinstance(raw, bytes) or not raw:
        raise SuiteError("MongoDB raw record export returned no file bytes")

    def unique_fields(pairs):
        result = {}
        for key, value in pairs:
            if key in result:
                raise ValueError("duplicate JSON field")
            result[key] = value
        return result

    try:
        rows = [json.loads(line, object_pairs_hook=unique_fields) for line in raw.decode("utf-8").splitlines()]
    except (ValueError, UnicodeError) as error:
        # Do not include document values or decoder exception context in reports.
        raise SuiteError("MongoDB export is not unambiguous UTF-8 JSONL") from None
    evidence = assert_mongodb_rows(rows, "transfer raw record export", expected)
    for row in rows:
        keys = {"_id", "displayName", "sourceVersion"} | ({"userInfo"} if row["_id"] != "7" else set())
        if set(row) != keys or row.get("sourceVersion") != {"$numberLong": "9007199254740993"}:
            raise SuiteError("MongoDB export changed unprotected fields or canonical BSON int64")
        if "userInfo" in row:
            expected_keys = {"nickName"} | ({"phone"} if row["_id"] == "4" or expected.get(row["_id"]) is not None else set())
            if set(row["userInfo"]) != expected_keys:
                raise SuiteError("MongoDB export introduced unexpected nested fields")
    execution = _object(client.request("GET", "/api/v1/monitor/executions/by-execution-id/" + execution_id,
                                       (200,)).payload, "MongoDB export Monitor execution")
    if (any(execution.get(key) != value for key, value in {
            "execution_id": execution_id, "module": "transfer", "source": "manager", "status": "success",
        }.items()) or execution.get("source_task_id") is not None
            or str(execution.get("triggered_by")) != str(identity["principal_id"])
            or nonnegative_int(execution.get("records_read"), "MongoDB records read") != 7
            or nonnegative_int(execution.get("records_written"), "MongoDB records written") != 7):
        raise SuiteError("MongoDB export provenance or actual record counts differ from the ordinary user execution")
    return dict(evidence, session_id=session_id, execution_id=execution_id, downloaded_bytes=len(raw),
                canonical_int64_preserved=True, same_user_verified=True, taskless_execution=True,
                manager_source_verified=True, actual_record_counts_verified=True)


def prepare_mongodb_source(client: GatewayClient, engine_id: int, deadline: float) -> dict[str, object]:
    scan = wait_for_scan(client, engine_id, deadline)
    source = find_item(client, engine_id, MONGODB_SOURCE, "collection")
    search = wait_for_technical_field(client, engine_id, source, MONGODB_FIELD, min(deadline, time.monotonic() + 60))
    return {"scan_execution_id": scan, "item": source, "technical_field_search": search}


def prepare_mongodb_transfer_targets(client: GatewayClient, engine_id: int, deadline: float) -> dict[str, object]:
    scans = {name: wait_for_postgres_item_scan(client, engine_id, name, deadline) for name in MONGODB_TRANSFER_TARGETS}
    if len(set(scans.values())) != len(MONGODB_TRANSFER_TARGETS):
        raise SuiteError("MongoDB query target refreshes require distinct executions for all three exact PG tables")
    items = {name: find_item(client, engine_id, TARGET_SCHEMA + "." + name, "table")
             for name in MONGODB_TRANSFER_TARGETS}
    locators = {name: build_item_locator(engine_id, item) for name, item in items.items()}
    for locator in locators.values():
        columns, rows = preview_rows(client, locator)
        if columns != list(MONGODB_TRANSFER_FIELDS) or rows:
            raise SuiteError("MongoDB query targets must start with the exact empty fixture structure")
    return {"scan_execution_ids": scans, "parent_locator": build_schema_locator(engine_id, items[MONGODB_TRANSFER_TARGETS[0]]),
            "locators": locators}


def mongodb_transfer_payload(locator: str, targets: Mapping[str, object], target: str, derived: bool) -> dict[str, object]:
    phone = {"$concat": ["$userInfo.phone", ""]} if derived else {"$ifNull": ["$userInfo.phone", None]}
    query = {"aggregate": "Persons", "pipeline": [{"$project": {
        "_id": "$_id", "display_name": {"$ifNull": ["$displayName", None]},
        "userInfo__phone": phone, "nick_name": {"$ifNull": ["$userInfo.nickName", None]},
    }}]}
    payload = SUPPORT.task_payload("addp_online_security_mongo_" + uuid.uuid4().hex, locator,
        str(targets["parent_locator"]), target, json.dumps(query, ensure_ascii=False, separators=(",", ":")),
        [{"source": name, "target": name, "target_type": "string", "nullable": name in {"userInfo__phone", "nick_name"}}
         for name in MONGODB_TRANSFER_FIELDS])
    payload["auto_scan_metadata"] = False  # Seeded and scanned targets keep their structure.
    return payload


def assert_mongodb_transfer_rows(preview: tuple[list[str], list[dict[str, object]]],
                                 expected: Mapping[str, object]) -> dict[str, object]:
    columns, rows = preview
    if columns != list(MONGODB_TRANSFER_FIELDS) or len(rows) != 7:
        raise SuiteError("MongoDB query target has unexpected columns or row count")
    observed = {}
    for row in rows:
        key = row.get("_id")
        if (key not in set("1234567") or key in observed or set(row) != set(MONGODB_TRANSFER_FIELDS)
                or row["display_name"] != "person-" + key
                or row["nick_name"] != ("nickname-" + key if key != "7" else None)):
            raise SuiteError("MongoDB query target changed row identity or adjacent fields")
        observed[key] = row["userInfo__phone"]
    if observed != {key: expected.get(key) for key in "1234567"}:
        raise SuiteError("MongoDB query target differs from the independent algorithm values")
    return {"rows": 7, "algorithm_values_verified": True, "null_and_missing_as_sql_null": True,
            "adjacent_fields_preserved": True}


def verify_mongodb_query_transfer(client: GatewayClient, locator: str, targets: Mapping[str, object],
                                  identity: Mapping[str, object], expected: Mapping[str, object] | None,
                                  deadline: float, *, control: bool = False) -> dict[str, object]:
    denied = expected is None
    target = MONGODB_TRANSFER_TARGETS[1 if control else 2 if denied else 0]
    target_locator = str(_object(targets["locators"], "MongoDB transfer targets")[target])
    if denied:
        columns, rows = preview_rows(client, target_locator)
        if columns != list(MONGODB_TRANSFER_FIELDS) or rows:
            raise SuiteError("MongoDB denied query target is not empty before execution")
    tasks: list[int] = []
    error: BaseException | None = None
    evidence: dict[str, object] = {}
    try:
        task_id, execution = create_and_run_task(client, mongodb_transfer_payload(locator, targets, target, control or denied),
            deadline, tasks, expected_status="failed" if denied else "success")
        execution_id = execution.get("execution_id")
        try:
            if str(uuid.UUID(str(execution_id))) != execution_id:
                raise ValueError
        except (ValueError, TypeError, AttributeError) as invalid:
            raise SuiteError("MongoDB query Transfer execution UUID is invalid") from invalid
        if (positive_int(execution.get("task_id"), "query task id") != task_id
                or positive_int(execution.get("trigger_by"), "query initiator") != positive_int(identity["principal_id"], "ordinary user")
                or execution.get("status") != ("failed" if denied else "success")):
            raise SuiteError("MongoDB query execution identity or terminal status differs")
        written = nonnegative_int(execution.get("records_written"), "query records written")
        if denied:
            protection_diagnostic = validate_transfer_protection_refusal(execution, "preparation", "query_output_lineage_unresolved", "protection_lineage_unverified")
            diagnostics = _object(execution.get("error_details"), "query failure diagnostics")
            if (written != 0 or nonnegative_int(execution.get("bytes_written"), "query bytes written") != 0
                    or "result" in (execution.get("metadata") or {}) or "result" in execution
                    or diagnostics.get("category") != "execution_failed"
                    or diagnostics.get("code") != "query_output_lineage_unresolved"
                    or "error_msg" in execution or "message" in diagnostics or "details" in diagnostics):
                raise SuiteError("MongoDB derived query must fail at the protection lineage gate with zero writes")
            columns, rows = preview_rows(client, target_locator)
            if columns != list(MONGODB_TRANSFER_FIELDS) or rows:
                raise SuiteError("MongoDB denied query wrote target rows")
            evidence = {"derived_output_denied": True, "protection_failure": "query_output_lineage_unresolved",
                        "target_empty_before_and_after": True, "bytes_written": 0, **protection_diagnostic}
        else:
            if written != 7 or nonnegative_int(execution.get("records_read"), "query records read") != 7:
                raise SuiteError("MongoDB query execution must read and write all seven rows")
            evidence = assert_mongodb_transfer_rows(preview_rows(client, target_locator), expected)
            if control:
                evidence["source_values_verified"] = True
        evidence.update(execution_id=execution_id, task_id=task_id, records_written=written, same_user_verified=True)
    except BaseException as failure:
        error = failure
    try:
        cleanup_tasks(client, tasks)
    except BaseException as cleanup_error:
        raise SuiteError(f"MongoDB query task cleanup failed after {type(error).__name__ if error else 'execution'}") from cleanup_error
    if error:
        raise error
    evidence["task_deleted"] = True
    return evidence


def exercise_mongodb_algorithms(client: GatewayClient, engine_id: int, prepared: Mapping[str, object],
                               transfer_targets: Mapping[str, object],
                               deadline: float, timeout: float) -> dict[str, object]:
    identity = validate_user_identity(client, positive_int(required_environment("ADDP_ONLINE_TEST_TENANT_ID"), "Tenant id"))
    scan = prepared["scan_execution_id"]
    source = _object(prepared.get("item"), "prepared MongoDB item")
    locator = build_item_locator(engine_id, source)
    unprotected_derived = verify_unprotected_mongodb_derived_query(client, engine_id, locator, deadline)
    unprotected_transfer = verify_mongodb_query_transfer(client, locator, transfer_targets, identity,
        SOURCE_VALUES, deadline, control=True)
    enrollment_id, initialized = ensure_enrollment(client, engine_id, MONGODB_SOURCE, locator)
    assessment_id, confirmed, finding_id = ensure_detected_assessment(
        client, enrollment_id, deadline, MONGODB_FIELD, PHONE_DETECTOR)
    # Confirmed fields leave the manual-assessment candidate list. Validate the
    # Meta-derived structure frozen by the formal Assessment instead.
    assessment = _object(client.request("GET", f"/api/v1/security/assessments/{assessment_id}", (200,)).payload, "MongoDB Assessment")
    current = _object(assessment.get("current"), "MongoDB Assessment current revision")
    component = _object(current.get("component"), "MongoDB assessed component")
    if (assessment.get("id") != assessment_id or assessment.get("enrollment_id") != enrollment_id
            or current.get("conclusion") != "sensitive" or component.get("key") != MONGODB_FIELD
            or component.get("value_type") != "string"
            or component.get("path") != [{"name": "userInfo", "container": "object"}, {"name": "phone", "container": "scalar"}]
            or not isinstance(component.get("schema_fingerprint"), str)
            or not component["schema_fingerprint"].startswith("sha256:")):
        raise SuiteError("Meta-derived Assessment must bind the actual nested userInfo.phone string component")
    phones = [item for item in definition_array(client, "/api/v1/security/sensitive-data-types") if item.get("code") == "phone"]
    if len(phones) != 1:
        raise SuiteError("MongoDB acceptance requires exactly one phone type")
    phone = phones[0]
    baselines = [item for item in definition_array(client, "/api/v1/security/protection-baselines")
                 if item.get("sensitive_data_type_id") == phone["id"]
                 and item.get("security_grade_id") == phone["default_security_grade_id"] and item.get("enabled") is True]
    if len(baselines) != 1:
        raise SuiteError("MongoDB acceptance requires an enabled phone Baseline")
    baseline = baselines[0]
    original, baseline_id = baseline_body(baseline), str(baseline["id"])
    version = positive_int(baseline["version"], "Baseline version")
    if any(item.get("assessment_id") == assessment_id and item.get("state") == "active"
           for item in list_pages(client, "/api/v1/security/protection-policies")):
        raise SuiteError("MongoDB fixture has a stale active field Policy")
    policies: list[str] = []
    evidence: list[dict[str, object]] = []
    scenario_error: BaseException | None = None
    try:
        for index, (algorithm, parameters) in enumerate(ALGORITHM_CASES):
            path = f"/api/v1/security/protection-baselines/{baseline_id}"
            current = _object(client.request("GET", path, (200,)).payload, "phone Baseline")
            if positive_int(current["version"], "Baseline version") != version:
                raise SuiteError("phone Baseline changed outside this run")
            body = dict(original, version=version, effect="mask", algorithm=algorithm,
                        parameters=parameters, allowed_algorithms=permitted_algorithms(algorithm),
                        invalid_value_effect="suppress", enabled=True)
            version = positive_int(_object(client.request("PUT", path, (200,), body).payload, "updated Baseline")["version"], "Baseline version")
            wait_for_algorithm_projections(client, enrollment_id, deadline)
            expected = spatial_expected(algorithm, parameters)
            _, rows = preview_rows(client, locator)
            case = {"algorithm": algorithm, "manager": assert_mongodb_rows(rows, "manager", expected),
                    "technical_field_search": wait_for_technical_field(client, engine_id, source, MONGODB_FIELD, min(deadline, time.monotonic() + 60))}
            case["query_boundaries"] = verify_mongodb_query_boundaries(client, engine_id, locator, deadline)
            case["develop"] = assert_mongodb_rows(
                develop_rows(client, engine_id, locator, deadline, MONGODB_FIND_QUERY, "mql"), "develop", expected)
            case["raw_record_export"] = verify_mongodb_raw_export(client, locator, identity, expected, deadline)
            if algorithm == SM3_ALGORITHM:
                case["security_unavailability"] = exercise_owner_unavailability(client,
                    positive_int(required_environment("ADDP_ONLINE_TEST_TENANT_ID"), "Tenant id"), {
                    "develop": lambda: assert_mongodb_rows(develop_rows(client, engine_id, locator, deadline,
                        MONGODB_FIND_QUERY, "mql"), "Develop during Security outage", expected),
                    "develop_query_boundaries": lambda: verify_mongodb_query_boundaries(client, engine_id, locator, deadline),
                    "transfer": lambda: verify_mongodb_query_transfer(client, locator, transfer_targets, identity, expected, deadline),
                    "derived_transfer_denied": lambda: verify_mongodb_query_transfer(client, locator, transfer_targets, identity, None, deadline),
                }, deadline)
            case["query_transfer"] = verify_mongodb_query_transfer(client, locator, transfer_targets, identity, expected, deadline)
            case["derived_transfer_denied"] = verify_mongodb_query_transfer(client, locator, transfer_targets, identity, None, deadline)
            if index == 0:
                policy = _object(client.request("POST", "/api/v1/security/protection-policies", (201,), {
                    "assessment_id": assessment_id, "consumer_owner": "manager", "action": "preview",
                    "effect": "mask", "algorithm": SM3_ALGORITHM, "parameters": {},
                    "invalid_value_effect": "suppress", "rationale": "Online nested field independent algorithm acceptance",
                }).payload, "nested field Policy")
                policies.append(str(policy["id"]))
                wait_for_algorithm_projections(client, enrollment_id, deadline)
                _, rows = preview_rows(client, locator)
                case["independent_manager_policy"] = assert_mongodb_rows(rows, "manager independent Policy", SM3_VALUES)
                case["develop_during_manager_policy"] = assert_mongodb_rows(
                    develop_rows(client, engine_id, locator, deadline, MONGODB_FIND_QUERY, "mql"),
                    "develop during Manager Policy", expected)
                case["export_during_manager_policy"] = verify_mongodb_raw_export(client, locator, identity, expected, deadline)
                case["transfer_during_manager_policy"] = verify_mongodb_query_transfer(client, locator, transfer_targets, identity, expected, deadline)
                case["restart_recovery"] = exercise_restart_recovery(client, engine_id, source, enrollment_id,
                    baseline_id, policies, SM3_VALUES, deadline, field_name=MONGODB_FIELD, assert_rows=assert_mongodb_rows)
                policy_path = f"/api/v1/security/protection-policies/{policies[0]}"
                current_policy = _object(client.request("GET", policy_path, (200,)).payload, "nested field Policy")
                client.request("DELETE", policy_path, (200,), {"version": current_policy["version"], "rationale": "Online nested field case finished"})
                wait_for_algorithm_projections(client, enrollment_id, deadline)
                _, rows = preview_rows(client, locator)
                case["baseline_after_policy_revocation"] = assert_mongodb_rows(rows, "manager after Policy revocation", expected)
            evidence.append(case)
    except BaseException as error:
        scenario_error = error
    try:
        restore_algorithm_state(client, baseline_id, original, policies, None, [], enrollment_id, timeout, version)
    except BaseException as error:
        if scenario_error:
            raise SuiteError(f"MongoDB scenario failed: {scenario_error}; {error}") from error
        raise
    if scenario_error:
        raise scenario_error
    transfers = [unprotected_transfer] + [case[key] for case in evidence
        for key in ("query_transfer", "derived_transfer_denied")]
    transfers.append(evidence[0]["transfer_during_manager_policy"])
    transfers.extend(evidence[2]["security_unavailability"]["outputs"][key]
                     for key in ("transfer", "derived_transfer_denied"))
    if (len(transfers) != 10 or len({entry["task_id"] for entry in transfers}) != 10
            or len({entry["execution_id"] for entry in transfers}) != 10
            or not all(entry["task_deleted"] for entry in transfers)):
        raise SuiteError("MongoDB query transfers require ten distinct cleaned tasks and executions")
    return {"source_collection": MONGODB_SOURCE, "component_key": MONGODB_FIELD, "enrollment_id": enrollment_id,
            "unprotected_derived_query": unprotected_derived,
            "unprotected_derived_transfer": unprotected_transfer,
            "target_scan_execution_ids": transfer_targets["scan_execution_ids"],
            "query_transfer_cleanup": {"created_tasks": 10, "deleted_tasks": 10, "residual_tasks": 0},
            "initial_technical_field_search": prepared["technical_field_search"],
            "component": component,
            "scan_execution_id": scan, "enrollment_initialized": initialized,
            "finding_id": finding_id, "assessment_id": assessment_id, "finding_confirmed": confirmed,
            "detector": PHONE_DETECTOR, "all_owner_projections_acknowledged": True,
            "cases": evidence, "baseline_restored": True, "active_policy_residuals": 0}


def assert_bank_card_rows(rows: Iterable[Mapping[str, object]], owner: str,
                          columns: Iterable[str] | None = None, *, protected: bool = True) -> dict[str, object]:
    rows = list(rows)
    columns = list(columns) if columns is not None else None
    ids = [normalize_id(row.get("id")) for row in rows]
    if len(rows) != 5 or set(ids) != EXPECTED_IDS:
        raise SuiteError(owner + " bank-card output lost or duplicated rows")
    if columns is not None and (len(columns) != len(BANK_FIELDS) or set(columns) != set(BANK_FIELDS)):
        raise SuiteError(owner + " bank-card output changed its field schema")
    for key, row in zip(ids, rows):
        fields = set(row)
        allowed = [set(BANK_FIELDS)]
        if key == "5" and protected:
            allowed.append(set(BANK_FIELDS) - {BANK_FIELD})
        expected = BANK_MASKED if protected else BANK_SOURCE_VALUES
        if (fields not in allowed or row.get(BANK_FIELD) != expected[key]
                or row.get("customer_code") != "CUST-1000" + key
                or row.get("bank_account_no") != "account-" + key
                or row.get("card_id") != "card-" + key
                or row.get("bank_card_verified") != "verified-" + key
                or normalize_id(row.get("credit_card_number")) != str(100 + int(key))):
            raise SuiteError(owner + " bank-card output differs from the independent fixture expectations")
    return {"rows": 5, "masked_values_verified": protected, "source_values_verified": not protected,
            "null_preserved": True, "empty_value_suppressed": protected, "non_sensitive_fields_preserved": True}


def assert_bank_card_mixed_rows(rows: Iterable[Mapping[str, object]], owner: str) -> dict[str, object]:
    rows = list(rows)
    originals = []
    for row in rows:
        key = normalize_id(row.get("id"))
        if (key not in EXPECTED_IDS or row.get("copied_card") != BANK_MASKED[key]
                or ("copied_card" in row) != (BANK_FIELD in row)
                or row.get("copied_code") != "CUST-1000" + key):
            raise SuiteError(owner + " mixed wildcard copies are not protected consistently")
        originals.append({k: v for k, v in row.items() if k not in {"copied_card", "copied_code"}})
    evidence = assert_bank_card_rows(originals, owner)
    return {**evidence, "sensitive_copies_verified": True, "non_sensitive_copy_verified": True}


def bank_card_sql_service_payload(name: str, engine_id: int, source: Mapping[str, object], locator: str,
                                  *, output_sources: Mapping[str, str] | None = None,
                                  parameter_name: str | None = None, parameter_default: int | None = None) -> dict[str, object]:
    attributes = _object(source.get("attributes"), "bank-card source attributes")
    table = _object(_object(attributes.get("type_info"), "bank-card type info").get("table"), "bank-card table")
    fields = _array(table.get("fields"), "bank-card source fields")
    if not all(isinstance(field, dict) for field in fields) or [field.get("name") for field in fields] != BANK_FIELDS:
        raise SuiteError("SQL page fixture must use the actual bank-card source fields")
    contract = json.loads(json.dumps(table))
    if output_sources is None:
        output_sources = {**{name: name for name in BANK_FIELDS}, "copied_card": BANK_FIELD, "copied_code": "customer_code"}
        projection = "b.*,b." + BANK_FIELD + " AS copied_card,b.customer_code AS copied_code"
    else:
        projection = ",".join("b." + source + (" AS " + output if output != source else "")
                              for output, source in output_sources.items())
    contract["fields"] = []
    for output, source_name in output_sources.items():
        copied = json.loads(json.dumps(next(field for field in fields if field["name"] == source_name)))
        copied["name"] = output
        if output != source_name:
            copied.pop("path", None)
        contract["fields"].append(copied)
    payload = service_payload(name, engine_id, locator, list(output_sources))
    payload["config_type"] = "sql"
    payload["sql_query"] = "SELECT " + projection + " FROM " + BANK_SOURCE + " b WHERE b.id>=" + (":" + parameter_name if parameter_name else "1") + " ORDER BY b.id LIMIT 100"
    if parameter_name:
        payload["named_parameters"] = [{"name": parameter_name, "type": "int", "required": parameter_default is None,
                                         **({"default": parameter_default} if parameter_default is not None else {})}]
        if parameter_default is not None:
            payload["named_parameters"][0]["options"] = [
                {"value": 1, "labels": {"zh-cn": "第一组", "en": "First range"}},
                {"value": 2, "labels": {"zh-cn": "第二组", "en": "Second range"}}]
            payload["named_parameters"].append({"name": "minimum_code", "type": "string", "required": False, "default": "CUST-10001",
                "options": [{"value": "CUST-10001", "labels": {"zh-cn": "起点一", "en": "First code"}},
                            {"value": "CUST-10003", "labels": {"zh-cn": "起点三", "en": "Third code"}}]})
            payload["sql_query"] = payload["sql_query"].replace(" ORDER BY b.id", " AND b.customer_code>=:minimum_code ORDER BY b.id")
    payload["data_config"].pop("locator")
    payload["data_config"]["stable_key"] = ["id"]
    payload["output_contract"] = {"table": contract}
    return payload


def bank_card_computed_service_payload(name: str, engine_id: int, source: Mapping[str, object], locator: str) -> dict[str, object]:
    payload = bank_card_sql_service_payload(name, engine_id, source, locator)
    fields = payload["output_contract"]["table"]["fields"]
    identifier = next(field for field in fields if field["name"] == "id")
    computed = dict(next(field for field in fields if field["name"] == BANK_FIELD))
    computed["name"] = "computed"
    computed.pop("path", None)
    payload["sql_query"] = "SELECT id,substring(" + BANK_FIELD + ",1,100) AS computed FROM " + BANK_SOURCE
    payload["data_config"]["default_fields"] = ["id", "computed"]
    payload["output_contract"]["table"]["fields"] = [identifier, computed]
    return payload


def exercise_bank_card_computed_outputs(client: GatewayClient, engine_id: int, locator: str, deadline: float) -> dict[str, object]:
    queries = {
        "substring": "SELECT substring(" + BANK_FIELD + ",1,100) AS computed FROM " + BANK_SOURCE,
        "coalesce": "SELECT coalesce(" + BANK_FIELD + ",NULL) AS computed FROM " + BANK_SOURCE,
        "case": "SELECT CASE WHEN " + BANK_FIELD + " IS NULL THEN NULL ELSE " + BANK_FIELD + " END AS computed FROM " + BANK_SOURCE,
        "cast": "SELECT CAST(" + BANK_FIELD + " AS CHAR) AS computed FROM " + BANK_SOURCE,
        "subquery_alias": "SELECT w.computed FROM (SELECT substring(" + BANK_FIELD + ",1,100) AS computed FROM " + BANK_SOURCE + ") w",
        "union": "SELECT " + BANK_FIELD + " AS computed FROM " + BANK_SOURCE + " UNION ALL SELECT customer_code AS other FROM " + BANK_SOURCE,
    }
    cases = {}
    execution_ids = set()
    for name, query in queries.items():
        execution = develop_execution(client, engine_id, locator, deadline, query, "sql")
        execution_id = execution.get("execution_id")
        try:
            valid_id = isinstance(execution_id, str) and str(uuid.UUID(execution_id)) == execution_id and uuid.UUID(execution_id).int != 0
        except (ValueError, TypeError):
            valid_id = False
        if not valid_id or execution_id in execution_ids:
            raise SuiteError("computed refusal must use distinct actual execution UUIDs")
        execution_ids.add(execution_id)
        evidence = validate_develop_protection_refusal(execution, "preparation", "protection_computed_output_unsupported")
        history = _object(client.request("GET", "/api/v1/develop/executions/" + execution_id, (200,)).payload, "computed execution history")
        if history.get("execution_id") != execution_id:
            raise SuiteError("computed refusal history execution differs")
        validate_develop_protection_refusal(history, "preparation", "protection_computed_output_unsupported")
        cases[name] = {**evidence, "execution_id": execution_id, "history_result_absent": True}
    counted = develop_rows(client, engine_id, locator, deadline, "SELECT count(*) AS count FROM " + BANK_SOURCE)
    if len(counted) != 1 or set(counted[0]) != {"count"} or normalize_id(counted[0]["count"]) != "5":
        raise SuiteError("value-free count control changed")
    ordinary = develop_rows(client, engine_id, locator, deadline, "SELECT id+1 AS next_id FROM " + BANK_SOURCE + " ORDER BY id")
    if [normalize_id(row.get("next_id")) for row in ordinary] != ["2", "3", "4", "5", "6"] or any(set(row) != {"next_id"} for row in ordinary):
        raise SuiteError("unprotected calculation control changed")
    return {"cases": cases, "count_star": 5, "unprotected_calculation_rows": 5, "protected_results_absent": True}


def develop_refusal_with_history(client: GatewayClient, engine_id: int, locator: str,
                                 query: str, reason: str, deadline: float) -> dict[str, object]:
    execution = develop_execution(client, engine_id, locator, deadline, query, "sql")
    execution_id = execution.get("execution_id")
    try:
        valid = isinstance(execution_id, str) and str(uuid.UUID(execution_id)) == execution_id and uuid.UUID(execution_id).int != 0
    except (ValueError, TypeError):
        valid = False
    if not valid:
        raise SuiteError("protection refusal needs an actual execution UUID")
    evidence = validate_develop_protection_refusal(execution, "preparation", reason)
    history = _object(client.request("GET", "/api/v1/develop/executions/" + execution_id, (200,)).payload,
                      "protection refusal history")
    if history.get("execution_id") != execution_id or history.get("error_details") != execution.get("error_details"):
        raise SuiteError("protection refusal history differs from the same execution")
    validate_develop_protection_refusal(history, "preparation", reason)
    return {**evidence, "execution_id": execution_id, "history_result_absent": True}


def postgres_query_refusal_payload(locator: str, parent: str, reason: str) -> dict[str, object]:
    relation = TARGET_SCHEMA + "." + SPATIAL_SOURCE
    if reason == "protection_computed_output_unsupported":
        query = "SELECT id,CAST(value_a AS text) AS value_a FROM " + relation
    elif reason == "protection_operation_unsupported":
        query = "SELECT DISTINCT id,value_a FROM " + relation
    else:
        raise SuiteError("unsupported PostgreSQL query refusal fixture")
    payload = transfer_payload("addp_security_refusal_" + uuid.uuid4().hex, locator, parent, BANK_TARGET)
    payload["config"]["source"]["query"] = {"language": "sql", "statement": query}
    payload["config"]["transforms"] = [{"type": "field_mapping", "version": "v1", "mode": "project", "fields": [
        {"source": "id", "target": "id", "target_type": "bigint", "nullable": False},
        {"source": "value_a", "target": BANK_FIELD, "target_type": "string", "nullable": True}]}]
    return payload


def postgres_query_transfer_refusal(client: GatewayClient, engine_id: int, parent: str, target_locator: str,
                                    reason: str, deadline: float, principal_id: int) -> dict[str, object]:
    # This existing fixture is PostgreSQL and already enrolled by the earlier
    # spatial scalar scenario. MySQL does not provide query read sessions.
    source = find_item(client, engine_id, TARGET_SCHEMA + "." + SPATIAL_SOURCE, "table")
    locator = build_item_locator(engine_id, source)
    payload = postgres_query_refusal_payload(locator, parent, reason)
    evidence = transfer_refusal_with_history(client, payload, target_locator, reason, deadline, principal_id)
    return {**evidence, "query_source": {"engine_type": "postgresql", "locator": locator}}


def transfer_refusal_with_history(client: GatewayClient, payload: dict[str, object], target_locator: str,
                                  reason: str, deadline: float, principal_id: int) -> dict[str, object]:
    before = preview_rows(client, target_locator)
    tasks: list[int] = []
    try:
        _, execution = create_and_run_task(client, payload, deadline, tasks, expected_status="failed")
        execution_id = execution.get("execution_id")
        try:
            if str(uuid.UUID(str(execution_id))) != execution_id or uuid.UUID(execution_id).int == 0:
                raise ValueError()
        except (ValueError, TypeError, AttributeError) as error:
            raise SuiteError("Transfer refusal needs an actual execution UUID") from error
        evidence = validate_transfer_protection_refusal(execution, "preparation", "data_protection_required", reason)
        history = _object(client.request("GET", "/api/v1/transfer/executions/" + execution_id, (200,)).payload, "same Transfer refusal")
        if history.get("execution_id") != execution_id or history.get("error_details") != execution.get("error_details"):
            raise SuiteError("Transfer refusal history changed its execution or diagnostic")
        validate_transfer_protection_refusal(history, "preparation", "data_protection_required", reason)
        for row in (execution, history):
            if (positive_int(row.get("trigger_by"), "refusal initiator") != principal_id
                    or nonnegative_int(row.get("records_written"), "refusal writes") != 0
                    or nonnegative_int(row.get("bytes_written"), "refusal bytes") != 0
                    or "result" in (row.get("metadata") or {}) or "result" in row):
                raise SuiteError("Transfer refusal retained output or wrote data")
        if preview_rows(client, target_locator) != before:
            raise SuiteError("Transfer refusal changed its existing target")
        result = {**evidence, "execution_id": execution_id, "history_result_absent": True,
                  "records_written": 0, "bytes_written": 0, "target_unchanged": True, "same_user_verified": True,
                  "created_resources": 1, "deleted_resources": 1, "residual_resources": 0}
    finally:
        cleanup_tasks(client, tasks)
    return result


def bank_outlet_refusals(client: GatewayClient, engine_id: int, query_engine_id: int, source: Mapping[str, object], fields: list[str], locator: str,
                        parent: str, target_locator: str, reason: str, query: str | None,
                        deadline: float, principal_id: int) -> dict[str, object]:
    if reason not in {"protection_not_ready", "protection_schema_mismatch", "protection_operation_unsupported"}:
        raise SuiteError("unsupported bank outlet refusal fixture")
    outcomes = {}
    if reason != "protection_operation_unsupported":
        response = client.request("GET", "/api/v1/manager/preview?" + urllib.parse.urlencode({"locator": locator, "page": 1, "page_size": 100}), (403,))
        validate_manager_protection_refusal(response)
        outcomes["manager"] = {"http_status": 403, "error_code": "security_protection_required", "result_absent": True}
    name = "addp-security-refusal-" + uuid.uuid4().hex
    service = service_payload(name, engine_id, locator, fields)
    if reason == "protection_operation_unsupported":
        service = bank_card_computed_service_payload(name, engine_id, source, locator)
        service["sql_query"] = query
        service["data_config"]["default_fields"] = ["id", BANK_FIELD]
        service["output_contract"]["table"]["fields"][1]["name"] = BANK_FIELD
    service_id = None
    try:
        created = _object(client.request("POST", "/api/v1/service/query", (201,), service).payload, "refusal Service")
        service_id = positive_int(created.get("id"), "refusal Service ID")
        response = client.request("POST", "/api/query/" + name + "/query", (403,), {
            "select": service["data_config"]["default_fields"], "order_by": [{"field": "id", "direction": "asc"}],
            "page": {"limit": 2}, "format": "json"})
        validate_service_protection_refusal(response, reason)
        outcomes["service"] = {"http_status": 403, "error_code": "data_protection_required", "result_absent": True}
        if query:
            outcomes["transfer"] = postgres_query_transfer_refusal(client, query_engine_id, parent, target_locator, reason, deadline, principal_id)
        else:
            payload = transfer_payload("addp_security_refusal_" + uuid.uuid4().hex, locator, parent, BANK_TARGET)
            outcomes["transfer"] = transfer_refusal_with_history(client, payload, target_locator, reason, deadline, principal_id)
    finally:
        cleanup_service(client, service_id)
    return outcomes


def exercise_unready_source(client: GatewayClient, engine_id: int, principal_id: int, deadline: float) -> dict[str, object]:
    # The initializer's basic scan proves identity only. Discovery must consume
    # structured facts before its zero-Finding result can prove this probe.
    wait_for_postgres_item_scan(client, engine_id, SPATIAL_SOURCE, deadline)
    source = find_item(client, engine_id, TARGET_SCHEMA + "." + SPATIAL_SOURCE, "table")
    target = find_item(client, engine_id, TARGET_SCHEMA + "." + BANK_TARGET, "table")
    locator = build_item_locator(engine_id, source)
    enrollment_id, initialized = ensure_enrollment(client, engine_id, source["full_name"], locator)
    if not initialized:
        raise SuiteError("unready source must be a fresh isolated enrollment")
    while time.monotonic() < deadline:
        before = _object(client.request("GET", "/api/v1/security/protection-enrollments/" + enrollment_id, (200,)).payload, "unready discovery")
        if before.get("state") not in {"activating", "enrolling"}:
            raise SuiteError("unready source left its actual enrolling lifecycle")
        summary = before.get("discovery_summary") or {}
        if summary.get("status") == "completed":
            if any(type(summary.get(key)) is not int or summary[key] != 0 for key in ("finding_count", "reviewed_count", "pending_review_count")):
                raise SuiteError("unready source discovery must complete without Findings")
            if not before.get("latest_discovery_execution_id") or not before.get("latest_source_snapshot_hash"):
                raise SuiteError("unready source has no completed discovery identity")
            break
        time.sleep(1)
    else:
        raise SuiteError("unready source discovery did not complete before the deadline")
    # No matching Findings or manual Assessments exist: discovery has already
    # completed, so empty-rule enrolling is stable rather than a Worker race.
    proof = exercise_enrolling_refusal(client, enrollment_id, engine_id, locator, deadline,
        "SELECT id,value_a FROM " + TARGET_SCHEMA + "." + SPATIAL_SOURCE)
    proof["outlets"] = bank_outlet_refusals(client, engine_id, engine_id, source, SPATIAL_FIELDS, locator,
        build_schema_locator(engine_id, target), build_item_locator(engine_id, target),
        "protection_not_ready", None, deadline, principal_id)
    after = _object(client.request("GET", "/api/v1/security/protection-enrollments/" + enrollment_id, (200,)).payload, "unready source after outlets")
    def revisions(enrollment):
        progress = [_object(p, "unready owner") for p in _array(enrollment.get("owner_progress"), "unready owners")]
        if (enrollment.get("state") != "enrolling" or len(progress) != len(PROTECTION_OWNERS)
                or {p.get("consumer_owner") for p in progress} != set(PROTECTION_OWNERS)
                or any(p.get("projection_state") != "enrolling" or p.get("rules") != [] for p in progress)):
            raise SuiteError("unready source did not retain actual empty enrolling projections")
        return {p["consumer_owner"]: (p.get("revision"), p.get("published_cursor")) for p in progress}
    if (revisions(before) != revisions(after) or any(p.get("acknowledged") is not True for p in after["owner_progress"])
            or any(before.get(key) != after.get(key) for key in ("latest_discovery_execution_id", "latest_source_snapshot_hash", "discovery_summary"))):
        raise SuiteError("unready source changed during outlet refusal acceptance")
    return {**proof, "fixture_source": {"engine_type": "postgresql", "locator": locator,
            "discovery_execution_id": after["latest_discovery_execution_id"],
            "owner_revisions": {owner: values[0] for owner, values in revisions(after).items()}},
            "discovery_completed_without_findings": True, "all_outlets_enrolling_verified": True}


def protection_reason_matrix(report: Mapping[str, object]) -> dict[str, object]:
    """Validate the closed outlet matrix; protocol references never assert HTTP coverage."""
    bank = report["bank_card_metadata"]
    reasons = ("computed_output_unsupported", "lineage_unverified", "not_ready", "expired",
               "not_yet_valid", "schema_mismatch", "operation_unsupported")
    matrix = {"protection_" + reason: {owner: {
        "level": "protocol_only", "entry": "make test-common-postgres",
        "case": "TestProjectionStoreReasonMatrixAgainstPostgres/" + owner + "/protection_" + reason,
        "scope": "shared owner-local protocol, not outlet HTTP"} for owner in OWNER_ACTIONS} for reason in reasons}
    def runtime(reason, owner, evidence):
        if owner in {"manager", "service"}:
            expected_code = "security_protection_required" if owner == "manager" else "data_protection_required"
            if evidence != {"http_status": 403, "error_code": expected_code, "result_absent": True}:
                raise SuiteError("matrix HTTP refusal differs from its closed safe contract")
            transport = "http_controlled_fixture"
        else:
            expected_code = "develop.query.protection_required" if owner == "develop" else (
                "query_output_lineage_unresolved" if reason == "protection_lineage_unverified" else "data_protection_required")
            if (evidence.get("diagnostic_reason") != reason or evidence.get("diagnostic_stage") != "preparation"
                    or evidence.get("diagnostic_code") != expected_code or evidence.get("history_result_absent") is not True):
                raise SuiteError("matrix execution lacks its precise safe historical reason")
            try:
                value = evidence.get("execution_id")
                if str(uuid.UUID(str(value))) != value or uuid.UUID(value).int == 0: raise ValueError()
            except (ValueError, TypeError, AttributeError) as error:
                raise SuiteError("matrix execution needs a canonical UUID") from error
            if owner == "transfer" and (type(evidence.get("records_written")) is not int or evidence["records_written"] != 0
                    or type(evidence.get("bytes_written")) is not int or evidence["bytes_written"] != 0
                    or evidence.get("target_unchanged") is not True or evidence.get("same_user_verified") is not True):
                raise SuiteError("matrix Transfer needs zero writes and an unchanged target")
            if owner == "develop" and evidence.get("denied_result_absent") is not True:
                raise SuiteError("matrix Develop refusal retained output")
            if owner == "transfer" and reason in {"protection_computed_output_unsupported", "protection_operation_unsupported"}:
                source = evidence.get("query_source") or {}
                locator = urllib.parse.urlsplit(str(source.get("locator", "")))
                if (source.get("engine_type") != "postgresql" or locator.scheme != "addp" or locator.netloc != "engine"
                        or not re.fullmatch(r"/[1-9][0-9]*/path/" + TARGET_SCHEMA + "/" + SPATIAL_SOURCE, locator.path)
                        or urllib.parse.parse_qs(locator.query).get("type") != ["table"]):
                    raise SuiteError("matrix SQL Transfer refusal must identify its actual PostgreSQL source")
            transport = "execution_history"
        matrix[reason][owner] = {"level": "runtime", "transport": transport, "evidence": evidence}
    refusals = bank["refusal_causes"]
    unready = refusals["not_ready"]
    source = _object(unready.get("fixture_source"), "unready matrix source")
    try:
        discovery_id = source.get("discovery_execution_id")
        if str(uuid.UUID(str(discovery_id))) != discovery_id or uuid.UUID(discovery_id).int == 0:
            raise ValueError()
    except (ValueError, TypeError, AttributeError) as error:
        raise SuiteError("unready matrix needs an actual discovery UUID") from error
    revisions = _object(source.get("owner_revisions"), "unready matrix revisions")
    locator = urllib.parse.urlsplit(str(source.get("locator", "")))
    if (source.get("engine_type") != "postgresql" or locator.scheme != "addp" or locator.netloc != "engine"
            or not re.fullmatch(r"/[1-9][0-9]*/path/" + TARGET_SCHEMA + "/" + SPATIAL_SOURCE, locator.path)
            or urllib.parse.parse_qs(locator.query).get("type") != ["table"]
            or set(revisions) != set(PROTECTION_OWNERS) or any(not isinstance(v, str) or not re.fullmatch(r"[0-9]{20}", v) for v in revisions.values())
            or unready.get("discovery_completed_without_findings") is not True or unready.get("all_outlets_enrolling_verified") is not True):
        raise SuiteError("unready matrix needs its stable actual PostgreSQL source")
    for name in ("not_ready", "schema_mismatch", "operation_unsupported"):
        proof = refusals[name]
        reason = "protection_" + name
        runtime(reason, "develop", {k:v for k,v in proof.items() if k not in {"outlets", "enrolling_acknowledged", "fixture_source", "discovery_completed_without_findings", "all_outlets_enrolling_verified"}})
        expected = {"service", "transfer"} if name == "operation_unsupported" else {"manager", "service", "transfer"}
        if set(proof["outlets"]) != expected: raise SuiteError("matrix outlet refusal is incomplete")
        for owner, evidence in proof["outlets"].items(): runtime(reason, owner, evidence)
        if name == "not_ready":
            for cell in matrix[reason].values(): cell["fixture_source"] = source
    computed = bank["computed_outputs"]
    runtime("protection_computed_output_unsupported", "develop", computed["cases"]["substring"])
    runtime("protection_computed_output_unsupported", "service", computed["service_refusal"])
    runtime("protection_computed_output_unsupported", "transfer", computed["transfer_refusal"])
    mongodb = _object(report.get("mongodb_algorithms"), "required MongoDB acceptance evidence")
    mongo_cases = _array(mongodb.get("cases"), "required MongoDB acceptance cases")
    if not mongo_cases:
        raise SuiteError("reason matrix requires actual MongoDB acceptance cases")
    mongo = _object(mongo_cases[0], "MongoDB acceptance case")
    runtime("protection_lineage_unverified", "develop", mongo["query_boundaries"])
    derived = mongo["derived_transfer_denied"]
    runtime("protection_lineage_unverified", "transfer", {**derived,
        "history_result_absent": True, "target_unchanged": derived["target_empty_before_and_after"]})
    expired = report["resource_validity"]["expired_outputs"]
    for owner in ("manager", "service"):
        runtime("protection_expired", owner, {"http_status": expired[owner + "_http_status"],
            "error_code": "security_protection_required" if owner == "manager" else expired["service_error_code"], "result_absent": expired["result_absent"]})
    runtime("protection_expired", "develop", {"execution_id": expired["develop_execution_id"],
        "diagnostic_reason": "protection_expired", "diagnostic_stage": "preparation", "diagnostic_code": "develop.query.protection_required",
        "history_result_absent": True, "denied_result_absent": expired["result_absent"]})
    runtime("protection_expired", "transfer", {**expired["transfer_diagnostic"], "execution_id": expired["transfer_execution_id"],
        "history_result_absent": True, "records_written": expired["records_written"], "bytes_written": expired["bytes_written"], "target_unchanged": expired["target_unchanged"], "same_user_verified": report["resource_validity"]["same_user_verified"]})
    counts = {level: sum(cell["level"] == level for row in matrix.values() for cell in row.values()) for level in ("runtime", "protocol_only")}
    if counts != {"runtime": 20, "protocol_only": 8}: raise SuiteError("unexpected reason matrix coverage")
    return {"scope": "ordinary MySQL table and MongoDB collection profile; protocol-only cells retain outlet T4 gaps",
            "rows": matrix, "coverage_counts": counts}


def exercise_enrolling_refusal(client: GatewayClient, enrollment_id: str, engine_id: int,
                               locator: str, deadline: float, query: str) -> dict[str, object]:
    while time.monotonic() < deadline:
        enrollment = _object(client.request("GET", "/api/v1/security/protection-enrollments/" + enrollment_id,
                                            (200,)).payload, "unready enrollment")
        if enrollment.get("state") == "activating":
            time.sleep(1)
            continue
        if enrollment.get("state") != "enrolling":
            raise SuiteError("unready acceptance requires the actual enrolling state")
        progress = [_object(v, "enrolling owner") for v in _array(enrollment.get("owner_progress"), "enrolling owners")]
        by_owner = {v.get("consumer_owner"): v for v in progress}
        if (set(by_owner) == set(PROTECTION_OWNERS) and len(progress) == len(PROTECTION_OWNERS)
                and all(v.get("projection_state") == "enrolling" and v.get("acknowledged") is True
                        and v.get("rules") == [] for v in progress)):
            result = develop_refusal_with_history(client, engine_id, locator, query,
                "protection_not_ready", deadline)
            return {**result, "enrolling_acknowledged": True}
        time.sleep(1)
    raise SuiteError("enrolling protection did not converge before refusal acceptance")


def run_bank_schema_fixture(action: str, deadline: float) -> None:
    if action not in {"bank-schema-add", "bank-schema-remove"}:
        raise SuiteError("unsupported owned schema action")
    repository = Path(__file__).resolve().parents[2]
    SUPPORT.require_hosted_security_lifecycle(repository)
    remaining = 30 if action == "bank-schema-remove" else deadline - time.monotonic()
    if remaining <= 0:
        raise SuiteError("owned schema acceptance exceeded its budget")
    result = subprocess.run(["bash", "business/scripts/online-security-owner-fixture.sh", action],
        cwd=repository, capture_output=True, text=True, timeout=min(remaining, 30))
    if result.returncode:
        raise SuiteError("owned bank schema fixture failed: " + action)


def exercise_bank_card_refusal_causes(client: GatewayClient, enrollment_id: str, engine_id: int,
                                      locator: str, deadline: float, probe: Callable[[str, str | None], dict[str, object]]) -> dict[str, object]:
    # This direct field has proven lineage. The SQL output compiler rejects
    # string-literal predicates in its current conservative transform subset.
    unsupported = develop_refusal_with_history(client, engine_id, locator,
        "SELECT id," + BANK_FIELD + " FROM " + BANK_SOURCE + " WHERE customer_code='CUST-10001'",
        "protection_operation_unsupported", deadline)
    unsupported["outlets"] = probe("protection_operation_unsupported",
        "SELECT id," + BANK_FIELD + " FROM " + BANK_SOURCE + " WHERE customer_code='CUST-10001'")
    before = _object(client.request("GET", "/api/v1/security/protection-enrollments/" + enrollment_id,
                                    (200,)).payload, "pre-drift enrollment")
    attempted = False
    try:
        attempted = True
        run_bank_schema_fixture("bank-schema-add", deadline)
        mismatch = develop_refusal_with_history(client, engine_id, locator,
            "SELECT id," + BANK_FIELD + " FROM " + BANK_SOURCE,
            "protection_schema_mismatch", deadline)
        mismatch["outlets"] = probe("protection_schema_mismatch", None)
    finally:
        if attempted:
            run_bank_schema_fixture("bank-schema-remove", deadline)
    after = _object(client.request("GET", "/api/v1/security/protection-enrollments/" + enrollment_id,
                                   (200,)).payload, "restored enrollment")
    if before.get("owner_progress") != after.get("owner_progress"):
        raise SuiteError("schema drift acceptance unexpectedly changed protection revisions")
    recovered = assert_bank_card_rows(develop_rows(client, engine_id, locator, deadline,
        "SELECT " + ",".join(BANK_FIELDS) + " FROM " + BANK_SOURCE + " ORDER BY id"), "schema restoration query")
    return {"operation_unsupported": unsupported, "schema_mismatch": mismatch,
            "schema_restored": True, "protection_revisions_unchanged": True, "recovered": recovered}


def exercise_bank_card_sql_pages(client: GatewayClient, name: str) -> dict[str, object]:
    rows = []
    cursor = ""
    seen = set()
    for index, count in enumerate([2, 2, 1]):
        page = {"limit": 2}
        if cursor:
            page["cursor"] = cursor
        payload = _object(client.request("POST", "/api/query/" + urllib.parse.quote(name, safe="") + "/query", (200,),
            {"select": BANK_FIELDS + ["copied_card", "copied_code"], "order_by": [{"field": "id", "direction": "asc"}], "page": page, "format": "json"}).payload, "SQL page result")
        data = _array(payload.get("data"), "SQL page rows")
        pagination = _object(payload.get("page"), "SQL page pagination")
        more = index < 2
        if len(data) != count or type(pagination.get("has_more")) is not bool or pagination["has_more"] != more:
            raise SuiteError("SQL service cursor page count or continuation differs")
        cursor = pagination.get("next_cursor", "")
        if not isinstance(cursor, str) or (more and (not cursor or cursor in seen)):
            raise SuiteError("SQL service cursor must advance")
        if not more and cursor:
            raise SuiteError("SQL service final page must not continue")
        seen.add(cursor)
        rows.extend(_object(row, "SQL page row") for row in data)
    if [normalize_id(row.get("id")) for row in rows] != ["1", "2", "3", "4", "5"]:
        raise SuiteError("SQL service cursor pages lost, duplicated or reordered rows")
    return {**assert_bank_card_mixed_rows(rows, "Service SQL cursor pages"), "pages": 3,
            "page_sizes": [2, 2, 1], "no_duplicate_or_missing_rows": True, "actual_source_contract_verified": True}


def bank_card_projections(enrollment: Mapping[str, object]) -> dict[str, object]:
    progress = _array(enrollment.get("owner_progress"), "bank-card Owner progress")
    if enrollment.get("state") != "active" or {p.get("consumer_owner") for p in progress if isinstance(p, dict)} != set(PROTECTION_OWNERS) or len(progress) != len(PROTECTION_OWNERS):
        raise SuiteError("bank-card Enrollment must have all required Owner projections")
    graph = next(p for p in progress if p.get("consumer_owner") == "graph")
    if graph.get("acknowledged") is not True or graph.get("projection_state") != "active" or not any(rule.get("action") == "graph_read" and rule.get("effect") == "deny" for rule in graph.get("rules", [])):
        raise SuiteError("Graph protection deny must be installed")
    evidence = {}
    for owner, action in OWNER_ACTIONS.items():
        matches = [p for p in progress if isinstance(p, dict) and p.get("consumer_owner") == owner]
        if len(matches) != 1:
            raise SuiteError("bank-card Owner progress is not unique")
        item = matches[0]
        rules = _array(item.get("rules"), "bank-card Owner rules")
        revision = item.get("revision")
        if (item.get("projection_state") != "active" or item.get("acknowledged") is not True
                or item.get("validity") != "valid"
                or not isinstance(revision, str) or not re.fullmatch(r"[0-9]{20}", revision)
                or int(revision) <= 0 or not item.get("published_cursor")
                or (action, "mask") not in {(r.get("action"), r.get("effect"))
                                            for r in rules if isinstance(r, dict)}):
            raise SuiteError("bank-card Owner did not acknowledge its current mask projection")
        try:
            uuid.UUID(str(item.get("projection_id")))
        except ValueError as error:
            raise SuiteError("bank-card projection ID is invalid") from error
        acknowledged = utc_timestamp(item.get("acknowledged_at"), "bank-card acknowledgement")
        discovered = utc_timestamp(enrollment.get("last_discovered_at"), "bank-card discovery time")
        if acknowledged < discovered:
            raise SuiteError("bank-card acknowledgement predates discovery")
        evidence[owner] = {"projection_id": item["projection_id"], "revision": revision,
                           "published_cursor": item["published_cursor"], "acknowledged": True,
                           "action": action, "effect": "mask"}
    return evidence


def assert_bank_card_discovery(client: GatewayClient, enrollment_id: str,
                               assessment_id: str, finding_id: str) -> dict[str, object]:
    findings = list_pages(client, "/api/v1/security/findings?" + urllib.parse.urlencode(
        {"enrollment_id": enrollment_id, "snapshot_scope": "current"}))
    if (len(findings) != 1 or findings[0].get("id") != finding_id
            or findings[0].get("detector_version") != BANK_DETECTOR
            or _object(findings[0].get("component"), "bank-card Finding component").get("key") != BANK_FIELD):
        raise SuiteError("bank-card discovery must find only the exact string field, excluding negative fields")
    assessment = _object(client.request("GET", "/api/v1/security/assessments/" + assessment_id,
                                        (200,)).payload, "bank-card Assessment")
    current = _object(assessment.get("current"), "bank-card Assessment revision")
    component = _object(current.get("component"), "bank-card assessed component")
    types = [item for item in definition_array(client, "/api/v1/security/sensitive-data-types")
             if item.get("code") == "bank_card"]
    if len(types) != 1:
        raise SuiteError("bank-card discovery requires its unique configured sensitive type")
    type_id = positive_int(types[0].get("id"), "bank-card sensitive type ID")
    if (assessment.get("id") != assessment_id or assessment.get("enrollment_id") != enrollment_id
            or positive_int(current.get("sensitive_data_type_id"), "bank-card Assessment type") != type_id
            or positive_int(findings[0].get("sensitive_data_type_id"), "bank-card Finding type") != type_id
            or current.get("conclusion") != "sensitive" or component.get("key") != BANK_FIELD
            or component.get("value_type") != "string"
            or component.get("path") != [{"name": BANK_FIELD, "container": "scalar"}]
            or not isinstance(component.get("schema_fingerprint"), str)
            or not component["schema_fingerprint"].startswith("sha256:")):
        raise SuiteError("bank-card Assessment must bind the actual Meta string field")
    return {"finding_id": finding_id, "assessment_id": assessment_id,
            "sensitive_data_type_id": str(type_id),
            "detector": BANK_DETECTOR, "component_key": BANK_FIELD,
            "meta_string_component_verified": True, "negative_fields_not_detected": True}


def exercise_bank_card_metadata(client: GatewayClient, source_engine_id: int,
                                target_engine_id: int, database: str, run_id: str,
                                identity: Mapping[str, object], deadline: float, enrolling_refusal: dict[str, object]) -> dict[str, object]:
    source = find_item(client, source_engine_id, database + "." + BANK_SOURCE, "table")
    target = find_item(client, target_engine_id, TARGET_SCHEMA + "." + BANK_TARGET, "table")
    locator = build_item_locator(source_engine_id, source)
    columns, rows = preview_rows(client, build_item_locator(target_engine_id, target))
    if columns != ["id"] or rows:
        raise SuiteError("bank-card Transfer target must start empty")
    columns, rows = preview_rows(client, locator)
    assert_bank_card_rows(rows, "Unprotected bank-card source control", columns, protected=False)
    enrollment_id, initialized = ensure_enrollment(client, source_engine_id, database + "." + BANK_SOURCE, locator)
    if not initialized:
        raise SuiteError("bank protection acceptance requires a fresh isolated enrollment")
    parent = build_schema_locator(target_engine_id, target)
    target_locator = build_item_locator(target_engine_id, target)
    def probe(reason, query):
        return bank_outlet_refusals(client, source_engine_id, target_engine_id, source, BANK_FIELDS, locator, parent, target_locator, reason, query, deadline, positive_int(identity["principal_id"], "ordinary principal"))
    assessment_id, confirmed, finding_id = ensure_detected_assessment(
        client, enrollment_id, deadline, BANK_FIELD, BANK_DETECTOR)
    discovery = assert_bank_card_discovery(client, enrollment_id, assessment_id, finding_id)
    wait_for_algorithm_projections(client, enrollment_id, deadline)
    enrollment = _object(client.request("GET", "/api/v1/security/protection-enrollments/" + enrollment_id,
                                        (200,)).payload, "bank-card Enrollment")
    projections = bank_card_projections(enrollment)
    refusal_causes = exercise_bank_card_refusal_causes(client, enrollment_id, source_engine_id, locator, deadline, probe)
    name = "addp-online-security-bank-" + run_suffix(run_id, "-")
    service_id = None
    sql_service_id = None
    computed_service_id = None
    tasks: list[int] = []
    failure: BaseException | None = None
    outputs: dict[str, object] = {}
    try:
        columns, rows = preview_rows(client, locator)
        outputs["manager"] = assert_bank_card_rows(rows, "Manager bank-card preview", columns)
        query = "SELECT " + ", ".join(BANK_FIELDS) + " FROM " + BANK_SOURCE + " ORDER BY id"
        outputs["develop"] = assert_bank_card_rows(
            develop_rows(client, source_engine_id, locator, deadline, query), "Develop bank-card query")
        develop_wildcard = {}
        for label, statement in {
            "unqualified": "SELECT * FROM " + BANK_SOURCE + " ORDER BY id",
            "table_alias": "SELECT b.* FROM " + BANK_SOURCE + " b ORDER BY b.id",
        }.items():
            develop_wildcard[label] = assert_bank_card_rows(
                develop_rows(client, source_engine_id, locator, deadline, statement),
                "Develop bank-card wildcard " + label)
            if develop_wildcard[label] != outputs["develop"]:
                raise SuiteError("Develop wildcard differs from direct-field protection")
        develop_mixed_wildcard = {}
        for label, statement in {
            "copy_after_star": "SELECT b.*,b." + BANK_FIELD + " AS copied_card,b.customer_code AS copied_code FROM " + BANK_SOURCE + " b ORDER BY b.id",
            "copy_before_star": "SELECT b." + BANK_FIELD + " AS copied_card,b.customer_code AS copied_code,b.* FROM " + BANK_SOURCE + " b ORDER BY b.id",
        }.items():
            develop_mixed_wildcard[label] = assert_bank_card_mixed_rows(
                develop_rows(client, source_engine_id, locator, deadline, statement),
                "Develop bank-card mixed wildcard " + label)
        develop_page_wildcard = {}
        for label, statement in {
            "outer_star": "SELECT w.* FROM (SELECT b.*,b." + BANK_FIELD + " AS copied_card,b.customer_code AS copied_code FROM " + BANK_SOURCE + " b WHERE b.id>=1 ORDER BY b.id LIMIT 100) w ORDER BY w.id LIMIT 100",
            "outer_direct": "SELECT " + ",".join("w." + field for field in BANK_FIELDS + ["copied_card", "copied_code"]) + " FROM (SELECT b.*,b." + BANK_FIELD + " AS copied_card,b.customer_code AS copied_code FROM " + BANK_SOURCE + " b) w ORDER BY w.id LIMIT 100",
        }.items():
            develop_page_wildcard[label] = assert_bank_card_mixed_rows(
                develop_rows(client, source_engine_id, locator, deadline, statement), "Develop wildcard page " + label)
        service = _object(client.request("POST", "/api/v1/service/query", (201,),
            service_payload(name, source_engine_id, locator, BANK_FIELDS)).payload, "bank-card Query Service")
        service_id = positive_int(service.get("id"), "bank-card service ID")
        outputs["service"] = assert_bank_card_rows(service_rows(client, name, BANK_FIELDS), "Service bank-card query")
        sql_name = name + "-sql-page"
        sql_service = _object(client.request("POST", "/api/v1/service/query", (201,),
            bank_card_sql_service_payload(sql_name, source_engine_id, source, locator)).payload, "bank-card SQL service")
        sql_service_id = positive_int(sql_service.get("id"), "bank-card SQL service ID")
        service_sql_page = exercise_bank_card_sql_pages(client, sql_name)
        computed_outputs = exercise_bank_card_computed_outputs(client, source_engine_id, locator, deadline)
        computed_name = name + "-derived"
        computed_service = _object(client.request("POST", "/api/v1/service/query", (201,),
            bank_card_computed_service_payload(computed_name, source_engine_id, source, locator)).payload, "bank-card computed SQL service")
        computed_service_id = positive_int(computed_service.get("id"), "bank-card computed SQL service ID")
        refusal = client.request("POST", "/api/query/" + urllib.parse.quote(computed_name, safe="") + "/query", (403,),
            {"select": ["id", "computed"], "order_by": [{"field": "id", "direction": "asc"}], "page": {"limit": 2}, "format": "json"})
        validate_service_protection_refusal(refusal, "protection_computed_output_unsupported")
        computed_outputs["service_refusal"] = {"http_status": 403, "error_code": "data_protection_required", "result_absent": True}
        computed_outputs["transfer_refusal"] = postgres_query_transfer_refusal(client, target_engine_id, parent,
            target_locator, "protection_computed_output_unsupported", deadline, positive_int(identity["principal_id"], "ordinary principal"))

        task_id, execution = create_and_run_task(client,
            transfer_payload("addp_online_security_bank_" + run_suffix(run_id, "_"), locator,
                             build_schema_locator(target_engine_id, target), BANK_TARGET), deadline, tasks)
        execution_id = execution.get("execution_id")
        try:
            if str(uuid.UUID(str(execution_id))) != execution_id:
                raise ValueError
        except (ValueError, TypeError, AttributeError) as error:
            raise SuiteError("bank-card Transfer execution UUID is invalid") from error
        if (execution.get("status") != "success" or positive_int(execution.get("task_id"), "bank task") != task_id
                or positive_int(execution.get("trigger_by"), "bank initiator") != positive_int(identity["principal_id"], "ordinary user")
                or nonnegative_int(execution.get("records_read"), "bank rows read") != 5
                or nonnegative_int(execution.get("records_written"), "bank rows written") != 5):
            raise SuiteError("bank-card Transfer execution provenance or counts differ")
        scan = wait_for_postgres_item_scan(client, target_engine_id, BANK_TARGET, deadline)
        target = find_item(client, target_engine_id, TARGET_SCHEMA + "." + BANK_TARGET, "table")
        columns, rows = preview_rows(client, build_item_locator(target_engine_id, target))
        outputs["transfer"] = {**assert_bank_card_rows(rows, "Transfer bank-card target", columns),
            "execution_id": execution_id, "task_id": task_id, "records_read": 5, "records_written": 5,
            "same_user_verified": True, "target_empty_before": True, "target_output_verified": True,
            "target_rescan_execution_id": scan}
    except BaseException as error:
        failure = error
    cleanup_errors = []
    for cleanup in (lambda: cleanup_tasks(client, tasks), lambda: cleanup_service(client, service_id), lambda: cleanup_service(client, sql_service_id), lambda: cleanup_service(client, computed_service_id)):
        try:
            cleanup()
        except BaseException as error:
            cleanup_errors.append(str(error))
    if cleanup_errors:
        raise SuiteError("bank-card owned resource cleanup failed: " + "; ".join(cleanup_errors)) from failure
    if failure:
        raise failure
    return {**discovery, "enrollment_id": enrollment_id, "enrollment_initialized": initialized,
            "unprotected_source_verified": True,
            "finding_confirmed": confirmed, "source_table": database + "." + BANK_SOURCE,
            "target_table": TARGET_SCHEMA + "." + BANK_TARGET, "service_id": service_id,
            "algorithm": STRUCTURED_MASK_ALGORITHM, "projections": projections, "owners": outputs,
            "develop_wildcard": develop_wildcard,
            "develop_mixed_wildcard": develop_mixed_wildcard,
            "develop_page_wildcard": develop_page_wildcard, "service_sql_page": service_sql_page,
            "computed_outputs": computed_outputs, "computed_service_deleted": True,
            "refusal_causes": {"not_ready": enrolling_refusal, **refusal_causes},
            "task_deleted": True, "service_deleted": True, "sql_service_deleted": True, "temporary_execution_resources": 11,
            "temporary_execution_resource_residuals": 0}



def role_projection(client: GatewayClient, enrollment_id: str, owner: str = "service") -> dict[str, object]:
    enrollment = _object(client.request("GET", "/api/v1/security/protection-enrollments/" + enrollment_id,
                                        (200,)).payload, "role cursor Enrollment")
    matches = [item for item in _array(enrollment.get("owner_progress"), "role cursor owner progress")
               if isinstance(item, dict) and item.get("consumer_owner") == owner]
    if enrollment.get("state") != "active" or len(matches) != 1:
        raise SuiteError("role cursor requires one active Owner projection")
    progress = matches[0]
    if (progress.get("projection_state") != "active"
            or not isinstance(progress.get("revision"), str)
            or re.fullmatch(r"[0-9]{20}", progress["revision"]) is None
            or int(progress["revision"]) <= 0
            or any(not isinstance(progress.get(key), str) or not progress[key]
                   for key in ("projection_id", "published_cursor"))):
        raise SuiteError("role cursor Owner projection identity is incomplete")
    return {key: progress.get(key) for key in ("projection_id", "revision", "published_cursor", "acknowledged")}


def wait_role_projection(client: GatewayClient, enrollment_id: str,
                                 previous: Mapping[str, object], deadline: float, owner: str = "service") -> dict[str, object]:
    while time.monotonic() < deadline:
        current = role_projection(client, enrollment_id, owner)
        if current["projection_id"] != previous["projection_id"]:
            raise SuiteError("role cursor Owner projection identity changed")
        if (int(current["revision"]) > int(previous["revision"])
                and current["published_cursor"] != previous["published_cursor"]
                and current["acknowledged"] is True):
            return current
        time.sleep(1)
    raise SuiteError("role cursor Owner projection did not acknowledge a new revision")


def service_role_query_request(fields: Iterable[str], cursor: str = "", *,
                               parameters: Mapping[str, object] | None = None, format_name: str = "json", page_limit: int = 4) -> dict[str, object]:
    request = {"select": list(fields), "order_by": [{"field": "id", "direction": "asc"}],
               "page": {"limit": page_limit, **({"cursor": cursor} if cursor else {})}, "format": format_name}
    if parameters is not None:
        request["parameters"] = dict(parameters)
    return request


def assert_service_role_page(client: GatewayClient, path: str, expected_ids: list[str],
                             role_selected: bool, cursor: str = "", *,
                             output_sources: Mapping[str, str] | None = None,
                             parameters: Mapping[str, object] | None = None, page_limit: int = 4,
                             verify_pagination_headers: bool = False,
                             expected_output: Mapping[str, Mapping[str, object]] | None = None) -> tuple[dict[str, object], str, str]:
    output_sources = output_sources if output_sources is not None else {field: field for field in BANK_FIELDS}
    fields = list(output_sources)
    request = service_role_query_request(fields, cursor, parameters=parameters, page_limit=page_limit)
    response = client.request("POST", path, (200,), request)
    json_cache = export_no_store(response)
    if not isinstance(response.content_type, str) or response.content_type.split(";", 1)[0].strip().lower() != "application/json":
        raise SuiteError("role cursor JSON response has an incorrect Content-Type")
    payload = _object(response.payload, "role cursor JSON page")
    rows = [_object(row, "role cursor row") for row in _array(payload.get("data"), "role cursor data")]
    if [normalize_id(row.get("id")) for row in rows] != expected_ids:
        raise SuiteError("role cursor page lost, duplicated or reordered rows")
    page = _object(payload.get("page"), "role cursor page")
    more = expected_ids[-1] != "5"
    next_cursor = page.get("next_cursor", "")
    version = payload.get("service_version")
    if (page.get("has_more") is not more or not isinstance(next_cursor, str)
            or bool(next_cursor) != more or (more and next_cursor == cursor)
            or not isinstance(version, str) or not version):
        raise SuiteError("role cursor pagination or service version is invalid")
    protected_fields = {name for name, source in output_sources.items() if source == BANK_FIELD}
    for key, row in zip(expected_ids, rows):
        if expected_output is None:
            original = BANK_SOURCE_VALUES[key]
            protected = ("*" * len(original) if original else None) if role_selected else BANK_MASKED[key]
            source = {"id": key, "customer_code": "CUST-1000" + key, BANK_FIELD: protected,
                      "bank_account_no": "account-" + key, "card_id": "card-" + key,
                      "bank_card_verified": "verified-" + key, "credit_card_number": str(100 + int(key))}
            expected = {output: source[source_name] for output, source_name in output_sources.items()}
            optional = protected_fields
        else:
            expected = expected_output[key]
            optional = {field for field in fields if expected[field] is None}
        allowed = [set(fields)] + ([set(fields) - optional] if key == "5" else [])
        if set(row) not in allowed:
            raise SuiteError("role cursor output field identities or suppressed aliases differ from the fixture")
        for output, source_name in output_sources.items():
            actual = normalize_id(row.get(output)) if source_name in {"id", "credit_card_number"} else row.get(output)
            if actual != expected[output]:
                raise SuiteError("role cursor protected or adjacent field differs from the independent fixture")
    csv_response = client.request("POST", path, (200,), dict(request, format="csv"), raw_response=True)
    csv_cache = export_no_store(csv_response)
    if not isinstance(csv_response.content_type, str) or csv_response.content_type.split(";", 1)[0].strip().lower() != "text/csv":
        raise SuiteError("role cursor CSV response has an incorrect Content-Type")
    if verify_pagination_headers and (csv_response.pagination_versions != (version,)
            or csv_response.pagination_has_more != (str(more).lower(),)):
        raise SuiteError("CSV pagination headers must uniquely match the corresponding JSON page")
    if not isinstance(csv_response.payload, bytes):
        raise SuiteError("role cursor CSV response must be bytes")
    try:
        reader = csv.DictReader(io.StringIO(csv_response.payload.decode("utf-8-sig")))
        csv_rows = list(reader)
    except (UnicodeError, csv.Error) as error:
        raise SuiteError("role cursor CSV is malformed") from error
    expected_csv = [{field: "" if row.get(field) is None else str(row[field]) for field in fields} for row in rows]
    if reader.fieldnames != fields or csv_rows != expected_csv:
        raise SuiteError("role cursor CSV fields, protected values or empty cells differ from JSON")
    return ({"json_http_status": response.status, "csv_http_status": csv_response.status,
             "json_cache_control": json_cache, "csv_cache_control": csv_cache,
             "csv_sha256": hashlib.sha256(csv_response.payload).hexdigest(),
             "rows": len(rows), "ids": expected_ids, "protected_values_verified": True,
             "non_sensitive_fields_preserved": True, "csv_empty_cells_verified": True,
             "has_more": more, "service_version": version, "page_limit": page_limit,
             **({"csv_pagination_headers_verified": True} if verify_pagination_headers else {})}, next_cursor, version)


def assert_service_role_refusal(response: SUPPORT.Response) -> dict[str, object]:
    export_no_store(response)
    payload = _object(response.payload, "role cursor refusal")
    if (response.status != 409 or set(payload) != {"error", "error_code"}
            or payload.get("error_code") != "query_protection_choice_invalid"
            or not isinstance(payload.get("error"), str) or not payload["error"].strip()):
        raise SuiteError("role cursor must refuse with exact 409 choice-invalid and no result")
    return {"http_status": response.status, "error_code": payload["error_code"], "result_absent": True}


def service_subject_role_observation(client: GatewayClient, identity: Mapping[str, object]) -> dict[str, object]:
    roles = _object(client.request("GET", "/api/v1/system/auth/subject-roles", (200,)).payload, "own roles")
    keys = roles.get("role_keys")
    now = datetime.now(timezone.utc)
    if (roles.get("tenant_id") != identity["tenant_id"] or roles.get("actor_principal_id") != identity["principal_id"]
            or not isinstance(keys, list) or not keys or not all(isinstance(key, str) for key in keys)
            or keys != sorted(set(keys)) or any(key in FORBIDDEN_ADMIN_ROLES for key in keys)
            or any(not isinstance(roles.get(key), str) or not roles[key] for key in ("tenant_membership_id", "authorization_version"))
            or utc_timestamp(roles.get("expires_at"), "own roles expiry") <= now
            or utc_timestamp(roles.get("observed_at"), "own roles observation") > now + timedelta(minutes=1)):
        raise SuiteError("role cursor requires the same ordinary current Tenant User")
    return roles


def service_subject_roles(client: GatewayClient, identity: Mapping[str, object]) -> dict[str, object]:
    roles = service_subject_role_observation(client, identity)
    return {key: roles.get(key) for key in ("tenant_id", "actor_principal_id", "tenant_membership_id", "authorization_version", "role_keys")}


def create_role_policy(client: GatewayClient, assessment_id: str, role_keys: list[str], owner: str = "service") -> dict[str, object]:
    action = OWNER_ACTIONS[owner]
    previous = [policy for policy in list_pages(client, "/api/v1/security/protection-policies")
                if policy.get("assessment_id") == assessment_id and policy.get("consumer_owner") == owner
                and policy.get("action") == action]
    if len(previous) > 1 or any(policy.get("state") != "revoked" for policy in previous):
        raise SuiteError("role fixture must not take over an active Owner Policy")
    body = {
        "effect": "mask", "algorithm": STRUCTURED_MASK_ALGORITHM,
        "parameters": {"prefix_runes": 1, "suffix_runes": 1, "mask_rune": "*"},
        "invalid_value_effect": "suppress", "rationale": "Disposable Owner role option acceptance",
        "role_options": [{"name": "Online cursor full mask", "role_keys": role_keys,
                          "decision": {"effect": "mask", "algorithm": STRUCTURED_MASK_ALGORITHM,
                                       "parameters": {"prefix_runes": 0, "suffix_runes": 0, "mask_rune": "*"},
                                       "invalid_value_effect": "suppress"}}],
    }
    if previous:
        return _object(client.request("PUT", "/api/v1/security/protection-policies/" + str(previous[0]["id"]),
            (200,), dict(body, version=previous[0]["version"])).payload, "role Policy reactivation")
    return _object(client.request("POST", "/api/v1/security/protection-policies", (201,),
        dict(body, assessment_id=assessment_id, consumer_owner=owner, action=action)).payload, "role cursor Policy")

def role_choice_target(source: Mapping[str, object]) -> dict[str, object]:
    return {"owner_module": "meta", "resource_type": "data_item", "resource_identity": source["fingerprint"]}


def role_choice_from_candidate(field: Mapping[str, object], target: Mapping[str, object],
        component: str, policy: Mapping[str, object], *, eligible: bool = True) -> dict[str, object]:
    policy_id = str(policy["id"])
    saved_options = _array(_object(policy.get("current"), "role Policy current").get("role_options"), "saved role options")
    if len(saved_options) != 1:
        raise SuiteError("role cursor Policy did not create exactly one server-owned option")
    option_id = _object(saved_options[0], "saved role option").get("id")
    try:
        if str(uuid.UUID(str(option_id))) != option_id:
            raise ValueError
    except (ValueError, TypeError, AttributeError) as error:
        raise SuiteError("role cursor Policy did not return a canonical option UUID") from error
    options = [{"id": option_id, "name": "Online cursor full mask"}] if eligible else []
    if (field.get("target") != target or field.get("component_key") != component or field.get("policy_id") != policy_id
            or positive_int(field.get("policy_revision"), "role policy revision") != positive_int(policy.get("current_revision"), "Policy revision")
            or field.get("options") != options):
        raise SuiteError("role cursor choice does not bind this source, qualification and Policy revision")
    return {"target": target, "component_key": component, "selection": {
        "policy_id": policy_id, "assessment_revision": positive_int(field.get("assessment_revision"), "Assessment revision"),
        "policy_revision": positive_int(field["policy_revision"], "Policy revision"), "option_id": option_id}}


def owner_role_choice(client: GatewayClient, locator: str, source: Mapping[str, object], policy: Mapping[str, object], owner: str = "service", engine_id: int | None = None, *, service_sql: str | None = None, parameters: Mapping[str, object] | None = None, component: str = BANK_FIELD) -> dict[str, object]:
    if owner == "service":
        request = ({"config_type": "table", "target_locator": locator} if service_sql is None else
                   {"config_type": "sql", "engine_id": positive_int(engine_id, "SQL role engine"), "sql": service_sql, "parameters": dict(parameters or {})})
        options = _object(client.request("POST", "/api/v1/service/query-protection-options", (200,), request).payload, "Owner role options")
        if service_sql is not None and len(_array(options.get("fields"), "SQL role fields")) != 1:
            raise SuiteError("SQL aliases must expose exactly one source field choice")
    else:
        option_path = "/source-protection-options?" if owner == "transfer" else "/query-protection-options?"
        options = _object(client.request("GET", "/api/v1/" + owner + option_path +
            urllib.parse.urlencode({("source_locator" if owner == "transfer" else "target_locator"): locator,
                                   **({"engine_id": engine_id} if owner == "develop" else {})}), (200,)).payload, "Owner role options")
    matches = [field for field in _array(options.get("fields"), "Owner role fields")
               if isinstance(field, dict) and field.get("component_key") == component]
    if len(matches) != 1:
        raise SuiteError("role cursor requires exactly one matching source field")
    return role_choice_from_candidate(matches[0], role_choice_target(source), component, policy)


def restore_service_default(client: GatewayClient, service_path: str, query_path: str, choice: Mapping[str, object], retained: Mapping[str, object], *,
                            output_sources: Mapping[str, str] | None = None,
                            parameters: Mapping[str, object] | None = None,
                            expected_output: Mapping[str, Mapping[str, object]] | None = None,
                            verify_pagination_headers: bool = False) -> tuple[dict[str, object], str]:
    def definition():
        return _object(client.request("GET", service_path, (200,)).payload, "role cursor saved Service")
    if retained.get("status") != "inactive":
        client.request("PUT", service_path, (200,), {"version": retained["version"], "status": "inactive"})
    stopped = definition()
    if stopped.get("status") != "inactive" or stopped["data_config"].get("protection_choices") != [choice]:
        raise SuiteError("role cursor pure stop must retain the invalid choice")
    publish_protection_change(client, service_path, {"version": stopped["version"],
        "data_config": {"protection_choices": []}})
    cleared = definition()
    if cleared["data_config"].get("protection_choices") != [] or cleared.get("status") != "inactive":
        raise SuiteError("role cursor explicit removal did not persist")
    client.request("PUT", service_path, (200,), {"version": cleared["version"], "status": "active"})
    recovery, recovered_cursor, recovered_version = assert_service_role_page(client, query_path, ["1", "2", "3", "4"], False,
        output_sources=output_sources, parameters=parameters, expected_output=expected_output,
        verify_pagination_headers=verify_pagination_headers)
    recovered_last, _, last_version = assert_service_role_page(client, query_path, ["5"], False, recovered_cursor,
        output_sources=output_sources, parameters=parameters, expected_output=expected_output,
        verify_pagination_headers=verify_pagination_headers)
    recovery.update(continuation=recovered_last, total_rows=5)
    if last_version != recovered_version:
        raise SuiteError("default recovery pagination changed its Service version")
    return recovery, recovered_version


def cleanup_service_role_resources(client: GatewayClient, policy_id: str | None, service_id: int | None, cause: BaseException | None = None) -> dict[str, object]:
    final_policy = {}
    cleanup_errors = []
    if policy_id is not None:
        try:
            path = "/api/v1/security/protection-policies/" + policy_id
            current = _object(client.request("GET", path, (200,)).payload, "role Policy cleanup")
            if current.get("state") == "active":
                client.request("DELETE", path, (200,), {"version": current["version"], "rationale": "Disposable role cursor cleanup"})
            final_policy = _object(client.request("GET", path, (200,)).payload, "revoked role Policy")
            if final_policy.get("state") != "revoked":
                raise SuiteError("role cursor Policy cleanup left an active option")
        except BaseException as error:
            cleanup_errors.append(str(error))
    try:
        cleanup_service(client, service_id)
    except BaseException as error:
        cleanup_errors.append(str(error))
    if cleanup_errors:
        raise SuiteError("role cursor cleanup failed: " + "; ".join(cleanup_errors)) from cause
    return final_policy


def assert_service_parameter_refusal(response: SUPPORT.Response) -> dict[str, object]:
    error = _object(response.payload, "SQL parameter refusal")
    if (response.status != 400 or set(error) != {"error", "error_code"}
            or error.get("error_code") != "invalid_structured_query"
            or not isinstance(error.get("error"), str) or not error["error"].strip()
            or not isinstance(response.content_type, str)
            or response.content_type.split(";", 1)[0].strip().lower() != "application/json"):
        raise SuiteError("SQL parameter error must be exact 400 structured-query, not a protection refusal or result")
    return {"http_status": 400, "error_code": "invalid_structured_query",
            "result_absent": True, "cache_control": export_no_store(response)}


def service_role_parameter_boundaries(client: GatewayClient, query_path: str, cursor: str,
                                      version: str, selected: bool, *, defaulted: bool = False) -> dict[str, object]:
    default_resolution = {}
    if defaulted:
        omitted, omitted_cursor, omitted_version = assert_service_role_page(
            client, query_path, ["1", "2", "3", "4"], selected, output_sources=BANK_ROLE_SQL_OUTPUTS)
        explicit, explicit_cursor, explicit_version = assert_service_role_page(
            client, query_path, ["1", "2", "3", "4"], selected, output_sources=BANK_ROLE_SQL_OUTPUTS, parameters={"minimum_id": 1})
        omitted_next, _, omitted_next_version = assert_service_role_page(
            client, query_path, ["5"], selected, omitted_cursor, output_sources=BANK_ROLE_SQL_OUTPUTS, parameters={"minimum_id": 1})
        explicit_next, _, explicit_next_version = assert_service_role_page(
            client, query_path, ["5"], selected, explicit_cursor, output_sources=BANK_ROLE_SQL_OUTPUTS)
        if (any(value != version for value in (omitted_version, explicit_version, omitted_next_version, explicit_next_version))
                or omitted["csv_sha256"] != explicit["csv_sha256"]
                or omitted_next["csv_sha256"] != explicit_next["csv_sha256"]):
            raise SuiteError("optional parameter omission and explicit default must share result bytes and cursor binding")
        default_resolution = {"omitted_member_first": omitted, "explicit_default_first": explicit,
            "omitted_cursor_explicit_continuation": omitted_next, "explicit_cursor_omitted_continuation": explicit_next,
            "resolved_default_equivalence_verified": True}
    alternate, _, alternate_version = assert_service_role_page(
        client, query_path, ["2", "3", "4", "5"], selected,
        output_sources=BANK_ROLE_SQL_OUTPUTS, parameters={"minimum_id": 2})
    if alternate_version != version:
        raise SuiteError("runtime parameter values changed the published Service version")
    refusals = {}
    probes = {"cursor_parameter_changed": ({"minimum_id": 2}, cursor),
              "required_missing": ({}, ""), "undeclared": ({"minimum_id": 1, "undeclared": 1}, ""),
              "invalid_scalar": ({"minimum_id": {"not_a_scalar": True}}, "")}
    if defaulted:
        probes.pop("required_missing")
        probes.update(explicit_null=({"minimum_id": None}, ""), boolean_scalar=({"minimum_id": True}, ""),
                      empty_string=({"minimum_id": ""}, ""))
    for name, (values, probe_cursor) in probes.items():
        refusals[name] = {}
        for format_name in ("json", "csv"):
            response = client.request("POST", query_path, (400,), service_role_query_request(
                BANK_ROLE_SQL_OUTPUTS, probe_cursor, parameters=values, format_name=format_name))
            refusals[name][format_name] = assert_service_parameter_refusal(response)
    return {"alternate_value_output": alternate, "refusals": refusals,
            "published_service_version_unchanged": True, "continuation_parameters_bound": True,
            **({"default_resolution": default_resolution} if defaulted else {})}


def verify_service_string_default_revision(client: GatewayClient, service_path: str,
        query_path: str, before: dict[str, object], old_cursor: str, old_version: str,
        prior_output: Mapping[str, object]) -> dict[str, object]:
    old_values = {"minimum_id": 2, "minimum_code": "CUST-10001"}
    new_values = {"minimum_id": 2, "minimum_code": "CUST-10003"}

    def read(ids, values=None, cursor="", limit=2):
        return assert_service_role_page(client, query_path, ids, False, cursor,
            output_sources=BANK_ROLE_SQL_OUTPUTS, parameters=values, page_limit=limit,
            verify_pagination_headers=True)

    control, control_cursor, control_version = read(["3", "4"], new_values)
    control_last, _, control_last_version = read(["5"], new_values, control_cursor)
    reference, _, reference_version = read(["3", "4", "5"], new_values, limit=4)
    if any(value != old_version for value in (control_version, control_last_version, reference_version)):
        raise SuiteError("string default control changed the published version")
    invalid_updates = {}
    for label, values in (("null", {"minimum_code": None}), ("numeric", {"minimum_code": 3}),
            ("boolean", {"minimum_code": True}), ("empty", {"minimum_code": ""}),
            ("outside_options", {"minimum_code": "CUST-10002"}),
            ("mixed_partial_invalid", {"minimum_id": 1, "minimum_code": "CUST-10002"})):
        response = client.request("PUT", service_path + "/draft", (400,), {"version": before["version"], "named_parameter_defaults": values})
        error = _object(response.payload, "rejected string default update")
        if (response.status != 400 or set(error) != {"error", "error_code"}
                or error.get("error_code") != "invalid_named_parameter_defaults"
                or not isinstance(error.get("error"), str) or not error["error"].strip()
                or not isinstance(response.content_type, str)
                or response.content_type.split(";", 1)[0].strip().lower() != "application/json"):
            raise SuiteError("invalid string default must be exact localized 400 without results")
        if _object(client.request("GET", service_path, (200,)).payload, "unchanged string definition") != before:
            raise SuiteError("invalid string default mutated the definition or version")
        invalid_updates[label] = {"http_status": 400, "error_code": "invalid_named_parameter_defaults",
            "result_absent": True, "complete_definition_unchanged": True}
    retained, _, retained_version = read(["4", "5"], cursor=old_cursor)
    if retained_version != old_version:
        raise SuiteError("rejected string default invalidated the original cursor")
    publish_protection_change(client, service_path, {"version": before["version"],
        "named_parameter_defaults": {"minimum_code": "CUST-10003"}})
    after = _object(client.request("GET", service_path, (200,)).payload, "updated string default")
    expected = copy.deepcopy(before)
    expected["named_parameters"][1]["default"] = "CUST-10003"
    ignored = {"version", "updated_at", "service_version"}
    if (positive_int(after.get("version"), "string default Service version") <= before["version"]
            or {k: v for k, v in after.items() if k not in ignored} != {k: v for k, v in expected.items() if k not in ignored}):
        raise SuiteError("string default update changed immutable declarations or did not persist")
    old_refusals = {}
    for label, values in (("omitted", None), ("explicit_old_defaults", old_values)):
        old_refusals[label] = {}
        for fmt in ("json", "csv"):
            old_refusals[label][fmt] = assert_service_parameter_refusal(client.request("POST", query_path, (400,),
                service_role_query_request(BANK_ROLE_SQL_OUTPUTS, old_cursor, parameters=values, format_name=fmt, page_limit=2)))
    omitted, omitted_cursor, version = read(["3", "4"])
    omitted_last, _, last_version = read(["5"], new_values, omitted_cursor)
    explicit, explicit_cursor, explicit_version = read(["3", "4"], new_values)
    explicit_last, _, explicit_last_version = read(["5"], cursor=explicit_cursor)
    new_reference, _, new_reference_version = read(["3", "4", "5"], limit=4)
    prior, _, prior_version = read(["2", "3", "4", "5"], old_values, limit=4)
    joined = omitted["ids"] + omitted_last["ids"]
    if (version == old_version or any(value != version for value in (last_version, explicit_version,
            explicit_last_version, new_reference_version, prior_version))
            or joined != reference["ids"] or joined != new_reference["ids"] or len(set(joined)) != 3
            or joined != sorted(joined, key=int) or explicit["ids"] + explicit_last["ids"] != joined
            or len({control["csv_sha256"], omitted["csv_sha256"], explicit["csv_sha256"]}) != 1
            or len({control_last["csv_sha256"], omitted_last["csv_sha256"], explicit_last["csv_sha256"]}) != 1
            or reference["csv_sha256"] != new_reference["csv_sha256"] or prior["csv_sha256"] != prior_output["csv_sha256"]):
        raise SuiteError("string default output or continuation differs from protected reference")
    changed_refusals = {}
    for label, values in (("integer_parameter_changed", {**new_values, "minimum_id": 1}),
                          ("string_parameter_changed", old_values)):
        changed_refusals[label] = {}
        for fmt in ("json", "csv"):
            changed_refusals[label][fmt] = assert_service_parameter_refusal(client.request("POST", query_path, (400,),
                service_role_query_request(BANK_ROLE_SQL_OUTPUTS, omitted_cursor, parameters=values, format_name=fmt, page_limit=2)))
    response = client.request("PUT", service_path + "/draft", (409,), {"version": before["version"],
        "named_parameter_defaults": {"minimum_code": "CUST-10001"}})
    error = _object(response.payload, "stale string default revision")
    if (response.status != 409 or set(error) != {"error", "error_code"}
            or error.get("error_code") != "resource_version_conflict"
            or not isinstance(error.get("error"), str) or not error["error"].strip()
            or not isinstance(response.content_type, str)
            or response.content_type.split(";", 1)[0].strip().lower() != "application/json"
            or _object(client.request("GET", service_path, (200,)).payload, "final string default") != after):
        raise SuiteError("stale string default must reject without mutating published state")
    return {"invalid_default_updates": invalid_updates, "unchanged_default_cursor": retained,
        "old_cursor_refusals": old_refusals, "omitted_first": omitted, "omitted_cursor_explicit_second": omitted_last,
        "explicit_first": explicit, "explicit_cursor_omitted_second": explicit_last,
        "before_revision_first": control, "before_revision_second": control_last,
        "reference_output": new_reference, "explicit_old_value_new_query": prior,
        "changed_parameter_refusals": changed_refusals, "combined_ids": joined,
        "reference_rows_verified": True, "csv_pagination_headers_verified": True,
        "option_domains_preserved": True, "immutable_declarations_preserved": True,
        "service_version_changed": True, "runtime_queries_unchanged": True,
        "stale_update": {"http_status": 409, "error_code": "resource_version_conflict", "complete_definition_unchanged": True}}


def verify_service_published_default_revision(client: GatewayClient, service_path: str,
        query_path: str, before: dict[str, object], old_cursor: str, old_version: str) -> dict[str, object]:
    control_first, control_cursor, control_version = assert_service_role_page(client, query_path, ["2", "3"], False,
        output_sources=BANK_ROLE_SQL_OUTPUTS, parameters={"minimum_id": 2, "minimum_code": "CUST-10001"}, page_limit=2, verify_pagination_headers=True)
    control_second, _, control_last_version = assert_service_role_page(client, query_path, ["4", "5"], False, control_cursor,
        output_sources=BANK_ROLE_SQL_OUTPUTS, parameters={"minimum_id": 2, "minimum_code": "CUST-10001"}, page_limit=2, verify_pagination_headers=True)
    if control_version != old_version or control_last_version != old_version:
        raise SuiteError("pre-revision continuation changed the published version")
    invalid_default_updates = {}
    for label, values in (("integer_outside_options", {"minimum_id": 3}),
                          ("string_outside_options", {"minimum_code": "CUST-10002"}),
                          ("mixed_partial_invalid", {"minimum_id": 2, "minimum_code": "CUST-10002"})):
        response = client.request("PUT", service_path + "/draft", (400,), {"version": before["version"], "named_parameter_defaults": values})
        error = _object(response.payload, "rejected option default update")
        if (response.status != 400 or set(error) != {"error", "error_code"}
                or error.get("error_code") != "invalid_named_parameter_defaults"
                or not isinstance(error.get("error"), str) or not error["error"].strip()
                or not isinstance(response.content_type, str)
                or response.content_type.split(";", 1)[0].strip().lower() != "application/json"):
            raise SuiteError("out-of-domain default must be exact localized 400 without result data")
        if _object(client.request("GET", service_path, (200,)).payload, "unchanged rejected default definition") != before:
            raise SuiteError("rejected option default update mutated the definition, labels or version")
        invalid_default_updates[label] = {"http_status": 400, "error_code": "invalid_named_parameter_defaults",
            "result_absent": True, "complete_definition_unchanged": True}
    unchanged_default_cursor, _, unchanged_version = assert_service_role_page(client, query_path, ["5"], False, old_cursor,
        output_sources=BANK_ROLE_SQL_OUTPUTS, verify_pagination_headers=True)
    if unchanged_version != old_version:
        raise SuiteError("rejected option update invalidated the original default cursor")
    publish_protection_change(client, service_path, {"version": before["version"], "named_parameter_defaults": {"minimum_id": 2}})
    after = _object(client.request("GET", service_path, (200,)).payload, "updated published default")
    expected = copy.deepcopy(before)
    expected["named_parameters"][0]["default"] = 2
    ignored = {"version", "updated_at", "service_version"}
    if (positive_int(after.get("version"), "updated Service version") <= before["version"]
            or {k: v for k, v in after.items() if k not in ignored} != {k: v for k, v in expected.items() if k not in ignored}):
        raise SuiteError("published default edit changed immutable declarations or did not persist")
    refusals = {}
    for label, parameters in (("omitted", None), ("explicit_old_default", {"minimum_id": 1})):
        refusals[label] = {}
        for format_name in ("json", "csv"):
            response = client.request("POST", query_path, (400,), service_role_query_request(
                BANK_ROLE_SQL_OUTPUTS, old_cursor, parameters=parameters, format_name=format_name))
            refusals[label][format_name] = assert_service_parameter_refusal(response)
    omitted, _, version = assert_service_role_page(client, query_path, ["2", "3", "4", "5"], False,
        output_sources=BANK_ROLE_SQL_OUTPUTS, verify_pagination_headers=True)
    explicit, _, explicit_version = assert_service_role_page(client, query_path, ["2", "3", "4", "5"], False,
        output_sources=BANK_ROLE_SQL_OUTPUTS, parameters={"minimum_id": 2})
    prior, cursor, prior_version = assert_service_role_page(client, query_path, ["1", "2", "3", "4"], False,
        output_sources=BANK_ROLE_SQL_OUTPUTS, parameters={"minimum_id": 1})
    last, _, last_version = assert_service_role_page(client, query_path, ["5"], False, cursor,
        output_sources=BANK_ROLE_SQL_OUTPUTS, parameters={"minimum_id": 1})
    if (version == old_version or any(v != version for v in (explicit_version, prior_version, last_version))
            or omitted["csv_sha256"] != explicit["csv_sha256"]):
        raise SuiteError("updated defaults must change cursor version and retain current masking for all inputs")
    omitted_first, omitted_cursor, first_version = assert_service_role_page(client, query_path, ["2", "3"], False,
        output_sources=BANK_ROLE_SQL_OUTPUTS, page_limit=2, verify_pagination_headers=True)
    omitted_second, _, second_version = assert_service_role_page(client, query_path, ["4", "5"], False, omitted_cursor,
        output_sources=BANK_ROLE_SQL_OUTPUTS, parameters={"minimum_id": 2, "minimum_code": "CUST-10001"}, page_limit=2, verify_pagination_headers=True)
    explicit_first, explicit_cursor, explicit_first_version = assert_service_role_page(client, query_path, ["2", "3"], False,
        output_sources=BANK_ROLE_SQL_OUTPUTS, parameters={"minimum_id": 2, "minimum_code": "CUST-10001"}, page_limit=2, verify_pagination_headers=True)
    explicit_second, _, explicit_second_version = assert_service_role_page(client, query_path, ["4", "5"], False, explicit_cursor,
        output_sources=BANK_ROLE_SQL_OUTPUTS, page_limit=2, verify_pagination_headers=True)
    joined = omitted_first["ids"] + omitted_second["ids"]
    if (joined != omitted["ids"] or len(set(joined)) != 4 or joined != sorted(joined, key=int)
            or explicit_first["ids"] + explicit_second["ids"] != joined
            or any(v != version for v in (first_version, second_version, explicit_first_version, explicit_second_version))
            or len({control_first["csv_sha256"], omitted_first["csv_sha256"], explicit_first["csv_sha256"]}) != 1
            or len({control_second["csv_sha256"], omitted_second["csv_sha256"], explicit_second["csv_sha256"]}) != 1):
        raise SuiteError("new-default continuation differs from the independent four-row reference or prior CSV")
    changed_parameter_refusals = {}
    for label, values in (("integer_parameter_changed", {"minimum_id": 1}),
                          ("string_parameter_changed", {"minimum_id": 2, "minimum_code": "CUST-10003"})):
        changed_parameter_refusals[label] = {}
        for format_name in ("json", "csv"):
            response = client.request("POST", query_path, (400,), service_role_query_request(BANK_ROLE_SQL_OUTPUTS,
                omitted_cursor, parameters=values, format_name=format_name, page_limit=2))
            changed_parameter_refusals[label][format_name] = assert_service_parameter_refusal(response)
    continuation_checks = {"before_revision_first": control_first, "before_revision_second": control_second,
        "omitted_first": omitted_first, "omitted_cursor_explicit_second": omitted_second,
        "explicit_first": explicit_first, "explicit_cursor_omitted_second": explicit_second,
        "reference_output": omitted, "reference_rows": 4, "combined_ids": joined,
        "reference_rows_verified": True, "no_overlap_verified": True, "strict_order_verified": True,
        "csv_pagination_headers_verified": True, "changed_parameter_refusals": changed_parameter_refusals}
    if _object(client.request("GET", service_path, (200,)).payload, "default after queries") != after:
        raise SuiteError("runtime queries mutated the published default")
    string_revision = verify_service_string_default_revision(client, service_path, query_path, after,
        omitted_cursor, version, omitted)
    return {"old_cursor_refusals": refusals, "new_default_output": omitted, "continuation_checks": continuation_checks,
        "string_default_revision": string_revision,
        "invalid_default_updates": invalid_default_updates, "unchanged_default_cursor": unchanged_default_cursor,
        "option_domains_preserved": True,
        "explicit_new_default_output": explicit, "explicit_old_value_new_query": dict(prior, continuation=last),
        "immutable_declarations_preserved": True, "default_revision_persisted": True,
        "service_version_changed": True, "runtime_queries_unchanged": True}


def exercise_service_role_cursor_revocation(client: GatewayClient, engine_id: int, database: str,
        bank: Mapping[str, object], identity: Mapping[str, object], run_id: str, deadline: float,
        *, config_type: str = "table", parameters: Mapping[str, object] | None = None,
        parameter_default: int | None = None) -> dict[str, object]:
    """One owned lifecycle for native tables and proven single-table SQL aliases."""
    if config_type not in {"table", "sql"}:
        raise SuiteError("role cursor fixture supports only native table or direct SQL")
    if parameter_default is not None:
        if (config_type != "sql" or type(parameter_default) is not int or parameter_default != 1
                or not isinstance(parameters, Mapping) or parameters):
            raise SuiteError("optional SQL fixture requires default integer 1 and an empty input mapping")
    elif parameters is not None and (config_type != "sql" or not isinstance(parameters, Mapping)
            or set(parameters) != {"minimum_id"} or type(parameters["minimum_id"]) is not int or parameters["minimum_id"] != 1):
        raise SuiteError("parameterized SQL fixture requires exactly one integer minimum_id=1")
    source = find_item(client, engine_id, database + "." + BANK_SOURCE, "table")
    locator = build_item_locator(engine_id, source)
    output_sources = BANK_ROLE_SQL_OUTPUTS if config_type == "sql" else {field: field for field in BANK_FIELDS}
    fields = list(output_sources)
    enrollment_id, assessment_id = str(bank["enrollment_id"]), str(bank["assessment_id"])
    previous = role_projection(client, enrollment_id)
    roles = service_subject_roles(client, identity)
    policies = list_pages(client, "/api/v1/security/protection-policies")
    if any(policy.get("assessment_id") == assessment_id and policy.get("consumer_owner") == "service"
           and policy.get("action") == "service_execute" and policy.get("state") == "active" for policy in policies):
        raise SuiteError("role cursor fixture already has an active Service Policy")
    baseline_before = definition_array(client, "/api/v1/security/protection-baselines")
    policy_id = None
    service_id = None
    failure = None
    result = {}
    parameter_checks = {}
    try:
        name = ("online-security-" + ("sql-default-" if parameter_default is not None else "sql-parameter-" if parameters is not None else "sql-" if config_type == "sql" else "") + "role-cursor-" + run_suffix(run_id, "-"))[:120].rstrip("-")
        body = (bank_card_sql_service_payload(name, engine_id, source, locator, output_sources=output_sources,
                            parameter_name="minimum_id" if parameters is not None else None, parameter_default=parameter_default)
                if config_type == "sql" else service_payload(name, engine_id, locator, fields))
        body["protocols"]["rest_api"]["formats"] = ["json", "csv"]
        body["data_config"]["protection_choices"] = []
        created = _object(client.request("POST", "/api/v1/service/query", (201,), body).payload, "role cursor Service")
        service_id = positive_int(created.get("id"), "role Service ID")
        service_path = f"/api/v1/service/query/{service_id}"
        def definition():
            current = _object(client.request("GET", service_path, (200,)).payload, "role cursor saved Service")
            if (current.get("config_type") != config_type or current.get("engine_id") != engine_id
                    or current.get("public_access") is not False):
                raise SuiteError("role cursor Service must retain its private source configuration")
            if config_type == "sql":
                snapshot = _object(_object(current.get("data_config"), "SQL role config").get("source_snapshot", {}), "SQL role snapshot")
                if snapshot.get("source") is not None:
                    raise SuiteError("SQL role service snapshot must not declare a Meta source")
                if current.get("sql_query") != body["sql_query"]:
                    raise SuiteError("SQL role service changed the published SQL")
                if current.get("named_parameters") != body.get("named_parameters", []):
                    raise SuiteError("SQL role service named parameter array differs from its published declaration")
            return current
        initial = definition()
        if initial.get("status") != "active" or initial["data_config"].get("protection_choices") != []:
            raise SuiteError("role cursor Service must start with explicit default protection")
        query_path = "/api/query/" + urllib.parse.quote(name, safe="") + "/query"
        default_first, default_cursor, default_version = assert_service_role_page(
            client, query_path, ["1", "2", "3", "4"], False, output_sources=output_sources, parameters=parameters)
        default_last, _, last_default_version = assert_service_role_page(
            client, query_path, ["5"], False, default_cursor, output_sources=output_sources, parameters=parameters)
        if last_default_version != default_version:
            raise SuiteError("initial default pagination changed its Service version")
        if parameters is not None:
            parameter_checks["default_before_selection"] = service_role_parameter_boundaries(client, query_path, default_cursor, default_version, False, defaulted=parameter_default is not None)
            if definition() != initial:
                raise SuiteError("SQL parameter probes changed the initial definition")
        policy = create_role_policy(client, assessment_id, roles["role_keys"])
        policy_id = str(policy["id"])
        installed = wait_role_projection(client, enrollment_id, previous, deadline)
        choice = owner_role_choice(client, locator, source, policy, engine_id=engine_id,
                                   service_sql=body["sql_query"] if config_type == "sql" else None,
                                   parameters={"minimum_id": parameter_default, "minimum_code": "CUST-10001"} if parameter_default is not None else parameters)
        publish_protection_change(client, service_path, {"version": initial["version"],
                       "data_config": {"protection_choices": [choice]}})
        selected = definition()
        if selected.get("status") != "active" or selected["data_config"].get("protection_choices") != [choice]:
            raise SuiteError("role cursor Service must persist the explicit source choice")
        first, cursor, version = assert_service_role_page(
            client, query_path, ["1", "2", "3", "4"], True, output_sources=output_sources, parameters=parameters)
        continuation, _, continued_version = assert_service_role_page(
            client, query_path, ["5"], True, cursor, output_sources=output_sources, parameters=parameters)
        if continued_version != version or version == default_version:
            raise SuiteError("role selection did not bind a distinct stable Service version")
        if parameters is not None:
            parameter_checks["role_selected"] = service_role_parameter_boundaries(client, query_path, cursor, version, True, defaulted=parameter_default is not None)
            if definition() != selected:
                raise SuiteError("SQL parameter probes changed the selected definition")
        current = _object(client.request("GET", "/api/v1/security/protection-policies/" + policy_id, (200,)).payload, "role Policy version")
        client.request("DELETE", "/api/v1/security/protection-policies/" + policy_id, (200,),
                       {"version": current["version"], "rationale": "Revoke only this run's role option; retain saved Service choice"})
        revoked = wait_role_projection(client, enrollment_id, installed, deadline)
        retained = definition()
        if retained != selected:
            raise SuiteError("role cursor Service definition changed before the old cursor probes")
        denials = {}
        controls = {}
        for format_name in ("json", "csv"):
            request = service_role_query_request(fields, cursor, parameters=parameters, format_name=format_name)
            denials[format_name] = assert_service_role_refusal(client.request("POST", query_path, (409,), request))
            controls[format_name] = assert_service_role_refusal(client.request(
                "POST", query_path, (409,), dict(request, page={"limit": 4})))
        explicit_default_refusals = {}
        if parameter_default is not None:
            for format_name in ("json", "csv"):
                request = service_role_query_request(fields, cursor, parameters={"minimum_id": 1}, format_name=format_name)
                explicit_default_refusals[format_name] = {
                    "old_cursor": assert_service_role_refusal(client.request("POST", query_path, (409,), request)),
                    "new_query": assert_service_role_refusal(client.request("POST", query_path, (409,), dict(request, page={"limit": 4})))}
        saved_refusal = exact_role_conflict(client.request("PUT", service_path, (409,),
            {"version": retained["version"], "title": retained["title"]}), "query_protection_choice_invalid")
        if definition() != retained:
            raise SuiteError("rejected retained-choice save changed the Service")
        client.request("PUT", service_path, (200,), {"version": retained["version"], "status": "inactive"})
        stopped = definition()
        if stopped.get("status") != "inactive" or stopped["data_config"].get("protection_choices") != [choice]:
            raise SuiteError("pure stop must retain the unavailable role choice")
        reenable_refusal = exact_role_conflict(client.request("PUT", service_path, (409,),
            {"version": stopped["version"], "status": "active"}), "query_protection_choice_invalid")
        if definition() != stopped:
            raise SuiteError("rejected stale-choice re-enable changed the Service")
        recovery, recovered_version = restore_service_default(
            client, service_path, query_path, choice, stopped, output_sources=output_sources, parameters=parameters)
        if (recovered_version == version or recovery["csv_sha256"] != default_first["csv_sha256"]
                or recovery["continuation"]["csv_sha256"] != default_last["csv_sha256"]):
            raise SuiteError("explicit default recovery did not restore the original CSV bytes and choice version")
        recovered = definition()
        if parameters is not None:
            _, recovery_cursor, recovery_version = assert_service_role_page(client, query_path, ["1", "2", "3", "4"], False,
                output_sources=output_sources, parameters=parameters)
            if recovery_version != recovered_version:
                raise SuiteError("parameter default recovery changed its Service version")
            parameter_checks["default_restored"] = service_role_parameter_boundaries(client, query_path, recovery_cursor, recovered_version, False, defaulted=parameter_default is not None)
            if definition() != recovered:
                raise SuiteError("SQL parameter probes changed the recovered definition")
        default_revision = {}
        if parameter_default is not None:
            default_revision = verify_service_published_default_revision(
                client, service_path, query_path, recovered, recovery_cursor, recovered_version)
        if service_subject_roles(client, identity) != roles:
            raise SuiteError("role cursor recovery changed current User eligibility facts")
        if definition_array(client, "/api/v1/security/protection-baselines") != baseline_before:
            raise SuiteError("role cursor acceptance changed a default Baseline")
        result = {"source_locator": locator, "service_id": service_id, "policy_id": policy_id,
                  "config_type": config_type, "named_parameters": body.get("named_parameters", []),
                  "parameter_boundary_checks": parameter_checks, "published_default_revision": default_revision, "protected_output_fields": [name for name, source in output_sources.items() if source == BANK_FIELD],
                  "principal_id": identity["principal_id"], "tenant_id": identity["tenant_id"],
                  "choice": choice, "installed_projection": installed, "revoked_projection": revoked,
                  "default_before_selection": dict(default_first, continuation=default_last, total_rows=5),
                  "first_page": first, "valid_old_cursor_continuation": continuation,
                  "old_cursor": {"length": len(cursor), "sha256": hashlib.sha256(cursor.encode()).hexdigest()},
                  "old_cursor_refusals": denials, "no_cursor_refusals": controls,
                  "explicit_default_parameter_refusals": explicit_default_refusals,
                  "retained_choice_save_refusal": saved_refusal, "stale_choice_reenable_refusal": reenable_refusal,
                  "saved_choice_retained_until_explicit_removal": True, "pure_stop_retained_invalid_choice": True,
                  "explicit_removal_default_recovery": recovery, "default_csv_restored_exactly": True,
                  "user_roles_unchanged": True, "baselines_unchanged": True}
    except BaseException as error:
        failure = error
    final_policy = cleanup_service_role_resources(client, policy_id, service_id, failure)
    if failure:
        raise failure
    # Policy revisions remain audit facts until the disposable Infra is destroyed.
    return dict(result, created_resources=1, deleted_resources=1, residual_resources=0,
                created_policies=1, revoked_policies=1, policy_revoked=True,
                final_policy_revision=positive_int(final_policy["current_revision"], "revoked Policy revision"),
                service_deleted=True)

SERVICE_ELIGIBILITY_ROLE = "online.security_masking_eligible"
SERVICE_ROLE_READER_PERMISSIONS = {"service.definition.read", "service.definition.create", "service.definition.update", "service.definition.publish", "service.definition.offline",
                                   "service.definition.delete", "service.data_read.execute", "meta.catalog.read"}
SERVICE_ROLE_CONTROLLER_PERMISSIONS = {"iam.tenant_role_assignment.read", "iam.tenant_role_assignment.revoke"}
SERVICE_ROLE_EXPIRY_CONTROLLER_PERMISSIONS = SERVICE_ROLE_CONTROLLER_PERMISSIONS | {"iam.tenant_role_assignment.create"}
SERVICE_ROLE_EXPIRY_SECONDS = 90
SERVICE_ROLE_ENVIRONMENT = ("ADDP_ONLINE_SECURITY_ROLE_USER_ACCESS_TOKEN", "ADDP_ONLINE_SECURITY_ROLE_USER_USERNAME",
                           "ADDP_ONLINE_SECURITY_ROLE_USER_PASSWORD", "ADDP_ONLINE_SECURITY_ROLE_ASSIGNMENT_ID",
                           "ADDP_ONLINE_SECURITY_ROLE_CONTROLLER_ACCESS_TOKEN")

DEVELOP_ROLE_ENVIRONMENT = ("ADDP_ONLINE_SECURITY_DEVELOP_ROLE_USERNAME", "ADDP_ONLINE_SECURITY_DEVELOP_ROLE_PASSWORD")
TRANSFER_ROLE_ENVIRONMENT = ("ADDP_ONLINE_SECURITY_TRANSFER_ROLE_USERNAME", "ADDP_ONLINE_SECURITY_TRANSFER_ROLE_PASSWORD")
ROLE_ENVIRONMENT = SERVICE_ROLE_ENVIRONMENT + DEVELOP_ROLE_ENVIRONMENT + TRANSFER_ROLE_ENVIRONMENT


def service_role_user_identity(client: GatewayClient, tenant_id: str, required: set[str], *, iam_controller: bool = False) -> dict[str, object]:
    context = _object(client.request("GET", "/api/v1/system/auth/context", (200,)).payload, "role User AuthContext")
    principal = _object(context.get("principal"), "role User principal")
    tenant = _object(context.get("context"), "role User Tenant")
    token = _object(context.get("token"), "role User credential")
    authorization = _object(context.get("authorization"), "role User authorization")
    if (principal.get("type") != "user" or tenant.get("type") != "tenant" or tenant.get("tenant_id") != tenant_id
            or token.get("type") != "first_party_access_token" or context.get("delegation") is not None):
        raise SuiteError("role revocation must use a first-party User in the same Tenant")
    roles, permissions = set(), set()
    for item in _array(authorization.get("role_assignments"), "role User assignments"):
        assignment = _object(item, "role User assignment")
        key = assignment.get("role_key")
        granted = assignment.get("permissions")
        if not isinstance(key, str) or not isinstance(granted, list) or not all(isinstance(p, str) for p in granted):
            raise SuiteError("role User permissions are incomplete")
        roles.add(key)
        permissions.update(granted)
    if ((not iam_controller and (roles & FORBIDDEN_ADMIN_ROLES or permissions != required))
            or (iam_controller and (roles != {"tenant.administrator"} or not required <= permissions))):
        raise SuiteError("role revocation User must have exactly its ordinary fixture permissions")
    return {"principal_id": str(positive_int(principal.get("id"), "role User ID")), "tenant_id": tenant_id,
            "membership_id": str(positive_int(tenant.get("tenant_membership_id"), "role User membership")),
            "authorization_version": str(positive_int(authorization.get("authorization_version"), "role User authorization version")),
            "permissions": sorted(permissions)}


def assert_service_eligibility_assignment(payload: object, identity: Mapping[str, object], assignment_id: str, status: str, username: str = "external-online-security-role-reader") -> dict[str, object]:
    assignment = _object(payload, "masking eligibility Assignment")
    if (assignment.get("id") != assignment_id or assignment.get("principal_type") != "user"
            or assignment.get("principal_id") != identity["principal_id"]
            or assignment.get("membership_id") != identity["membership_id"]
            or assignment.get("role_key") != SERVICE_ELIGIBILITY_ROLE or assignment.get("scope_type") != "tenant"
            or assignment.get("username") != username or assignment.get("status") != status):
        raise SuiteError("role revocation target differs from the dedicated eligibility Assignment")
    return {key: assignment[key] for key in ("id", "principal_id", "membership_id", "role_key", "status")}


def formal_service_role_login(public: GatewayClient, environment: Mapping[str, str]) -> GatewayClient:
    issued = _object(public.request("POST", "/api/v1/system/login", (200,), {
        "username": environment["ADDP_ONLINE_SECURITY_ROLE_USER_USERNAME"],
        "password": environment["ADDP_ONLINE_SECURITY_ROLE_USER_PASSWORD"]}).payload, "formal role User login")
    token = _object(issued.get("session"), "role User new session").get("access_token")
    if issued.get("next_action") != "session_issued" or not isinstance(token, str) or not token:
        raise SuiteError("role scenario must formally issue a User session")
    return GatewayClient(public.base_url, token, public.timeout)


def assert_service_eligibility_denials(reader: GatewayClient, query_path: str, cursor: str, *,
        output_sources: Mapping[str, str] | None = None,
        parameters: Mapping[str, object] | None = None) -> dict[str, object]:
    denials = {}
    fields = output_sources if output_sources is not None else BANK_FIELDS
    for label, format_name, value in (("json", "json", cursor), ("csv", "csv", cursor),
                                     ("no_cursor", "json", ""), ("no_cursor_csv", "csv", "")):
        request = service_role_query_request(fields, value, parameters=parameters, format_name=format_name)
        refusal = reader.request("POST", query_path, (403,), request)
        payload = _object(refusal.payload, "role eligibility refusal")
        if (refusal.status != 403 or set(payload) != {"error", "error_code"}
                or payload.get("error_code") != "query_protection_roles_unavailable"
                or not isinstance(payload.get("error"), str) or not payload["error"].strip()
                or not isinstance(refusal.content_type, str)
                or refusal.content_type.split(";", 1)[0].strip().lower() != "application/json"):
            raise SuiteError("membership refusal must be exact 403 roles-unavailable with no result")
        denials[label] = {"http_status": refusal.status, "error_code": payload["error_code"],
                         "result_absent": True, "cache_control": export_no_store(refusal)}
    return denials


def prepare_service_sql_eligibility(reader: GatewayClient, engine_id: int, source: Mapping[str, object],
        locator: str, policy: Mapping[str, object], name: str, owned_ids: list[int]) -> dict[str, object]:
    parameters = {"minimum_id": 1}
    body = bank_card_sql_service_payload(name, engine_id, source, locator,
        output_sources=BANK_ROLE_SQL_OUTPUTS, parameter_name="minimum_id")
    choice = owner_role_choice(reader, locator, source, policy, engine_id=engine_id,
                              service_sql=body["sql_query"], parameters=parameters)
    body["protocols"]["rest_api"]["formats"] = ["json", "csv"]
    body["data_config"]["protection_choices"] = [choice]
    created = _object(reader.request("POST", "/api/v1/service/query", (201,), body).payload, "SQL eligibility Service")
    service_id = positive_int(created.get("id"), "SQL eligibility Service ID")
    owned_ids.append(service_id)
    path = f"/api/v1/service/query/{service_id}"
    selected = _object(reader.request("GET", path, (200,)).payload, "SQL eligibility definition")
    snapshot = _object(_object(selected.get("data_config"), "SQL eligibility config").get("source_snapshot", {}), "SQL snapshot")
    if (selected.get("config_type") != "sql" or selected.get("engine_id") != engine_id
            or selected.get("status") != "active" or selected.get("public_access") is not False
            or selected.get("sql_query") != body["sql_query"]
            or selected.get("named_parameters") != body["named_parameters"]
            or snapshot.get("source") is not None
            or selected["data_config"].get("protection_choices") != [choice]):
        raise SuiteError("SQL eligibility definition changed source, parameter declaration or selected method")
    query_path = "/api/query/" + urllib.parse.quote(name, safe="") + "/query"
    first, cursor, version = assert_service_role_page(reader, query_path, ["1", "2", "3", "4"], True,
        output_sources=BANK_ROLE_SQL_OUTPUTS, parameters=parameters)
    continuation, _, last_version = assert_service_role_page(reader, query_path, ["5"], True, cursor,
        output_sources=BANK_ROLE_SQL_OUTPUTS, parameters=parameters)
    if version != last_version:
        raise SuiteError("SQL eligibility positive control changed Service version")
    return {"service_id": service_id, "service_path": path, "query_path": query_path,
            "selected": selected, "choice": choice, "cursor": cursor, "version": version,
            "first_page": first, "valid_cursor_continuation": continuation}


def verify_service_sql_eligibility(reader: GatewayClient, prepared: Mapping[str, object]) -> dict[str, object]:
    path = str(prepared["service_path"])
    if reader.request("GET", path, (200,)).payload != prepared["selected"]:
        raise SuiteError("SQL eligibility loss changed the saved Service definition")
    selected = _object(prepared["selected"], "SQL eligibility saved definition")
    options = _object(reader.request("POST", "/api/v1/service/query-protection-options", (200,),
        {"config_type": "sql", "engine_id": selected["engine_id"], "sql": selected["sql_query"],
         "parameters": {"minimum_id": 1}}).payload, "SQL expired eligibility options")
    if any(_object(field, "SQL eligibility field").get("options")
           for field in _array(options.get("fields"), "SQL eligibility fields")):
        raise SuiteError("ineligible SQL User still observes a role option")
    denials = assert_service_eligibility_denials(reader, str(prepared["query_path"]), str(prepared["cursor"]),
        output_sources=BANK_ROLE_SQL_OUTPUTS, parameters={"minimum_id": 1})
    recovery, version = restore_service_default(reader, path, str(prepared["query_path"]),
        prepared["choice"], prepared["selected"], output_sources=BANK_ROLE_SQL_OUTPUTS, parameters={"minimum_id": 1})
    if version == prepared["version"]:
        raise SuiteError("SQL eligibility default recovery retained selected version")
    return {"config_type": "sql", "service_id": prepared["service_id"],
            "named_parameters": [{"name": "minimum_id", "type": "int", "required": True}],
            "protected_output_fields": ["card_alias", "card_copy"], "saved_definition_unchanged_at_refusal": True,
            "ineligible_sql_options_absent": True,
            "first_page": prepared["first_page"], "valid_cursor_continuation": prepared["valid_cursor_continuation"],
            "old_cursor": {"length": len(str(prepared["cursor"])),
                           "sha256": hashlib.sha256(str(prepared["cursor"]).encode()).hexdigest()},
            "eligibility_refusals": denials, "explicit_default_recovery": recovery}


def cleanup_service_sql_eligibility(client: GatewayClient, service_ids: list[int],
                                    cause: BaseException | None) -> None:
    errors = []
    for service_id in service_ids:
        try:
            cleanup_service_role_resources(client, None, service_id, cause)
        except BaseException as error:
            errors.append(str(error))
    if errors:
        raise SuiteError("SQL eligibility cleanup failed: " + "; ".join(errors)) from cause


SERVICE_JOIN_OUTPUTS = {"id": "id", "left_secret": "value_a", "left_copy": "value_a", "right_secret": "value_a"}


def prepare_service_join_eligibility(governor: GatewayClient, reader: GatewayClient, engine_id: int,
        name: str, deadline: float, service_ids: list[int], policy_ids: list[str]) -> dict[str, object]:
    fields = list(SERVICE_JOIN_OUTPUTS)
    sql = (f"SELECT l.id,l.value_a AS left_secret,l.value_a AS left_copy,r.value_a AS right_secret "
           f"FROM {TARGET_SCHEMA}.{SPATIAL_SOURCE} l JOIN {TARGET_SCHEMA}.{SPATIAL_TARGET} r ON l.id=r.id")
    body = service_payload(name, engine_id, "", fields)
    body.update(config_type="sql", sql_query=sql)
    body["data_config"].pop("locator")
    body["data_config"]["stable_key"] = ["id"]
    body["protocols"]["rest_api"]["formats"] = ["json", "csv"]
    sources = []
    for table, outputs in ((SPATIAL_SOURCE, ["left_copy", "left_secret"]), (SPATIAL_TARGET, ["right_secret"])):
        full_name = f"{TARGET_SCHEMA}.{table}"
        item = find_item(governor, engine_id, full_name, "table")
        enrollment = current_enrollment(governor, engine_id, full_name)
        if enrollment is None:
            raise SuiteError("Service JOIN requires the previously assessed spatial sources")
        enrollment_id = str(enrollment["id"])
        assessments = [item for item in list_pages(governor, "/api/v1/security/assessments?" +
                       urllib.parse.urlencode({"enrollment_id": enrollment_id})) if item.get("component_key") == "value_a"]
        if len(assessments) != 1:
            raise SuiteError("Service JOIN requires one value_a Assessment per source")
        previous = role_projection(governor, enrollment_id)
        policy = create_role_policy(governor, str(assessments[0]["id"]), [SERVICE_ELIGIBILITY_ROLE])
        policy_id = str(policy["id"])
        policy_ids.append(policy_id)
        installed = wait_role_projection(governor, enrollment_id, previous, deadline)
        policy_path = "/api/v1/security/protection-policies/" + policy_id
        published = _object(governor.request("GET", policy_path, (200,)).payload, "Service JOIN Policy")
        sources.append({"item": item, "outputs": outputs, "enrollment_id": enrollment_id, "policy_path": policy_path,
                        "policy": published, "projection": installed})
    if len({source["item"]["fingerprint"] for source in sources}) != 2:
        raise SuiteError("Service JOIN candidates require two distinct DataItems")
    contract = []
    for output, source_name in SERVICE_JOIN_OUTPUTS.items():
        item = sources[1 if output == "right_secret" else 0]["item"]
        table = _object(item["attributes"]["type_info"]["table"], "Service JOIN source structure")
        matches = [field for field in _array(table.get("fields"), "Service JOIN source fields") if field.get("name") == source_name]
        if len(matches) != 1 or table.get("primary_key") != ["id"]:
            raise SuiteError("Service JOIN needs each source's actual fields and id primary key")
        field = dict(matches[0], name=output)
        field.pop("path", None)
        contract.append(field)
    body["output_contract"] = {"table": {"fields": contract, "primary_key": ["id"]}}
    request = {"config_type": "sql", "engine_id": engine_id, "sql": sql, "parameters": {}}
    choices = service_join_choices(reader, request, sources, eligible=True)
    choice = choices[0]
    body["data_config"]["protection_choices"] = [choice]
    created = _object(reader.request("POST", "/api/v1/service/query", (201,), body).payload, "Service JOIN definition")
    service_id = positive_int(created.get("id"), "Service JOIN ID")
    service_ids.append(service_id)
    path = f"/api/v1/service/query/{service_id}"
    selected = _object(reader.request("GET", path, (200,)).payload, "saved Service JOIN definition")
    config = _object(selected.get("data_config"), "Service JOIN config")
    if (selected.get("config_type") != "sql" or selected.get("engine_id") != engine_id or selected.get("sql_query") != sql
            or selected.get("status") != "active" or selected.get("public_access") is not False
            or config.get("protection_choices") != [choice]
            or _object(config.get("source_snapshot", {}), "Service JOIN output snapshot").get("source") is not None):
        raise SuiteError("Service JOIN definition did not preserve its exact private left-side choice")
    query_path = "/api/query/" + urllib.parse.quote(name, safe="") + "/query"
    expected = service_join_values(role_selected=True)
    first, cursor, version = assert_service_role_page(reader, query_path, ["1", "2", "3", "4"], True,
        output_sources=SERVICE_JOIN_OUTPUTS, expected_output=expected, verify_pagination_headers=True)
    last, _, last_version = assert_service_role_page(reader, query_path, ["5"], True, cursor,
        output_sources=SERVICE_JOIN_OUTPUTS, expected_output=expected, verify_pagination_headers=True)
    if last_version != version:
        raise SuiteError("Service JOIN positive control changed service version")
    return {"service_id": service_id, "service_path": path, "query_path": query_path, "choice": choice,
            "selected": selected, "request": request, "sources": sources, "cursor": cursor, "version": version,
            "first_page": first, "valid_cursor_continuation": last}


def service_join_choices(reader: GatewayClient, request: Mapping[str, object],
                         sources: list[dict[str, object]], *, eligible: bool) -> list[dict[str, object]]:
    options = _object(reader.request("POST", "/api/v1/service/query-protection-options", (200,), request).payload, "Service JOIN candidates")
    fields = [_object(field, "Service JOIN candidate") for field in _array(options.get("fields"), "Service JOIN fields")]
    if len(fields) != 2:
        raise SuiteError("Service JOIN must return two source fields")
    choices = []
    for source in sources:
        target = role_choice_target(source["item"])
        matches = [field for field in fields if field.get("target") == target and field.get("component_key") == "value_a"]
        if len(matches) != 1 or matches[0].get("output_fields") != source["outputs"]:
            raise SuiteError("Service JOIN same-named fields did not bind to distinct output columns")
        choices.append(role_choice_from_candidate(matches[0], target, "value_a", source["policy"], eligible=eligible))
    return choices


def service_join_values(*, role_selected: bool) -> dict[str, dict[str, str | None]]:
    # Check the fixed spatial seed and the previous stage's independent SM3 vectors.
    left_default = {"1": "1*********8", "2": "张***c", "3": "a*c", "4": None, "5": None}
    right_default = {key: value[0] + "*" * 62 + value[-1] if value else None for key, value in SM3_VALUES.items()}
    rows = {}
    for key, original in SOURCE_VALUES.items():
        left = ("*" * len(original) if original else None) if role_selected else left_default[key]
        rows[key] = {"id": key, "left_secret": left, "left_copy": left, "right_secret": right_default[key]}
    return rows


def verify_service_join_eligibility(governor: GatewayClient, reader: GatewayClient,
                                   prepared: Mapping[str, object]) -> dict[str, object]:
    path, query_path = str(prepared["service_path"]), str(prepared["query_path"])
    if reader.request("GET", path, (200,)).payload != prepared["selected"]:
        raise SuiteError("Service JOIN eligibility loss changed the saved definition")
    sources = prepared["sources"]
    service_join_choices(reader, prepared["request"], sources, eligible=False)
    denials = assert_service_eligibility_denials(reader, query_path, str(prepared["cursor"]),
        output_sources=SERVICE_JOIN_OUTPUTS)
    for source in sources:
        if (governor.request("GET", source["policy_path"], (200,)).payload != source["policy"]
                or role_projection(governor, source["enrollment_id"]) != source["projection"]):
            raise SuiteError("Service JOIN qualification loss changed a source Policy or projection")
    recovery, version = restore_service_default(reader, path, query_path, prepared["choice"], prepared["selected"],
        output_sources=SERVICE_JOIN_OUTPUTS, expected_output=service_join_values(role_selected=False),
        verify_pagination_headers=True)
    if version == prepared["version"]:
        raise SuiteError("Service JOIN recovery retained the selected version")
    return {"service_id": prepared["service_id"], "choice": prepared["choice"],
            "source_fields": [{"target": role_choice_target(source["item"]), "component_key": "value_a",
                               "output_fields": source["outputs"], "projection": source["projection"]}
                              for source in sources],
            "first_page": prepared["first_page"], "valid_cursor_continuation": prepared["valid_cursor_continuation"],
            "old_cursor": {"length": len(str(prepared["cursor"])),
                           "sha256": hashlib.sha256(str(prepared["cursor"]).encode()).hexdigest()},
            "eligibility_refusals": denials, "explicit_default_recovery": recovery,
            "policies_projections_and_saved_choice_unchanged_at_refusal": True,
            "ineligible_options_absent": True}


def exercise_service_role_membership_revocation(client: GatewayClient, engine_id: int, postgres_engine_id: int, database: str,
        bank: Mapping[str, object], owner_identity: Mapping[str, object], run_id: str, deadline: float,
        environment: Mapping[str, str] | None = None) -> dict[str, object]:
    env = os.environ if environment is None else environment
    if any(not isinstance(env.get(key), str) or not env[key] for key in SERVICE_ROLE_ENVIRONMENT):
        raise SuiteError("role revocation requires dedicated owner-only fixture credentials")
    if env["ADDP_ONLINE_SECURITY_ROLE_USER_USERNAME"] != "external-online-security-role-reader":
        raise SuiteError("role revocation must not use a personal username")
    reader = GatewayClient(client.base_url, env["ADDP_ONLINE_SECURITY_ROLE_USER_ACCESS_TOKEN"], client.timeout)
    controller = GatewayClient(client.base_url, env["ADDP_ONLINE_SECURITY_ROLE_CONTROLLER_ACCESS_TOKEN"], client.timeout)
    public = GatewayClient(client.base_url, "", client.timeout)
    identity = service_role_user_identity(reader, str(owner_identity["tenant_id"]), SERVICE_ROLE_READER_PERMISSIONS)
    operator = service_role_user_identity(controller, identity["tenant_id"], SERVICE_ROLE_CONTROLLER_PERMISSIONS, iam_controller=True)
    if len({identity["principal_id"], operator["principal_id"], owner_identity["principal_id"]}) != 3:
        raise SuiteError("role consumer, controller and governance owner must be distinct Users")
    roles = service_subject_roles(reader, identity)
    if SERVICE_ELIGIBILITY_ROLE not in roles["role_keys"]:
        raise SuiteError("dedicated Service User lacks the masking eligibility role")
    assignment_id = str(positive_int(env["ADDP_ONLINE_SECURITY_ROLE_ASSIGNMENT_ID"], "eligibility Assignment ID"))
    assignment_path = "/api/v1/system/tenant/role_assignments/" + assignment_id
    target = assert_service_eligibility_assignment(controller.request("GET", assignment_path, (200,)).payload, identity, assignment_id, "active")
    policy_id = service_id = None
    failure = None
    result = {}
    sql_service_ids = []
    join_policy_ids = []
    try:
        source = find_item(client, engine_id, database + "." + BANK_SOURCE, "table")
        locator = build_item_locator(engine_id, source)
        enrollment_id = str(bank["enrollment_id"])
        before_projection = role_projection(client, enrollment_id)
        baseline = definition_array(client, "/api/v1/security/protection-baselines")
        policy = create_role_policy(client, str(bank["assessment_id"]), [SERVICE_ELIGIBILITY_ROLE])
        policy_id = str(policy["id"])
        installed = wait_role_projection(client, enrollment_id, before_projection, deadline)
        policy_path = "/api/v1/security/protection-policies/" + policy_id
        published_policy = _object(client.request("GET", policy_path, (200,)).payload, "published eligibility Policy")
        choice = owner_role_choice(reader, locator, source, policy)
        name = ("online-security-membership-" + run_suffix(run_id, "-"))[:120].rstrip("-")
        body = service_payload(name, engine_id, locator, BANK_FIELDS)
        body["protocols"]["rest_api"]["formats"] = ["json", "csv"]
        body["data_config"]["protection_choices"] = [choice]
        created = _object(reader.request("POST", "/api/v1/service/query", (201,), body).payload, "membership Service")
        service_id = positive_int(created.get("id"), "membership Service ID")
        service_path = f"/api/v1/service/query/{service_id}"
        selected = _object(reader.request("GET", service_path, (200,)).payload, "membership Service definition")
        if (selected.get("status") != "active" or selected.get("public_access") is not False
                or _object(selected.get("data_config"), "membership Service config").get("protection_choices") != [choice]):
            raise SuiteError("membership Service must preserve the private explicit role choice")
        query_path = "/api/query/" + urllib.parse.quote(name, safe="") + "/query"
        first, cursor, version = assert_service_role_page(reader, query_path, ["1", "2", "3", "4"], True)
        continuation, _, last_version = assert_service_role_page(reader, query_path, ["5"], True, cursor)
        if last_version != version:
            raise SuiteError("membership Service version changed before role revocation")
        sql_prepared = prepare_service_sql_eligibility(reader, engine_id, source, locator, policy,
            ("online-security-sql-membership-" + run_suffix(run_id, "-"))[:120].rstrip("-"), sql_service_ids)
        join_prepared = prepare_service_join_eligibility(client, reader, postgres_engine_id,
            ("online-security-join-membership-" + run_suffix(run_id, "-"))[:120].rstrip("-"),
            deadline, sql_service_ids, join_policy_ids)
        revoked = assert_service_eligibility_assignment(controller.request("POST", assignment_path + "/revoke", (200,),
            {"reason": "Disposable masking eligibility revocation; keep functional permissions and Policy unchanged"}).payload,
            identity, assignment_id, "revoked")
        old_session = reader.request("GET", "/api/v1/system/auth/context", (401,))
        if old_session.status != 401 or not set(_object(old_session.payload, "old session refusal")) <= {"error", "error_code"}:
            raise SuiteError("revoked eligibility must invalidate the old session without returning identity")
        fresh = formal_service_role_login(public, env)
        if fresh.token == reader.token:
            raise SuiteError("role revocation must formally issue a fresh User session")
        current = service_role_user_identity(fresh, identity["tenant_id"], SERVICE_ROLE_READER_PERMISSIONS)
        if ({k: v for k, v in current.items() if k != "authorization_version"} !=
                {k: v for k, v in identity.items() if k != "authorization_version"}
                or int(current["authorization_version"]) <= int(identity["authorization_version"])):
            raise SuiteError("fresh role User identity or functional permissions changed")
        current_roles = service_subject_roles(fresh, current)
        if current_roles["role_keys"] != [key for key in roles["role_keys"] if key != SERVICE_ELIGIBILITY_ROLE]:
            raise SuiteError("role revocation must remove only the dedicated eligibility role")
        if (client.request("GET", policy_path, (200,)).payload != published_policy
                or role_projection(client, enrollment_id) != installed
                or fresh.request("GET", service_path, (200,)).payload != selected):
            raise SuiteError("membership revocation must not change Policy, protection projection or Service definition")
        options = _object(fresh.request("POST", "/api/v1/service/query-protection-options", (200,),
            {"config_type": "table", "target_locator": locator}).payload, "revoked role options")
        if any(_object(field, "revoked role field").get("options") for field in _array(options.get("fields"), "revoked role fields")):
            raise SuiteError("revoked User still observes eligible masking options")
        denials = assert_service_eligibility_denials(fresh, query_path, cursor)
        sql_result = verify_service_sql_eligibility(fresh, sql_prepared)
        join_result = verify_service_join_eligibility(client, fresh, join_prepared)
        recovery, recovered_version = restore_service_default(fresh, service_path, query_path, choice, selected)
        if (recovered_version == version or client.request("GET", policy_path, (200,)).payload != published_policy
                or role_projection(client, enrollment_id) != installed
                or definition_array(client, "/api/v1/security/protection-baselines") != baseline):
            raise SuiteError("membership default recovery must not alter protection facts")
        result = {"identity_before": identity, "identity_after": current, "role_keys_before": roles["role_keys"],
            "role_keys_after": current_roles["role_keys"], "assignment_before": target, "assignment_after": revoked,
            "controller_principal_id": operator["principal_id"], "choice": choice, "service_id": service_id,
            "policy_revision": policy["current_revision"], "installed_projection": installed,
            "policy_projection_and_saved_choice_unchanged_at_refusal": True, "functional_permissions_unchanged": True,
            "old_session_http_status": 401, "formal_same_user_login_verified": True,
            "first_page": first, "valid_cursor_continuation": continuation,
            "old_cursor": {"length": len(cursor), "sha256": hashlib.sha256(cursor.encode()).hexdigest()},
            "fresh_user_refusals": denials, "explicit_default_recovery": recovery, "sql_eligibility": sql_result,
            "postgres_join_eligibility": join_result}
    except BaseException as error:
        failure = error
    errors = []
    try:
        assignment = controller.request("GET", assignment_path, (200,)).payload
        state = _object(assignment, "eligibility cleanup").get("status")
        assert_service_eligibility_assignment(assignment, identity, assignment_id, state)
        if state == "active":
            assignment = controller.request("POST", assignment_path + "/revoke", (200,),
                {"reason": "Disposable masking eligibility cleanup"}).payload
        assert_service_eligibility_assignment(assignment, identity, assignment_id, "revoked")
    except BaseException as error:
        errors.append(str(error))
    try:
        cleanup_service_sql_eligibility(client, sql_service_ids, failure)
    except BaseException as error:
        errors.append(str(error))
    try:
        cleanup_service_role_resources(client, policy_id, service_id, failure)
    except BaseException as error:
        errors.append(str(error))
    for join_policy_id in join_policy_ids:
        try:
            cleanup_service_role_resources(client, join_policy_id, None, failure)
        except BaseException as error:
            errors.append(str(error))
    if errors:
        raise SuiteError("membership revocation cleanup failed: " + "; ".join(errors)) from failure
    if failure:
        raise failure
    return dict(result, created_resources=3, deleted_resources=3, residual_resources=0,
                postgres_join_policies_revoked=len(join_policy_ids),
                eligibility_assignment_revoked=True, policy_revoked=True, service_deleted=True)


def assert_timed_service_assignment(payload: object, identity: Mapping[str, object], assignment_id: str,
        role_id: str, expires_at: datetime, effective_state: str, username: str = "external-online-security-role-reader") -> dict[str, object]:
    assignment = _object(payload, "timed Service eligibility Assignment")
    binding = assert_service_eligibility_assignment(assignment, identity, assignment_id, "active", username)
    if (assignment.get("role_id") != role_id or assignment.get("effective_state") != effective_state
            or utc_timestamp(assignment.get("valid_until"), "eligibility valid_until") != expires_at
            or any(assignment.get(key) is not None for key in ("revoked_at", "revoked_by", "revoked_reason"))):
        raise SuiteError("timed eligibility must preserve its deadline and natural effective state without revocation")
    return dict(binding, role_id=role_id, valid_until=assignment["valid_until"], effective_state=effective_state)


def cleanup_timed_service_assignment(controller: GatewayClient, identity: Mapping[str, object], assignment_id: str,
        role_id: str, expires_at: datetime, username: str = "external-online-security-role-reader") -> str:
    path = "/api/v1/system/tenant/role_assignments/" + assignment_id
    assignment = _object(controller.request("GET", path, (200,)).payload, "timed eligibility cleanup")
    if assignment.get("status") == "revoked":
        assert_service_eligibility_assignment(assignment, identity, assignment_id, "revoked", username)
        return "revoked"
    state = assignment.get("effective_state")
    if state not in {"effective", "expired"}:
        raise SuiteError("timed eligibility cleanup cannot identify its effective state")
    assert_timed_service_assignment(assignment, identity, assignment_id, role_id, expires_at, state, username)
    if state == "expired":
        return "expired"
    # A cleanup command may cross the real deadline. Never retry the mutation;
    # a typed expired conflict is resolved by one authoritative read.
    response = controller.request("POST", path + "/revoke", (200, 409), {"reason": "Disposable timed masking eligibility cleanup"})
    if response.status == 200:
        assert_service_eligibility_assignment(response.payload, identity, assignment_id, "revoked", username)
        return "revoked"
    if _object(response.payload, "timed cleanup conflict").get("error_code") != "role_assignment_expired":
        raise SuiteError("timed eligibility cleanup returned an unrelated conflict")
    assert_timed_service_assignment(controller.request("GET", path, (200,)).payload,
                                    identity, assignment_id, role_id, expires_at, "expired", username)
    return "expired"


def exercise_service_role_membership_expiry(client: GatewayClient, engine_id: int, database: str,
        bank: Mapping[str, object], owner_identity: Mapping[str, object], run_id: str, deadline: float,
        environment: Mapping[str, str] | None = None) -> dict[str, object]:
    env = os.environ if environment is None else environment
    if any(not isinstance(env.get(key), str) or not env[key] for key in SERVICE_ROLE_ENVIRONMENT):
        raise SuiteError("role expiry requires the dedicated owner-only fixture credentials")
    if env["ADDP_ONLINE_SECURITY_ROLE_USER_USERNAME"] != "external-online-security-role-reader":
        raise SuiteError("role expiry must not use a personal username")
    public = GatewayClient(client.base_url, "", client.timeout)
    controller = GatewayClient(client.base_url, env["ADDP_ONLINE_SECURITY_ROLE_CONTROLLER_ACCESS_TOKEN"], client.timeout)
    reader = formal_service_role_login(public, env)
    identity = service_role_user_identity(reader, str(owner_identity["tenant_id"]), SERVICE_ROLE_READER_PERMISSIONS)
    operator = service_role_user_identity(controller, identity["tenant_id"], SERVICE_ROLE_EXPIRY_CONTROLLER_PERMISSIONS, iam_controller=True)
    if len({identity["principal_id"], operator["principal_id"], owner_identity["principal_id"]}) != 3:
        raise SuiteError("timed role consumer, IAM controller and governor must be distinct")
    initial_roles = service_subject_role_observation(reader, identity)
    if SERVICE_ELIGIBILITY_ROLE in initial_roles["role_keys"]:
        raise SuiteError("role expiry requires the previous eligibility to be revoked")
    previous_id = str(positive_int(env["ADDP_ONLINE_SECURITY_ROLE_ASSIGNMENT_ID"], "previous eligibility ID"))
    previous_path = "/api/v1/system/tenant/role_assignments/" + previous_id
    previous_assignment = _object(controller.request("GET", previous_path, (200,)).payload, "previous eligibility Assignment")
    assert_service_eligibility_assignment(previous_assignment, identity, previous_id, "revoked")
    role_id = str(positive_int(previous_assignment.get("role_id"), "masking eligibility role ID"))
    policy_id = service_id = assignment_id = None
    expires_at = None
    failure = None
    result = {}
    sql_service_ids = []
    try:
        source = find_item(client, engine_id, database + "." + BANK_SOURCE, "table")
        locator = build_item_locator(engine_id, source)
        enrollment_id = str(bank["enrollment_id"])
        baseline = definition_array(client, "/api/v1/security/protection-baselines")
        previous_projection = role_projection(client, enrollment_id)
        policy = create_role_policy(client, str(bank["assessment_id"]), [SERVICE_ELIGIBILITY_ROLE])
        policy_id = str(policy["id"])
        installed = wait_role_projection(client, enrollment_id, previous_projection, deadline)
        policy_path = "/api/v1/security/protection-policies/" + policy_id
        published_policy = client.request("GET", policy_path, (200,)).payload
        if deadline - time.monotonic() < SERVICE_ROLE_EXPIRY_SECONDS + 15:
            raise SuiteError("role natural expiry has insufficient remaining suite budget")
        observed = service_subject_role_observation(reader, identity)
        expires_at = utc_timestamp(observed.get("observed_at"), "System database observation") + timedelta(seconds=SERVICE_ROLE_EXPIRY_SECONDS)
        created = _array(controller.request("POST", "/api/v1/system/tenant/role_assignments", (201,), {
            "membership_id": identity["membership_id"], "role_ids": [role_id], "valid_until": expires_at.isoformat(),
            "reason": "Disposable natural masking eligibility expiry; preserve main functional role"}).payload, "timed eligibility creation")
        if len(created) != 1:
            raise SuiteError("role expiry must create exactly one timed Assignment")
        new_id = str(positive_int(_object(created[0], "timed Assignment").get("id"), "timed Assignment ID"))
        if new_id == previous_id:
            raise SuiteError("role expiry must not overwrite the previous revoked Assignment")
        assignment_id = new_id
        before_assignment = assert_timed_service_assignment(created[0], identity, assignment_id, role_id, expires_at, "effective")
        # Granting the new timed assignment advances authorization_version.
        # Log in once after that mutation, then retain this exact session.
        active_reader = formal_service_role_login(public, env)
        active = service_role_user_identity(active_reader, identity["tenant_id"], SERVICE_ROLE_READER_PERMISSIONS)
        if ({k: v for k, v in active.items() if k != "authorization_version"} !=
                {k: v for k, v in identity.items() if k != "authorization_version"}
                or int(active["authorization_version"]) <= int(identity["authorization_version"])):
            raise SuiteError("timed assignment changed identity or functional permissions")
        roles_before = service_subject_role_observation(active_reader, active)
        if (roles_before["role_keys"] != sorted(initial_roles["role_keys"] + [SERVICE_ELIGIBILITY_ROLE])
                or utc_timestamp(roles_before.get("expires_at"), "current role observation deadline") != expires_at):
            raise SuiteError("current role observation must include only the timed eligibility and its exact deadline")
        context = _object(active_reader.request("GET", "/api/v1/system/auth/context", (200,)).payload, "timed User session")
        if utc_timestamp(_object(context.get("token"), "timed User credential").get("expires_at"), "Access Token expiry") <= expires_at + timedelta(seconds=15):
            raise SuiteError("User credential must outlive the role deadline and refusal probes")
        choice = owner_role_choice(active_reader, locator, source, policy)
        name = ("online-security-role-expiry-" + run_suffix(run_id, "-"))[:120].rstrip("-")
        body = service_payload(name, engine_id, locator, BANK_FIELDS)
        body["protocols"]["rest_api"]["formats"] = ["json", "csv"]
        body["data_config"]["protection_choices"] = [choice]
        service = _object(active_reader.request("POST", "/api/v1/service/query", (201,), body).payload, "timed Service")
        service_id = positive_int(service.get("id"), "timed Service ID")
        service_path = f"/api/v1/service/query/{service_id}"
        selected = active_reader.request("GET", service_path, (200,)).payload
        if (_object(selected, "timed Service definition").get("public_access") is not False or selected.get("status") != "active"
                or _object(selected.get("data_config"), "timed Service config").get("protection_choices") != [choice]):
            raise SuiteError("timed Service must persist the private role choice")
        query_path = "/api/query/" + urllib.parse.quote(name, safe="") + "/query"
        first, cursor, version = assert_service_role_page(active_reader, query_path, ["1", "2", "3", "4"], True)
        continuation, _, last_version = assert_service_role_page(active_reader, query_path, ["5"], True, cursor)
        sql_prepared = prepare_service_sql_eligibility(active_reader, engine_id, source, locator, policy,
            ("online-security-sql-role-expiry-" + run_suffix(run_id, "-"))[:120].rstrip("-"), sql_service_ids)
        before_wait = service_subject_role_observation(active_reader, active)
        if (last_version != version or SERVICE_ELIGIBILITY_ROLE not in before_wait["role_keys"]
                or utc_timestamp(before_wait.get("observed_at"), "baseline database observation") >= expires_at):
            raise SuiteError("timed role positive control did not finish before natural expiry")
        wait_protection_deadline(expires_at, deadline)
        after = service_role_user_identity(active_reader, identity["tenant_id"], SERVICE_ROLE_READER_PERMISSIONS)
        roles_after = service_subject_role_observation(active_reader, after)
        if (after != active or roles_after["role_keys"] != initial_roles["role_keys"]
                or utc_timestamp(roles_after.get("observed_at"), "expired database observation") < expires_at):
            raise SuiteError("natural expiry must retain the same session and functional permissions, removing only eligibility")
        assignment_path = "/api/v1/system/tenant/role_assignments/" + assignment_id
        expired_assignment = assert_timed_service_assignment(controller.request("GET", assignment_path, (200,)).payload,
                                                            active, assignment_id, role_id, expires_at, "expired")
        if (client.request("GET", policy_path, (200,)).payload != published_policy
                or role_projection(client, enrollment_id) != installed
                or active_reader.request("GET", service_path, (200,)).payload != selected):
            raise SuiteError("natural role expiry changed Policy, protection projection or saved Service choice")
        denials = assert_service_eligibility_denials(active_reader, query_path, cursor)
        sql_result = verify_service_sql_eligibility(active_reader, sql_prepared)
        recovery, recovered_version = restore_service_default(active_reader, service_path, query_path, choice, selected)
        if (recovered_version == version or service_role_user_identity(active_reader, identity["tenant_id"], SERVICE_ROLE_READER_PERMISSIONS) != active
                or client.request("GET", policy_path, (200,)).payload != published_policy
                or role_projection(client, enrollment_id) != installed
                or definition_array(client, "/api/v1/security/protection-baselines") != baseline
                or controller.request("GET", previous_path, (200,)).payload != previous_assignment):
            raise SuiteError("natural expiry recovery changed protection or previous revocation facts")
        result = {"identity_before": active, "identity_after": after, "same_access_session_valid": True,
            "functional_permissions_and_authorization_version_unchanged": True,
            "role_keys_before": roles_before["role_keys"], "role_keys_after": roles_after["role_keys"],
            "assignment_before": before_assignment, "assignment_after": expired_assignment,
            "database_observed_before": before_wait["observed_at"], "database_observed_after": roles_after["observed_at"],
            "natural_expiry_verified": True, "policy_projection_and_saved_choice_unchanged_at_refusal": True,
            "choice": choice, "service_id": service_id, "installed_projection": installed,
            "first_page": first, "valid_cursor_continuation": continuation,
            "old_cursor": {"length": len(cursor), "sha256": hashlib.sha256(cursor.encode()).hexdigest()},
            "same_session_refusals": denials, "explicit_default_recovery": recovery, "sql_eligibility": sql_result}
    except BaseException as error:
        failure = error
    errors = []
    assignment_cleanup = None
    if assignment_id is not None:
        try:
            assignment_cleanup = cleanup_timed_service_assignment(controller, identity, assignment_id, role_id, expires_at)
        except BaseException as error:
            errors.append(str(error))
    try:
        cleanup_service_sql_eligibility(client, sql_service_ids, failure)
    except BaseException as error:
        errors.append(str(error))
    try:
        cleanup_service_role_resources(client, policy_id, service_id, failure)
    except BaseException as error:
        errors.append(str(error))
    if errors:
        raise SuiteError("natural role expiry cleanup failed: " + "; ".join(errors)) from failure
    if failure:
        raise failure
    if assignment_cleanup != "expired":
        raise SuiteError("natural role expiry cannot pass by revoking eligibility")
    return dict(result, created_resources=2, deleted_resources=2, residual_resources=0,
                timed_assignment_cleanup="expired", policy_revoked=True, service_deleted=True)


DEVELOP_ROLE_USERNAME = "external-online-security-develop-reader"
DEVELOP_ROLE_READER_PERMISSIONS = {"develop.task.execute", "develop.task.read", "develop.data_read.execute",
    "system.execution_authorization.create", "meta.catalog.read", "service.definition.read"}


def assert_develop_role_result(execution: Mapping[str, object], selected: bool) -> dict[str, object]:
    if execution.get("status") != "success":
        raise SuiteError("Develop role positive control must succeed")
    result = _object(_object(execution.get("metadata"), "Develop role metadata").get("result"), "Develop role result")
    columns = _array(result.get("columns"), "Develop role columns")
    rows = _array(_object(result.get("summary"), "Develop role summary").get("preview_rows"), "Develop role preview")
    return assert_role_masked_rows(rows, columns, selected)


def assert_role_masked_rows(rows: list[object], columns: list[object], selected: bool) -> dict[str, object]:
    rows = [_object(row, "Owner role row") for row in rows]
    if [normalize_id(row.get("id")) for row in rows] != ["1", "2", "3", "4", "5"]:
        raise SuiteError("Develop role control lost, duplicated or reordered five rows")
    if selected:
        # Reuse the full adjacent-field oracle while checking the selected mask
        # independently; never infer the expected mask from the returned data.
        for index, row in enumerate(rows, 1):
            allowed = [set(BANK_FIELDS)]
            if index == 5:
                allowed.append(set(BANK_FIELDS) - {BANK_FIELD})
            if set(row) not in allowed:
                raise SuiteError("Develop selected result changed the field schema")
        default_rows = [dict(row, **{BANK_FIELD: BANK_MASKED[str(index)]}) for index, row in enumerate(rows, 1)]
        assert_bank_card_rows(default_rows, "Develop selected adjacent fields", columns)
        for index, row in enumerate(rows, 1):
            value = BANK_SOURCE_VALUES[str(index)]
            if row.get(BANK_FIELD) != ("*" * len(value) if value else None):
                raise SuiteError("Develop selected result did not apply the full role mask")
    else:
        assert_bank_card_rows(rows, "Develop default history", columns)
    return {"rows": 5, "selected_full_mask": selected, "default_mask": not selected,
            "non_sensitive_fields_preserved": True, "null_and_empty_verified": True}


def develop_role_snapshot(execution: Mapping[str, object], choice: Mapping[str, object]) -> dict[str, object]:
    value = _object(_object(execution.get("execution_config"), "Develop execution snapshot").get("content"), "Develop content snapshot")
    if value.get("protection_choices") != [choice]:
        raise SuiteError("Develop immutable execution snapshot lost the explicit role choice")
    execution_id = execution.get("execution_id")
    try:
        if not isinstance(execution_id, str) or str(uuid.UUID(execution_id)) != execution_id or uuid.UUID(execution_id).int == 0:
            raise ValueError
    except (ValueError, TypeError, AttributeError) as error:
        raise SuiteError("Develop role scenario requires a real execution UUID") from error
    return value


def exercise_develop_role_membership_expiry(client: GatewayClient, engine_id: int, database: str,
        bank: Mapping[str, object], owner_identity: Mapping[str, object], deadline: float,
        environment: Mapping[str, str] | None = None) -> dict[str, object]:
    env = os.environ if environment is None else environment
    username = env.get("ADDP_ONLINE_SECURITY_DEVELOP_ROLE_USERNAME")
    password = env.get("ADDP_ONLINE_SECURITY_DEVELOP_ROLE_PASSWORD")
    if username != DEVELOP_ROLE_USERNAME or not isinstance(password, str) or not password:
        raise SuiteError("Develop expiry requires its independent disposable reader credentials")
    # The existing formal login mechanism is shared; only this in-memory mapping
    # selects the independent Develop user. Credentials never enter evidence.
    login_env = {"ADDP_ONLINE_SECURITY_ROLE_USER_USERNAME": username, "ADDP_ONLINE_SECURITY_ROLE_USER_PASSWORD": password}
    public = GatewayClient(client.base_url, "", client.timeout)
    controller = GatewayClient(client.base_url, env["ADDP_ONLINE_SECURITY_ROLE_CONTROLLER_ACCESS_TOKEN"], client.timeout)
    reader = formal_service_role_login(public, login_env)
    identity = service_role_user_identity(reader, str(owner_identity["tenant_id"]), DEVELOP_ROLE_READER_PERMISSIONS)
    operator = service_role_user_identity(controller, identity["tenant_id"], SERVICE_ROLE_EXPIRY_CONTROLLER_PERMISSIONS, iam_controller=True)
    if len({identity["principal_id"], operator["principal_id"], owner_identity["principal_id"]}) != 3:
        raise SuiteError("Develop consumer, governor and IAM controller must be distinct")
    initial = service_subject_role_observation(reader, identity)
    if SERVICE_ELIGIBILITY_ROLE in initial["role_keys"]:
        raise SuiteError("Develop reader must start without masking eligibility")
    previous_id = str(positive_int(env["ADDP_ONLINE_SECURITY_ROLE_ASSIGNMENT_ID"], "Service revoked Assignment ID"))
    previous_path = "/api/v1/system/tenant/role_assignments/" + previous_id
    previous = _object(controller.request("GET", previous_path, (200,)).payload, "Service qualification audit")
    if (previous.get("status") != "revoked" or previous.get("role_key") != SERVICE_ELIGIBILITY_ROLE or previous.get("principal_id") == identity["principal_id"]
            or previous.get("username") != "external-online-security-role-reader"):
        raise SuiteError("Develop must reuse only the role definition, preserving the other user's revoked Assignment")
    role_id = str(positive_int(previous.get("role_id"), "eligibility Role ID"))
    policy_id = assignment_id = None
    expires_at = None
    failure = None
    result = {}
    try:
        source = find_item(client, engine_id, database + "." + BANK_SOURCE, "table")
        locator = build_item_locator(engine_id, source)
        enrollment_id = str(bank["enrollment_id"])
        baselines = definition_array(client, "/api/v1/security/protection-baselines")
        old_projection = role_projection(client, enrollment_id, "develop")
        policy = create_role_policy(client, str(bank["assessment_id"]), [SERVICE_ELIGIBILITY_ROLE], "develop")
        policy_id = str(policy["id"])
        installed = wait_role_projection(client, enrollment_id, old_projection, deadline, "develop")
        policy_path = "/api/v1/security/protection-policies/" + policy_id
        published = client.request("GET", policy_path, (200,)).payload
        observed = service_subject_role_observation(reader, identity)
        expires_at = utc_timestamp(observed.get("observed_at"), "Develop System database time") + timedelta(seconds=SERVICE_ROLE_EXPIRY_SECONDS)
        if deadline - time.monotonic() < SERVICE_ROLE_EXPIRY_SECONDS + 15:
            raise SuiteError("Develop role expiry has insufficient remaining suite budget")
        created = _array(controller.request("POST", "/api/v1/system/tenant/role_assignments", (201,), {
            "membership_id": identity["membership_id"], "role_ids": [role_id], "valid_until": expires_at.isoformat(),
            "reason": "Disposable Develop masking eligibility natural expiry"}).payload, "Develop timed Assignment")
        if len(created) != 1:
            raise SuiteError("Develop expiry must create exactly one Assignment")
        assignment_id = str(positive_int(_object(created[0], "Develop Assignment").get("id"), "Develop Assignment ID"))
        if assignment_id == previous_id:
            raise SuiteError("Develop cannot overwrite Service Assignment audit")
        before_assignment = assert_timed_service_assignment(created[0], identity, assignment_id, role_id, expires_at, "effective", username)
        active_reader = formal_service_role_login(public, login_env)
        active = service_role_user_identity(active_reader, identity["tenant_id"], DEVELOP_ROLE_READER_PERMISSIONS)
        if ({k:v for k,v in active.items() if k != "authorization_version"} != {k:v for k,v in identity.items() if k != "authorization_version"}
                or int(active["authorization_version"]) <= int(identity["authorization_version"])):
            raise SuiteError("Develop timed grant changed identity or functional permissions")
        roles_before = service_subject_role_observation(active_reader, active)
        context = _object(active_reader.request("GET", "/api/v1/system/auth/context", (200,)).payload, "Develop same session")
        if (roles_before["role_keys"] != sorted(initial["role_keys"] + [SERVICE_ELIGIBILITY_ROLE])
                or utc_timestamp(roles_before.get("expires_at"), "Develop observation deadline") != expires_at
                or utc_timestamp(_object(context.get("token"), "Develop credential").get("expires_at"), "Develop token expiry") <= expires_at + timedelta(seconds=15)):
            raise SuiteError("Develop requires the exact qualification deadline and a longer-lived session")
        choice = owner_role_choice(active_reader, locator, source, policy, "develop", engine_id)
        query = "SELECT " + ",".join(BANK_FIELDS) + " FROM " + BANK_SOURCE + " ORDER BY id"
        success = develop_execution(active_reader, engine_id, locator, deadline, query, "sql", choices=[choice])
        snapshot = develop_role_snapshot(success, choice)
        successful_id = success["execution_id"]
        path = "/api/v1/develop/executions/" + successful_id
        history_before = assert_develop_role_result(success, False)
        live_before = assert_develop_role_result(_object(active_reader.request("GET", path + "/result", (200,)).payload, "Develop live result"), True)
        before_wait = service_subject_role_observation(active_reader, active)
        if (SERVICE_ELIGIBILITY_ROLE not in before_wait["role_keys"]
                or utc_timestamp(before_wait.get("observed_at"), "Develop baseline database time") >= expires_at):
            raise SuiteError("Develop positive control must finish before eligibility expires")
        wait_protection_deadline(expires_at, deadline)
        after = service_role_user_identity(active_reader, identity["tenant_id"], DEVELOP_ROLE_READER_PERMISSIONS)
        roles_after = service_subject_role_observation(active_reader, after)
        if (after != active or roles_after["role_keys"] != initial["role_keys"]
                or utc_timestamp(roles_after.get("observed_at"), "Develop expired database time") < expires_at):
            raise SuiteError("Develop natural expiry must preserve the exact session, authorization version and permissions")
        assignment_after = assert_timed_service_assignment(controller.request("GET", "/api/v1/system/tenant/role_assignments/" + assignment_id, (200,)).payload,
            active, assignment_id, role_id, expires_at, "expired", username)
        history = _object(active_reader.request("GET", path, (200,)).payload, "Develop history after expiry")
        if (develop_role_snapshot(history, choice) != snapshot or client.request("GET", policy_path, (200,)).payload != published
                or role_projection(client, enrollment_id, "develop") != installed):
            raise SuiteError("Develop role expiry changed Policy, projection or saved execution choice")
        history_after = assert_develop_role_result(history, False)
        denied = active_reader.request("GET", path + "/result", (409,))
        error = _object(denied.payload, "Develop expired role delivery refusal")
        if (set(error) != {"error", "error_code"} or error.get("error_code") != "query_protection_roles_unavailable"
                or not isinstance(error.get("error"), str) or not error["error"].strip()):
            raise SuiteError("Develop live delivery requires exact role-unavailable 409 with no result")
        failed = develop_execution(active_reader, engine_id, locator, deadline, query, "sql", choices=[choice])
        develop_role_snapshot(failed, choice)
        refusal = validate_develop_protection_refusal(failed, "preparation", "protection_role_choice_unavailable")
        failed_history = _object(active_reader.request("GET", "/api/v1/develop/executions/" + failed["execution_id"], (200,)).payload, "Develop refused history")
        if failed_history.get("execution_id") != failed["execution_id"] or failed_history.get("error_details") != failed.get("error_details"):
            raise SuiteError("Develop role refusal must persist on the same execution")
        validate_develop_protection_refusal(failed_history, "preparation", "protection_role_choice_unavailable")
        recovery = develop_execution(active_reader, engine_id, locator, deadline, query, "sql", choices=[])
        recovery_evidence = assert_develop_role_result(recovery, False)
        recovery_live = assert_develop_role_result(_object(active_reader.request("GET", "/api/v1/develop/executions/" + recovery["execution_id"] + "/result", (200,)).payload, "Develop default recovery"), False)
        ids = [successful_id, failed["execution_id"], recovery["execution_id"]]
        if (len(set(ids)) != 3 or any(str(uuid.UUID(value)) != value or uuid.UUID(value).int == 0 for value in ids)
                or _object(recovery.get("execution_config"), "recovery snapshot").get("content", {}).get("protection_choices") != []
                or service_role_user_identity(active_reader, identity["tenant_id"], DEVELOP_ROLE_READER_PERMISSIONS) != active
                or client.request("GET", policy_path, (200,)).payload != published
                or role_projection(client, enrollment_id, "develop") != installed
                or definition_array(client, "/api/v1/security/protection-baselines") != baselines
                or controller.request("GET", previous_path, (200,)).payload != previous):
            raise SuiteError("Develop recovery changed immutable protection, identity or Service audit facts")
        result = {"identity_before": active, "identity_after": after, "same_access_session_valid": True,
            "functional_permissions_and_authorization_version_unchanged": True, "natural_expiry_verified": True,
            "role_keys_before": roles_before["role_keys"], "role_keys_after": roles_after["role_keys"],
            "assignment_before": before_assignment, "assignment_after": assignment_after,
            "database_observed_before": before_wait["observed_at"], "database_observed_after": roles_after["observed_at"],
            "policy_projection_and_execution_choice_unchanged": True, "choice": choice, "installed_projection": installed,
            "successful_execution_id": successful_id, "selected_live_result": live_before,
            "history_before": history_before, "history_after": history_after,
            "old_live_result_refusal": {"http_status": denied.status, "error_code": error["error_code"], "result_absent": True},
            "new_query_refusal": {**refusal, "execution_id": failed["execution_id"], "same_history_result_absent": True},
            "explicit_default_recovery": {**recovery_evidence, "execution_id": recovery["execution_id"], "live": recovery_live}}
    except BaseException as error:
        failure = error
    errors = []
    assignment_cleanup = None
    if assignment_id is not None:
        try:
            assignment_cleanup = cleanup_timed_service_assignment(controller, identity, assignment_id, role_id, expires_at, username)
        except BaseException as error:
            errors.append(str(error))
    try:
        cleanup_service_role_resources(client, policy_id, None, failure)
    except BaseException as error:
        errors.append(str(error))
    if errors:
        raise SuiteError("Develop natural eligibility expiry cleanup failed: " + "; ".join(errors)) from failure
    if failure:
        raise failure
    if assignment_cleanup != "expired":
        raise SuiteError("Develop natural eligibility cannot pass by revoking its Assignment")
    return dict(result, timed_assignment_cleanup="expired", policy_revoked=True,
                temporary_definitions_created=0, residual_resources=0)


TRANSFER_ROLE_USERNAME = "external-online-security-transfer-reader"
TRANSFER_ROLE_READER_PERMISSIONS = DEVELOP_ROLE_READER_PERMISSIONS | {"develop.data_write.execute", "transfer.task.create",
    "transfer.task.read", "transfer.task.update", "transfer.task.delete", "transfer.task.execute"}


def exact_role_conflict(response: SUPPORT.Response, code: str) -> dict[str, object]:
    error = _object(response.payload, "role qualification refusal")
    if (response.status != 409 or set(error) != {"error", "error_code"} or error.get("error_code") != code
            or not isinstance(error.get("error"), str) or not error["error"].strip()):
        raise SuiteError("role qualification refusal must preserve its exact HTTP code and contain no result")
    return {"http_status": 409, "error_code": code, "result_absent": True}


def transfer_role_execution(client: GatewayClient, path: str, task_id: int, actor_id: str, deadline: float) -> dict[str, object]:
    started = _object(client.request("POST", path + "/start", (200,)).payload, "role Transfer started execution")
    execution_id = started.get("execution_id")
    if not isinstance(execution_id, str) or str(uuid.UUID(execution_id)) != execution_id or uuid.UUID(execution_id).int == 0:
        raise SuiteError("role Transfer must return a real execution UUID")
    while time.monotonic() < deadline:
        execution = _object(client.request("GET", "/api/v1/transfer/executions/" + execution_id, (200,)).payload, "role Transfer execution")
        if execution.get("status") == "success":
            if (execution.get("execution_id") != execution_id or positive_int(execution.get("task_id"), "role Transfer task") != task_id
                    or str(positive_int(execution.get("trigger_by"), "role Transfer actor")) != actor_id
                    or execution.get("trigger_type") != "manual"
                    or nonnegative_int(execution.get("records_read"), "role rows read") != 5
                    or nonnegative_int(execution.get("records_written"), "role rows written") != 5):
                raise SuiteError("role Transfer execution identity or actual counts differ")
            return {"execution_id": execution_id, "task_id": task_id, "same_user_verified": True, "records_read": 5, "records_written": 5}
        if execution.get("status") in TERMINAL_STATUSES:
            raise SuiteError("role Transfer positive control failed")
        time.sleep(1)
    raise SuiteError("role Transfer did not finish before the deadline")


def transfer_role_execution_ids(client: GatewayClient, path: str) -> list[str]:
    page = _object(client.request("GET", path + "/executions?page=1&page_size=100", (200,)).payload, "role task executions")
    rows = [_object(row, "role execution history") for row in _array(page.get("data"), "role task history")]
    ids = [row.get("execution_id") for row in rows]
    if (page.get("total") != len(ids) or len(ids) != len(set(ids)) or not all(
            isinstance(value, str) and str(uuid.UUID(value)) == value and uuid.UUID(value).int != 0 for value in ids)):
        raise SuiteError("role task execution list must be complete and use distinct UUIDs")
    return sorted(ids)


def transfer_role_target(client: GatewayClient, locator: str, selected: bool) -> tuple[dict[str, object], list[dict[str, object]]]:
    columns, rows = preview_rows(client, locator)
    rows = sorted(rows, key=lambda row: normalize_id(row.get("id")))
    return assert_role_masked_rows(rows, columns, selected), rows


def export_no_store(response: SUPPORT.Response) -> str:
    if response.cache_control != ("no-store",):
        raise SuiteError("export delivery must return exactly one Cache-Control: no-store")
    return response.cache_control[0]


def transfer_role_csv(client: GatewayClient, execution: Mapping[str, object], selected: bool,
                      deadline: float, filename: str, actor_id: str) -> tuple[dict[str, object], str]:
    execution_id = execution["execution_id"]
    created_response = client.request("POST", "/api/v1/develop/executions/" + execution_id + "/exports", (202,),
        {"format": "csv", "file_name": filename})
    create_cache = export_no_store(created_response)
    created = _object(created_response.payload, "role CSV session")
    session_id = positive_int(created.get("id"), "role CSV session ID")
    transfer_id = created.get("transfer_execution_id")
    if not isinstance(transfer_id, str) or str(uuid.UUID(transfer_id)) != transfer_id or uuid.UUID(transfer_id).int == 0 or transfer_id == execution_id:
        raise SuiteError("CSV must use its own actual Transfer execution UUID")
    session_path = "/api/v1/develop/exports/" + str(session_id)
    while time.monotonic() < deadline:
        status_response = client.request("GET", session_path, (200,))
        status_cache = export_no_store(status_response)
        session = _object(status_response.payload, "role CSV status")
        if (session.get("id") != session_id or session.get("transfer_execution_id") != transfer_id
                or session.get("format") != "csv" or session.get("requires_current_user", False) is not selected):
            raise SuiteError("CSV session identity, format or current-user delivery binding differs")
        if session.get("status") == "success":
            break
        if session.get("status") in TERMINAL_STATUSES:
            raise SuiteError("role CSV generation failed")
        time.sleep(1)
    else:
        raise SuiteError("role CSV generation timed out")
    if urllib.parse.urlsplit(str(session.get("download_url"))).path != session_path + "/file":
        raise SuiteError("role CSV download must stay on its exact session route")
    transfer = _object(client.request("GET", "/api/v1/transfer/executions/" + transfer_id, (200,)).payload,
                       "CSV actual Transfer execution")
    # Public trigger_by is owner-verified human provenance. Default exports do
    # not acquire a User execution authority, and private Actor/EA fields are
    # intentionally absent from this professional response.
    if (transfer.get("execution_id") != transfer_id or transfer.get("status") != "success"
            or nonnegative_int(transfer.get("task_id"), "CSV task definition") != 0
            or transfer.get("trigger_type") != "manual"
            or positive_int(transfer.get("trigger_by"), "CSV initiator") != positive_int(actor_id, "CSV current User")
            or nonnegative_int(transfer.get("records_read"), "CSV actual rows read") != 5
            or nonnegative_int(transfer.get("records_written"), "CSV actual rows written") != 5):
        raise SuiteError("CSV actual Transfer execution provenance, status or counts differ")
    file_response = client.request("GET", session_path + "/file", (200,), raw_response=True)
    file_cache = export_no_store(file_response)
    raw = file_response.payload
    if not isinstance(raw, bytes) or not raw:
        raise SuiteError("CSV control needs actual nonempty file bytes")
    try:
        reader = csv.DictReader(io.StringIO(raw.decode("utf-8-sig")))
        rows = list(reader)
    except (UnicodeError, csv.Error) as error:
        raise SuiteError("role CSV must be valid UTF-8") from error
    if reader.fieldnames != BANK_FIELDS:
        raise SuiteError("role CSV changed its columns")
    for row in rows:
        if row.get(BANK_FIELD) == "":
            row[BANK_FIELD] = None
    evidence = assert_role_masked_rows(rows, BANK_FIELDS, selected)
    return ({**evidence, "session_id": session_id, "transfer_execution_id": transfer_id,
             "bytes": len(raw), "sha256": hashlib.sha256(raw).hexdigest(), "csv_empty_cells_verified": True,
             "cache_control": {"create": create_cache, "status": status_cache, "file": file_cache}}, session_path)


def export_boundary(response: SUPPORT.Response, owner: str, phase: str, session_id: int,
                    stage: str, language: str = "") -> dict[str, object]:
    cache = export_no_store(response)
    identifiers = {part.strip() for value in response.request_id for part in value.split(",") if part.strip()}
    if len(identifiers) != 1:
        raise SuiteError("export response needs one unambiguous request identity")
    request_id = identifiers.pop()
    try:
        if str(uuid.UUID(request_id)) != request_id or uuid.UUID(request_id).int == 0:
            raise ValueError
    except (ValueError, TypeError, AttributeError) as error:
        raise SuiteError("export response request identity must be a UUID") from error
    return {"owner": owner, "phase": phase, "session_id": session_id, "stage": stage,
            "language": language, "request_id": request_id, "http_status": response.status, "cache_control": cache}


def default_export_csv(client: GatewayClient, owner: str, locator: str, query_id: str,
                       phase: str, actor_id: str, deadline: float, directory: Path,
                       boundaries: list[dict[str, object]]) -> tuple[dict[str, object], dict[str, object]]:
    selected = phase == "tightened"
    route = "/api/v1/manager/exports" if owner == "manager" else "/api/v1/develop/executions/" + query_id + "/exports"
    filename = owner + "-" + phase + ".csv"
    body = {"format": "csv", "file_name": filename}
    if owner == "manager":
        body["source_item_locator"] = locator
    response = client.request("POST", route, (202,), body)
    session = _object(response.payload, "default export session")
    session_id = positive_int(session.get("id"), "default export session ID")
    transfer_id = session.get("transfer_execution_id")
    try:
        if not isinstance(transfer_id, str) or str(uuid.UUID(transfer_id)) != transfer_id or uuid.UUID(transfer_id).int == 0 or transfer_id == query_id:
            raise ValueError
    except (ValueError, TypeError, AttributeError) as error:
        raise SuiteError("default export requires a separate actual Transfer UUID") from error
    boundaries.append(export_boundary(response, owner, phase, session_id, "create"))
    path = "/api/v1/" + owner + "/exports/" + str(session_id)
    polls = []
    while time.monotonic() < deadline:
        response = client.request("GET", path, (200,))
        poll = export_boundary(response, owner, phase, session_id, "status")
        polls.append(poll)
        session = _object(response.payload, "default export status")
        if (session.get("id") != session_id or session.get("transfer_execution_id") != transfer_id
                or session.get("format") != "csv" or session.get("requires_current_user", False) is not False):
            raise SuiteError("default export changed its session identity or acquired a role selection")
        if session.get("status") == "success":
            break
        if session.get("status") in TERMINAL_STATUSES:
            raise SuiteError("default export failed before file delivery")
        time.sleep(1)
    else:
        raise SuiteError("default export generation timed out")
    boundaries.append(poll)
    if urllib.parse.urlsplit(str(session.get("download_url"))).path != path + "/file":
        raise SuiteError("default export download route differs from its session")
    transfer = _object(client.request("GET", "/api/v1/transfer/executions/" + transfer_id, (200,)).payload,
                       "default export actual Transfer execution")
    if (transfer.get("execution_id") != transfer_id or transfer.get("status") != "success"
            or nonnegative_int(transfer.get("task_id"), "default export task") != 0
            or transfer.get("trigger_type") != "manual"
            or positive_int(transfer.get("trigger_by"), "default export initiator") != positive_int(actor_id, "current User")
            or nonnegative_int(transfer.get("records_read"), "default export read count") != 5
            or nonnegative_int(transfer.get("records_written"), "default export write count") != 5):
        raise SuiteError("default export execution provenance, status or counts differ")
    response = client.request("GET", path + "/file", (200,), raw_response=True)
    boundaries.append(export_boundary(response, owner, phase, session_id, "file"))
    if (not isinstance(response.content_type, str) or response.content_type.split(";", 1)[0].strip().lower() != "text/csv"
            or not isinstance(response.content_disposition, str) or response.content_disposition.split(";", 1)[0].strip().lower() != "attachment"
            or not isinstance(response.payload, bytes) or not response.payload):
        raise SuiteError("default export must deliver actual CSV attachment bytes")
    try:
        reader = csv.DictReader(io.StringIO(response.payload.decode("utf-8-sig"), newline=""))
        rows = list(reader)
    except (UnicodeError, csv.Error) as error:
        raise SuiteError("default export is not valid UTF-8 CSV") from error
    if reader.fieldnames != BANK_FIELDS or any(set(row) != set(BANK_FIELDS) for row in rows):
        raise SuiteError("default CSV changed the source columns")
    for row in rows:
        if row[BANK_FIELD] == "":
            row[BANK_FIELD] = None
    rows.sort(key=lambda row: normalize_id(row.get("id")))
    evidence = assert_role_masked_rows(rows, BANK_FIELDS, selected)
    records = {normalize_id(row["id"]): row for row in rows}
    directory.mkdir(parents=True, exist_ok=True, mode=0o700)
    (directory / filename).write_bytes(response.payload)
    return ({**evidence, "owner": owner, "phase": phase, "session_id": session_id,
             "transfer_execution_id": transfer_id, "artifact": filename, "bytes": len(response.payload),
             "sha256": hashlib.sha256(response.payload).hexdigest(), "status_poll_observations": polls,
             "csv_empty_cells_verified": True}, records)


def default_export_refusals(client: GatewayClient, exports: list[dict[str, object]], phase: str,
                            boundaries: list[dict[str, object]]) -> None:
    for item in exports:
        owner, session_id = str(item["owner"]), positive_int(item["session_id"], "old export session")
        path = "/api/v1/" + owner + "/exports/" + str(session_id)
        for language, advice in (("zh-CN", "重新导出"), ("en", "Export again")):
            for stage, suffix in (("status", ""), ("file", "/file")):
                response = client.request("GET", path + suffix, (409,), language=language)
                boundary = export_boundary(response, owner, phase, session_id, stage, language)
                payload = _object(response.payload, "old export protection refusal")
                if (set(payload) != {"error", "error_code"} or payload.get("error_code") != "export_protection_changed"
                        or not isinstance(payload.get("error"), str) or advice not in payload["error"]
                        or not isinstance(response.content_type, str) or response.content_type.split(";", 1)[0].strip().lower() != "application/json"
                        or response.content_disposition is not None):
                    raise SuiteError("old export must refuse with its precise localized JSON cause and no attachment or result")
                boundaries.append(dict(boundary, error_code=payload["error_code"], result_absent=True,
                                       reexport_advice_verified=True))


def exercise_default_export_protection(client: GatewayClient, engine_id: int, database: str,
        bank: Mapping[str, object], identity: Mapping[str, object], deadline: float, directory: Path) -> dict[str, object]:
    """Only this disposable source's export override changes; no IAM or source writes."""
    source = find_item(client, engine_id, database + "." + BANK_SOURCE, "table")
    locator = build_item_locator(engine_id, source)
    if urllib.parse.parse_qs(urllib.parse.urlsplit(locator).query).get("item_id") != [str(positive_int(source.get("id"), "source Meta item"))]:
        raise SuiteError("native Manager export must retain its actual Meta snapshot identity")
    assessment_id, enrollment_id = str(bank["assessment_id"]), str(bank["enrollment_id"])
    def policies():
        return [item for item in list_pages(client, "/api/v1/security/protection-policies")
                if item.get("assessment_id") == assessment_id and item.get("consumer_owner") == "transfer" and item.get("action") == "export"]
    existing = policies()
    if len(existing) > 1 or any(item.get("state") != "revoked" for item in existing):
        raise SuiteError("default export probe cannot take over an active or ambiguous Policy")
    previous = existing[0] if existing else None
    policy_id = str(previous["id"]) if previous else None
    initial_version = positive_int(previous["version"], "initial export Policy version") if previous else 0
    nonce = "online-default-export-" + str(uuid.uuid4())
    initial_projection = role_projection(client, enrollment_id, "transfer")
    baseline = definition_array(client, "/api/v1/security/protection-baselines")
    before_identity = validate_user_identity(client, positive_int(identity["tenant_id"], "export Tenant"))
    if before_identity != identity:
        raise SuiteError("default export must retain its original ordinary User")
    query = develop_execution(client, engine_id, locator, deadline,
        "SELECT " + ",".join(BANK_FIELDS) + " FROM " + BANK_SOURCE + " ORDER BY id", "sql", choices=[], export_choices=[])
    assert_develop_role_result(query, False)
    query_id = str(query["execution_id"])
    if str(uuid.UUID(query_id)) != query_id or uuid.UUID(query_id).int == 0:
        raise SuiteError("default export query needs its actual UUID")
    query_snapshot = json.loads(json.dumps(query.get("execution_config")))
    content = _object(_object(query_snapshot, "default query snapshot").get("content"), "default query content")
    if content.get("protection_choices") != [] or content.get("export_protection_choices") != []:
        raise SuiteError("default export query must freeze explicit empty choices")
    exports, boundaries, records, projections = [], [], {}, {"before": initial_projection}
    attempted = False
    restored = False
    final_policy = None
    def read_owned_policy():
        candidates = policies()
        if len(candidates) > 1:
            raise SuiteError("concurrent export Policy identity change")
        if not candidates:
            return None
        current = _object(client.request("GET", "/api/v1/security/protection-policies/" + str(candidates[0]["id"]), (200,)).payload, "export Policy readback")
        if (current.get("assessment_id") != assessment_id or current.get("consumer_owner") != "transfer"
                or current.get("action") != "export" or (policy_id is not None and str(current.get("id")) != policy_id)):
            raise SuiteError("export Policy binding changed during cleanup")
        return current
    def restore_policy():
        nonlocal restored, final_policy, policy_id
        current = read_owned_policy()
        if current is None and previous is None:
            restored = True  # The attempted create did not persist.
            return
        if current is None:
            raise SuiteError("existing export Policy disappeared during cleanup")
        version = positive_int(current.get("version"), "cleanup export Policy version")
        if current.get("state") == "revoked" and version == initial_version:
            restored, final_policy = True, current
            return
        revision = _object(current.get("current"), "cleanup Policy revision")
        if (not isinstance(revision.get("rationale"), str) or not revision["rationale"].startswith(nonce)
                or version not in {initial_version + 1, initial_version + 2}):
            raise SuiteError("concurrent Policy mutation: cleanup will not overwrite it")
        policy_id = str(current["id"])
        if current.get("state") == "active" and version == initial_version + 1:
            final_policy = _object(client.request("DELETE", "/api/v1/security/protection-policies/" + policy_id, (200,),
                {"version": version, "rationale": nonce + " restore default export"}).payload, "restored export Policy")
        elif current.get("state") == "revoked" and version == initial_version + 2:
            final_policy = current  # A DELETE with an uncertain result already committed.
        else:
            raise SuiteError("unexpected export Policy cleanup transition")
        if final_policy.get("state") != "revoked" or positive_int(final_policy.get("version"), "restored Policy version") != initial_version + 2:
            raise SuiteError("export Policy restoration did not revoke exactly our override")
        restored = True
    failure = None
    try:
        for phase in ("before", "tightened", "restored"):
            if phase == "tightened":
                body = {"effect": "mask", "algorithm": STRUCTURED_MASK_ALGORITHM,
                        "parameters": {"prefix_runes": 0, "suffix_runes": 0, "mask_rune": "*"},
                        "invalid_value_effect": "suppress", "role_options": [], "rationale": nonce + " temporary export tightening"}
                attempted = True
                response = client.request("PUT" if previous else "POST", "/api/v1/security/protection-policies" + ("/" + policy_id if previous else ""),
                    (200,) if previous else (201,), dict(body, version=initial_version) if previous else dict(body, assessment_id=assessment_id, consumer_owner="transfer", action="export"))
                active = _object(response.payload, "temporary default export Policy")
                candidate_id = active.get("id")
                if (not isinstance(candidate_id, str) or str(uuid.UUID(candidate_id)) != candidate_id or uuid.UUID(candidate_id).int == 0
                        or (policy_id is not None and candidate_id != policy_id)
                        or active.get("assessment_id") != assessment_id or active.get("consumer_owner") != "transfer"
                        or active.get("action") != "export" or active.get("state") != "active"
                        or positive_int(active.get("version"), "active Policy version") != initial_version + 1):
                    raise SuiteError("default export tightening changed an unexpected Policy binding or version")
                policy_id = candidate_id
                projections[phase] = wait_role_projection(client, enrollment_id, projections["before"], deadline, "transfer")
                default_export_refusals(client, exports, "after_tightening", boundaries)
            elif phase == "restored":
                restore_policy()
                projections[phase] = wait_role_projection(client, enrollment_id, projections["tightened"], deadline, "transfer")
                default_export_refusals(client, exports, "after_restoration", boundaries)
            for owner in ("manager", "develop"):
                item, data = default_export_csv(client, owner, locator, query_id, phase, str(identity["principal_id"]), deadline, directory, boundaries)
                exports.append(item)
                records[owner, phase] = data
                if phase == "restored" and data != records[owner, "before"]:
                    raise SuiteError("default re-export did not restore the initial record values")
        ids = [item["transfer_execution_id"] for item in exports]
        keys = {(x["owner"], x["phase"], x["session_id"], x["stage"], x["language"]) for x in boundaries}
        if (len(exports) != 6 or len(set(ids + [query_id])) != 7 or len(boundaries) != 42 or len(keys) != 42
                or len({x["request_id"] for x in boundaries}) != 42
                or sum(x["http_status"] == 409 for x in boundaries) != 24
                or records["manager", "before"] != records["develop", "before"]
                or records["manager", "tightened"] != records["develop", "tightened"]
                or validate_user_identity(client, positive_int(identity["tenant_id"], "export Tenant")) != identity
                or definition_array(client, "/api/v1/security/protection-baselines") != baseline):
            raise SuiteError("default export matrix, identity, baseline or owner parity differs")
        retained_query = _object(client.request("GET", "/api/v1/develop/executions/" + query_id, (200,)).payload, "unchanged default export query")
        if retained_query.get("execution_config") != query_snapshot:
            raise SuiteError("default export changed its original query snapshot")
        assert_develop_role_result(retained_query, False)
    except BaseException as error:
        failure = error
    if attempted and not restored:
        try:
            restore_policy()
        except BaseException as error:
            raise SuiteError("default export Policy cleanup failed: " + str(error)) from failure
    if failure:
        raise failure
    if not restored or final_policy is None:
        raise SuiteError("default export did not verify restoration")
    return {"source_locator": locator, "query_execution_id": query_id, "exports": exports, "boundaries": boundaries,
            "projections": projections, "policy_id": policy_id, "initial_policy_version": initial_version,
            "final_policy_version": positive_int(final_policy["version"], "final Policy version"),
            "policy_restored": True, "same_user_and_baselines_unchanged": True, "query_snapshot_unchanged": True,
            "retained_export_sessions": 6, "artifact_cleanup_scope": "isolated Infra teardown"}


def exercise_transfer_role_membership_expiry(client: GatewayClient, engine_id: int, target_engine_id: int, database: str,
        bank: Mapping[str, object], owner_identity: Mapping[str, object], run_id: str, deadline: float,
        environment: Mapping[str, str] | None = None) -> dict[str, object]:
    env = os.environ if environment is None else environment
    username, password = (env.get(key) for key in TRANSFER_ROLE_ENVIRONMENT)
    if username != TRANSFER_ROLE_USERNAME or not isinstance(password, str) or not password:
        raise SuiteError("Transfer expiry requires its own disposable reader credentials")
    login = {"ADDP_ONLINE_SECURITY_ROLE_USER_USERNAME": username, "ADDP_ONLINE_SECURITY_ROLE_USER_PASSWORD": password}
    public = GatewayClient(client.base_url, "", client.timeout)
    controller = GatewayClient(client.base_url, env["ADDP_ONLINE_SECURITY_ROLE_CONTROLLER_ACCESS_TOKEN"], client.timeout)
    reader = formal_service_role_login(public, login)
    identity = service_role_user_identity(reader, str(owner_identity["tenant_id"]), TRANSFER_ROLE_READER_PERMISSIONS)
    operator = service_role_user_identity(controller, identity["tenant_id"], SERVICE_ROLE_EXPIRY_CONTROLLER_PERMISSIONS, iam_controller=True)
    if len({identity["principal_id"], operator["principal_id"], owner_identity["principal_id"]}) != 3:
        raise SuiteError("Transfer reader, governor and controller must be distinct")
    initial = service_subject_role_observation(reader, identity)
    if SERVICE_ELIGIBILITY_ROLE in initial["role_keys"]:
        raise SuiteError("Transfer reader must start without masking eligibility")
    previous_path = "/api/v1/system/tenant/role_assignments/" + str(positive_int(env["ADDP_ONLINE_SECURITY_ROLE_ASSIGNMENT_ID"], "Service audit ID"))
    previous = _object(controller.request("GET", previous_path, (200,)).payload, "Service qualification audit")
    if (previous.get("role_key") != SERVICE_ELIGIBILITY_ROLE or previous.get("status") != "revoked"
            or previous.get("username") != "external-online-security-role-reader" or previous.get("principal_id") == identity["principal_id"]):
        raise SuiteError("Transfer must preserve the other reader's revoked eligibility audit")
    role_id = str(positive_int(previous.get("role_id"), "eligibility Role ID"))
    cleanup_reader = reader
    assignment_id = policy_id = None
    expires_at = None
    tasks = []
    failure = None
    result = {}
    try:
        source = find_item(client, engine_id, database + "." + BANK_SOURCE, "table")
        target = find_item(client, target_engine_id, TARGET_SCHEMA + "." + BANK_TARGET, "table")
        locator, target_locator = build_item_locator(engine_id, source), build_item_locator(target_engine_id, target)
        parent = build_schema_locator(target_engine_id, target)
        enrollment_id = str(bank["enrollment_id"])
        baselines = definition_array(client, "/api/v1/security/protection-baselines")
        before_projection = role_projection(client, enrollment_id, "transfer")
        policy = create_role_policy(client, str(bank["assessment_id"]), [SERVICE_ELIGIBILITY_ROLE], "transfer")
        policy_id = str(policy["id"])
        installed = wait_role_projection(client, enrollment_id, before_projection, deadline, "transfer")
        policy_path = "/api/v1/security/protection-policies/" + policy_id
        published = client.request("GET", policy_path, (200,)).payload
        expires_at = utc_timestamp(service_subject_role_observation(reader, identity).get("observed_at"), "Transfer database time") + timedelta(seconds=SERVICE_ROLE_EXPIRY_SECONDS)
        if deadline - time.monotonic() < SERVICE_ROLE_EXPIRY_SECONDS + 15:
            raise SuiteError("Transfer expiry has insufficient remaining suite budget")
        created = _array(controller.request("POST", "/api/v1/system/tenant/role_assignments", (201,), {
            "membership_id": identity["membership_id"], "role_ids": [role_id], "valid_until": expires_at.isoformat(),
            "reason": "Disposable Transfer role eligibility natural expiry"}).payload, "Transfer timed Assignment")
        if len(created) != 1:
            raise SuiteError("Transfer must create exactly one timed qualification")
        assignment_id = str(positive_int(_object(created[0], "Transfer Assignment").get("id"), "Transfer Assignment ID"))
        if assignment_id == previous["id"]:
            raise SuiteError("Transfer cannot replace an older audit Assignment")
        before_assignment = assert_timed_service_assignment(created[0], identity, assignment_id, role_id, expires_at, "effective", username)
        active_reader = formal_service_role_login(public, login)
        cleanup_reader = active_reader
        active = service_role_user_identity(active_reader, identity["tenant_id"], TRANSFER_ROLE_READER_PERMISSIONS)
        if ({k:v for k,v in active.items() if k != "authorization_version"} != {k:v for k,v in identity.items() if k != "authorization_version"}
                or int(active["authorization_version"]) <= int(identity["authorization_version"])):
            raise SuiteError("Transfer timed grant changed functional identity or permissions")
        roles_before = service_subject_role_observation(active_reader, active)
        context = _object(active_reader.request("GET", "/api/v1/system/auth/context", (200,)).payload, "Transfer same session")
        if (roles_before["role_keys"] != sorted(initial["role_keys"] + [SERVICE_ELIGIBILITY_ROLE])
                or utc_timestamp(roles_before.get("expires_at"), "Transfer observation deadline") != expires_at
                or utc_timestamp(_object(context.get("token"), "Transfer credential").get("expires_at"), "Transfer token expiry") <= expires_at + timedelta(seconds=15)):
            raise SuiteError("Transfer requires the exact role deadline and a longer-lived session")
        choice = owner_role_choice(active_reader, locator, source, policy, "transfer")
        selection = {"source_locator": locator, "protection_choices": [choice]}
        checked = active_reader.request("POST", "/api/v1/transfer/source-protection-checks", (200,), selection).payload
        if checked != {"valid": True}:
            raise SuiteError("Transfer selected method was not valid before expiry")
        body = transfer_payload("p145_role_expiry_" + run_suffix(run_id, "_"), locator, parent, BANK_TARGET)
        body["config"]["source"]["protection_choices"] = [choice]
        created_task = _object(active_reader.request("POST", "/api/v1/transfer/task-definitions", (201,), body).payload, "role task")
        task_id = positive_int(created_task.get("id"), "role task ID")
        tasks.append(task_id)
        task_path = "/api/v1/transfer/task-definitions/" + str(task_id)
        first_execution = transfer_role_execution(active_reader, task_path, task_id, active["principal_id"], deadline)
        target_before, target_rows = transfer_role_target(client, target_locator, True)
        saved = _object(active_reader.request("GET", task_path, (200,)).payload, "saved role task")
        saved_config = _object(saved.get("config"), "saved Transfer config")
        if _object(saved_config.get("source"), "saved source").get("protection_choices") != [choice]:
            raise SuiteError("Transfer did not persist the exact role choice")
        history_ids = transfer_role_execution_ids(active_reader, task_path)
        if history_ids != [first_execution["execution_id"]]:
            raise SuiteError("role task must start with exactly one successful execution")
        query = "SELECT " + ",".join(BANK_FIELDS) + " FROM " + BANK_SOURCE + " ORDER BY id"
        source_query = develop_execution(active_reader, engine_id, locator, deadline, query, "sql", export_choices=[choice])
        query_default = assert_develop_role_result(source_query, False)
        query_config = _object(source_query.get("execution_config"), "export query snapshot")
        if _object(query_config.get("content"), "export content").get("export_protection_choices") != [choice]:
            raise SuiteError("query snapshot must freeze the separate export selection")
        csv_before, session_path = transfer_role_csv(active_reader, source_query, True, deadline, "p145-role-expiry-selected.csv", active["principal_id"])
        before_wait = service_subject_role_observation(active_reader, active)
        if (SERVICE_ELIGIBILITY_ROLE not in before_wait["role_keys"]
                or utc_timestamp(before_wait.get("observed_at"), "Transfer positive database time") >= expires_at):
            raise SuiteError("task and actual CSV controls must complete before natural expiry")
        wait_protection_deadline(expires_at, deadline)
        after = service_role_user_identity(active_reader, identity["tenant_id"], TRANSFER_ROLE_READER_PERMISSIONS)
        roles_after = service_subject_role_observation(active_reader, after)
        if (after != active or roles_after["role_keys"] != initial["role_keys"]
                or utc_timestamp(roles_after.get("observed_at"), "Transfer expired database time") < expires_at):
            raise SuiteError("Transfer expiry must preserve the same session and all functional authority")
        assignment_after = assert_timed_service_assignment(controller.request("GET", "/api/v1/system/tenant/role_assignments/" + assignment_id, (200,)).payload,
            active, assignment_id, role_id, expires_at, "expired", username)
        denials = {}
        export_cache_refusals = {}
        for name, method, path, payload, code in (
            ("task_start", "POST", task_path + "/start", None, "transfer_protection_roles_unavailable"),
            ("task_name_update", "PUT", task_path, {"name": body["name"] + "-refused"}, "transfer_protection_roles_unavailable"),
            ("direct_selection_check", "POST", "/api/v1/transfer/source-protection-checks", selection, "transfer_protection_roles_unavailable"),
            ("old_export_status", "GET", session_path, None, "query_protection_roles_unavailable"),
            ("old_file_download", "GET", session_path + "/file", None, "query_protection_roles_unavailable"),
            ("new_export_same_snapshot", "POST", "/api/v1/develop/executions/" + source_query["execution_id"] + "/exports", {"format": "csv", "file_name": "must-not-create.csv"}, "query_protection_roles_unavailable")):
            refusal_response = active_reader.request(method, path, (409,), payload)
            denials[name] = exact_role_conflict(refusal_response, code)
            if path.startswith("/api/v1/develop/"):
                export_cache_refusals[name] = export_no_store(refusal_response)
        retained = _object(active_reader.request("GET", task_path, (200,)).payload, "retained expired task")
        _, target_after_rows = transfer_role_target(client, target_locator, True)
        old_query = _object(active_reader.request("GET", "/api/v1/develop/executions/" + source_query["execution_id"], (200,)).payload, "retained export query")
        if (retained.get("config") != saved_config or retained.get("name") != saved.get("name")
                or transfer_role_execution_ids(active_reader, task_path) != history_ids or target_after_rows != target_rows
                or old_query.get("execution_config") != query_config or client.request("GET", policy_path, (200,)).payload != published
                or role_projection(client, enrollment_id, "transfer") != installed):
            raise SuiteError("expired qualification changed task/query/Policy/projection or wrote a new target execution")
        assert_develop_role_result(old_query, False)
        cleared_config = json.loads(json.dumps(saved_config))
        cleared_config["source"]["protection_choices"] = []
        cleared = _object(active_reader.request("PUT", task_path, (200,), {"config": cleared_config}).payload, "explicit default task")
        if _object(cleared.get("config"), "cleared task config").get("source", {}).get("protection_choices") != []:
            raise SuiteError("default recovery requires explicit saved empty choices")
        recovered_execution = transfer_role_execution(active_reader, task_path, task_id, active["principal_id"], deadline)
        target_default, _ = transfer_role_target(client, target_locator, False)
        recovered_query = develop_execution(active_reader, engine_id, locator, deadline, query, "sql", export_choices=[])
        assert_develop_role_result(recovered_query, False)
        if _object(recovered_query.get("execution_config"), "default query").get("content", {}).get("export_protection_choices") != []:
            raise SuiteError("default CSV recovery must explicitly clear the export selection")
        csv_default, new_session_path = transfer_role_csv(active_reader, recovered_query, False, deadline, "p145-role-expiry-default.csv", active["principal_id"])
        old_file_response = active_reader.request("GET", session_path + "/file", (409,))
        still_denied = exact_role_conflict(old_file_response, "query_protection_roles_unavailable")
        export_cache_refusals["old_file_after_default_recovery"] = export_no_store(old_file_response)
        execution_ids = [first_execution["execution_id"], recovered_execution["execution_id"], source_query["execution_id"], recovered_query["execution_id"],
                         csv_before["transfer_execution_id"], csv_default["transfer_execution_id"]]
        if (len(set(execution_ids)) != 6 or new_session_path == session_path
                or transfer_role_execution_ids(active_reader, task_path) != sorted([first_execution["execution_id"], recovered_execution["execution_id"]])
                or service_role_user_identity(active_reader, identity["tenant_id"], TRANSFER_ROLE_READER_PERMISSIONS) != active
                or client.request("GET", policy_path, (200,)).payload != published or role_projection(client, enrollment_id, "transfer") != installed
                or definition_array(client, "/api/v1/security/protection-baselines") != baselines
                or controller.request("GET", previous_path, (200,)).payload != previous):
            raise SuiteError("Transfer default recovery changed qualification or protection facts")
        result = {"identity_before": active, "identity_after": after, "same_access_session_valid": True,
            "functional_permissions_and_authorization_version_unchanged": True, "natural_expiry_verified": True,
            "assignment_before": before_assignment, "assignment_after": assignment_after,
            "role_keys_before": roles_before["role_keys"], "role_keys_after": roles_after["role_keys"],
            "database_observed_before": before_wait["observed_at"], "database_observed_after": roles_after["observed_at"],
            "choice": choice, "installed_projection": installed, "task_id": task_id, "first_execution": first_execution,
            "selected_target": target_before, "default_query_preview": query_default, "selected_csv": csv_before,
            "same_session_refusals": denials, "export_refusal_cache_control": export_cache_refusals,
            "no_execution_or_target_write_after_refusal": True,
            "task_query_policy_and_projection_unchanged": True, "export_bff_role_reason_preserved": True, "default_execution": recovered_execution,
            "default_target": target_default, "default_csv": csv_default, "old_file_still_refused_after_default_recovery": still_denied}
    except BaseException as error:
        failure = error
    errors = []
    assignment_cleanup = None
    for cleanup in (
        lambda: cleanup_tasks(cleanup_reader, tasks),
        lambda: cleanup_service_role_resources(client, policy_id, None, failure),
        lambda: cleanup_timed_service_assignment(controller, identity, assignment_id, role_id, expires_at, username) if assignment_id is not None else None):
        try:
            value = cleanup()
            if value in ("expired", "revoked"):
                assignment_cleanup = value
        except BaseException as error:
            errors.append(str(error))
    if errors:
        raise SuiteError("Transfer expiry cleanup failed: " + "; ".join(errors)) from failure
    if failure:
        raise failure
    if assignment_cleanup != "expired":
        raise SuiteError("Transfer expiry cannot pass by revoking qualification")
    return dict(result, timed_assignment_cleanup="expired", policy_revoked=True, task_deleted=True,
                created_resources=1, deleted_resources=1, residual_resources=0,
                retained_export_sessions=2, retained_export_cleanup_boundary="disposable_infra")


def validity_snapshot(enrollment: Mapping[str, object], mode: str,
                      expected_deadline: datetime | None, *, expired: bool = False) -> dict[str, object]:
    if mode not in {"permanent", "until"} or (mode == "permanent") != (expected_deadline is None) or (expired and mode == "permanent"):
        raise SuiteError("invalid resource validity expectation")
    if enrollment.get("validity_mode") != mode or "expires_at" not in enrollment:
        raise SuiteError("resource protection validity mode is missing or differs")
    actual = enrollment["expires_at"]
    if expected_deadline is None:
        if actual is not None:
            raise SuiteError("permanent resource has an unexpected deadline")
    elif utc_timestamp(actual, "resource protection deadline") != expected_deadline:
        raise SuiteError("resource protection deadline changed")
    progress = [_object(item, "validity Owner") for item in _array(enrollment.get("owner_progress"), "resource validity owners")]
    if len(progress) != len(PROTECTION_OWNERS):
        raise SuiteError("resource validity requires all required Owner projections")
    result = {}
    for owner in PROTECTION_OWNERS:
        matches = [item for item in progress if item.get("consumer_owner") == owner]
        if len(matches) != 1:
            raise SuiteError("resource validity Owner is missing or duplicated")
        item = matches[0]
        if (item.get("acknowledged") is not True or item.get("projection_state") != "active"
                or item.get("validity") != ("expired" if expired else "valid")
                or "expires_at" not in item):
            raise SuiteError("resource validity is not synchronized or has the wrong time state: "
                             f"Owner={owner}, acknowledged={item.get('acknowledged')}, "
                             f"projection_state={item.get('projection_state')}, validity={item.get('validity')}")
        if expected_deadline is None:
            if item["expires_at"] is not None:
                raise SuiteError("permanent Owner still has a hidden deadline")
        elif utc_timestamp(item["expires_at"], "Owner deadline") != expected_deadline:
            raise SuiteError("Owner did not install the exact resource deadline")
        revision = item.get("revision")
        if not isinstance(revision, str) or not re.fullmatch(r"[0-9]{20}", revision):
            raise SuiteError("validity Owner revision is invalid")
        result[owner] = {key: item[key] for key in ("projection_id", "revision", "published_cursor")}
    return result


def wait_protection_deadline(expires_at: datetime, deadline: float) -> None:
    # Real elapsed wall-clock time; never modify clocks or bypass Owner stores.
    while datetime.now(timezone.utc) <= expires_at + timedelta(seconds=1):
        if time.monotonic() >= deadline:
            raise SuiteError("resource protection natural expiry exceeded the suite budget")
        time.sleep(1)


def exercise_resource_validity(client: GatewayClient, enrollment_id: str, source_engine_id: int,
                               target_engine_id: int, locator: str, parent_locator: str,
                               target_locator: str, service_name: str, task_name: str,
                               identity: Mapping[str, object], deadline: float,
                               tasks: list[int]) -> dict[str, object]:
    wait_for_algorithm_projections(client, enrollment_id, deadline)
    path = "/api/v1/security/protection-enrollments/" + enrollment_id
    original = _object(client.request("GET", path, (200,)).payload, "validity resource")
    initial = validity_snapshot(original, "permanent", None)
    processes = {owner: SUPPORT.ready_process(owner) for owner in OWNER_ACTIONS}
    configured_deadline = (datetime.now(timezone.utc) + timedelta(seconds=90)).replace(microsecond=0)
    def update(row, mode, until):
        return _object(client.request("PUT", path + "/validity", (200,), {
            "version": positive_int(row.get("version"), "validity resource version"),
            "validity_mode": mode, "expires_at": until.isoformat() if until else None,
        }).payload, "updated validity resource")
    def synchronized(mode, until):
        wait_for_algorithm_projections(client, enrollment_id, deadline)
        row = _object(client.request("GET", path, (200,)).payload, "synchronized validity resource")
        return row, validity_snapshot(row, mode, until)
    def normal_outputs(suffix):
        columns, rows = preview_rows(client, locator)
        return {"manager": assert_mysql_customer_rows(rows, "Manager validity " + suffix, columns),
                "develop": assert_mysql_customer_rows(develop_rows(client, source_engine_id, locator, deadline), "Develop validity " + suffix),
                "service": assert_mysql_customer_rows(service_rows(client, service_name), "Service validity " + suffix),
                "transfer": verify_mysql_transfer_output(client, target_engine_id, locator, parent_locator,
                    task_name + "_validity_" + suffix, identity, deadline, tasks)}
    changed = False
    result = {}
    try:
        changed = True
        bounded = update(original, "until", configured_deadline)
        bounded, installed = synchronized("until", configured_deadline)
        for owner in OWNER_ACTIONS:
            if (installed[owner]["projection_id"] != initial[owner]["projection_id"]
                    or installed[owner]["revision"] <= initial[owner]["revision"]):
                raise SuiteError("validity update did not publish higher stable Owner revisions")
        conflict = client.request("PUT", path + "/validity", (409,), {
            "version": original["version"], "validity_mode": "permanent", "expires_at": None,
        })
        if _object(conflict.payload, "stale validity rejection").get("error_code") != "resource_version_conflict":
            raise SuiteError("stale validity update did not produce a version conflict")
        before = normal_outputs("before")
        if datetime.now(timezone.utc) >= configured_deadline:
            raise SuiteError("bounded validity pre-expiry outputs finished after the deadline")
        wait_protection_deadline(configured_deadline, deadline)
        expiry_observed_at = datetime.now(timezone.utc).isoformat()
        expired = _object(client.request("GET", path, (200,)).payload, "expired resource")
        if validity_snapshot(expired, "until", configured_deadline, expired=True) != installed:
            raise SuiteError("natural expiry silently refreshed Owner rules")
        query = urllib.parse.urlencode({"locator": locator, "page": 1, "page_size": 100})
        manager = client.request("GET", "/api/v1/manager/preview?" + query, (403,))
        validate_manager_protection_refusal(manager)
        if any(key in _object(manager.payload, "expired preview error") for key in ("data", "rows", "columns")):
            raise SuiteError("expired preview exposed data or field structure")
        develop = develop_execution(client, source_engine_id, locator, deadline,
            "SELECT id, customer_code, email FROM customers ORDER BY id", "sql")
        if develop.get("status") != "failed" or "result" in (develop.get("metadata") or {}):
            raise SuiteError("expired Develop query returned a result")
        validate_develop_protection_refusal(develop, "preparation", "protection_expired")
        service = client.request("POST", "/api/query/" + urllib.parse.quote(service_name, safe="") + "/query", (403,), {
            "select": ["id", "customer_code", "email"], "order_by": [{"field": "id", "direction": "asc"}],
            "page": {"limit": 100}, "format": "json",
        })
        validate_service_protection_refusal(service, "protection_expired")
        columns_before, rows_before = preview_rows(client, target_locator)
        _, transfer = create_and_run_task(client, transfer_payload(task_name + "_validity_expired", locator, parent_locator),
                                          deadline, tasks, expected_status="failed")
        transfer_diagnostic = validate_transfer_protection_refusal(transfer, "preparation", "data_protection_required", "protection_expired")
        if ("result" in (transfer.get("metadata") or {}) or "result" in transfer
                or nonnegative_int(transfer.get("records_written"), "expired Transfer writes") != 0
                or nonnegative_int(transfer.get("bytes_written"), "expired Transfer bytes") != 0
                or positive_int(transfer.get("trigger_by"), "expired Transfer initiator") != positive_int(identity["principal_id"], "ordinary User")):
            raise SuiteError("expired Transfer wrote data or changed its initiating User")
        if preview_rows(client, target_locator) != (columns_before, rows_before):
            raise SuiteError("expired Transfer changed the existing protected target")
        restored = update(expired, "permanent", None)
        restored, renewed = synchronized("permanent", None)
        for owner in OWNER_ACTIONS:
            if renewed[owner]["projection_id"] != installed[owner]["projection_id"] or renewed[owner]["revision"] <= installed[owner]["revision"]:
                raise SuiteError("explicit restoration did not publish newer Owner revisions")
        after = normal_outputs("restored")
        if validate_user_identity(client, positive_int(identity["tenant_id"], "validity Tenant")) != identity:
            raise SuiteError("validity acceptance changed the ordinary User or Tenant")
        if any(SUPPORT.ready_process(owner) != processes[owner] for owner in OWNER_ACTIONS):
            raise SuiteError("validity acceptance changed an Owner process")
        result = {"initial_permanent": initial, "configured_deadline": configured_deadline.isoformat(),
                  "bounded": installed, "expired": installed, "restored_permanent": renewed,
                  "before_expiry": before, "after_restoration": after,
                  "same_user_verified": True, "owner_processes_unchanged": True,
                  "natural_expiry_verified": True, "stale_version_rejected": True,
                  "expiry_observed_at": expiry_observed_at, "owner_processes": processes,
                  "expired_outputs": {"manager_http_status": 403, "develop_status": "failed", "develop_execution_id": develop["execution_id"], "service_http_status": 403,
                    "service_error_code": "data_protection_required", "transfer_diagnostic": transfer_diagnostic,
                    "transfer_execution_id": transfer["execution_id"], "records_written": 0, "bytes_written": 0,
                    "target_unchanged": True, "result_absent": True}, "permanent_restored": True}
    finally:
        if changed:
            current = _object(client.request("GET", path, (200,)).payload, "validity cleanup resource")
            if current.get("validity_mode") != "permanent":
                update(current, "permanent", None)
                synchronized("permanent", None)
    return result


PROTECTION_PHASES = (
    "metadata_preparation", "identity_governance", "initial_scans", "unready_source",
    "spatial_algorithms", "postgres_transfer_join", "postgres_grouped_outputs", "bank_card_metadata",
    "service_role_cursor_revocation", "service_sql_role_cursor_revocation",
    "service_sql_parameter_role_cursor_revocation", "service_sql_default_parameter_role_cursor_revocation",
    "service_role_membership_revocation", "service_role_membership_expiry",
    "develop_role_membership_expiry", "transfer_role_membership_expiry", "default_export_protection",
    "email_source_preparation", "email_four_owner_outputs", "security_unavailability",
    "transfer_output", "explicit_rediscovery", "resource_validity", "relational_cleanup",
    "mongodb_algorithms", "reason_matrix", "browser_preparation", "browser_acceptance",
)


class PhaseTimings:
    """Durable diagnostics only; never a substitute for domain acceptance."""
    def __init__(self, path: Path):
        self.path = path
        self._records = []
        self._result = "running"
        self._active = False
        self.path.parent.mkdir(parents=True, exist_ok=True)
        self._write(new=True)

    def _write(self, *, new=False):
        temporary = None
        try:
            with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=self.path.parent,
                    prefix="." + self.path.name + ".", delete=False) as stream:
                temporary = Path(stream.name)
                json.dump({"schema_version": "addp.security-phase-timings/v1", "result": self._result,
                           "phases": self._records}, stream, allow_nan=False)
                stream.flush()
                os.fsync(stream.fileno())
            if new:
                try:
                    os.link(temporary, self.path)
                except FileExistsError as error:
                    raise SuiteError("phase timing journal already exists") from error
            else:
                os.replace(temporary, self.path)
        finally:
            if temporary is not None:
                temporary.unlink(missing_ok=True)

    def _save_failure(self):
        try:
            self._write()
        except OSError:
            # Preserve the original scenario exception, without recording its values.
            print("Security phase timing failure could not be persisted", file=sys.stderr)

    @contextmanager
    def phase(self, name):
        if (self._result != "running" or self._active or name not in PROTECTION_PHASES
                or (self._records and PROTECTION_PHASES.index(name) <= PROTECTION_PHASES.index(self._records[-1]["phase"]))):
            raise SuiteError("invalid phase timing transition")
        record = {"phase": name, "status": "running", "started_at": datetime.now(timezone.utc).isoformat(),
                  "finished_at": None, "elapsed_ms": None}
        self._records.append(record)
        self._active = True
        started = time.monotonic()
        try:
            self._write()
            yield
        except BaseException:
            record.update(status="failed", finished_at=datetime.now(timezone.utc).isoformat(),
                          elapsed_ms=int((time.monotonic() - started) * 1000))
            self._active = False
            self._save_failure()
            raise
        else:
            record.update(status="passed", finished_at=datetime.now(timezone.utc).isoformat(),
                          elapsed_ms=int((time.monotonic() - started) * 1000))
            self._active = False
            self._write()

    def finish(self, result):
        if self._result != "running" or self._active or result not in {"passed", "failed"}:
            raise SuiteError("invalid phase timing completion")
        if result == "passed" and (tuple(r["phase"] for r in self._records) != PROTECTION_PHASES
                or any(r["status"] != "passed" for r in self._records)):
            raise SuiteError("phase timing completion requires every fixed stage")
        self._result = result
        if result == "failed":
            self._save_failure()
        else:
            try:
                self._write()
            except OSError:
                self._result = "running"
                raise


def run_scenario(
    client: GatewayClient,
    tenant_id: int,
    source_engine_id: int,
    target_engine_id: int,
    source_database: str,
    run_id: str,
    timeout: float,
    *, role_environment: Mapping[str, str] | None = None, timings: PhaseTimings,
) -> dict[str, object]:
    deadline = time.monotonic() + timeout
    with timings.phase('identity_governance'):
        identity = validate_user_identity(client, tenant_id)
        governance = validate_governance(client)
        default_protection_transaction = exercise_default_protection_transaction(
            client,
            positive_int(
                governance.get("security_classification_id"),
                "governance security classification id",
            ),
            positive_int(governance.get("security_grade_id"), "governance security grade id"),
        )
    with timings.phase('initial_scans'):
        source_scan = wait_for_scan(client, source_engine_id, deadline)
        target_scan = wait_for_postgres_item_scan(client, target_engine_id, TARGET_TABLE, deadline)
    with timings.phase('unready_source'):
        enrolling_refusal = exercise_unready_source(client, target_engine_id, positive_int(identity["principal_id"], "ordinary principal"), deadline)
    with timings.phase('spatial_algorithms'):
        spatial_algorithms = exercise_spatial_algorithms(client, target_engine_id, run_id, deadline, timeout)
    with timings.phase('postgres_transfer_join'):
        postgres_transfer_join = exercise_postgres_transfer_join(
            client, target_engine_id, run_id, positive_int(identity["principal_id"], "ordinary principal"), deadline)
    with timings.phase('postgres_grouped_outputs'):
        postgres_grouped_outputs = exercise_postgres_grouped_outputs(client, target_engine_id, run_id, identity, deadline)
    with timings.phase('bank_card_metadata'):
        bank_card_metadata = exercise_bank_card_metadata(
            client, source_engine_id, target_engine_id, source_database, run_id, identity, deadline, enrolling_refusal)
    with timings.phase('service_role_cursor_revocation'):
        service_role_cursor_revocation = exercise_service_role_cursor_revocation(
            client, source_engine_id, source_database, bank_card_metadata, identity, run_id, deadline)
    with timings.phase('service_sql_role_cursor_revocation'):
        service_sql_role_cursor_revocation = exercise_service_role_cursor_revocation(
            client, source_engine_id, source_database, bank_card_metadata, identity, run_id, deadline, config_type="sql")
    with timings.phase('service_sql_parameter_role_cursor_revocation'):
        service_sql_parameter_role_cursor_revocation = exercise_service_role_cursor_revocation(
            client, source_engine_id, source_database, bank_card_metadata, identity, run_id, deadline,
            config_type="sql", parameters={"minimum_id": 1})
    with timings.phase('service_sql_default_parameter_role_cursor_revocation'):
        service_sql_default_parameter_role_cursor_revocation = exercise_service_role_cursor_revocation(
            client, source_engine_id, source_database, bank_card_metadata, identity, run_id, deadline,
            config_type="sql", parameters={}, parameter_default=1)
    with timings.phase('service_role_membership_revocation'):
        service_role_membership_revocation = exercise_service_role_membership_revocation(
            client, source_engine_id, target_engine_id, source_database, bank_card_metadata, identity, run_id, deadline, role_environment)
    with timings.phase('service_role_membership_expiry'):
        service_role_membership_expiry = exercise_service_role_membership_expiry(
            client, source_engine_id, source_database, bank_card_metadata, identity, run_id, deadline, role_environment)
    with timings.phase('develop_role_membership_expiry'):
        develop_role_membership_expiry = exercise_develop_role_membership_expiry(
            client, source_engine_id, source_database, bank_card_metadata, identity, deadline, role_environment)
    with timings.phase('transfer_role_membership_expiry'):
        transfer_role_membership_expiry = exercise_transfer_role_membership_expiry(
            client, source_engine_id, target_engine_id, source_database, bank_card_metadata, identity, run_id, deadline, role_environment)
    with timings.phase('default_export_protection'):
        default_export_protection = exercise_default_export_protection(
            client, source_engine_id, source_database, bank_card_metadata, identity, deadline,
            Path(required_environment("ADDP_ONLINE_ARTIFACT_DIR")) / "default-export-protection")
    with timings.phase('email_source_preparation'):
        source_full_name = f"{source_database}.{SOURCE_TABLE}"
        source_item = find_item(client, source_engine_id, source_full_name, "table")
        target_item = find_item(
            client, target_engine_id, f"{TARGET_SCHEMA}.{TARGET_TABLE}", "table"
        )
        source_locator = build_item_locator(source_engine_id, source_item)
        target_locator = build_item_locator(target_engine_id, target_item)
        target_parent_locator = build_schema_locator(target_engine_id, target_item)
        enrollment_id, enrollment_initialized = ensure_enrollment(
            client, source_engine_id, source_full_name, source_locator
        )
        assessment_id, assessment_initialized, finding_id = ensure_detected_assessment(
            client, enrollment_id, deadline, "email", EMAIL_DETECTOR,
        )
        projections = wait_for_owner_projections(client, enrollment_id, deadline)

    safe_run_id = run_suffix(run_id, "-")
    service_name = (SERVICE_PREFIX + safe_run_id)[:120].rstrip("-")
    task_name = TASK_PREFIX + run_suffix(run_id, "_")
    service_id: int | None = None
    task_ids: list[int] = []
    scenario_error: BaseException | None = None
    cleanup_errors: list[str] = []
    result: dict[str, object] = {}
    try:
        with timings.phase('email_four_owner_outputs'):
            manager_columns, manager_data = preview_rows(client, source_locator)
            manager = assert_email_suppressed(manager_data, "manager", manager_columns)
            develop = assert_email_suppressed(
                develop_rows(client, source_engine_id, source_locator, deadline), "develop"
            )
            created_service = _object(
                client.request(
                    "POST",
                    "/api/v1/service/query",
                    (201,),
                    service_payload(service_name, source_engine_id, source_locator),
                ).payload,
                "Query Service",
            )
            service_id = positive_int(created_service.get("id"), "Query Service id")
            service = assert_email_suppressed(service_rows(client, service_name), "service")

        with timings.phase('security_unavailability'):
            outage = exercise_owner_unavailability(client, tenant_id, {
                "develop": lambda: assert_email_suppressed(
                    develop_rows(client, source_engine_id, source_locator, deadline), "Develop during Security outage"),
                "service": lambda: assert_email_suppressed(service_rows(client, service_name), "Service during Security outage"),
                "transfer": lambda: verify_mysql_outage_transfer(client, target_engine_id, source_locator,
                    target_parent_locator, target_locator, task_name + "_outage", identity, deadline, task_ids),
            }, deadline)

        with timings.phase('transfer_output'):
            _, transfer_execution = create_and_run_task(
                client,
                transfer_payload(task_name, source_locator, target_parent_locator),
                deadline,
                task_ids,
            )
            target_rescan = wait_for_postgres_item_scan(client, target_engine_id, TARGET_TABLE, deadline)
            current_target = find_item(
                client, target_engine_id, f"{TARGET_SCHEMA}.{TARGET_TABLE}", "table"
            )
            target_columns, target_rows = preview_rows(
                client, build_item_locator(target_engine_id, current_target)
            )
            transfer = assert_email_suppressed(target_rows, "transfer", target_columns)
            if "customer_code" not in target_columns:
                raise SuiteError("Transfer target lost non-sensitive customer fields")

        def manager_after_rediscovery():
            columns, rows = preview_rows(client, source_locator)
            return assert_mysql_customer_rows(rows, "Manager after rediscovery", columns)

        with timings.phase('explicit_rediscovery'):
            rediscovery = exercise_explicit_rediscovery(client, enrollment_id, {
                "manager": manager_after_rediscovery,
                "develop": lambda: assert_mysql_customer_rows(develop_rows(client, source_engine_id, source_locator, deadline), "Develop after rediscovery"),
                "service": lambda: assert_mysql_customer_rows(service_rows(client, service_name), "Service after rediscovery"),
                "transfer": lambda: verify_mysql_transfer_output(client, target_engine_id, source_locator,
                    target_parent_locator, task_name + "_rediscovery", identity, deadline, task_ids),
            }, deadline)

        with timings.phase('resource_validity'):
            resource_validity = exercise_resource_validity(client, enrollment_id, source_engine_id, target_engine_id,
                source_locator, target_parent_locator, target_locator, service_name, task_name, identity, deadline, task_ids)
        result = {
            "resource_validity": resource_validity,
            "schema_version": "addp.security-mysql-owner-protection-online/v46",
            "postgres_refresh_scope": {"mode": "exact_items", "initializer_depth": "basic",
                "schema": TARGET_SCHEMA, "tables": list(POSTGRES_READ_TARGETS)},
            "result": "passed",
            "identity": identity,
            "governance": governance,
            "default_protection_transaction": default_protection_transaction,
            "spatial_algorithms": spatial_algorithms,
            "postgres_transfer_join": postgres_transfer_join,
            "postgres_grouped_outputs": postgres_grouped_outputs,
            "bank_card_metadata": bank_card_metadata,
            "service_role_cursor_revocation": service_role_cursor_revocation,
            "service_sql_role_cursor_revocation": service_sql_role_cursor_revocation,
            "service_sql_parameter_role_cursor_revocation": service_sql_parameter_role_cursor_revocation,
            "service_sql_default_parameter_role_cursor_revocation": service_sql_default_parameter_role_cursor_revocation,
            "service_role_membership_revocation": service_role_membership_revocation,
            "service_role_membership_expiry": service_role_membership_expiry,
            "develop_role_membership_expiry": develop_role_membership_expiry,
            "transfer_role_membership_expiry": transfer_role_membership_expiry,
            "default_export_protection": default_export_protection,
            "fixture": {
                "source_engine_id": str(source_engine_id),
                "target_engine_id": str(target_engine_id),
                "source_scan_execution_id": source_scan,
                "target_scan_execution_id": target_scan,
                "target_rescan_execution_id": target_rescan,
                "security_enrollment_id": enrollment_id,
                "security_assessment_id": assessment_id,
                "security_finding_id": finding_id,
                "enrollment_initialized": enrollment_initialized,
                "assessment_initialized": assessment_initialized,
            },
            "projections": projections,
            "security_unavailability": outage,
            "explicit_rediscovery": rediscovery,
            "owners": {
                "manager": manager,
                "develop": develop,
                "service": service,
                "transfer": {
                    **transfer,
                    "execution_id": transfer_execution.get("execution_id"),
                    "records_written": transfer_execution.get("records_written"),
                },
            },
            "created_resources": 14 + len(task_ids) + postgres_transfer_join["deleted_tasks"] + postgres_grouped_outputs["created_resources"],
            "deleted_resources": 14 + len(task_ids) + postgres_transfer_join["deleted_tasks"] + postgres_grouped_outputs["deleted_resources"],
            "residual_resources": 0,
        }
    except BaseException as error:
        scenario_error = error
    with timings.phase('relational_cleanup'):
        try:
            cleanup_tasks(client, task_ids)
        except BaseException as error:
            cleanup_errors.append(str(error))
        try:
            cleanup_service(client, service_id)
        except BaseException as error:
            cleanup_errors.append(str(error))
        if cleanup_errors:
            prefix = f"scenario failed: {scenario_error}; " if scenario_error else ""
            raise SuiteError(prefix + "cleanup failed: " + "; ".join(cleanup_errors))
    if scenario_error is not None:
        raise scenario_error
    return result


def handle_termination(signum: int, frame: object) -> None:
    raise SuiteError("Online Security acceptance interrupted; restoring owned resources")


require_hosted_initialization = SUPPORT.require_hosted_initialization


def initialize_postgres_read_grants(
    authorizer: GatewayClient, consumer: GatewayClient, tenant_id: int, postgres_engine_id: int,
) -> None:
    """Prepare only the PostgreSQL reads consumed by the protection scenario."""
    validate_user_identity(consumer, tenant_id)
    targets = [(postgres_engine_id, "schema", TARGET_SCHEMA, name) for name in POSTGRES_READ_TARGETS]
    try:
        REGISTRATION.source_grant_participants(authorizer, consumer, tenant_id, scan_preparation=True)
        wait_for_scan(authorizer, postgres_engine_id, time.monotonic() + 180, scan_depth="basic")
        REGISTRATION.initialize_exact_record_read_grants(authorizer, consumer, tenant_id, targets, scan_preparation=True)
    except REGISTRATION.RegistrationError as error:
        raise SuiteError(str(error)) from error
    wait_for_manager_search_ready(consumer, postgres_engine_id, "value_c", time.monotonic() + 60)


RECORD_GRANT_CHECKPOINT = "security-record-grants.json"


def record_grant_targets(environment):
    def value(name):
        result = environment.get(name)
        if not isinstance(result, str) or not result.strip():
            raise SuiteError("missing metadata preparation environment: " + name)
        return result
    mysql = positive_int(value("ADDP_ONLINE_WORKBENCH_MYSQL_ENGINE_ID"), "MySQL Engine id")
    mongo = positive_int(value("ADDP_ONLINE_SECURITY_MONGODB_ENGINE_ID"), "MongoDB Engine id")
    database = value("ADDP_ONLINE_WORKBENCH_MYSQL_DATABASE")
    if mysql == mongo or database != "security_fixture":
        raise SuiteError("metadata preparation requires distinct disposable MySQL/MongoDB engines")
    return [REGISTRATION.ExactRecordGrants.target(mongo, "Outdoor", "Persons", "collection"),
            *[REGISTRATION.ExactRecordGrants.target(mysql, database, name, "table")
              for name in (SOURCE_TABLE, BANK_SOURCE)]]


def write_record_grant_checkpoint(state, *, new=False):
    path = Path(required_environment("ADDP_ONLINE_SECRET_DIR"), RECORD_GRANT_CHECKPOINT)
    temporary = path.with_name(path.name + "." + uuid.uuid4().hex + ".tmp")
    try:
        with os.fdopen(os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), "w") as stream:
            json.dump(state, stream, allow_nan=False)
            stream.flush()
            os.fsync(stream.fileno())
        if new:
            os.link(temporary, path)  # Never take over another preparation.
        else:
            os.replace(temporary, path)
    finally:
        temporary.unlink(missing_ok=True)


def record_grant_receipt(stage, state, **details):
    path = Path(required_environment("ADDP_ONLINE_ARTIFACT_DIR"), "security-record-grant-" + stage + ".json")
    path.write_text(json.dumps({**state, **details}, indent=2, allow_nan=False) + "\n")


RECORD_GRANT_ACTIONS = ("metadata_read", "read")


def initialize_record_grants(authorizer, consumer, tenant_id):
    targets = record_grant_targets(os.environ)
    state = dict(schema_version="addp.security-record-grant-fixture/v2",
        run_id=required_environment("ADDP_ONLINE_TEST_RUN_ID"), tenant_id=tenant_id,
        targets=targets, actions=list(RECORD_GRANT_ACTIONS), pending=[], issued=[], scan_executions=[])
    def checkpoint(action, rows):
        state["pending"] = [row for row in state["pending"] if row["action"] != action] + copy.deepcopy(rows)
        for row in rows:
            previous = next((r for r in state["issued"] if r["request_id"] == row["request_id"]), None)
            if previous is None: state["issued"].append(copy.deepcopy(row))
            else: previous.update(copy.deepcopy(row))
        write_record_grant_checkpoint(state)
    grants = {action: REGISTRATION.ExactRecordGrants(authorizer, consumer, tenant_id,
        action=action, on_change=lambda rows, action=action: checkpoint(action, rows), scan_preparation=True)
        for action in RECORD_GRANT_ACTIONS}
    state.update(operator=grants["metadata_read"].operator, recipient=grants["metadata_read"].recipient)
    if any((g.operator, g.recipient) != (state["operator"], state["recipient"]) for g in grants.values()):
        raise SuiteError("record Grant preparation identity changed")
    write_record_grant_checkpoint(state, new=True)
    for engine in dict.fromkeys(target["engine_id"] for target in targets):
        execution = wait_for_scan(authorizer, engine, time.monotonic() + 180, scan_depth="basic")
        state["scan_executions"].append(dict(engine_id=engine, execution_id=execution))
        write_record_grant_checkpoint(state)
    items = []
    for action in RECORD_GRANT_ACTIONS:
        for target in targets:
            segments = target["segments"]
            receipt = grants[action].grant(target["engine_id"], segments[1]["name"], segments[2]["name"], segments[2]["term"])
            item = find_item(consumer, target["engine_id"], segments[1]["name"] + "." + segments[2]["name"], segments[2]["term"])
            if item.get("fingerprint") != receipt["item_fingerprint"]:
                raise SuiteError("record Grant must expose the same persisted DataItem fingerprint")
            items.append(dict(action=action, engine_id=target["engine_id"], item_id=item["id"], item_fingerprint=item["fingerprint"]))
    record_grant_receipt("preparation", state, status="passed", visible_items=items,
        metadata_grants=3, read_grants=3, content_readable=True)


def cleanup_record_grants(authorizer, consumer, tenant_id):
    targets = record_grant_targets(os.environ)
    path = Path(required_environment("ADDP_ONLINE_SECRET_DIR"), RECORD_GRANT_CHECKPOINT)
    with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW), "r") as stream:
        info = os.fstat(stream.fileno())
        if not stat.S_ISREG(info.st_mode) or stat.S_IMODE(info.st_mode) != 0o600 or info.st_uid != os.getuid():
            raise SuiteError("record Grant checkpoint must be a private owned regular file")
        state = json.load(stream)
    grants = {action: REGISTRATION.ExactRecordGrants(authorizer, consumer, tenant_id,
        action=action, scan_preparation=True) for action in RECORD_GRANT_ACTIONS}
    expected = dict(schema_version="addp.security-record-grant-fixture/v2",
        run_id=required_environment("ADDP_ONLINE_TEST_RUN_ID"), tenant_id=tenant_id,
        targets=targets, actions=list(RECORD_GRANT_ACTIONS),
        operator=grants["metadata_read"].operator, recipient=grants["metadata_read"].recipient)
    if (not isinstance(state, dict) or set(state) != set(expected) | {"pending", "issued", "scan_executions"}
        or any(state.get(k) != v for k, v in expected.items())
        or any((g.operator, g.recipient) != (expected["operator"], expected["recipient"]) for g in grants.values())
        or not isinstance(state["pending"], list) or not isinstance(state["issued"], list)
        or len(state["pending"]) > 6 or len(state["issued"]) > 6):
        raise SuiteError("record Grant checkpoint does not match this Run and its exact six Grants")
    for key in ("pending", "issued"):
        seen_ids, seen_pairs = set(), []
        for row in state[key]:
            if (not isinstance(row, dict) or set(row) != {"engine", "request_id", "target", "action", "confirmed"}
                or row["target"] not in targets or row["engine"] != row["target"]["engine_id"]
                or row["action"] not in RECORD_GRANT_ACTIONS
                or type(row["engine"]) is not int or type(row["confirmed"]) is not bool
                or not isinstance(row["request_id"], str)
                or re.fullmatch(r"[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}", row["request_id"]) is None
                or row["request_id"] in seen_ids or (row["action"], row["target"]) in seen_pairs):
                raise SuiteError("record Grant checkpoint contains an unapproved Grant")
            seen_ids.add(row["request_id"]); seen_pairs.append((row["action"], row["target"]))
    if any(row not in state["issued"] for row in state["pending"]):
        raise SuiteError("record Grant checkpoint lost its issued request")
    def checkpoint(action, rows):
        state["pending"] = [row for row in state["pending"] if row["action"] != action] + copy.deepcopy(rows)
        write_record_grant_checkpoint(state)
    errors = []
    # Read is removed first; independent metadata visibility survives until its own revoke.
    for action in reversed(RECORD_GRANT_ACTIONS):
        grant = grants[action]
        grant.pending = copy.deepcopy([row for row in state["pending"] if row["action"] == action])
        grant.on_change = lambda rows, action=action: checkpoint(action, rows)
        try:
            grant.cleanup()
        except Exception as error:
            errors.append(REGISTRATION.metadata_error_evidence(error, "cleanup_" + action))
    for target in targets:
        try:
            grants["read"].observe(target, False, phase="cleanup_final_content_read")
            grants["metadata_read"].observe(target, False, phase="cleanup_final_visibility")
        except Exception as error:
            errors.append(REGISTRATION.metadata_error_evidence(error, "cleanup_final_observation"))
    record_grant_receipt("cleanup", state, status="failed" if errors else "passed", errors=errors,
        grants_revoked=not state["pending"], content_unreadable=not errors, metadata_hidden=not errors)
    if errors:
        raise SuiteError("record Grant cleanup or final observation failed")



def initialize_governance(client: GatewayClient, tenant_id: int) -> None:
    SUPPORT.initialize_fresh_governance(client, tenant_id, [
        {"code": "email", "protection": {"effect": "suppress", "invalid_value_effect": "suppress"}, "detector": EMAIL_DETECTOR},
        {"code": "phone", "detector": PHONE_DETECTOR, "protection": {"effect": "mask", "algorithm": STRUCTURED_MASK_ALGORITHM,
            "parameters": {"prefix_runes": 3, "suffix_runes": 4, "mask_rune": "*"},
            "allowed_algorithms": [case[0] for case in ALGORITHM_CASES], "invalid_value_effect": "suppress"}},
        {"code": "bank_card", "detector": BANK_DETECTOR, "protection": {
            "effect": "mask", "algorithm": STRUCTURED_MASK_ALGORITHM,
            "parameters": {"prefix_runes": 1, "suffix_runes": 1, "mask_rune": "*"},
            "allowed_algorithms": [STRUCTURED_MASK_ALGORITHM], "invalid_value_effect": "suppress"}},
    ])


def result_browser_context(client: GatewayClient, engine_id: int, source: Mapping[str, object],
                           targets: Mapping[str, object], enrollment_id: str) -> dict[str, object]:
    phones = [row for row in definition_array(client, "/api/v1/security/sensitive-data-types") if row.get("code") == "phone"]
    if len(phones) != 1:
        raise SuiteError("result browser requires the exact phone type")
    baselines = [row for row in definition_array(client, "/api/v1/security/protection-baselines")
                 if row.get("sensitive_data_type_id") == phones[0]["id"]
                 and row.get("security_grade_id") == phones[0]["default_security_grade_id"] and row.get("enabled") is True]
    if len(baselines) != 1:
        raise SuiteError("result browser requires the exact phone baseline")
    original = baseline_body(baselines[0])
    original.pop("version")  # Restoration preserves semantics, never rolls back the CAS version.
    parameters = {"prefix_runes": 3, "suffix_runes": 4, "mask_rune": "*"}
    if (original["effect"] != "mask" or original["algorithm"] != STRUCTURED_MASK_ALGORITHM
            or original["parameters"] != parameters or original["invalid_value_effect"] != "suppress"):
        raise SuiteError("result browser requires the restored default phone mask")
    target = MONGODB_TRANSFER_TARGETS[2]
    normal = mongodb_transfer_payload(build_item_locator(engine_id, source), targets, target, False)
    denied = mongodb_transfer_payload(build_item_locator(engine_id, source), targets, target, False)
    denied["config"]["target"]["policy"]["apply_mode"] = "append"
    return {"baseline_id": str(baselines[0]["id"]), "baseline_body": original,
            "enrollment_id": enrollment_id, "target_locator": targets["locators"][target],
            "columns": list(MONGODB_TRANSFER_FIELDS), "expected_phones": spatial_expected(STRUCTURED_MASK_ALGORITHM, parameters),
            "normal_payload": normal, "denied_payload": denied}


def validate_export_browser_report(payload: object, run_id: str, tenant_id: str) -> dict[str, object]:
    report = _object(payload, "Manager export browser report")
    expected = {
        "schema_version": "addp.security-manager-export-browser/v10", "result": "passed",
        "run_id": run_id, "tenant_id": tenant_id, "records": 5,
        "email_field_present": False, "non_sensitive_fields_preserved": True,
        "same_user_verified": True, "initiator_verified": True, "taskless_execution": True,
        "manager_source_verified": True, "monitor_detail_visible": True,
        "protected_preview_verified": True, "technical_field_search_verified": True,
        "search_to_preview_verified": True,
        "resource_combination_filters_verified": True, "resource_literal_filter_verified": True,
        "resource_scope_intersection_verified": True, "resource_reset_verified": True,
        "resource_filter_total_verified": True, "resource_filters_read_only": True,
        "owner_validity_visible": True, "resource_filter_case_count": 9,
        "browser_session_rebound_verified": True, "resource_permanent_validity_visible": True,
        "develop_alias_protected": True, "develop_refusal_rows": 0,
        "develop_refusal_diagnostic_verified": True, "develop_refusal_visible": True,
        "develop_monitor_same_execution": True,
        "additional_protection_histories_verified": True, "additional_protection_monitors_verified": True,
        "additional_protection_refusal_count": 3,
        "service_normal_output_verified": True, "service_refusal_http_status": 403,
        "service_refusal_visible": True, "service_old_preview_cleared": True, "service_restored_output_verified": True,
        "service_chinese_expiry_verified": True, "service_chinese_recovery_verified": True,
        "transfer_refusal_diagnostic_verified": True, "transfer_refusal_visible": True, "transfer_monitor_same_execution": True,
        "transfer_target_unchanged": True, "output_protection_permanent_restored": True,
        "output_browser_created_resources": 2, "output_browser_deleted_resources": 2, "output_browser_residual_resources": 0,
        "expected_service_refusal_403": 2,
        "transfer_result_stage": "result", "transfer_result_diagnostic_verified": True,
        "transfer_result_visible": True, "transfer_result_monitor_same_execution": True,
        "transfer_result_target_unchanged": True, "transfer_result_records_written": 0,
        "transfer_result_baseline_restored": True, "transfer_result_recovery_verified": True,
        "result_browser_created_resources": 2, "result_browser_deleted_resources": 2, "result_browser_residual_resources": 0,
        "browser_warning_errors": 0, "failed_business_responses": 0, "anonymous_refresh_401": 1,
    }
    mismatches = [key for key, value in expected.items()
                  if type(report.get(key)) is not type(value) or report.get(key) != value]
    if set(report) != set(expected) | {"execution_id", "protection_transfer_execution_id", "result_transfer_execution_id"}:
        mismatches.append("report_fields")
    execution_id = report.get("execution_id")
    try:
        valid_uuid = (isinstance(execution_id, str) and str(uuid.UUID(execution_id)) == execution_id
                      and uuid.UUID(execution_id).int != 0)
    except ValueError:
        valid_uuid = False
    if not valid_uuid:
        mismatches.append("execution_id")
    refusal_id = report.get("protection_transfer_execution_id")
    try:
        valid_refusal_id = (isinstance(refusal_id, str) and str(uuid.UUID(refusal_id)) == refusal_id
                            and uuid.UUID(refusal_id).int != 0 and refusal_id != execution_id)
    except ValueError:
        valid_refusal_id = False
    if not valid_refusal_id:
        mismatches.append("protection_transfer_execution_id")
    result_id = report.get("result_transfer_execution_id")
    try:
        valid_result_id = (isinstance(result_id, str) and str(uuid.UUID(result_id)) == result_id
                           and uuid.UUID(result_id).int != 0 and result_id not in {execution_id, refusal_id})
    except (ValueError, TypeError):
        valid_result_id = False
    if not valid_result_id:
        mismatches.append("result_transfer_execution_id")
    if mismatches:
        raise SuiteError("Manager export browser report mismatch: " + ", ".join(mismatches))
    return report


def run_export_browser(repository: Path, environment: Mapping[str, str], locator: str,
                       output_context: Mapping[str, object]) -> dict[str, object]:
    required = ("ADDP_ONLINE_ARTIFACT_DIR", "ADDP_ONLINE_TEST_RUN_ID", "ADDP_ONLINE_TEST_TENANT_ID",
                "ADDP_ONLINE_TEST_USER_ACCESS_TOKEN", "ADDP_ONLINE_TEST_USER_USERNAME",
                "ADDP_ONLINE_TEST_USER_PASSWORD", "ADDP_ONLINE_SECURITY_MONGODB_ENGINE_ID", "GATEWAY_URL", "CONSOLE_URL")
    missing = [key for key in required if not environment.get(key)]
    if missing:
        raise SuiteError("Manager export browser environment is missing: " + ", ".join(missing))
    report_path = Path(environment["ADDP_ONLINE_ARTIFACT_DIR"]) / "security-manager-export-browser.json"
    report_path.unlink(missing_ok=True)
    screenshots = [report_path.parent / name for name in (
        "security-manager-protected-preview.png", "security-manager-field-search.png",
        "security-manager-export.png", "security-manager-export-monitor.png",
        "security-resource-combination-filters.png", "security-resource-empty-intersection.png",
        "security-resource-filter-reset.png", "security-develop-protection-refusal.png",
        "security-develop-protection-monitor.png", "security-service-protection-refusal.png",
        "security-service-protection-restored.png", "security-service-protection-refusal-zh-cn.png", "security-service-protection-restored-zh-cn.png", "security-transfer-protection-refusal.png",
        "security-transfer-protection-monitor.png", "security-transfer-result-refusal.png", "security-transfer-result-monitor.png",
    )] + [report_path.parent / f"security-develop-{name}-{view}.png"
          for name in ("not_ready", "operation_unsupported", "schema_mismatch") for view in ("history", "monitor")]
    for screenshot in screenshots:
        screenshot.unlink(missing_ok=True)
    browser_environment = dict(online_browser.browser_env(environment, *online_browser.USER_API, "ADDP_ONLINE_SECURITY_MONGODB_ENGINE_ID"), ADDP_ONLINE_SECURITY_EXPORT_LOCATOR=locator,
                               ADDP_ONLINE_SECURITY_OUTPUT_BROWSER_CONTEXT=json.dumps(
                                   dict(output_context, required_owners=list(PROTECTION_OWNERS)), ensure_ascii=False))
    # Preserve the explicit role separation contract even if browser defaults change.
    for key in ROLE_ENVIRONMENT:
        browser_environment.pop(key, None)
    result = subprocess.run(
        ["npm", "exec", "--", "playwright", "test", "--config=playwright.online.config.js",
         "e2e/online/security-manager-export.spec.js"],
        cwd=repository / "console/frontend", env=browser_environment, text=True, capture_output=True,
    )
    if result.stdout:
        print(result.stdout, end="" if result.stdout.endswith("\n") else "\n")
    if result.stderr:
        print(result.stderr, end="" if result.stderr.endswith("\n") else "\n", file=sys.stderr)
    if result.returncode:
        raise SuiteError(f"Manager export Playwright exited with status {result.returncode}")
    if not report_path.is_file():
        raise SuiteError("Playwright did not write security-manager-export-browser.json")
    if any(not screenshot.is_file() or screenshot.stat().st_size == 0 for screenshot in screenshots):
        raise SuiteError("Manager protection browser screenshots are missing or empty")
    try:
        report = json.loads(report_path.read_text(encoding="utf-8"))
    except json.JSONDecodeError as error:
        raise SuiteError("Manager export browser report is not valid JSON") from error
    return validate_export_browser_report(report, environment["ADDP_ONLINE_TEST_RUN_ID"],
                                         environment["ADDP_ONLINE_TEST_TENANT_ID"])


def main() -> int:
    parser = argparse.ArgumentParser()
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--initialize", action="store_true", help="prepare Hosted governance, seven PostgreSQL reads and three metadata/read Grant pairs")
    mode.add_argument("--cleanup-record-grants", action="store_true", help="revoke only this Run's six exact record Grants")
    arguments = parser.parse_args()
    signal.signal(signal.SIGTERM, handle_termination)
    if arguments.initialize or arguments.cleanup_record_grants:
        require_hosted_initialization(os.environ)
        if arguments.cleanup_record_grants:
            cleanup_record_grants(
                GatewayClient(required_environment("GATEWAY_URL"), required_environment("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN"), 30),
                GatewayClient(required_environment("GATEWAY_URL"), required_environment("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN"), 30),
                positive_int(required_environment("ADDP_ONLINE_TEST_TENANT_ID"), "Tenant id"))
            return 0
        initialize_governance(GatewayClient(required_environment("GATEWAY_URL"),
            required_environment("ADDP_ONLINE_FIXTURE_SECURITY_ACCESS_TOKEN"), 30),
            positive_int(required_environment("ADDP_ONLINE_TEST_TENANT_ID"), "Tenant id"))
        initialize_postgres_read_grants(
            GatewayClient(required_environment("GATEWAY_URL"), required_environment("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN"), 30),
            GatewayClient(required_environment("GATEWAY_URL"), required_environment("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN"), 30),
            positive_int(required_environment("ADDP_ONLINE_TEST_TENANT_ID"), "Tenant id"),
            positive_int(required_environment("ADDP_ONLINE_TEST_ENGINE_ID"), "PostgreSQL Engine id"),
        )
        initialize_record_grants(
            GatewayClient(required_environment("GATEWAY_URL"), required_environment("ADDP_ONLINE_FIXTURE_SOURCE_ACCESS_TOKEN"), 30),
            GatewayClient(required_environment("GATEWAY_URL"), required_environment("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN"), 30),
            positive_int(required_environment("ADDP_ONLINE_TEST_TENANT_ID"), "Tenant id"))
        print("Disposable Security governance, PostgreSQL reads and three metadata/read Grant pairs are ready")
        return 0
    if os.environ.get("ADDP_ONLINE_TEST") != "1":
        raise SuiteError("ADDP_ONLINE_TEST must be exactly 1")
    SUPPORT.require_hosted_security_lifecycle(Path(__file__).resolve().parents[2])
    # Keep the IAM controller and dedicated reader out of every lifecycle and
    # browser subprocess; only the bounded membership scenario receives them.
    role_environment = {key: required_environment(key) for key in ROLE_ENVIRONMENT}
    for key in ROLE_ENVIRONMENT:
        os.environ.pop(key, None)
    tenant_id = positive_int(
        required_environment("ADDP_ONLINE_TEST_TENANT_ID"),
        "ADDP_ONLINE_TEST_TENANT_ID",
    )
    source_engine_id = positive_int(
        required_environment("ADDP_ONLINE_WORKBENCH_MYSQL_ENGINE_ID"),
        "ADDP_ONLINE_WORKBENCH_MYSQL_ENGINE_ID",
    )
    target_engine_id = positive_int(
        required_environment("ADDP_ONLINE_TEST_ENGINE_ID"),
        "ADDP_ONLINE_TEST_ENGINE_ID",
    )
    mongodb_engine_id = positive_int(required_environment("ADDP_ONLINE_SECURITY_MONGODB_ENGINE_ID"), "MongoDB Engine id")
    timeout = float(os.environ.get("ADDP_ONLINE_TEST_TIMEOUT_SECONDS", "900"))
    if timeout <= 60:
        raise SuiteError("ADDP_ONLINE_TEST_TIMEOUT_SECONDS must be greater than 60")
    client = GatewayClient(
        required_environment("GATEWAY_URL"),
        required_environment("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN"),
        min(timeout, 30),
    )
    # Submit the initial technical snapshot while no protection mutation can
    # isolate Manager's index. A successful Meta scan alone is not index proof.
    timings = PhaseTimings(Path(required_environment("ADDP_ONLINE_ARTIFACT_DIR")) / "security-phase-timings.json")
    try:
        with timings.phase('metadata_preparation'):
            validate_user_identity(client, tenant_id)
            wait_for_manager_search_ready(client, mongodb_engine_id, MONGODB_FIELD, time.monotonic() + min(timeout, 60))
            mongodb_source = prepare_mongodb_source(client, mongodb_engine_id, time.monotonic() + timeout)
            mongodb_transfer_targets = prepare_mongodb_transfer_targets(client, target_engine_id, time.monotonic() + timeout)
        report = run_scenario(
            client,
            tenant_id,
            source_engine_id,
            target_engine_id,
            required_environment("ADDP_ONLINE_WORKBENCH_MYSQL_DATABASE"),
            required_environment("ADDP_ONLINE_TEST_RUN_ID"),
            timeout,
            role_environment=role_environment, timings=timings,
        )
        with timings.phase('mongodb_algorithms'):
            report["mongodb_algorithms"] = exercise_mongodb_algorithms(client, mongodb_engine_id, mongodb_source,
                mongodb_transfer_targets, time.monotonic() + timeout, timeout)
        with timings.phase('reason_matrix'):
            report["protection_reason_matrix"] = protection_reason_matrix(report)
        with timings.phase('browser_preparation'):
            source_item = find_item(client, source_engine_id,
                                    f"{required_environment('ADDP_ONLINE_WORKBENCH_MYSQL_DATABASE')}.{SOURCE_TABLE}", "table")
            # Projection changes and owned-resource cleanup queue external index purges.
            # Require the final protected field to be searchable before browser entry.
            report["manager_export_search_readiness"] = wait_for_technical_field(
                client, source_engine_id, source_item, "email", time.monotonic() + min(timeout, 120))
            target_item = find_item(client, target_engine_id, f"{TARGET_SCHEMA}.{TARGET_TABLE}", "table")
            source_locator = build_item_locator(source_engine_id, source_item)
            browser_name = "online-security-browser-" + run_suffix(required_environment("ADDP_ONLINE_TEST_RUN_ID"), "-")
            output_context = {
                "principal_id": report["identity"]["principal_id"],
                "enrollment_id": report["fixture"]["security_enrollment_id"],
                "target_locator": build_item_locator(target_engine_id, target_item),
                "service_payload": service_payload(browser_name, source_engine_id, source_locator),
                "transfer_payload": transfer_payload(browser_name, source_locator, build_schema_locator(target_engine_id, target_item)),
                "result_protection": result_browser_context(client, mongodb_engine_id, mongodb_source["item"],
                    mongodb_transfer_targets, report["mongodb_algorithms"]["enrollment_id"]),
                "additional_refusals": {name: report["bank_card_metadata"]["refusal_causes"][name]
                                        for name in ("not_ready", "operation_unsupported", "schema_mismatch")},
            }
        with timings.phase('browser_acceptance'):
            report["manager_export_browser"] = run_export_browser(
                Path(__file__).resolve().parents[2], dict(os.environ), source_locator, output_context)
        timings.finish("passed")
    except BaseException:
        timings.finish("failed")
        raise
    print(json.dumps(report, ensure_ascii=False, sort_keys=True))
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except SuiteError as error:
        print(str(error), file=sys.stderr)
        raise SystemExit(1)
