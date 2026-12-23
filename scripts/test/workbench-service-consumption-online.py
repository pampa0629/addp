#!/usr/bin/env python3
"""Accept Service -> Workbench consumption with the dedicated Business MySQL fixture."""

from __future__ import annotations

import csv
import io
import json
import os
import subprocess
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from dataclasses import dataclass
from decimal import Decimal, InvalidOperation
from pathlib import Path
from typing import Any, Callable, Iterable, Mapping

if not __package__:
    sys.path.insert(0, str(Path(__file__).resolve().parents[2]))
from scripts.test.online_browser import USER_API, browser_env


SERVICE_NAME = "commerce-order-analysis"
DENIED_SERVICE_NAME = "commerce-order-analysis-denied"
SQL = """SELECT
  o.order_no,
  c.customer_code,
  c.city,
  c.membership_level,
  o.status,
  o.total_amount,
  o.payment_method,
  o.ordered_at,
  o.shipped_at,
  c.active AS active_customer
FROM orders o
JOIN customers c ON c.id = o.customer_id"""
FIELDS = [
    "order_no",
    "customer_code",
    "city",
    "membership_level",
    "status",
    "total_amount",
    "payment_method",
    "ordered_at",
    "shipped_at",
    "active_customer",
]
FILTERABLE_FIELDS = [
    "ordered_at",
    "status",
    "city",
    "membership_level",
    "active_customer",
]
PII_FIELDS = {"name", "email", "phone", "shipping_address"}
REQUIRED_PERMISSIONS = {
    "service.data_read.execute",
    "service.application_access.update",
    "service.definition.create",
    "service.definition.delete",
    "service.definition.read",
    "service.definition.update", "service.definition.publish",
    "workbench.data_application.create",
    "workbench.data_application.delete",
    "workbench.data_application.read",
}
FORBIDDEN_ADMIN_ROLES = {
    "platform.audit_administrator",
    "platform.security_administrator",
    "platform.system_administrator",
    "tenant.administrator",
}
API_CONSUMER_ADMIN_PERMISSIONS = {
    "iam.api_consumer.create",
    "iam.api_consumer.delete",
    "iam.api_consumer.read",
    "iam.api_consumer_credential.create",
}
API_CONSUMER_REVOCATION_TIMEOUT_SECONDS = 45.0


class SuiteError(RuntimeError):
    pass


@dataclass
class Response:
    status: int
    payload: Any
    headers: Mapping[str, str]
    raw: bytes = b""


def _http_request(
    base_url: str,
    timeout: float,
    method: str,
    path: str,
    expected: Iterable[int],
    headers: Mapping[str, str],
    body: dict[str, object] | None = None,
) -> Response:
    data = None if body is None else json.dumps(body).encode()
    origin = os.environ["ADDP_PUBLISHED_SERVICE_ORIGIN"].rstrip("/") if path.startswith("/api/query/") else base_url
    request = urllib.request.Request(
        origin + path,
        data=data,
        method=method,
        headers=dict(headers),
    )
    try:
        with urllib.request.urlopen(request, timeout=timeout) as response:
            status = response.status
            raw = response.read()
            response_headers = dict(response.headers.items())
    except urllib.error.HTTPError as error:
        status = error.code
        raw = error.read()
        response_headers = dict(error.headers.items()) if error.headers else {}
    except (urllib.error.URLError, TimeoutError) as error:
        raise SuiteError(f"{method} {path} transport failed: {error}") from error
    content_type = next(
        (value for key, value in response_headers.items() if key.lower() == "content-type"),
        "",
    ).lower()
    payload: Any = {}
    if raw and ("json" in content_type or status >= 400):
        try:
            payload = json.loads(raw)
        except json.JSONDecodeError as error:
            raise SuiteError(f"{method} {path} returned invalid JSON") from error
    if status not in set(expected):
        code = payload.get("error_code", "unknown") if isinstance(payload, dict) else "unknown"
        raise SuiteError(f"{method} {path} returned HTTP {status} ({code})")
    return Response(status=status, payload=payload, headers=response_headers, raw=raw)


class GatewayClient:
    def __init__(self, base_url: str, token: str, timeout: float) -> None:
        parsed = urllib.parse.urlsplit(base_url)
        if parsed.scheme not in {"http", "https"} or not parsed.netloc:
            raise SuiteError("GATEWAY_URL must be an absolute HTTP(S) URL")
        self.base_url = base_url.rstrip("/")
        self.token = token
        self.timeout = timeout

    def _request(
        self,
        method: str,
        path: str,
        expected: Iterable[int],
        body: dict[str, object] | None = None,
        headers: Mapping[str, str] | None = None,
    ) -> Response:
        request_headers = {
            "Accept": "application/json",
            "Content-Type": "application/json",
            "Authorization": f"Bearer {self.token}",
        }
        request_headers.update(headers or {})
        return _http_request(
            self.base_url,
            self.timeout,
            method,
            path,
            expected,
            request_headers,
            body,
        )

    def request(
        self,
        method: str,
        path: str,
        expected: Iterable[int],
        body: dict[str, object] | None = None,
    ) -> Response:
        return self._request(method, path, expected, body)

    def query(
        self,
        body: dict[str, object],
        *,
        intent: str = "query",
    ) -> Response:
        path = "/api/query/" + urllib.parse.quote(SERVICE_NAME, safe="") + "/query"
        return self._request(
            "POST",
            path,
            (200,),
            body,
            {"X-ADDP-Query-Intent": intent},
        )


