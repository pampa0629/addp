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


def launch(argv, environment):
    if len(argv) < 5:
        print("Usage: process-metrics-launch.py UNIT MODULE ROLE RECEIVER PROGRAM [ARGS...]", file=sys.stderr)
        return 2
    unit, module, role, receiver, *program = argv
    child = dict(environment)
    if module not in ("system", "gateway", "manager", "meta"):
        child.pop("REDIS_PASSWORD", None)
        child.pop("REDIS_DB", None)
        if module != "develop":
            child.pop("REDIS_HOST", None)
            child.pop("REDIS_PORT", None)
    if module != "manager":
        child.pop("MANAGER_SEARCH_REDIS_PASSWORD", None)
        child.pop("MANAGER_SEARCH_REDIS_PASSWORD_FILE", None)
    if module != "system":
        child.pop("ADDP_INFRA_REDIS_CONFIG_PASSWORD", None)
    if module != "develop":
        child.pop("DEVELOP_ADMISSION_REDIS_PASSWORD", None)
    cdc_secret = child.pop(CDC_SECRET_ENV, None)
    if (unit, module, role) in CDC_SECRET_OWNERS:
        if child.get("ADDP_ONLINE_HOSTED") != "1":
            # Native dotenv loaders also read the root .env. Keep this
            # credential in private state, outside their shared input.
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
    child.pop("ADDP_DATABASE_DEPLOY_USER", None)
    child.pop("ADDP_DATABASE_DEPLOY_PASSWORD", None)
    if child.get("ADDP_DATABASE_RUNTIME_USER") and module in ("system", "meta", "gateway", "inference", "workbench", "manager", "security", "agent", "copilot", "orchestrator", "monitor", "standard", "model", "service", "asset", "catalog", "graph", "ontology", "develop", "quality", "transfer"):
        # These processes use the prepared platform schema. The bootstrap
        # login also serves unmigrated owners and must stay outside these children.
        for key in ("POSTGRES_USER", "POSTGRES_PASSWORD"):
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


def main(argv):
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
