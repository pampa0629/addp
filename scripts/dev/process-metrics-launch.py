#!/usr/bin/env python3
"""Inject one development launch unit's inputs, then exec its receiver.

The SDK owns address, certificate and listener validation. This adapter owns
the development plan and the current launch unit's process environment.
"""

import json
import os
from pathlib import Path
import re
import runpy
import sys

PLAN_ENV = "ADDP_DEV_PROCESS_METRICS_PLAN"
SDK_ENV = "ADDP_PROCESS_METRICS_DEPLOYMENTS"
INVALID = "dev_process_metrics_plan_invalid"
FIELDS = {"module_name", "role", "listen", "endpoint", "tls_dir"}
CDC_SECRET_ENV = "TRANSFER_CONTINUOUS_WORKER_SERVICE_CLIENT_SECRET"
CDC_SECRET_FILE = ".dev-state/transfer-continuous-worker.key"
CDC_SECRET_OWNERS = {
    ("system", "system", "backend"),
    ("transfer-continuous-worker-1", "transfer", "worker"),
    ("transfer-continuous-worker-2", "transfer", "worker"),
}


# All launch modes share one module identity policy. System also provisions
# the configured machine clients. The continuous worker key is handled below.
BACKEND_MODULES = frozenset({
    "agent", "asset", "catalog", "copilot", "develop", "graph", "inference", "knowledge",
    "manager", "meta", "model", "monitor", "ontology", "orchestrator", "portal",
    "quality", "security", "service", "standard", "transfer", "workbench",
})
SYSTEM_CLIENT_MODULES = BACKEND_MODULES | {
    "system", "gateway", "ai_workflow", "document_workflow", "duckdb", "geopython_workflow",
    "jupyter_metrics", "model3d_workflow", "pointcloud_workflow", "prometheus",
    "spark_workflow", "supermap_metrics",
}
WORKER_MODULES = {
    "security-worker": "security",
    **{f"meta-worker-{i}": "meta" for i in (1, 2)},
    **{f"quality-worker-{i}": "quality" for i in (1, 2)},
    **{f"transfer-bounded-worker-{i}": "transfer" for i in (1, 2)},
    **{f"transfer-continuous-worker-{i}": "transfer" for i in (1, 2)},
}


def service_clients(unit, module, role):
    if (unit, module, role) == ("system", "system", "backend"):
        return SYSTEM_CLIENT_MODULES
    if ((role == "backend" and unit == module and module in BACKEND_MODULES)
            or (unit, module, role) == ("gateway", "gateway", "ingress")
            or (role == "worker" and WORKER_MODULES.get(unit) == module)):
        return {module}
    return set()