class APIConsumerClient:
    def __init__(self, base_url: str, credential: str, timeout: float) -> None:
        parsed = urllib.parse.urlsplit(base_url)
        if parsed.scheme not in {"http", "https"} or not parsed.netloc:
            raise SuiteError("GATEWAY_URL must be an absolute HTTP(S) URL")
        if not credential.startswith("addp_api_"):
            raise SuiteError("created API consumer credential has an invalid prefix")
        self.base_url = base_url.rstrip("/")
        self._credential = credential
        self.timeout = timeout

    def request(
        self,
        method: str,
        path: str,
        expected: Iterable[int],
        body: dict[str, object] | None = None,
        headers: Mapping[str, str] | None = None,
    ) -> Response:
        request_headers = {
            "Accept": "application/json",
            "Content-Type": "application/json",
            "X-API-Key": self._credential,
        }
        request_headers.update(headers or {})
        return _http_request(
            self.base_url,
            self.timeout,
            method,
            path,
            expected,
            request_headers,
            body,
        )

    def query(
        self,
        service_name: str,
        body: dict[str, object],
        expected: Iterable[int],
    ) -> Response:
        path = "/api/query/" + urllib.parse.quote(service_name, safe="") + "/query"
        return self.request(
            "POST",
            path,
            expected,
            body,
            {"X-ADDP-Query-Intent": "query"},
        )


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
        parsed = int(value)  # type: ignore[arg-type]
    except (TypeError, ValueError) as error:
        raise SuiteError(f"{field} must be a positive integer") from error
    if parsed <= 0 or str(parsed) != str(value):
        raise SuiteError(f"{field} must be a canonical positive integer")
    return parsed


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
        raise SuiteError("Online Workbench token must belong to a User")
    principal_id = positive_int(principal.get("id"), "AuthContext principal.id")
    if tenant.get("type") != "tenant" or tenant.get("tenant_id") != str(tenant_id):
        raise SuiteError("Online Workbench token must use the configured Tenant Context")
    if token.get("type") not in {"first_party_access_token", "oauth_access_token"}:
        raise SuiteError("Online Workbench token must be a User Access Token")
    assignments = _array(authorization.get("role_assignments"), "AuthContext role_assignments")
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
    forbidden = roles & FORBIDDEN_ADMIN_ROLES
    if forbidden:
        raise SuiteError("Online Workbench token must not use administrator roles: " + ", ".join(sorted(forbidden)))
    missing = REQUIRED_PERMISSIONS - permissions
    if missing:
        raise SuiteError("Online Workbench token is missing required permissions: " + ", ".join(sorted(missing)))
    return {
        "principal_id": str(principal_id),
        "principal_type": "user",
        "tenant_id": str(tenant_id),
        "roles": sorted(roles),
        "permissions_verified": sorted(REQUIRED_PERMISSIONS),
    }


def validate_api_consumer_admin_identity(client: GatewayClient, tenant_id: int) -> dict[str, object]:
    context = _object(
        client.request("GET", "/api/v1/system/auth/context", (200,)).payload,
        "Tenant Administrator AuthContext",
    )
    principal = _object(context.get("principal"), "Tenant Administrator principal")
    tenant = _object(context.get("context"), "Tenant Administrator context")
    token = _object(context.get("token"), "Tenant Administrator token")
    authorization = _object(context.get("authorization"), "Tenant Administrator authorization")
    if principal.get("type") != "user":
        raise SuiteError("API consumer administrator token must belong to a User")
    principal_id = positive_int(principal.get("id"), "Tenant Administrator principal.id")
    if tenant.get("type") != "tenant" or tenant.get("tenant_id") != str(tenant_id):
        raise SuiteError("API consumer administrator token must use the configured Tenant Context")
    if token.get("type") not in {"first_party_access_token", "oauth_access_token"}:
        raise SuiteError("API consumer administrator token must be a User Access Token")
    assignments = _array(authorization.get("role_assignments"), "Tenant Administrator role_assignments")
    roles: set[str] = set()
    permissions: set[str] = set()
    for assignment in assignments:
        item = _object(assignment, "Tenant Administrator role assignment")
        role = item.get("role_key")
        granted = item.get("permissions")
        if not isinstance(role, str) or not isinstance(granted, list) or not all(isinstance(key, str) for key in granted):
            raise SuiteError("Tenant Administrator role assignment is incomplete")
        roles.add(role)
        permissions.update(granted)
    if "tenant.administrator" not in roles:
        raise SuiteError("API consumer administrator token must have the tenant.administrator role")
    forbidden = roles & {"platform.audit_administrator", "platform.security_administrator", "platform.system_administrator"}
    if forbidden:
        raise SuiteError("API consumer administrator token must not use platform administrator roles: " + ", ".join(sorted(forbidden)))
    missing = API_CONSUMER_ADMIN_PERMISSIONS - permissions
    if missing:
        raise SuiteError("API consumer administrator token is missing required permissions: " + ", ".join(sorted(missing)))
    return {
        "principal_id": str(principal_id),
        "principal_type": "user",
        "tenant_id": str(tenant_id),
        "roles": sorted(roles),
        "permissions_verified": sorted(API_CONSUMER_ADMIN_PERMISSIONS),
    }


