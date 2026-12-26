import asyncio
import json
from unittest.mock import AsyncMock, patch

import pytest
from fastapi import HTTPException
from fastapi.testclient import TestClient
from pydantic import ValidationError

from addp_common.auth import AuthorizationContext, RoleAssignment
from api.navigate_api import NavigateRequest
from api.query_agent_api import QueryGenerationRequest
from dependencies import auth


def test_query_request_rejects_client_supplied_identity():
    with pytest.raises(ValidationError):
        QueryGenerationRequest(
            query="查询城市",
            engine_id=8,
            query_language="sql",
            tenant_id=99,
            user_id=88,
        )


def test_navigate_request_rejects_client_supplied_identity():
    with pytest.raises(ValidationError):
        NavigateRequest(
            query="打开数据资产",
            tenant_id=99,
            user_id=88,
        )


def test_tenant_user_rejects_tenantless_context(monkeypatch):
    async def tenantless_user(*_args, **_kwargs):
        return AuthorizationContext(
            principal_id=1,
            tenant_id=None,
            context_type="platform",
        )

    monkeypatch.setattr(auth, "require_user", tenantless_user)
    with pytest.raises(HTTPException) as exc_info:
        asyncio.run(auth.require_tenant_user(None, "en"))
    assert exc_info.value.status_code == 403
    assert exc_info.value.detail == "This endpoint requires a tenant context"


def test_missing_bearer_token_is_unauthorized():
    with pytest.raises(HTTPException) as denied:
        asyncio.run(auth._resolve_user(None, "en"))
    assert denied.value.status_code == 401
    assert denied.value.detail == "Authentication token is required"


def test_permission_error_uses_addp_response_shape():
    from main import app
    from starlette.exceptions import HTTPException as StarletteHTTPException

    response = asyncio.run(app.exception_handlers[StarletteHTTPException](None, HTTPException(403, "Insufficient permission")))
    assert response.status_code == 403
    assert json.loads(response.body) == {"error": "Insufficient permission"}


def test_ready_copilot_http_permission_statuses_use_addp_errors():
    from main import app

    context = AuthorizationContext(principal_id=1, tenant_id=3, tenant_membership_id=8)
    with (
        patch("main.ready_response", return_value=({}, True)),
        patch("dependencies.auth.resolve_authorization_context", new=AsyncMock(return_value=context)),
    ):
        client = TestClient(app)
        path = "/api/v1/copilot/settings/inference-bindings/sql"
        unauthenticated = client.get(path, headers={"Accept-Language": "en"})
        denied = client.get(path, headers={"Authorization": "Bearer user-token", "Accept-Language": "en"})

    assert unauthenticated.status_code == 401
    assert unauthenticated.json() == {"error": "Authentication token is required"}
    assert denied.status_code == 403
    assert denied.json() == {"error": "Insufficient permission"}



def test_workflow_route_enforces_tool_guard_at_mount(monkeypatch):
    from main import app

    contexts = {
        "service": AuthorizationContext(
            principal_id=41,
            principal_type="service_principal",
            token_type="service_access_token",
            context_type="tenant",
            tenant_id=3,
            tenant_membership_id=8,
            client_id="addp-develop",
            audiences=("copilot",),
            scope_mode="restricted",
            scopes=("workflow.draft.generate",),
        ),
        "oauth-wrong-scope": AuthorizationContext(
            principal_id=7,
            principal_type="user",
            token_type="oauth_access_token",
            context_type="tenant",
            tenant_id=3,
            tenant_membership_id=8,
            audiences=("addp.api",),
            scope_mode="restricted",
            scopes=("other.scope",),
        ),
        "platform": AuthorizationContext(
            principal_id=7,
            principal_type="user",
            token_type="first_party_access_token",
            context_type="platform",
            tenant_id=None,
            tenant_membership_id=None,
            audiences=("addp.api",),
            scope_mode="unrestricted",
        ),
        "missing-membership": AuthorizationContext(
            principal_id=7,
            principal_type="user",
            token_type="delegated_access_token",
            context_type="tenant",
            tenant_id=3,
            tenant_membership_id=None,
            client_id="addp-agent",
            audiences=("copilot",),
            scope_mode="restricted",
            scopes=("workflow.draft.generate",),
            delegated_by_client_id="addp-agent",
            agent_run_id="run-1",
            tool_call_id="call-1",
        ),
        "wrong-audience": AuthorizationContext(
            principal_id=7,
            principal_type="user",
            token_type="delegated_access_token",
            context_type="tenant",
            tenant_id=3,
            tenant_membership_id=8,
            client_id="addp-agent",
            audiences=("develop",),
            scope_mode="restricted",
            scopes=("workflow.draft.generate",),
            delegated_by_client_id="addp-agent",
            agent_run_id="run-1",
            tool_call_id="call-1",
        ),
    }

    async def resolve(_system_url, token):
        return contexts[token]

    monkeypatch.setattr(auth, "resolve_authorization_context", resolve)
    client = TestClient(app)
    for token in contexts:
        response = client.post(
            "/api/v1/copilot/workflow/generate",
            headers={"Authorization": f"Bearer {token}"},
            json={"query": "分析铁路", "workflow_engine_id": 12},
        )
        assert response.status_code == 403, (token, response.status_code, response.text)


