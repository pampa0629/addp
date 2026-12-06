"""Verify IAM through the actual Gateway listener on the disposable OceanBase network."""
import base64
import json
import os
from pathlib import Path
import re
import runpy
import secrets
import subprocess
import sys
import time
import urllib.parse


ROOT = Path(__file__).resolve().parents[2]
CLI = runpy.run_path(str(ROOT / "system/backend/cmd/iam-bootstrap/testdata/mysql_cli.py"))


class SystemAPI:
    def __init__(self, container):
        self.container = container

    def call(self, stage, method, path, expected, *, data=None, form=None, token=None):
        url = f"http://127.0.0.1:8000/api/v1/system{path}"
        lines = [f"url = {json.dumps(url)}", f'request = "{method}"',
                 'write-out = "\\n%{http_code}"', 'max-time = 25']
        if token:
            lines.append(f'header = {json.dumps("Authorization: Bearer " + token)}')
        if form is not None:
            lines.extend(['header = "Content-Type: application/x-www-form-urlencoded"',
                          f"data-binary = {json.dumps(urllib.parse.urlencode(form))}"])
        if data is not None:
            lines.extend(['header = "Content-Type: application/json"',
                          f"data-binary = {json.dumps(json.dumps(data))}"])
        response = subprocess.run(
            ["docker", "exec", "-i", self.container, "curl", "-sS", "-K", "-"],
            input="\n".join(lines) + "\n", text=True, capture_output=True, check=True,
        )
        body, status = response.stdout.rsplit("\n", 1)
        try:
            decoded = json.loads(body) if body else {}
        except ValueError as error:
            raise RuntimeError(f"{stage}: HTTP {status} did not return JSON") from error
        result = {"stage": stage, "http": int(status), "ingress": "gateway"}
        if isinstance(decoded, dict):
            error = decoded.get("error_code") or decoded.get("error")
            if isinstance(error, str) and re.fullmatch("[a-zA-Z0-9_]+", error):
                result["error"] = error
        print(json.dumps(result), flush=True)
        if int(status) != expected:
            raise RuntimeError(f"{stage}: HTTP {status}, expected {expected}")
        return decoded

    def login(self, username, password, totp_secret=None):
        login = self.call(f"{username}-password", "POST", "/login", 200,
                          data={"username": username, "password": password})
        if totp_secret:
            if login["next_action"] != "verify_mfa":
                raise RuntimeError("platform login did not require MFA")
            key = base64.b32decode(totp_secret + "=" * (-len(totp_secret) % 8))
            code = CLI["totp"](key, int(time.time()) // 30)
            login = self.call(f"{username}-mfa", "POST", "/auth/mfa-verifications", 200,
                              data={"challenge_token": login["mfa"]["challenge_token"], "code": code})
        if login["next_action"] != "session_issued":
            raise RuntimeError(f"unexpected login result for {username}")
        return login["session"]["access_token"]

    def device_token(self, browser):
        device = self.call("device-code", "POST", "/oauth/device/code", 200,
                           form={"client_id": "addp-cli", "audience": "addp.api", "scope": "addp.api"})
        self.call("device-approval", "POST", "/oauth/device/authorizations", 204, token=browser,
                  data={"user_code": device["user_code"], "approve": True})
        time.sleep(device["interval"] + 0.2)
        response = self.call("oauth-token", "POST", "/oauth/token", 200, form={
            "grant_type": "urn:ietf:params:oauth:grant-type:device_code",
            "client_id": "addp-cli", "device_code": device["device_code"],
        })
        return response["access_token"]


def verify(work, system):
    administrators = json.loads((work / "oauth-test-administrators.json").read_text())
    owner = system.login(*administrators["platform.system_administrator"])
    security = system.login(*administrators["platform.security_administrator"])
    member_password = secrets.token_urlsafe(24)
    member = system.call("create-ordinary-user", "POST", "/platform/users", 201, token=security, data={
        "display_name": "OAuth Tenant Administrator",
        "local_account": {"username": "oceanbase-tenant-admin", "password": member_password},
    })
    tenant = system.call("create-and-initialize-tenant", "POST", "/platform/tenants", 201, token=owner, data={
        "code": "oceanbase-iam", "name": "OceanBase IAM", "description": "Disposable acceptance",
        "initial_administrator_principal_id": member["id"],
    })
    if not tenant["initialized"] or tenant["status"] != "active":
        raise RuntimeError("successful creation did not initialize the tenant")

    browser = system.login("oceanbase-tenant-admin", member_password)
    context = system.call("tenant-browser-context", "GET", "/auth/context", 200, token=browser)
    if context["principal"]["id"] != member["id"] or context["context"]["tenant_id"] != tenant["id"]:
        raise RuntimeError("browser selected a different tenant or principal")
    membership_id = context["context"]["tenant_membership_id"]
    assignments = system.call("tenant-role-assignments", "GET", f"/tenant/role_assignments?membership_id={membership_id}", 200, token=browser)
    initial, = [a for a in assignments["data"] if a["role_key"] == "tenant.administrator"]
    system.call("last-administrator-denied", "POST", f"/tenant/role_assignments/{initial['id']}/revoke",
                400, token=browser, data={"reason": "Disposable last administrator test"})
    roles = system.call("tenant-roles", "GET", "/tenant/roles", 200, token=browser)
    read_role, = [role for role in roles if role["role_key"] == "tenant.engine_management_reader"]
    assignments = system.call("grant-additional-role", "POST", "/tenant/role_assignments", 201, token=browser,
                              data={"membership_id": membership_id, "role_ids": [read_role["id"]],
                                    "reason": "Disposable revocation acceptance"})
    read_assignment, = assignments
    browser = system.login("oceanbase-tenant-admin", member_password)
    oauth = system.device_token(browser)
    context = system.call("issued-token-context", "GET", "/auth/context", 200, token=oauth)
    if (context["principal"]["id"] != member["id"] or context["context"]["tenant_id"] != tenant["id"]
            or context["context"]["tenant_membership_id"] != membership_id
            or context["token"]["type"] != "oauth_access_token" or context["client"]["client_id"] != "addp-cli"):
        raise RuntimeError("OAuth token belongs to an unexpected subject or client")
    grants = context["authorization"]["role_assignments"]
    if not any(grant["assignment_id"] == read_assignment["id"] and "system.engine.read" in grant["permissions"]
               for grant in grants):
        raise RuntimeError("issued OAuth token did not have the additional role")
    system.call("gateway-authorized-engine-types", "GET", "/engine-types", 200, token=oauth)
    revoked = system.call("revoke-additional-role", "POST", f"/tenant/role_assignments/{read_assignment['id']}/revoke",
                          200, token=browser, data={"reason": "Disposable revocation acceptance"})
    if revoked["status"] != "revoked":
        raise RuntimeError("role revocation was not committed")
    system.call("gateway-old-oauth-engine-types", "GET", "/engine-types", 401, token=oauth)
    system.call("old-oauth-token-after-role-revoke", "GET", "/auth/context", 401, token=oauth)
    fresh = system.login("oceanbase-tenant-admin", member_password)
    fresh_oauth = system.device_token(fresh)
    if fresh_oauth == oauth:
        raise RuntimeError("OAuth returned the revoked token")
    system.call("gateway-new-oauth-engine-types", "GET", "/engine-types", 403, token=fresh_oauth)
    fresh_context = system.call("new-token-context", "GET", "/auth/context", 200, token=fresh_oauth)
    if (fresh_context["principal"] != context["principal"] or fresh_context["context"] != context["context"]
            or fresh_context["token"]["type"] != "oauth_access_token"
            or fresh_context["client"]["client_id"] != context["client"]["client_id"]):
        raise RuntimeError("fresh OAuth token does not represent the original subject, tenant and client")
    old_version = int(context["authorization"]["authorization_version"])
    new_version = int(fresh_context["authorization"]["authorization_version"])
    if new_version != old_version + 1:
        raise RuntimeError("role revocation did not advance the subject version exactly once")
    if any("system.engine.read" in grant["permissions"] for grant in fresh_context["authorization"]["role_assignments"]):
        raise RuntimeError("a new session still carries the revoked engine read permission")
    remaining = system.call("new-session-retains-administrator", "GET", f"/tenant/role_assignments/{initial['id']}",
                            200, token=fresh)
    if remaining["status"] != "active" or remaining["role_key"] != "tenant.administrator":
        raise RuntimeError("revocation altered the initial tenant administrator")
    print(json.dumps({"result": "passed", "tenant_id": tenant["id"], "principal_id": member["id"],
                      "membership_id": membership_id, "revoked_assignment_id": read_assignment["id"],
                      "authorization_version_before": old_version, "authorization_version_after": new_version}))


def main():
    os.umask(0o077)
    stage, directory = sys.argv[1:3]
    work = Path(directory)
    if stage == "bootstrap":
        admins = CLI["main"](work, return_administrators=True)
        (work / "oauth-test-administrators.json").write_text(json.dumps(admins))
        print(json.dumps({"stage": "offline-bootstrap", "result": "passed", "administrators": len(admins)}))
    elif stage == "http":
        verify(work, SystemAPI(sys.argv[3]))
    else:
        raise ValueError("unknown acceptance stage")


if __name__ == "__main__":
    main()