def assert_no_existing_services(client: GatewayClient) -> None:
    for service_name in (SERVICE_NAME, DENIED_SERVICE_NAME):
        query = urllib.parse.urlencode({"search": service_name, "page": 1, "limit": 100})
        result = _object(
            client.request("GET", f"/api/v1/service/query?{query}", (200,)).payload,
            "Query Service list",
        )
        matches = [
            item
            for item in _array(result.get("data"), "Query Service list data")
            if isinstance(item, dict) and item.get("service_name") == service_name
        ]
        if matches:
            raise SuiteError(f"stale Query Service {service_name} exists before the run")


def query_service_payload(
    service_name: str,
    title: str,
    description: str,
    engine_id: int,
    contract: dict[str, object],
) -> dict[str, object]:
    return {
        "service_name": service_name,
        "title": title,
        "description": description,
        "keywords": ["commerce", "mysql", "workbench-online"],
        "config_type": "sql",
        "engine_id": engine_id,
        "sql_query": SQL,
        "data_config": {
            "stable_key": ["order_no"],
            "default_fields": FIELDS,
            "filterable_fields": FILTERABLE_FIELDS,
        },
        "output_contract": contract,
        "protocols": {"rest_api": {"enabled": True, "formats": ["json", "csv"]}},
        "public_access": False,
        "max_features": 100,
    }


def validate_output_contract(contract: dict[str, object], *, published: bool) -> None:
    table = _object(contract.get("table"), "SQL output contract table")
    fields = _array(table.get("fields"), "SQL output contract fields")
    by_name = {
        item.get("name"): item
        for item in fields
        if isinstance(item, dict) and isinstance(item.get("name"), str)
    }
    if list(by_name) != FIELDS:
        raise SuiteError(f"SQL output contract fields must be exactly {FIELDS}")
    if set(by_name) & PII_FIELDS:
        raise SuiteError("SQL output contract leaked PII fields")
    expected_types = {
        "order_no": "string",
        "customer_code": "string",
        "city": "string",
        "membership_level": "string",
        "status": "string",
        "total_amount": "decimal",
        "payment_method": "string",
        "ordered_at": "timestamp",
        "shipped_at": "timestamp",
        # MySQL exposes BOOLEAN as TINYINT metadata. The publisher resolves that
        # one ambiguous field explicitly; Service normalizes rows to the frozen
        # bool contract before returning JSON or CSV.
        "active_customer": "bool" if published else "int",
    }
    for name, expected in expected_types.items():
        if by_name[name].get("type") != expected:
            raise SuiteError(f"SQL output field {name} must use {expected}")
    if contract.get("spatial") is not None:
        raise SuiteError("commerce SQL output contract must not contain SpatialInfo")


def published_output_contract(detected: dict[str, object]) -> dict[str, object]:
    published = json.loads(json.dumps(detected))
    table = _object(published.get("table"), "published SQL output contract table")
    fields = _array(table.get("fields"), "published SQL output contract fields")
    matches = [item for item in fields if isinstance(item, dict) and item.get("name") == "active_customer"]
    if len(matches) != 1:
        raise SuiteError("detected SQL output contract must contain one active_customer field")
    matches[0]["type"] = "bool"
    validate_output_contract(published, published=True)
    return published


def validate_descriptor(descriptor: dict[str, object], service_id: int) -> str:
    if descriptor.get("schema_version") != "addp.service_consumer/v1":
        raise SuiteError("Consumer Descriptor schema_version is invalid")
    if descriptor.get("status") != "active" or descriptor.get("access_mode") != "private":
        raise SuiteError("commerce service must be an active private service")
    ref = _object(descriptor.get("ref"), "Consumer Descriptor ref")
    if ref != {"service_type": "query", "service_id": service_id}:
        raise SuiteError("Consumer Descriptor ref does not identify the created Query Service")
    fingerprint = descriptor.get("contract_fingerprint")
    if not isinstance(fingerprint, str) or not fingerprint.startswith("sha256:") or len(fingerprint) != 71:
        raise SuiteError("Consumer Descriptor contract_fingerprint is invalid")
    input_contract = _object(descriptor.get("input_contract"), "Consumer Descriptor input_contract")
    fields = _array(input_contract.get("fields"), "Consumer Descriptor input fields")
    by_name = {item.get("name"): item for item in fields if isinstance(item, dict)}
    if list(by_name) != FIELDS:
        raise SuiteError("Consumer Descriptor fields differ from the published contract")
    for name in FILTERABLE_FIELDS:
        if by_name[name].get("filterable") is not True:
            raise SuiteError(f"Consumer Descriptor field {name} must be filterable")
    order = _object(input_contract.get("order"), "Consumer Descriptor order")
    if order.get("stable_key") != ["order_no"]:
        raise SuiteError("Consumer Descriptor stable_key must be order_no")
    formats = input_contract.get("formats")
    if formats != ["json", "csv"]:
        raise SuiteError("non-spatial commerce service must expose only json and csv")
    output = _object(descriptor.get("output_contract"), "Consumer Descriptor output_contract")
    if output.get("kind") != "tabular" or output.get("spatial") is not None:
        raise SuiteError("commerce descriptor must be non-spatial tabular output")
    return fingerprint