def test_tenant_permission_dependency_requires_role_permission(monkeypatch):
    dependency = auth.require_tenant_permissions("copilot.sql.execute")

    async def allowed(*_args, **_kwargs):
        return AuthorizationContext(
            principal_id=1,
            tenant_id=3,
            tenant_membership_id=8,
            role_assignments=(
                RoleAssignment(1, "tenant.ai_user", "tenant", ("copilot.sql.execute",), 3),
            ),
        )

    monkeypatch.setattr(auth, "require_tenant_user", allowed)
    assert asyncio.run(dependency(None, "en")).principal_id == 1

    async def denied(*_args, **_kwargs):
        return AuthorizationContext(principal_id=1, tenant_id=3, tenant_membership_id=8)

    monkeypatch.setattr(auth, "require_tenant_user", denied)
    with pytest.raises(HTTPException) as exc_info:
        asyncio.run(dependency(None, "en"))
    assert exc_info.value.status_code == 403
    assert exc_info.value.detail == "Insufficient permission"


def test_tenant_service_dependency_requires_bound_client_and_permission(monkeypatch):
    dependency = auth.require_tenant_service("addp-graph", "copilot.knowledge_graph.execute")

    async def allowed(*_args, **_kwargs):
        return AuthorizationContext(
            principal_id=11,
            principal_type="service_principal",
            token_type="service_access_token",
            client_id="addp-graph",
            context_type="tenant",
            tenant_id=7,
            tenant_membership_id=9,
            role_assignments=(
                RoleAssignment(4, "tenant.graph_runtime", "tenant", ("copilot.knowledge_graph.execute",), 7),
            ),
        )

    monkeypatch.setattr(auth, "_resolve_user", allowed)
    assert asyncio.run(dependency(None, "en")).tenant_id == 7

    async def wrong_client(*_args, **_kwargs):
        return AuthorizationContext(
            principal_id=12,
            principal_type="service_principal",
            token_type="service_access_token",
            client_id="addp-copilot",
            context_type="tenant",
            tenant_id=7,
            tenant_membership_id=10,
            role_assignments=(
                RoleAssignment(5, "tenant.copilot_runtime", "tenant", ("copilot.knowledge_graph.execute",), 7),
            ),
        )

    monkeypatch.setattr(auth, "_resolve_user", wrong_client)
    with pytest.raises(HTTPException) as denied:
        asyncio.run(dependency(None, "en"))
    assert denied.value.status_code == 403
    assert denied.value.detail == "Service token has insufficient permission"


@pytest.mark.parametrize(
    ("context", "expected_detail"),
    [
        (
            AuthorizationContext(
                principal_id=41,
                principal_type="service_principal",
                context_type="tenant",
                tenant_id=3,
                tenant_membership_id=8,
                client_id="addp-develop",
                token_type="service_access_token",
                scope_mode="restricted",
                scopes=("addp.api",),
            ),
            "Delegated token has insufficient permission",
        ),
        (
            AuthorizationContext(
                principal_id=7,
                principal_type="user",
                context_type="tenant",
                tenant_id=3,
                tenant_membership_id=8,
                token_type="oauth_access_token",
                audiences=("addp.api",),
                scope_mode="restricted",
                scopes=("other.scope",),
            ),
            "Delegated token has insufficient permission",
        ),
        (
            AuthorizationContext(
                principal_id=7,
                principal_type="user",
                context_type="tenant",
                tenant_id=3,
                tenant_membership_id=8,
                client_id="addp-agent",
                token_type="delegated_access_token",
                audiences=("develop",),
                scope_mode="restricted",
                scopes=("workflow.draft.generate",),
                delegated_by_client_id="addp-agent",
                agent_run_id="run-1",
                tool_call_id="call-1",
            ),
            "Delegated token has insufficient permission",
        ),
        (
            AuthorizationContext(
                principal_id=7,
                principal_type="user",
                context_type="platform",
                tenant_id=None,
                tenant_membership_id=None,
                audiences=("addp.api",),
                scope_mode="unrestricted",
            ),
            "Delegated token has insufficient permission",
        ),
        (
            AuthorizationContext(
                principal_id=7,
                principal_type="user",
                context_type="tenant",
                tenant_id=3,
                tenant_membership_id=8,
                client_id="addp-agent",
                token_type="delegated_access_token",
                audiences=("copilot",),
                scope_mode="restricted",
                scopes=("workflow.draft.generate",),
            ),
            "Delegated token has insufficient permission",
        ),
    ],
)
def test_mounted_workflow_route_rejects_invalid_copilot_identities(monkeypatch, context, expected_detail):
    from main import app

    with (
        patch("main.ready_response", return_value=({}, True)),
        patch("dependencies.auth.resolve_authorization_context", new=AsyncMock(return_value=context)),
    ):
        client = TestClient(app)
        response = client.post(
            "/api/v1/copilot/workflow/generate",
            headers={"Authorization": "Bearer invalid-for-test", "Accept-Language": "en"},
            json={"query": "生成工作流", "workflow_engine_id": 1},
        )

    assert response.status_code == 403
    assert response.json() == {"error": expected_detail}


