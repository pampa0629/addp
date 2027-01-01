"""Deliver one pre-provisioned runtime login per platform database owner."""
import json
import os
from pathlib import Path
import re
import runpy
import sys
import tempfile

PRIVATE = runpy.run_path(str(Path(__file__).resolve().parents[1] / "utils/private-state.py"))
MODULES = "ADDP_DATABASE_RUNTIME_MODULES"
USER = "ADDP_DATABASE_RUNTIME_USER"
PASSWORD = "ADDP_DATABASE_RUNTIME_PASSWORD"
OWNERS = frozenset("""
    system gateway meta inference workbench manager security orchestrator monitor standard model
    service asset catalog graph ontology develop quality transfer agent copilot
""".split())
WORKERS = {
    "meta": ("meta-worker",),
    "quality": ("quality-worker",),
    "security": ("security-worker",),
    "transfer": ("transfer-bounded-worker", "transfer-continuous-worker"),
}


def configured(env):
    names = env[MODULES].split(",")
    if not set(names) <= OWNERS or len(names) != len(set(names)):
        raise ValueError("Invalid ADDP_DATABASE_RUNTIME_MODULES")
    if env.get(USER) in {f"addp_{owner}_runtime" for owner in OWNERS}:
        raise ValueError("A private module login cannot be used as the shared runtime login")
    return set(names)


def directory(root):
    return root / ".dev-state/database-runtime"


def credentials(root, owner, env):
    """Only accept a literal two-line env file, never source or interpolate it."""
    if owner not in OWNERS:
        raise ValueError("Unknown platform database owner")
    folder = directory(root)
    path = folder / (owner + ".env")
    try:
        if not folder.is_absolute() or not folder.is_dir():
            raise ValueError()
        PRIVATE["directory"](folder, 0o700)
        value, _ = PRIVATE["read"](path, 0o600)
        login = f"addp_{owner}_runtime"
        match = re.fullmatch(rf"{USER}={login}\n{PASSWORD}=([A-Za-z0-9_-]{{32,128}})\n?", value)
        if not match or login in (env.get(USER), env.get("ADDP_DATABASE_DEPLOY_USER"), env.get("POSTGRES_USER")):
            raise ValueError()
        return {USER: login, PASSWORD: match[1]}
    except (OSError, ValueError):
        raise ValueError(f"Invalid private database runtime file for {owner} (directory 0700, file 0600)") from None


def preflight(root, env, selected):
    private = configured(env)
    for owner in sorted(selected & private):
        credentials(root, owner, env)
    if selected - private and (not env.get(USER) or not env.get(PASSWORD)):
        raise ValueError("Unmigrated modules require ADDP_DATABASE_RUNTIME_USER and ADDP_DATABASE_RUNTIME_PASSWORD")


def native_selection(mode, names):
    if mode == "all":
        return OWNERS
    if mode == "exact":
        if not names or not set(names) <= OWNERS:
            raise ValueError("Unknown database owner")
        return set(names)
    if mode != "scoped" or not names:
        raise ValueError("Invalid database selection")
    # start.sh starts the common dependencies even for a scoped restart.
    selected = {"gateway", "system"} | (set(names) & OWNERS)
    if set(names) - {"asset", "catalog", "ontology"}:
        selected.add("meta")
    if "gateway" in names or "console" in names:
        selected.update("manager transfer orchestrator develop service monitor copilot standard model quality security catalog ontology".split())
    for module, dependency in (("manager", "transfer"), ("portal", "asset"), ("copilot", "develop"),
                               ("model", "standard"), ("quality", "standard"), ("workbench", "service")):
        if module in names:
            selected.add(dependency)
    return selected


def compose(root, env, services):
    """Compose environment lists take precedence over env_file, so override both keys explicitly."""
    private = configured(env)
    overrides = {}
    if "system-backend" not in services:
        raise ValueError("Missing System database service")
    for owner in sorted(OWNERS):
        backend = "gateway" if owner == "gateway" else owner + "-backend"
        targets = services.intersection((backend, *WORKERS.get(owner, ())))
        if not targets:
            continue
        if owner in private:
            login = credentials(root, owner, env)
            for service in sorted(targets):
                overrides[service] = {"environment": login}
        else:
            preflight(root, env, {owner})
    if overrides:
        # Production startup holds the workspace lifecycle lock and removes the file on exit.
        with tempfile.NamedTemporaryFile(mode="w", prefix=".compose-", suffix=".json",
                                         dir=directory(root), delete=False) as stream:
            try:
                json.dump({"services": overrides}, stream)
                stream.flush()
                print(stream.name, flush=True)
            except BaseException:
                Path(stream.name).unlink(missing_ok=True)
                raise


def main(action, root, *args):
    env = os.environ
    root = Path(root)
    if action == "check":
        preflight(root, env, native_selection(args[0], args[1:]))
    elif action == "compose":
        compose(root, env, set(sys.stdin.read().splitlines()))
    elif action in ("prepare", "verify"):
        owner, target = args
        if owner not in OWNERS:
            raise ValueError("Unknown platform database owner")
        if owner in configured(env):
            env.update(credentials(root, owner, env))
        else:
            preflight(root, env, {owner})
        if action == "verify":
            for key in ("ADDP_DATABASE_DEPLOY_USER", "ADDP_DATABASE_DEPLOY_PASSWORD", "POSTGRES_USER", "POSTGRES_PASSWORD",
                        "ADDP_DATABASE_BOOTSTRAP_USER", "ADDP_DATABASE_BOOTSTRAP_PASSWORD", "KNOWLEDGE_DSN",
                        "PGUSER", "PGPASSWORD", "PGPASSFILE", "MYSQL_PWD", "MYSQL_ROOT_PASSWORD",
                        "ADDP_INFRA_PG_CONFIG_PASSWORD", "ADDP_INFRA_REDIS_CONFIG_PASSWORD", MODULES):
                env.pop(key, None)
            env["ADDP_DEV_ENV_READY"] = "1"
            os.execv(target, [target, "check-database"])
        # Keep private values off stdout, argv and the parent launcher's environment.
        os.execvp("bash", ["bash", "-ec", 'ROOT_DIR=$1; source "$1/scripts/dev/platform-database.sh"; '
                             'addp_dev_install_database "$2" "$3"', "prepare", str(root), owner, target])
    else:
        raise ValueError("Unknown runtime database command")


if __name__ == "__main__":
    try:
        main(*sys.argv[1:])
    except (OSError, ValueError) as error:
        sys.exit(str(error))