def component(
    service_id: int,
    component_id: str,
    title: str,
    renderer_type: str,
    select: list[str],
    renderer_config: dict[str, object],
) -> dict[str, object]:
    return {
        "id": component_id,
        "title": title,
        "description": "ADDP Online Workbench MySQL application component",
        "service_ref": {"service_type": "query", "service_id": service_id},
        "contract_fingerprint": "sha256:" + "0" * 64,
        "parameter_definitions": [
            {"key": "statuses", "label": "Statuses", "control_type": "multiselect", "required": False},
        ],
        "query_template": {
            "select": select,
            "fixed_filter": None,
            "parameter_filters": [
                {"parameter_key": "statuses", "field": "status", "operator": "in"},
            ],
            "order_by": [{"field": "order_no", "direction": "asc"}],
            "page_limit": 2,
            "format": "json",
        },
        "default_parameter_values": {
            "statuses": ["delivered", "processing"],
        },
        "renderer_type": renderer_type,
        "renderer_config": renderer_config,
    }


def data_application_payload(service_id: int, run_id: str) -> dict[str, object]:
    table_id = "5d1ca794-1263-42c7-a974-ea3df352ae40"
    chart_id = "5f6e0ce8-547b-4da5-a44f-87b95b278986"
    table = component(service_id, table_id, "Orders", "table", FIELDS, {
        "columns": FIELDS,
        "field_presentations": [
            {"field": "city", "label": "Customer city"},
            {"field": "status", "label": "Order status", "value_labels": [
                {"value": "delivered", "label": "Delivered order"},
                {"value": "processing", "label": "Processing order"},
            ]},
        ],
    })
    chart = component(
        service_id, chart_id, "Order amounts", "chart", ["city", "total_amount"],
        {"chart_type": "bar", "dimension": "city", "measures": ["total_amount"]},
    )
    chart["parameter_definitions"].append(
        {"key": "selected_status", "label": "Selected status", "control_type": "text", "required": False}
    )
    chart["query_template"]["parameter_filters"].append(
        {"parameter_key": "selected_status", "field": "status", "operator": "eq"}
    )
    return {
        "name": f"Commerce order analysis {run_id}",
        "description": "ADDP Online Workbench MySQL acceptance data application",
        "snapshot": {
            "schema_version": "addp.workbench_data_application/v1",
            "page": {
                "id": "9431de97-91be-4e4e-8986-647a90d2bf3c",
                "title": "Commerce order analysis",
                "display_mode": "desktop",
                "refresh_interval_seconds": 0,
                "visible_sections": ["title", "parameters", "query_actions"],
                "placements": [
                    {"component_id": table_id, "x": 0, "y": 0, "width": 12, "height": 7},
                    {"component_id": chart_id, "x": 0, "y": 7, "width": 12, "height": 7},
                ],
            },
            "components": [table, chart],
            "parameters": [
                {"key": "statuses", "label": "Statuses", "control_type": "multiselect", "required": False, "default_value": ["delivered", "processing"]},
                {"key": "selected_status", "label": "Selected status", "control_type": "text", "required": False},
            ],
            "parameter_bindings": [
                {"application_parameter_key": "statuses", "component_id": table_id, "component_parameter_key": "statuses"},
                {"application_parameter_key": "statuses", "component_id": chart_id, "component_parameter_key": "statuses"},
                {"application_parameter_key": "selected_status", "component_id": chart_id, "component_parameter_key": "selected_status"},
            ],
            "selection_bindings": [{
                "source_component_id": table_id,
                "assignments": [{"source_field": "status", "application_parameter_key": "selected_status"}],
            }],
        },
    }


def query_filter() -> dict[str, object]:
    return {
        "and": [
            {"field": "ordered_at", "op": "gte", "value": "2026-04-20 00:00:00"},
            {"field": "status", "op": "in", "value": ["delivered", "processing", "paid"]},
            {"field": "city", "op": "in", "value": ["上海", "北京", "深圳", "成都"]},
            {"field": "membership_level", "op": "in", "value": ["gold", "platinum", "silver"]},
            {"field": "active_customer", "op": "eq", "value": True},
        ]
    }


def query_body(limit: int, cursor: str = "", format_name: str = "json") -> dict[str, object]:
    page: dict[str, object] = {"limit": limit}
    if cursor:
        page["cursor"] = cursor
    return {
        "select": FIELDS,
        "filter": query_filter(),
        "order_by": [{"field": "order_no", "direction": "asc"}],
        "page": page,
        "format": format_name,
    }


def require_error_code(response: Response, expected: str, resource: str) -> None:
    payload = _object(response.payload, resource)
    if payload.get("error_code") != expected:
        raise SuiteError(f"{resource} must return error_code={expected}")