def test_copilot_openapi_declares_authorization_contracts():
    from main import app

    specification = app.openapi()
    paths = specification["paths"]

    for path, methods in paths.items():
        if path in {"/", "/health/live", "/health/ready"}:
            continue
        for operation in methods.values():
            for status_code in ("401", "403"):
                schema = operation["responses"][status_code]["content"]["application/json"]["schema"]
                assert schema["$ref"].endswith("/ErrorResponse")

    assert paths["/query/generate"]["post"]["x-addp-auth-mode"] == "delegated_tool"
    assert paths["/query/generate"]["post"]["x-addp-required-permissions"] == [
        "copilot.sql.execute"
    ]
    assert {"400", "500", "502"}.issubset(paths["/query/generate"]["post"]["responses"])
    query_response = specification["components"]["schemas"]["QueryGenerationResponse"]
    assert "query_parameters" in query_response["properties"]
    assert query_response["properties"]["query_parameters"]["items"]["$ref"].endswith(
        "/QueryParameterDefinition"
    )
    assert paths["/notebook/generate"]["post"]["x-addp-auth-mode"] == "delegated_tool"
    assert paths["/notebook/generate"]["post"]["x-addp-required-permissions"] == [
        "copilot.notebook.execute"
    ]
    assert paths["/workflow/generate"]["post"]["x-addp-auth-mode"] == "delegated_tool"
    assert paths["/workflow/generate"]["post"]["x-addp-required-permissions"] == [
        "copilot.workflow.execute"
    ]
    assert paths["/transfer/generate"]["post"]["x-addp-auth-mode"] == "delegated_tool"
    assert paths["/transfer/generate"]["post"]["x-addp-required-permissions"] == [
        "copilot.transfer.execute",
    ]
    assert paths["/kg-build/extract"]["post"]["x-addp-auth-mode"] == "permission"
    assert paths["/kg-build/extract"]["post"]["x-addp-required-permissions"] == [
        "copilot.knowledge_graph.execute"
    ]
    assert paths["/standard-documents/extract"]["post"]["x-addp-auth-mode"] == "permission"
    assert paths["/standard-documents/extract"]["post"]["x-addp-required-permissions"] == [
        "copilot.standard_document.execute"
    ]
    assert paths["/navigate/guide"]["post"]["x-addp-auth-mode"] == "authenticated"
    assert paths["/settings/inference-bindings/{scenario_code}"]["get"]["x-addp-required-permissions"] == [
        "copilot.configuration.read"
    ]
    assert paths["/settings/inference-bindings/{scenario_code}"]["put"]["x-addp-required-permissions"] == [
        "copilot.configuration.update"
    ]
    assert paths["/health/live"]["get"]["x-addp-auth-mode"] == "public"
    assert paths["/health/ready"]["get"]["x-addp-auth-mode"] == "public"
    assert paths["/"]["get"]["x-addp-auth-mode"] == "public"

    query_schema = specification["components"]["schemas"]["QueryGenerationRequest"]
    navigate_schema = specification["components"]["schemas"]["NavigateRequest"]
    assert "tenant_id" not in query_schema.get("properties", {})
    assert "user_id" not in query_schema.get("properties", {})
    assert query_schema["properties"]["current_query"]["anyOf"][0]["type"] == "string"
    assert query_schema["properties"]["resource_scope_locator"]["anyOf"][0]["type"] == "string"
    assert "tenant_id" not in navigate_schema.get("properties", {})
    assert "user_id" not in navigate_schema.get("properties", {})
