"""Verify IAM through Gateway before and after the OceanBase log stream switches leaders."""
import base64
from concurrent.futures import ThreadPoolExecutor
from http.cookies import SimpleCookie
import json
import os
from pathlib import Path
import re
import runpy
import secrets
import subprocess
import sys
from threading import Event
import time
import urllib.parse


ROOT = Path(__file__).resolve().parents[2]
CLI = runpy.run_path(str(ROOT / "system/backend/cmd/iam-bootstrap/testdata/mysql_cli.py"))


class SystemAPI:
    def __init__(self, container, module="system", *, browser_session=False):
        self.container = container
        self.module = module
        self.browser_session = browser_session
        self.refresh_cookie = None

    def request(self, method, path, *, data=None, form=None, token=None, timeout=25):
        url = f"http://127.0.0.1:8000/api/v1/{self.module}{path}"
        lines = [f"url = {json.dumps(url)}", f'request = "{method}"',
                 'write-out = "\\n%{http_code}"', f'max-time = {timeout}']
        if self.browser_session:
            lines.append('dump-header = "-"')
            if self.refresh_cookie and path.startswith("/auth/mfa/"):
                lines.append(f"cookie = {json.dumps(self.refresh_cookie)}")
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
            input="\n".join(lines) + "\n", text=True, capture_output=True, check=True, timeout=timeout + 2,
        )
        body, status = response.stdout.rsplit("\n", 1)
        if self.browser_session:
            headers, body = body.split("\n\n", 1)
            for line in headers.splitlines():
                name, _, value = line.partition(":")
                if name.lower() == "set-cookie":
                    cookie = SimpleCookie(value.strip()).get("addp_refresh_token")
                    if cookie:
                        self.refresh_cookie = f"{cookie.key}={cookie.coded_value}"
        return int(status), body

    def call(self, stage, method, path, expected, *, data=None, form=None, token=None):
        status, body = self.request(method, path, data=data, form=form, token=token)
        try:
            decoded = json.loads(body) if body else {}
        except ValueError as error:
            raise RuntimeError(f"{stage}: HTTP {status} did not return JSON") from error
        result = {"stage": stage, "http": status, "ingress": "gateway"}
        if isinstance(decoded, dict):
            error = decoded.get("error_code") or decoded.get("error")
            if isinstance(error, str) and re.fullmatch("[a-zA-Z0-9_]+", error):
                result["error"] = error
        print(json.dumps(result), flush=True)
        if status != expected:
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

    def enroll_totp(self, token, password):
        enrollment = self.call("begin-totp-enrollment", "POST", "/auth/mfa/totp-enrollments", 201,
                               token=token, data={"current_password": password})
        secret = enrollment["secret"]
        key = base64.b32decode(secret + "=" * (-len(secret) % 8))
        counter = int(time.time()) // 30
        session = self.call("complete-totp-enrollment", "POST", "/auth/mfa/totp-enrollment-verifications", 200,
                            token=token, data={"enrollment_token": enrollment["enrollment_token"],
                                               "code": CLI["totp"](key, counter)})
        return session["access_token"], secret, (counter + 1) * 30

    def device_token(self, browser):
        device = self.call("device-code", "POST", "/oauth/device/code", 200,
                           form={"client_id": "addp-cli", "audience": "addp.api", "scope": "addp.api"})
        self.call("device-approval", "POST", "/oauth/device/authorizations", 204, token=browser,
                  data={"user_code": device["user_code"], "approve": True})
        time.sleep(device["interval"] + 0.2)
        return self.call("oauth-token", "POST", "/oauth/token", 200, form={
            "grant_type": "urn:ietf:params:oauth:grant-type:device_code",
            "client_id": "addp-cli", "device_code": device["device_code"],
        })