def wait_for_revoked_api_consumer_credential(
    client: APIConsumerClient,
    *,
    timeout_seconds: float = API_CONSUMER_REVOCATION_TIMEOUT_SECONDS,
) -> None:
    deadline = time.monotonic() + timeout_seconds
    while True:
        response = client.query(SERVICE_NAME, query_body(1), (200, 401))
        if response.status == 401:
            require_error_code(response, "api_consumer_credential_invalid", "revoked API consumer credential")
            return
        if time.monotonic() >= deadline:
            raise SuiteError(
                "deleted API consumer credential remained valid beyond "
                f"{timeout_seconds:g} seconds"
            )
        time.sleep(1)


def delete_api_consumer(client: GatewayClient, api_consumer_id: int) -> None:
    path = f"/api/v1/system/tenant/api-consumers/{api_consumer_id}"
    current = client.request("GET", path, (200, 404))
    if current.status == 200:
        client.request("DELETE", path, (204,))
    if client.request("GET", path, (404,)).status != 404:
        raise SuiteError("deleted API consumer remained readable")


def validate_rows(rows: list[object]) -> list[str]:
    order_numbers: list[str] = []
    for raw in rows:
        row = _object(raw, "query row")
        if set(row) != set(FIELDS) or set(row) & PII_FIELDS:
            raise SuiteError("query row fields differ from the PII-safe published contract")
        for name in ("order_no", "customer_code", "city", "membership_level", "status", "payment_method", "ordered_at"):
            if not isinstance(row.get(name), str) or not row[name]:
                raise SuiteError(f"query field {name} must be a non-empty string")
        if row.get("shipped_at") is not None and not isinstance(row.get("shipped_at"), str):
            raise SuiteError("shipped_at must be a timestamp string or null")
        if not isinstance(row.get("active_customer"), bool):
            raise SuiteError("active_customer must be a JSON boolean")
        try:
            Decimal(str(row.get("total_amount")))
        except (InvalidOperation, ValueError) as error:
            raise SuiteError("total_amount must be a decimal-compatible scalar") from error
        order_numbers.append(str(row["order_no"]))
    return order_numbers


def validate_json_pages(client: GatewayClient) -> dict[str, object]:
    first = _object(client.query(query_body(2)).payload, "first query page")
    first_rows = _array(first.get("data"), "first query page data")
    first_page = _object(first.get("page"), "first query page metadata")
    if len(first_rows) != 2 or first_page.get("has_more") is not True:
        raise SuiteError("first MySQL cursor page must contain two rows and has_more=true")
    cursor = first_page.get("next_cursor")
    if not isinstance(cursor, str) or not cursor:
        raise SuiteError("first MySQL cursor page must return next_cursor")
    second = _object(client.query(query_body(2, cursor)).payload, "second query page")
    second_rows = _array(second.get("data"), "second query page data")
    second_page = _object(second.get("page"), "second query page metadata")
    if len(second_rows) != 2 or second_page.get("has_more") is not False:
        raise SuiteError("second MySQL cursor page must contain two terminal rows")
    order_numbers = validate_rows(first_rows) + validate_rows(second_rows)
    if order_numbers != sorted(order_numbers) or len(set(order_numbers)) != 4:
        raise SuiteError("MySQL cursor pages must return four unique order_no values in stable order")
    if not isinstance(first.get("service_version"), str) or first.get("service_version") != second.get("service_version"):
        raise SuiteError("cursor pages must use one stable service_version")
    return {"rows": len(order_numbers), "pages": 2, "stable_key": "order_no"}


def _header(headers: Mapping[str, str], name: str) -> str:
    return next((value for key, value in headers.items() if key.lower() == name.lower()), "")


def validate_csv_export(client: GatewayClient) -> dict[str, object]:
    response = client.query(query_body(100, format_name="csv"), intent="export")
    if not _header(response.headers, "Content-Type").lower().startswith("text/csv"):
        raise SuiteError("CSV export must return text/csv")
    if _header(response.headers, "X-ADDP-Has-More").lower() != "false":
        raise SuiteError("bounded CSV export must be complete")
    rows = list(csv.reader(io.StringIO(response.raw.decode("utf-8-sig"))))
    if not rows or rows[0] != FIELDS or len(rows) != 5:
        raise SuiteError("CSV export must contain the PII-safe header and four rows")
    if set(rows[0]) & PII_FIELDS:
        raise SuiteError("CSV export leaked PII fields")
    return {"format": "csv", "rows": len(rows) - 1, "bounded": True}


