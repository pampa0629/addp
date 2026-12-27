import unittest
from unittest.mock import AsyncMock, patch

from addp_common.auth import (
    AuthorizationContext,
    allows_delegated_tool,
    allows_permissions,
    RoleAssignment,
    resolve_authorization_context,
)


class _SystemClient:
    response = None

    def __init__(self, **_kwargs):
        self.get_authorization_context = AsyncMock(return_value=self.response)

    async def __aenter__(self):
        return self

    async def __aexit__(self, *_args):
        return None


def _context_response(*, delegated: bool = False):
    return {
        "schema_version": "addp.auth_context/v1",
        "principal": {"type": "user", "id": "12"},
        "context": {"type": "tenant", "tenant_id": "3", "tenant_membership_id": "8"},
        "authentication": {
            "methods": ["password"],
            "assurance_level": "aal1",
            "authenticated_at": "2026-07-16T08:00:00Z",
            "step_up_expires_at": None,
        },
        "client": {
            "client_id": "addp-cli" if delegated else None,
            "audiences": ["develop"] if delegated else ["addp.api"],
            "scope_mode": "restricted" if delegated else "unrestricted",
            "scopes": ["workflow.validate"] if delegated else [],
        },
        "organization": {"departments": [], "project_groups": []},
        "authorization": {
            "authorization_version": "4",
            "role_assignments": [
                {
                    "assignment_id": "21",
                    "role_key": "tenant.data_engineer",
                    "scope": {"type": "tenant", "tenant_id": "3"},
                    "permissions": ["develop.task.read", "develop.task.execute"],
                    "source_type": "manual",
                    "valid_from": "2026-07-16T07:00:00Z",
                    "valid_until": None,
                }
            ],
        },
        "token": {
            "type": "delegated_access_token" if delegated else "first_party_access_token",
            "issued_at": "2026-07-16T08:00:00Z",
            "expires_at": "2026-07-16T08:15:00Z",
        },
        "delegation": (
            {"delegated_by_client_id": "addp-cli", "agent_run_id": "run-1", "tool_call_id": "call-1"}
            if delegated
            else None
        ),
    }


def _service_context_response(*, platform: bool = False):
    response = _context_response()
    response["principal"] = {"type": "service_principal", "id": "41"}
    if platform:
        response["context"] = {"type": "platform"}
        response["authorization"]["role_assignments"] = [
            {
                "assignment_id": "22",
                "role_key": "platform.service",
                "scope": {"type": "platform"},
                "permissions": ["system.engine.read"],
                "source_type": "manual",
                "valid_from": "2026-07-16T07:00:00Z",
                "valid_until": None,
            }
        ]
    response["authentication"] = {
        "methods": ["client_secret"],
        "assurance_level": "not_applicable",
        "authenticated_at": "2026-07-16T08:00:00Z",
        "step_up_expires_at": None,
    }
    response["client"] = {
        "client_id": "addp-develop",
        "audiences": ["addp.api"],
        "scope_mode": "restricted",
        "scopes": ["addp.api"],
    }
    response["token"]["type"] = "service_access_token"
    return response