def unique_object(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError(INVALID)
        result[key] = value
    return result


def parse_plan(raw):
    if raw == "":
        return {}
    if len(raw.encode("utf-8")) > 256 << 10:
        raise ValueError(INVALID)
    plan = json.loads(raw, object_pairs_hook=unique_object)
    if not isinstance(plan, dict) or len(plan) > 1000:
        raise ValueError(INVALID)
    seen = {name: set() for name in ("listen", "endpoint", "tls_dir")}
    for name, deployment in plan.items():
        if not re.fullmatch(r"[a-z0-9][a-z0-9_-]{0,99}", name):
            raise ValueError(INVALID)
        if not isinstance(deployment, dict) or not FIELDS <= set(deployment) or set(deployment) - FIELDS - {"cgroup_v2"}:
            raise ValueError(INVALID)
        if any(not isinstance(value, str) or not value or len(value) > 1024
               for key, value in deployment.items() if key in FIELDS):
            raise ValueError(INVALID)
        if "cgroup_v2" in deployment and type(deployment["cgroup_v2"]) is not bool:
            raise ValueError(INVALID)
        if not re.fullmatch(r"[a-z0-9_-]{1,50}", deployment["module_name"]):
            raise ValueError(INVALID)
        if deployment["role"] not in {"backend", "worker", "scheduler", "ingress"}:
            raise ValueError(INVALID)
        for field, values in seen.items():
            if deployment[field] in values:
                raise ValueError(INVALID)
            values.add(deployment[field])
    return plan


def select_deployment(raw, unit, module, role):
    plan = parse_plan(raw)
    selected = plan.get(unit)
    if selected is None:
        return ""
    if selected["module_name"] != module or selected["role"] != role:
        raise ValueError(INVALID)
    return json.dumps([selected], ensure_ascii=False, separators=(",", ":"))


def read_native_cdc_secret(root, *, optional=False):
    path = root / CDC_SECRET_FILE
    if optional and not os.path.lexists(path):
        return None
    private_state = Path(__file__).resolve().parents[1] / "utils/private-state.py"
    try:
        value, _ = runpy.run_path(str(private_state))["read"](path, 0o600)
    except FileNotFoundError:
        raise ValueError(f"Missing {CDC_SECRET_FILE}") from None
    except (OSError, ValueError):
        raise ValueError(f"Invalid {CDC_SECRET_FILE}: requires a private file with mode 0600") from None
    value = value.removesuffix("\n")
    if optional and not value:
        return None
    if not 32 <= len(value.encode("utf-8")) <= 72 or value != value.strip() or "\n" in value or "\r" in value:
        raise ValueError(f"Invalid {CDC_SECRET_FILE}: requires a single-line 32–72 byte secret without surrounding whitespace")
    return value


# Keep launch controls, never fixture users, test data sources or secret paths.
ONLINE_CONTROLS = frozenset({
    "ADDP_ONLINE_HOST", "ADDP_ONLINE_HOSTED", "ADDP_ONLINE_OWNER_MANAGED",
    "ADDP_ONLINE_TEST", "ADDP_ONLINE_ARTIFACT_DIR", "ADDP_ONLINE_PG_CPU_ARM",
    "ADDP_ONLINE_ORCHESTRATOR_CASE", "ADDP_ONLINE_DEVELOP_SYSTEM_OBSERVER",
})
TEST_CREDENTIAL_SUFFIXES = (
    "_TEST_DSN", "_TEST_USER", "_TEST_PASSWORD", "_TEST_KEY", "_TEST_ACCESS_KEY", "_TEST_SECRET_KEY",
)


def fixture_keys(environment):
    for key in environment:
        if key in ONLINE_CONTROLS:
            continue
        name = key.upper()
        if name.startswith(("ADDP_ONLINE_", "ADDP_TEST_")) or name.endswith(TEST_CREDENTIAL_SUFFIXES):
            yield key


KNOWLEDGE_PRIVATE_INPUTS = (
    "KNOWLEDGE_DSN", "KNOWLEDGE_SEARCH_KEY", "KNOWLEDGE_SOURCE_URL",
    "KNOWLEDGE_SECURITY_ENABLED", "KNOWLEDGE_SECURITY_URL", "KNOWLEDGE_BATCH_EXECUTOR_DIR",
)


def launch(argv, environment):
    if len(argv) < 5:
        print("Usage: process-metrics-launch.py UNIT MODULE ROLE RECEIVER PROGRAM [ARGS...]", file=sys.stderr)
        return 2
    unit, module, role, receiver, *program = argv
    if (unit, module, role) == ("knowledge", "knowledge", "backend"):
        # This service uses a private DSN and index key. Never inherit platform or storage credentials.
        inputs = {
            "PATH", "HOME", "LANG", "TZ", "TMPDIR", "SERVICE_HOST", "SYSTEM_URL", "META_URL", "MANAGER_URL",
            "MEILISEARCH_URL", "GRPC_AUTH_TOKEN", *KNOWLEDGE_PRIVATE_INPUTS,
            "KNOWLEDGE_SERVICE_CLIENT_SECRET", "KNOWLEDGE_BACKEND_PORT", "KNOWLEDGE_MODEL_PROFILE",
            "KNOWLEDGE_DIMENSIONS", "KNOWLEDGE_READER", "KNOWLEDGE_DOCREADER_PORT",
            "ADDP_BUILD_ID", "ADDP_GIT_COMMIT", "ADDP_BUILT_AT", "ADDP_SOURCE_FINGERPRINT",
            "ADDP_OBSERVABILITY_TRACES_ENABLED", "ADDP_TRACE_DEPLOYMENTS", PLAN_ENV, SDK_ENV,
            "ADDP_ONLINE_HOST", "ADDP_ONLINE_HOSTED",
        }
        child = {k: v for k, v in environment.items() if k in inputs or k.startswith(("ADDP_RUNTIME_LOG_", "ADDP_HOST_NODE_"))}
    else:
        child = dict(environment)
        for key in KNOWLEDGE_PRIVATE_INPUTS:
            child.pop(key, None)
    for key in fixture_keys(environment):
        child.pop(key, None)
    if module not in ("system", "gateway", "manager", "meta"):
        child.pop("REDIS_PASSWORD", None)
        child.pop("REDIS_DB", None)
        if module != "develop":
            child.pop("REDIS_HOST", None)
            child.pop("REDIS_PORT", None)
    if module != "manager":
        child.pop("MANAGER_SEARCH_REDIS_PASSWORD", None)
        child.pop("MANAGER_SEARCH_REDIS_PASSWORD_FILE", None)
    if (unit, module, role) != ("system", "system", "backend"):
        child.pop("ADDP_INFRA_REDIS_CONFIG_PASSWORD", None)
        child.pop("ADDP_INFRA_PG_CONFIG_PASSWORD", None)
    if module != "develop":
        child.pop("DEVELOP_ADMISSION_REDIS_PASSWORD", None)
    child.pop("ADDP_DEV_WORKER_UNIT", None)
    child.pop("ADDP_DEV_ENV_READY", None)
    hosted = child.get("ADDP_ONLINE_HOSTED") == "1"
    native = not hosted and child.get("ADDP_ONLINE_HOST") != "1"
    if native:
        # start.sh has already exported the root .env. Do not let Go LoadEnv
        # fill removed keys back in after this unit's environment is final.
        child["ADDP_DEV_ENV_READY"] = "1"
        if role == "worker":
            child["ADDP_DEV_WORKER_UNIT"] = unit
    # Separate the Hosted per-run credential before filtering module identities.
    cdc_secret = child.pop(CDC_SECRET_ENV, None)
    allowed = {name.upper() + "_SERVICE_CLIENT_SECRET" for name in service_clients(unit, module, role)}
    for name in list(child):
        if name.upper().endswith("_SERVICE_CLIENT_SECRET") and name not in allowed:
            child.pop(name)
    if (unit, module, role) in CDC_SECRET_OWNERS:
        if not hosted:
            # Native and dedicated runners use the private file, never an inherited key.
            try:
                cdc_secret = read_native_cdc_secret(Path(child.get("PROJECT_ROOT") or "."), optional=unit == "system")
            except ValueError as error:
                print(error, file=sys.stderr)
                return 1
        if cdc_secret is not None:
            child[CDC_SECRET_ENV] = cdc_secret
    provider = child.get("ADDP_INFRA_SEARCH_PROVIDER") or "meilisearch"
    for name in list(child):
        owner_key = re.fullmatch(r"ADDP_(MEILISEARCH|ELASTICSEARCH)_([A-Z]+)_(KEY|USER|PASSWORD)", name)
        if owner_key and (owner_key[1].lower() != provider or owner_key[2].lower() != module):
            child.pop(name)
    if module in ("catalog", "asset") or provider == "elasticsearch":
        child.pop("MEILISEARCH_MASTER_KEY", None)
    selected = child.pop("ADDP_DATABASE_RUNTIME_MODULES", "")
    uses_database = module not in ("portal", "knowledge") and module in service_clients(unit, module, role)
    if not native and role == "worker" and (unit, module) in {
        ("meta-worker", "meta"), ("quality-worker", "quality"), ("transfer-bounded-worker", "transfer"),
        ("transfer-continuous-worker", "transfer"),
    }:
        uses_database = True
    if not uses_database:
        child.pop("ADDP_DATABASE_RUNTIME_USER", None)
        child.pop("ADDP_DATABASE_RUNTIME_PASSWORD", None)
    elif native and selected:
        policy = runpy.run_path(str(Path(__file__).resolve().parents[1] / "infra/module-database.py"))
        try:
            root = Path(environment.get("PROJECT_ROOT") or ".")
            if module in policy["configured"](environment):
                child.update(policy["credentials"](root, module, environment))
            else:
                policy["preflight"](root, environment, {module})
        except ValueError as error:
            print(error, file=sys.stderr)
            return 1
    for key in ("POSTGRES_USER", "POSTGRES_PASSWORD", "ADDP_DATABASE_DEPLOY_USER", "ADDP_DATABASE_DEPLOY_PASSWORD",
                "ADDP_DATABASE_BOOTSTRAP_USER", "ADDP_DATABASE_BOOTSTRAP_PASSWORD",
                "PGUSER", "PGPASSWORD", "PGPASSFILE", "MYSQL_PWD", "MYSQL_ROOT_PASSWORD"):
        child.pop(key, None)
    try:
        # A development root SDK input is forbidden, even without a new plan.
        # Never let an inherited module/role array select another launch unit.
        if child.get(SDK_ENV, ""):
            raise ValueError(INVALID)
        deployment = select_deployment(child.get(PLAN_ENV, ""), unit, module, role)
    except (ValueError, RecursionError, UnicodeError):
        print(INVALID, file=sys.stderr)
        deployment = ""
    child.pop(PLAN_ENV, None)
    child[SDK_ENV] = deployment
    os.execvpe(receiver, [receiver, "launch", "--module", module, "--role", role, "--", *program], child)


def backend_registration(module, port):
    import http.client

    connection = http.client.HTTPConnection("127.0.0.1", port, timeout=1)
    try:
        connection.request("GET", "/health/ready")
        response = connection.getresponse()
        if response.status != 200:
            return "未确认就绪"
        payload = response.read(32769)
        if len(payload) > 32768:
            return "未取得有效响应"
        data = json.loads(payload)
        if (not isinstance(data, dict) or data.get("status") != "ready" or data.get("module") != module
                or data.get("role") != "backend" or not isinstance(data.get("instance_id"), str)
                or not data["instance_id"].strip()):
            return "未确认实例"
        state = data.get("registration_state")
        if state in ("registered", "starting", "recovering", "failed", "stopped"):
            return state
        return "未提供注册状态"
    except (OSError, ValueError, RecursionError, http.client.HTTPException):
        return "未取得有效响应"
    finally:
        connection.close()


def background_check(specs, root, budget=5):
    """Observe the selected units once. Never infer admission from a PID or local readiness."""
    import threading
    import time

    deadline = time.monotonic() + budget
    backends, workers, requests = {}, {}, {}

    def sample(module, port):
        backends[module] = backend_registration(module, port)

    try:
        for spec in specs:
            kind, name, value = spec.split(":")
            if not re.fullmatch(r"[a-z][a-z0-9-]*", name) or not re.fullmatch(r"[1-9][0-9]{0,9}", value):
                raise ValueError("invalid launch unit")
            if kind == "backend":
                backends[name] = None
                threading.Thread(target=sample, args=(name, int(value)), daemon=True).start()
            elif kind == "worker":
                workers[name] = "未确认领取检查"
                path = root / ".dev-state" / f"claim-{name}-{value}"
                try:
                    path.mkdir(mode=0o700)
                except OSError:
                    # Never trust or remove an earlier launch's evidence.
                    workers[name] = "无法创建本次检查目录"
                else:
                    requests[name] = path
            else:
                raise ValueError("invalid launch role")

        while True:
            for name, path in requests.items():
                if (path / "open").is_dir():
                    workers[name] = "领取检查通过"
                elif (path / "waiting").is_dir():
                    workers[name] = "暂不能领取"
            remaining = deadline - time.monotonic()
            if remaining <= 0 or (all(backends.values()) and
                                  all(workers[n] == "领取检查通过" for n in requests)):
                break
            time.sleep(min(0.1, remaining))
        snapshot = backends.copy()
        print("本次后台工作检查（仅观察注册和领取条件，未投递任务）")
        registered = [name for name, state in snapshot.items() if state == "registered"]
        if registered:
            print("  Backend 已注册  " + "、".join(registered))
        for name, state in snapshot.items():
            if state != "registered":
                print(f"  ⚠ {name} Backend 注册未确认（{state or '超时'}）")
        for name, state in workers.items():
            print(f"  {'✓' if state == '领取检查通过' else '⚠'} {name}  {state}")
        if any(state != "registered" for state in snapshot.values()) or any(
                state != "领取检查通过" for state in workers.values()):
            print("  请核对注册状态和 Worker 日志。旧版本、执行槽已满或尚未轮询时，可能无法确认领取资格。")
    finally:
        for path in requests.values():
            for marker in (path / "open", path / "waiting", path):
                try:
                    marker.rmdir()
                except FileNotFoundError:
                    pass
                except OSError:
                    print(f"  ⚠ 未能清理本次检查目录 {marker.name}", file=sys.stderr)


def main(argv):
    if argv == ["--list-fixture-keys"]:
        keys = sorted(fixture_keys(os.environ))
        if any(not re.fullmatch(r"[A-Za-z_][A-Za-z0-9_]*", key) for key in keys):
            print("Invalid fixture environment variable name", file=sys.stderr)
            return 1
        for key in keys:
            print(key)
        return 0
    if argv[:1] == ["--background-check"]:
        background_check(argv[1:], Path.cwd())
        return 0
    if len(argv) == 2 and argv[0] == "--check-native-cdc-secret":
        try:
            read_native_cdc_secret(Path(argv[1]))
        except ValueError as error:
            print(error, file=sys.stderr)
            return 1
        return 0
    return launch(argv, os.environ)


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