def run_suite(
    client: GatewayClient,
    admin_client: GatewayClient,
    tenant_id: int,
    engine_id: int,
    run_id: str,
    browser_runner: Callable[[int, str, str], dict[str, object]] | None = None,
    api_consumer_client_factory: Callable[[str], APIConsumerClient] | None = None,
) -> dict[str, object]:
    service_id: int | None = None
    service_ids: list[int] = []
    application_id: str | None = None
    api_consumer_id: int | None = None
    api_consumer_credential_created = False
    api_consumer_client: APIConsumerClient | None = None
    created = 0
    deleted = 0
    cleanup_errors: list[str] = []
    identity = validate_user_identity(client, tenant_id)
    api_consumer_admin_identity = validate_api_consumer_admin_identity(admin_client, tenant_id)
    assert_no_existing_services(client)
    if api_consumer_client_factory is None:
        api_consumer_client_factory = lambda credential: APIConsumerClient(
            client.base_url,
            credential,
            client.timeout,
        )
    try:
        detected_contract = _object(
            client.request(
                "POST",
                "/api/v1/service/sql/output-contract",
                (200,),
                {"engine_id": engine_id, "sql": SQL},
            ).payload,
            "SQL output contract",
        )
        validate_output_contract(detected_contract, published=False)
        contract = published_output_contract(detected_contract)
        for service_name, title, description in (
            (
                SERVICE_NAME,
                "Commerce order analysis",
                "PII-safe read-only order analysis over Business MySQL",
            ),
            (
                DENIED_SERVICE_NAME,
                "Commerce order analysis denied fixture",
                "Same-Tenant Query Service intentionally omitted from the API consumer grant",
            ),
        ):
            service = _object(
                client.request(
                    "POST",
                    "/api/v1/service/query",
                    (201,),
                    query_service_payload(service_name, title, description, engine_id, contract),
                ).payload,
                f"created Query Service {service_name}",
            )
            current_service_id = positive_int(service.get("id"), f"Query Service {service_name} id")
            service_ids.append(current_service_id)
            created += 1
            if service.get("tenant_id") != tenant_id or service.get("service_name") != service_name:
                raise SuiteError(f"created Query Service {service_name} identity is invalid")
            if service_name == SERVICE_NAME:
                service_id = current_service_id
        if service_id is None:
            raise SuiteError("primary Query Service was not created")
        descriptor_path = f"/api/v1/service/consumer/services/query/{service_id}"
        descriptor = _object(client.request("GET", descriptor_path, (200,)).payload, "Consumer Descriptor")
        original_fingerprint = validate_descriptor(descriptor, service_id)

        application = _object(
            client.request(
                "POST",
                "/api/v1/workbench/data_applications",
                (201,),
                data_application_payload(service_id, run_id),
            ).payload,
            "created Workbench Data Application",
        )
        application_id_value = application.get("id")
        if not isinstance(application_id_value, str) or not application_id_value:
            raise SuiteError("created Workbench Data Application id is missing")
        application_id = application_id_value
        created += 1
        snapshot = _object(application.get("snapshot"), "created Workbench Data Application snapshot")
        components = _array(snapshot.get("components"), "created Workbench Data Application components")
        if application.get("tenant_id") != tenant_id or len(components) != 2 or any(
            not isinstance(item, dict) or item.get("contract_fingerprint") != original_fingerprint
            for item in components
        ):
            raise SuiteError("Workbench Data Application did not bind the current Tenant and authoritative contract fingerprint")

        cursor_evidence = validate_json_pages(client)
        csv_evidence = validate_csv_export(client)

        api_consumer = _object(
            admin_client.request(
                "POST",
                "/api/v1/system/tenant/api-consumers",
                (201,),
                {
                    "name": f"Workbench Online API consumer {run_id}",
                    "description": "Temporary API consumer for the Workbench Service Online acceptance suite",
                    "rate_limit_per_minute": 60,
                },
            ).payload,
            "created API consumer",
        )
        api_consumer_id = positive_int(api_consumer.get("id"), "API consumer id")
        created += 1
        if api_consumer.get("service_grants"):
            raise SuiteError("New API consumer already has service grants")
        client.request("PUT", f"/api/v1/service/application-access/query/{service_id}/consumers/{api_consumer_id}", (204,))
        service_access = _object(client.request(
            "GET", f"/api/v1/service/application-access/query/{service_id}", (200,),
        ).payload, "Query Service application access")
        apps = _array(service_access.get("applications"), "service applications")
        if api_consumer.get("tenant_id") != tenant_id or not any(
            row.get("id") == str(api_consumer_id) and row.get("granted") is True for row in apps
        ):
            raise SuiteError("Query Service did not grant invocation to the new API consumer")

        credential_record = _object(
            admin_client.request(
                "POST",
                f"/api/v1/system/tenant/api-consumers/{api_consumer_id}/credentials",
                (201,),
                {"name": f"workbench-online-{run_id}"},
            ).payload,
            "created API consumer credential",
        )
        positive_int(credential_record.get("id"), "API consumer credential id")
        api_consumer_credential_created = True
        created += 1
        plain_text_credential = credential_record.get("plain_text_credential")
        if not isinstance(plain_text_credential, str) or not plain_text_credential.startswith("addp_api_"):
            raise SuiteError("created API consumer credential is missing its one-time API Key")
        api_consumer_client = api_consumer_client_factory(plain_text_credential)
        del plain_text_credential
        del credential_record

        allowed = api_consumer_client.query(SERVICE_NAME, query_body(1), (200,))
        denied = api_consumer_client.query(DENIED_SERVICE_NAME, query_body(1), (403,))
        require_error_code(denied, "api_consumer_service_denied", "ungranted Query Service")
        control_plane = api_consumer_client.request(
            "GET",
            "/api/v1/system/tenant/api-consumers",
            (401,),
        )
        require_error_code(
            control_plane,
            "api_consumer_control_plane_denied",
            "API consumer control-plane request",
        )
        delete_api_consumer(admin_client, api_consumer_id)
        api_consumer_id = None
        deleted += 1
        wait_for_revoked_api_consumer_credential(api_consumer_client)
        api_consumer_credential_created = False
        deleted += 1
        api_consumer_evidence = {
            "allowed_status": allowed.status,
            "ungranted_error_code": "api_consumer_service_denied",
            "control_plane_error_code": "api_consumer_control_plane_denied",
            "revoked_credential_error_code": "api_consumer_credential_invalid",
            "credential_exposed_in_report": False,
        }

        browser_evidence: dict[str, object] = {}
        if browser_runner is not None:
            browser_evidence = browser_runner(service_id, application_id, original_fingerprint)
        else:
            current_service = _object(client.request("GET", f"/api/v1/service/query/{service_id}", (200,)).payload, "Query Service")
            path = f"/api/v1/service/query/{service_id}/draft"
            staged = client.request("PUT", path, (200,), {"version": current_service["version"],
                "data_config": {"default_fields": FIELDS[:-1], "filterable_fields": FILTERABLE_FIELDS}}).payload
            ref = {"version": current_service["version"], "revision": staged["draft"]["revision"]}
            review = client.request("POST", path + "/review", (200,), ref).payload
            if review.get("expanded") is not False or not review.get("token"):
                raise SuiteError("changing the default projection unexpectedly expanded access")
            client.request("POST", path + "/publish", (204,), {**ref, "token": review["token"]})
        changed = _object(client.request("GET", descriptor_path, (200,)).payload, "changed Consumer Descriptor")
        changed_fingerprint = validate_descriptor(changed, service_id)
        if changed_fingerprint == original_fingerprint:
            raise SuiteError("public contract change did not change contract_fingerprint")
        saved = _object(
            client.request("GET", f"/api/v1/workbench/data_applications/{application_id}", (200,)).payload,
            "saved Workbench Data Application",
        )
        saved_snapshot = _object(saved.get("snapshot"), "saved Workbench Data Application snapshot")
        saved_components = _array(saved_snapshot.get("components"), "saved Workbench Data Application components")
        if any(not isinstance(item, dict) or item.get("contract_fingerprint") != original_fingerprint for item in saved_components):
            raise SuiteError("Workbench Data Application fingerprints changed without an explicit draft update")

        return {
            "schema_version": "addp.workbench-service-consumption-online/v2",
            "service_name": SERVICE_NAME,
            "source_engine": "mysql",
            "route": ["system", "gateway", "service", "workbench"],
            "identity": identity,
            "api_consumer_administrator_identity": api_consumer_admin_identity,
            "api_consumer": api_consumer_evidence,
            "cursor": cursor_evidence,
            "export": csv_evidence,
            "browser": browser_evidence,
            "renderers": {"table": True, "chart": True, "map": False},
            "contract_change_blocked": original_fingerprint != changed_fingerprint,
            "created_resources": created,
            "deleted_resources": created,
            "residual_resources": 0,
        }
    finally:
        if api_consumer_id is not None:
            try:
                delete_api_consumer(admin_client, api_consumer_id)
                deleted += 1
                api_consumer_id = None
            except SuiteError as error:
                cleanup_errors.append(f"API consumer: {error}")
        if api_consumer_credential_created and api_consumer_client is not None:
            try:
                wait_for_revoked_api_consumer_credential(api_consumer_client)
                deleted += 1
                api_consumer_credential_created = False
            except SuiteError as error:
                cleanup_errors.append(f"API consumer credential: {error}")
        if application_id is not None:
            try:
                current = client.request("GET", f"/api/v1/workbench/data_applications/{application_id}", (200, 404))
                if current.status == 200:
                    application = _object(current.payload, "cleanup Workbench Data Application")
                    version = positive_int(application.get("version"), "cleanup Data Application version")
                    if application.get("publication_status") == "published":
                        offline = _object(
                            client.request(
                                "POST",
                                f"/api/v1/workbench/data_applications/{application_id}/offline",
                                (200,),
                                {"version": version},
                            ).payload,
                            "offline Workbench Data Application",
                        )
                        version = positive_int(offline.get("version"), "offline Data Application version")
                    client.request(
                        "DELETE",
                        f"/api/v1/workbench/data_applications/{application_id}",
                        (200, 404),
                        {"version": version},
                    )
                if client.request("GET", f"/api/v1/workbench/data_applications/{application_id}", (404,)).status == 404:
                    deleted += 1
            except SuiteError as error:
                cleanup_errors.append(f"Workbench Data Application: {error}")
        for current_service_id in reversed(service_ids):
            try:
                current_service = client.request("GET", f"/api/v1/service/query/{current_service_id}", (200, 404))
                if current_service.status == 200:
                    client.request("DELETE", f"/api/v1/service/query/{current_service_id}", (200,), {"version": _object(current_service.payload, "Query Service")["version"]})
                if client.request("GET", f"/api/v1/service/query/{current_service_id}", (404,)).status == 404:
                    deleted += 1
            except SuiteError as error:
                cleanup_errors.append(f"Query Service {current_service_id}: {error}")
        if cleanup_errors:
            raise SuiteError("cleanup failed: " + "; ".join(cleanup_errors))
        if deleted != created:
            raise SuiteError(f"cleanup removed {deleted} of {created} temporary resources")