class AuthorizationContextTests(unittest.IsolatedAsyncioTestCase):
    async def test_organizational_assignment_does_not_grant_tenant_permission(self):
        context = AuthorizationContext(
            principal_id=12,
            tenant_id=3,
            role_assignments=(
                RoleAssignment(21, "tenant.data_engineer", "department", ("develop.task.read",), 3),
                RoleAssignment(22, "tenant.data_engineer", "tenant", ("develop.task.execute",), 3),
            ),
        )
        self.assertEqual(context.permissions, ("develop.task.execute",))
        self.assertFalse(allows_permissions(context, ("develop.task.read",)))
        self.assertTrue(allows_permissions(context, ("develop.task.execute",)))

    async def test_resolver_rejects_organizational_role_scope(self):
        for scope in ("department", "project_group"):
            response = _context_response()
            response["authorization"]["role_assignments"][0]["scope"] = {"type": scope, "tenant_id": "3"}
            _SystemClient.response = response
            with patch("addp_common.auth.SystemClient", _SystemClient):
                with self.assertRaisesRegex(ValueError, "scope.type is invalid"):
                    await resolve_authorization_context("http://system", "user-token")

    async def test_other_tenant_assignment_does_not_grant_permission(self):
        context = AuthorizationContext(
            principal_id=12,
            tenant_id=3,
            role_assignments=(RoleAssignment(23, "tenant.data_engineer", "tenant", ("develop.task.read",), 4),),
        )
        self.assertFalse(allows_permissions(context, ("develop.task.read",)))

    async def test_resolves_canonical_auth_context_v1(self):
        _SystemClient.response = _context_response()

        with patch("addp_common.auth.SystemClient", _SystemClient):
            context = await resolve_authorization_context("http://system", "user-token")

        self.assertIsInstance(context, AuthorizationContext)
        self.assertEqual(context.principal_id, 12)
        self.assertEqual(context.tenant_id, 3)
        self.assertEqual(context.context_type, "tenant")
        self.assertEqual(context.permissions, ("develop.task.execute", "develop.task.read"))
        self.assertTrue(allows_permissions(context, ("develop.task.read",)))
        self.assertFalse(allows_permissions(context, ("develop.task.delete",)))

    async def test_rejects_tenant_context_without_required_ids(self):
        _SystemClient.response = _context_response()
        _SystemClient.response["context"] = {"type": "tenant"}

        with patch("addp_common.auth.SystemClient", _SystemClient):
            with self.assertRaisesRegex(ValueError, "context fields are invalid"):
                await resolve_authorization_context("http://system", "user-token")

    async def test_delegated_context_keeps_owner_scope_and_audit_binding(self):
        _SystemClient.response = _context_response(delegated=True)

        with patch("addp_common.auth.SystemClient", _SystemClient):
            context = await resolve_authorization_context("http://system", "addp_dat_test")

        self.assertTrue(allows_delegated_tool(context, "develop", ("workflow.validate",)))
        self.assertFalse(allows_delegated_tool(context, "manager", ("workflow.validate",)))
        self.assertEqual(context.delegated_by_client_id, "addp-cli")
        self.assertEqual(context.agent_run_id, "run-1")
        self.assertEqual(context.tool_call_id, "call-1")

    async def test_owner_tool_guard_scopes_first_party_and_oauth_users(self):
        first_party = AuthorizationContext(principal_id=12, principal_type="user")
        self.assertTrue(allows_delegated_tool(first_party, "copilot", ("workflow.draft.generate",)))

        oauth = AuthorizationContext(
            principal_id=12,
            principal_type="user",
            token_type="oauth_access_token",
            scope_mode="restricted",
            scopes=("workflow.draft.generate",),
        )
        self.assertTrue(allows_delegated_tool(oauth, "copilot", ("workflow.draft.generate",)))
        self.assertFalse(allows_delegated_tool(oauth, "copilot", ("workflow.run",)))

        broad_oauth = AuthorizationContext(
            principal_id=12,
            principal_type="user",
            token_type="oauth_access_token",
            scope_mode="restricted",
            scopes=("addp.api",),
        )
        self.assertTrue(allows_delegated_tool(broad_oauth, "copilot", ("workflow.draft.generate",)))
        wrong_audience = AuthorizationContext(
            principal_id=12,
            principal_type="user",
            token_type="oauth_access_token",
            audiences=("other-owner",),
            scope_mode="restricted",
            scopes=("workflow.draft.generate",),
        )
        self.assertFalse(allows_delegated_tool(wrong_audience, "copilot", ("workflow.draft.generate",)))

    async def test_owner_tool_guard_requires_exact_delegated_owner_scope(self):
        delegated = AuthorizationContext(
            principal_id=12,
            principal_type="user",
            token_type="delegated_access_token",
            client_id="addp-agent",
            audiences=("copilot",),
            scope_mode="restricted",
            scopes=("workflow.draft.generate",),
            delegated_by_client_id="addp-agent",
            agent_run_id="run-1",
            tool_call_id="call-1",
        )
        self.assertTrue(allows_delegated_tool(delegated, "copilot", ("workflow.draft.generate",)))
        self.assertFalse(
            allows_delegated_tool(
                delegated,
                "copilot",
                ("workflow.draft.generate", "workflow.run"),
            )
        )
        wrong_owner = AuthorizationContext(
            **{**delegated.__dict__, "audiences": ("develop",)}
        )
        self.assertFalse(allows_delegated_tool(wrong_owner, "copilot", ("workflow.draft.generate",)))
        unbound = AuthorizationContext(**{**delegated.__dict__, "delegated_by_client_id": "other-agent"})
        self.assertFalse(allows_delegated_tool(unbound, "copilot", ("workflow.draft.generate",)))

        service = AuthorizationContext(
            principal_id=41,
            principal_type="service_principal",
            token_type="service_access_token",
            tenant_id=3,
            scope_mode="restricted",
            scopes=("addp.api",),
        )
        self.assertFalse(allows_delegated_tool(service, "copilot", ("workflow.draft.generate",)))

    async def test_resolves_service_access_token_context(self):
        _SystemClient.response = _service_context_response()

        with patch("addp_common.auth.SystemClient", _SystemClient):
            context = await resolve_authorization_context("http://system", "addp_at_service")

        self.assertEqual(context.principal_type, "service_principal")
        self.assertEqual(context.token_type, "service_access_token")
        self.assertEqual(context.client_id, "addp-develop")

    async def test_resolves_platform_service_access_token_context(self):
        _SystemClient.response = _service_context_response(platform=True)

        with patch("addp_common.auth.SystemClient", _SystemClient):
            context = await resolve_authorization_context("http://system", "addp_at_service")

        self.assertEqual(context.principal_type, "service_principal")
        self.assertEqual(context.context_type, "platform")
        self.assertIsNone(context.tenant_id)
        self.assertIsNone(context.tenant_membership_id)
        self.assertEqual(context.permissions, ("system.engine.read",))

    async def test_rejects_service_token_for_user_principal(self):
        _SystemClient.response = _context_response()
        _SystemClient.response["token"]["type"] = "service_access_token"

        with patch("addp_common.auth.SystemClient", _SystemClient):
            with self.assertRaisesRegex(ValueError, "user principal cannot use"):
                await resolve_authorization_context("http://system", "addp_at_service")

    async def test_rejects_legacy_flat_context(self):
        _SystemClient.response = {"user_id": 12, "tenant_id": 3, "user_type": "user"}

        with patch("addp_common.auth.SystemClient", _SystemClient):
            with self.assertRaisesRegex(ValueError, "root fields are invalid"):
                await resolve_authorization_context("http://system", "user-token")


if __name__ == "__main__":
    unittest.main()