def create_tenant(work, system, tenant_code, username):
    administrators = json.loads((work / "oauth-test-administrators.json").read_text())
    owner = system.login(*administrators["platform.system_administrator"])
    security = system.login(*administrators["platform.security_administrator"])
    member_password = secrets.token_urlsafe(24)
    member = system.call("create-ordinary-user", "POST", "/platform/users", 201, token=security, data={
        "display_name": "Disposable Tenant Administrator",
        "local_account": {"username": username, "password": member_password},
    })
    tenant = system.call("create-and-initialize-tenant", "POST", "/platform/tenants", 201, token=owner, data={
        "code": tenant_code, "name": tenant_code, "description": "Disposable acceptance",
        "initial_administrator_principal_id": member["id"],
    })
    if not tenant["initialized"] or tenant["status"] != "active":
        raise RuntimeError("successful creation did not initialize the tenant")

    browser = system.login(username, member_password)
    context = system.call("tenant-browser-context", "GET", "/auth/context", 200, token=browser)
    if context["principal"]["id"] != member["id"] or context["context"]["tenant_id"] != tenant["id"]:
        raise RuntimeError("browser selected a different tenant or principal")
    return context, browser, member_password


def verify_before_switch(work, system):
    username = "oceanbase-tenant-admin"
    context, browser, member_password = create_tenant(work, system, "oceanbase-iam", username)
    member_id = context["principal"]["id"]
    tenant_id = context["context"]["tenant_id"]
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
    browser = system.login(username, member_password)
    issued_at = time.monotonic()
    issued = system.device_token(browser)
    oauth = issued["access_token"]
    context = system.call("issued-token-context", "GET", "/auth/context", 200, token=oauth)
    if (context["principal"]["id"] != member_id or context["context"]["tenant_id"] != tenant_id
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
    browser = system.login(username, member_password)
    with (work / "oauth-switchover.json").open("x") as state:
        json.dump({"oauth": oauth, "expires_at": issued_at + issued["expires_in"], "browser": browser,
                   "context": context, "administrator_id": initial["id"], "revoked_id": read_assignment["id"]}, state)


def verify_after_switch(work, system):
    state_path = work / "oauth-switchover.json"
    state = json.loads(state_path.read_text())
    state_path.unlink()
    oauth = state["oauth"]
    context = state["context"]
    browser = state["browser"]
    system.call("after-switch-old-oauth-engine-types", "GET", "/engine-types", 401, token=oauth)
    system.call("after-switch-old-oauth-context", "GET", "/auth/context", 401, token=oauth)
    remaining_seconds = int(state["expires_at"] - time.monotonic())
    if remaining_seconds <= 0:
        raise RuntimeError("the original OAuth token expired before the post-switch rejection was verified")
    fresh_oauth = system.device_token(browser)["access_token"]
    if fresh_oauth == oauth:
        raise RuntimeError("OAuth returned the revoked token")
    system.call("gateway-new-oauth-engine-types", "GET", "/engine-types", 403, token=fresh_oauth)
    fresh_context = system.call("new-token-context", "GET", "/auth/context", 200, token=fresh_oauth)
    check_current_authorization(context, fresh_context)
    remaining = system.call("new-session-retains-administrator", "GET", f"/tenant/role_assignments/{state['administrator_id']}",
                            200, token=browser)
    if remaining["status"] != "active" or remaining["role_key"] != "tenant.administrator":
        raise RuntimeError("revocation altered the initial tenant administrator")
    print(json.dumps({"result": "passed", "tenant_id": context["context"]["tenant_id"],
                      "principal_id": context["principal"]["id"],
                      "membership_id": context["context"]["tenant_membership_id"],
                      "revoked_assignment_id": state["revoked_id"], "old_token_remaining_seconds": remaining_seconds,
                      "authorization_version_before": int(context["authorization"]["authorization_version"]),
                      "authorization_version_after": int(fresh_context["authorization"]["authorization_version"])}))


def check_current_authorization(context, fresh_context):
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


def sample_authorization(system, lane, token, expected, evidence, finished):
    stopped_file = evidence / "http-fault-stopped-ns"
    ready_file = evidence / f"http-fault-{lane}-ready"
    eligible = []
    records = []
    nominal = 401 if lane == "revoked" else 200
    with (evidence / f"http-fault-{lane}.jsonl").open("x", buffering=1) as trace:
        while not finished.is_set():
            started = time.monotonic_ns()
            try:
                status, body = system.request("GET", "/auth/context", token=token, timeout=2)
                error = None
            except subprocess.TimeoutExpired:
                status, error = None, "timeout"
            except subprocess.CalledProcessError as exc:
                status, error = None, f"transport_exit_{exc.returncode}"
            ended = time.monotonic_ns()
            record = {"started_ns": started, "ended_ns": ended, "status": status, "transport_error": error}
            trace.write(json.dumps(record) + "\n")
            records.append(record)
            if lane == "revoked" and status is not None and 200 <= status < 400:
                raise RuntimeError(f"revoked token was accepted or redirected, HTTP {status}")
            if lane == "valid" and status == 200:
                check_current_authorization(expected, json.loads(body))
            if status == nominal and not ready_file.exists():
                ready_file.write_text(f"{ended}\n")
            if stopped_file.exists() and started >= int(stopped_file.read_text()):
                if status == nominal:
                    eligible.append(ended)
                else:
                    eligible.clear()
                if len(eligible) == 3:
                    target = evidence / f"http-fault-{lane}-recovered-ns"
                    if not target.exists():
                        temporary = target.with_suffix(".tmp")
                        temporary.write_text(f"{eligible[0]}\n")
                        temporary.rename(target)
            finished.wait(max(0, 0.5 - (ended - started) / 1_000_000_000))
    return records


def observe_failover(work, system, evidence):
    state = json.loads((work / "oauth-switchover.json").read_text())
    control = system.device_token(state["browser"])["access_token"]
    context = system.call("fault-control-token-context", "GET", "/auth/context", 200, token=control)
    check_current_authorization(state["context"], context)
    finished = Event()
    deadline = time.monotonic() + 155
    with ThreadPoolExecutor(max_workers=2) as pool:
        workers = {
            lane: pool.submit(sample_authorization, system, lane, token, state["context"], evidence, finished)
            for lane, token in (("revoked", state["oauth"]), ("valid", control))
        }
        try:
            while not (evidence / "http-fault-finished").exists():
                for worker in workers.values():
                    if worker.done():
                        worker.result()
                if time.monotonic() >= deadline:
                    raise RuntimeError("the IAM fault observation did not finish")
                time.sleep(0.1)
        finally:
            finished.set()
        records = {lane: worker.result() for lane, worker in workers.items()}
    started = int((evidence / "http-fault-started-ns").read_text())
    stopped = int((evidence / "http-fault-stopped-ns").read_text())
    leader = int((evidence / "http-fault-new-leader-ns").read_text())
    recovered = int((evidence / "http-fault-valid-recovered-ns").read_text())
    by_status = {}
    for lane, samples in records.items():
        by_status[lane] = {}
        for item in samples:
            if item["ended_ns"] >= started:
                status = str(item["status"] or item["transport_error"])
                by_status[lane][status] = by_status[lane].get(status, 0) + 1
    print(json.dumps({"result": "passed", "sample_interval_ms": 500,
                      "stop_to_first_stable_read_ms": (recovered - started) / 1_000_000,
                      "confirmed_stop_to_first_stable_read_ms": (recovered - stopped) / 1_000_000,
                      "stop_to_new_leader_observed_ms": (leader - started) / 1_000_000,
                      "first_stable_read_minus_observed_leader_ms": (recovered - leader) / 1_000_000,
                      "samples_from_fault": by_status}))


def main():
    os.umask(0o077)
    stage, directory = sys.argv[1:3]
    work = Path(directory)
    if stage == "bootstrap":
        admins = CLI["main"](work, return_administrators=True)
        (work / "oauth-test-administrators.json").write_text(json.dumps(admins))
        (work / "bootstrap-totp-next-window").write_text(str((int(time.time()) // 30 + 1) * 30))
        print(json.dumps({"stage": "offline-bootstrap", "result": "passed", "administrators": len(admins)}))
    elif stage == "before-switch":
        verify_before_switch(work, SystemAPI(sys.argv[3]))
    elif stage == "after-switch":
        verify_after_switch(work, SystemAPI(sys.argv[3]))
    elif stage == "observe-failover":
        observe_failover(work, SystemAPI(sys.argv[3]), Path(sys.argv[4]))
    else:
        raise ValueError("unknown acceptance stage")


if __name__ == "__main__":
    main()