def required_environment(name: str) -> str:
    value = os.environ.get(name, "").strip()
    if not value:
        raise SuiteError(f"{name} is required")
    return value


def validate_browser_report(
    report: object,
    run_id: str,
    tenant_id: str,
    service_id: int,
    application_id: str,
) -> dict[str, object]:
    payload = _object(report, "Workbench browser report")
    expected = {
        "schema_version": "addp.workbench-service-consumption-browser/v1",
        "suite": "workbench-service-consumption",
        "run_id": run_id,
        "result": "passed",
        "tenant_id": tenant_id,
        "service_id": service_id,
        "application_id": application_id,
        "table_rows": 2,
        "chart_rendered": True,
        "map_available": False,
        "contract_change_blocked": True,
        "value_labels_rendered": True,
        "service_dimension_rendered": True,
        "export_preserved_raw_values": True,
        "selection_preserved_raw_values": True,
    }
    mismatches = [key for key, value in expected.items() if payload.get(key) != value]
    if mismatches:
        raise SuiteError("Workbench browser report contract mismatch: " + ", ".join(mismatches))
    return payload


def run_browser(
    repository: Path,
    environment: dict[str, str],
    service_id: int,
    application_id: str,
    original_fingerprint: str,
) -> dict[str, object]:
    artifact_dir = Path(required_environment("ADDP_ONLINE_ARTIFACT_DIR"))
    report_path = artifact_dir / "workbench-service-consumption-browser.json"
    report_path.unlink(missing_ok=True)
    browser_environment = browser_env(environment, *USER_API)
    browser_environment.update(
        {
            "ADDP_ONLINE_REPOSITORY": str(repository),
            "ADDP_ONLINE_WORKBENCH_SERVICE_ID": str(service_id),
            "ADDP_ONLINE_WORKBENCH_APPLICATION_ID": application_id,
            "ADDP_ONLINE_WORKBENCH_ORIGINAL_FINGERPRINT": original_fingerprint,
        }
    )
    result = subprocess.run(
        [
            "npm", "exec", "--", "playwright", "test",
            "--config=playwright.online.config.js",
            "e2e/online/workbench-service-consumption.spec.js",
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
        raise SuiteError("Playwright did not write workbench-service-consumption-browser.json")
    return validate_browser_report(
        json.loads(report_path.read_text(encoding="utf-8")),
        environment["ADDP_ONLINE_TEST_RUN_ID"],
        environment["ADDP_ONLINE_TEST_TENANT_ID"],
        service_id,
        application_id,
    )


def main() -> int:
    try:
        if os.environ.get("ADDP_ONLINE_TEST") != "1":
            raise SuiteError("ADDP_ONLINE_TEST must be exactly 1")
        tenant_id = positive_int(required_environment("ADDP_ONLINE_TEST_TENANT_ID"), "ADDP_ONLINE_TEST_TENANT_ID")
        engine_id = positive_int(
            required_environment("ADDP_ONLINE_WORKBENCH_MYSQL_ENGINE_ID"),
            "ADDP_ONLINE_WORKBENCH_MYSQL_ENGINE_ID",
        )
        timeout = float(os.environ.get("ADDP_ONLINE_REQUEST_TIMEOUT_SECONDS", "30"))
        if timeout <= 0:
            raise SuiteError("ADDP_ONLINE_REQUEST_TIMEOUT_SECONDS must be greater than zero")
        client = GatewayClient(
            required_environment("GATEWAY_URL"),
            required_environment("ADDP_ONLINE_TEST_USER_ACCESS_TOKEN"),
            timeout,
        )
        admin_client = GatewayClient(
            required_environment("GATEWAY_URL"),
            required_environment("ADDP_ONLINE_TEST_TENANT_ADMIN_ACCESS_TOKEN"),
            timeout,
        )
        required_environment("CONSOLE_URL")
        required_environment("ADDP_ONLINE_TEST_USER_USERNAME")
        required_environment("ADDP_ONLINE_TEST_USER_PASSWORD")
        required_environment("ADDP_ONLINE_ARTIFACT_DIR")
        environment = dict(os.environ)
        repository = Path(environment.get("ADDP_ONLINE_REPOSITORY", Path(__file__).parents[2])).resolve()
        report = run_suite(
            client,
            admin_client,
            tenant_id,
            engine_id,
            required_environment("ADDP_ONLINE_TEST_RUN_ID"),
            lambda service_id, application_id, fingerprint: run_browser(
                repository, environment, service_id, application_id, fingerprint
            ),
        )
    except (SuiteError, ValueError) as error:
        print(f"Workbench Service consumption Online suite failed: {error}", file=sys.stderr)
        return 1
    print(json.dumps(report, ensure_ascii=False, sort_keys=True))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
